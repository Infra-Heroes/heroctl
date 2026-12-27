package cmd

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// signupRun plays a person: lines are typed, passwords are the hidden inputs, and each
// refusal answers one attempt before the signup is accepted.
func signupRun(t *testing.T, lines string, passwords []string, refusals ...error) (string, []client.SignupRequest, error) {
	t.Helper()
	var out strings.Builder
	var sent []client.SignupRequest
	f := &signupForm{in: bufio.NewReader(strings.NewReader(lines)), out: &out, password: func() ([]byte, error) {
		if len(passwords) == 0 {
			return nil, io.EOF
		}
		p := passwords[0]
		passwords = passwords[1:]
		return []byte(p), nil
	}}
	err := runSignup(context.Background(), f, func(_ context.Context, r client.SignupRequest) (*client.SignupResponse, error) {
		sent = append(sent, r)
		if len(sent) <= len(refusals) {
			return nil, refusals[len(sent)-1]
		}
		resp := &client.SignupResponse{ConfirmEmailSent: true}
		resp.Org.Name = r.OrgName
		return resp, nil
	})
	return out.String(), sent, err
}

const (
	goodPassword = "Correct-Horse-1"
	goodLines    = "CODE-1\neve@example.org\neve\nacme\n"
)

func TestSignupSaysWhatIsNeededBeforeItAsks(t *testing.T) {
	out, sent, err := signupRun(t, goodLines, []string{goodPassword, goodPassword})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"https://infra-heroes.de/signup", "invitation into an organisation works too", "/agb", "/datenschutz", "at least 12 characters", "mail to eve@example.org"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, goodPassword) {
		t.Error("the password is in the output")
	}
	want := client.SignupRequest{InviteCode: "CODE-1", Email: "eve@example.org", Username: "eve", OrgName: "acme", Password: goodPassword}
	if len(sent) != 1 || sent[0] != want {
		t.Errorf("sent %d requests", len(sent))
	}
}

func TestSignupAsksAgainForWhatIsClearlyWrong(t *testing.T) {
	out, sent, err := signupRun(t, "\nCODE-1\nnot-an-address\neve@example.org\neve\nacme\n",
		[]string{"short", goodPassword, "Correct-Horse-2", goodPassword, goodPassword})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"this is required", "this is not an email address", "it needs at least 12 characters", "the two do not match"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if len(sent) != 1 || sent[0].Password != goodPassword || sent[0].Email != "eve@example.org" {
		t.Errorf("sent %d requests", len(sent))
	}
}

func TestSignupAsksOnlyForTheRefusedField(t *testing.T) {
	out, sent, err := signupRun(t, goodLines+"CODE-2\nacme-two\n", []string{goodPassword, goodPassword, "Better-Horse-22", "Better-Horse-22"},
		&client.StatusError{Code: http.StatusForbidden, Message: "invalid signup code"},
		&client.StatusError{Code: http.StatusConflict, Message: "org_name: an organisation with this name already exists"},
		&client.StatusError{Code: http.StatusBadRequest, Message: "password does not meet the requirements, it needs a symbol"})
	if err != nil {
		t.Fatal(err)
	}
	last := sent[len(sent)-1]
	want := client.SignupRequest{InviteCode: "CODE-2", Email: "eve@example.org", Username: "eve", OrgName: "acme-two", Password: "Better-Horse-22"}
	if len(sent) != 4 || last != want {
		t.Errorf("%d attempts, last for %s", len(sent), last.OrgName)
	}
	if strings.Count(out, "Email: ") != 1 || !strings.Contains(out, "Not accepted: invalid signup code") {
		t.Errorf("output:\n%s", out)
	}
}

func TestSignupStopsWhenAnotherAnswerWouldNotHelp(t *testing.T) {
	for name, refusal := range map[string]error{
		"offline":     errors.New("dial tcp: no route to host"),
		"broken":      &client.StatusError{Code: http.StatusInternalServerError, Message: "signup failed"},
		"busy":        &client.StatusError{Code: http.StatusTooManyRequests},
		"unknown 400": &client.StatusError{Code: http.StatusBadRequest, Message: "invalid request body"},
	} {
		if _, sent, err := signupRun(t, goodLines, []string{goodPassword, goodPassword}, refusal); !errors.Is(err, refusal) || len(sent) != 1 {
			t.Errorf("%s: %d attempts, err %v", name, len(sent), err)
		}
	}
}

func TestSignupEndsWhenTheInputEnds(t *testing.T) {
	if _, sent, err := signupRun(t, "CODE-1\n", nil); !errors.Is(err, io.EOF) || len(sent) != 0 {
		t.Errorf("fields: %v", err)
	}
	if _, _, err := signupRun(t, goodLines, nil); !errors.Is(err, io.EOF) {
		t.Errorf("password: %v", err)
	}
	if _, _, err := signupRun(t, goodLines, []string{goodPassword}); !errors.Is(err, io.EOF) {
		t.Errorf("repeated password: %v", err)
	}
	code := &client.StatusError{Code: http.StatusForbidden, Message: "invalid signup code"}
	if _, _, err := signupRun(t, goodLines, []string{goodPassword, goodPassword}, code); !errors.Is(err, io.EOF) {
		t.Errorf("after a refusal: %v", err)
	}
}

func TestSignupWithAnInvitationSaysHowToJoin(t *testing.T) {
	var out strings.Builder
	f := &signupForm{out: &out, req: client.SignupRequest{InviteCode: "inv-1"}}
	f.printCreated(&client.SignupResponse{InvitedTo: "acme"})
	if !strings.Contains(out.String(), "Then join acme with: heroctl accept-invite inv-1") {
		t.Errorf("output:\n%s", out.String())
	}
	other := &client.StatusError{Code: http.StatusForbidden, Message: "this invitation is for a different email address: register with the address it was sent to"}
	if got := refusedField(other); got != "email" {
		t.Errorf("asks for %q again, want the email", got)
	}
}

func TestRefusedField(t *testing.T) {
	for msg, want := range map[string]string{
		"username is required": "username", "User already exists": "username", `"x" is not an email address`: "email", "nothing known": "",
	} {
		if got := refusedField(&client.StatusError{Code: http.StatusBadRequest, Message: msg}); got != want {
			t.Errorf("%q: %q, want %q", msg, got, want)
		}
	}
}

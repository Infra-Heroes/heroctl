package cmd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/Infra-Heroes/heroctl/internal/build"
	"github.com/Infra-Heroes/heroctl/internal/client"
)

// minPassword is the shortest password the platform takes.
const minPassword = 12

const signupIntro = `A new account needs a signup code. None yet? Request one at https://infra-heroes.de/signup
The code of an invitation into an organisation works too, with the invited address. It
gives you an account of your own; you join that organisation afterwards.

By creating an account you accept the terms (https://infra-heroes.de/agb). The privacy
policy is at https://infra-heroes.de/datenschutz

`

func signupCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "signup",
		Short: "Create a new account",
		Long: `Create a new account with an organisation and a first project called default.

It asks for a signup code (request one at https://infra-heroes.de/signup) or the code of
an invitation into an organisation, your email address, a username, the name of your organisation and a password of at least 12
characters. When the platform refuses one of them, only that one is asked again.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if build.ServerURL == "" {
				return fmt.Errorf("binary is not configured — build with -ldflags to set ServerURL")
			}
			form := &signupForm{
				in:  bufio.NewReader(cmd.InOrStdin()),
				out: cmd.OutOrStdout(),
				password: func() ([]byte, error) {
					return term.ReadPassword(int(os.Stdin.Fd())) // #nosec G115 -- a file descriptor always fits in an int
				},
			}
			return runSignup(cmd.Context(), form, client.New(build.ServerURL, "", "", nil).Signup)
		},
	}
}

// signupForm asks for what a signup needs.
type signupForm struct {
	in       *bufio.Reader
	out      io.Writer
	password func() ([]byte, error)
	req      client.SignupRequest
}

// signupField is one question of the form.
type signupField struct {
	name, label, hint string
	value             *string
	check             func(string) error
}

func (f *signupForm) fields() []signupField {
	return []signupField{
		{"code", "Signup or invitation code", "", &f.req.InviteCode, notEmpty},
		{"email", "Email", "", &f.req.Email, checkEmail},
		{"username", "Username", "", &f.req.Username, notEmpty},
		{"org", "Organisation", "your company or team, it is on every invoice", &f.req.OrgName, notEmpty},
	}
}

func notEmpty(v string) error {
	if v == "" {
		return errors.New("this is required")
	}
	return nil
}

func checkEmail(v string) error {
	if addr, err := mail.ParseAddress(v); err != nil || addr.Address != v {
		return errors.New("this is not an email address")
	}
	return nil
}

// ask puts the question until the answer passes its check.
func (f *signupForm) ask(q signupField) error {
	for {
		label := q.label
		if q.hint != "" {
			label += " (" + q.hint + ")"
		}
		_, _ = fmt.Fprintf(f.out, "%s: ", label)
		line, err := f.in.ReadString('\n')
		value := strings.TrimSpace(line)
		if err != nil && value == "" {
			return fmt.Errorf("read %s: %w", strings.ToLower(q.label), err)
		}
		if bad := q.check(value); bad != nil {
			_, _ = fmt.Fprintf(f.out, "  %s\n", bad)
			continue
		}
		*q.value = value
		return nil
	}
}

func (f *signupForm) readPassword(label string) (string, error) {
	_, _ = fmt.Fprint(f.out, label)
	b, err := f.password()
	_, _ = fmt.Fprintln(f.out)
	if err != nil {
		return "", fmt.Errorf("read password: %w", err)
	}
	return string(b), nil
}

// askPassword asks twice: the input is hidden, so a typo would lock the person out.
func (f *signupForm) askPassword() error {
	for {
		first, err := f.readPassword(fmt.Sprintf("Password (at least %d characters, upper and lower case, a digit and a symbol; input hidden): ", minPassword))
		if err != nil {
			return err
		}
		if utf8.RuneCountInString(first) < minPassword {
			_, _ = fmt.Fprintf(f.out, "  it needs at least %d characters\n", minPassword)
			continue
		}
		again, err := f.readPassword("Repeat the password: ")
		if err != nil {
			return err
		}
		if first != again {
			_, _ = fmt.Fprintln(f.out, "  the two do not match")
			continue
		}
		f.req.Password = first
		return nil
	}
}

// refusedField names the field a refusal is about, or "" when no other answer would
// help: the platform is unreachable, busy or broken.
func refusedField(err error) string {
	var se *client.StatusError
	if !errors.As(err, &se) {
		return ""
	}
	msg := strings.ToLower(se.Message)
	switch se.Code {
	case http.StatusForbidden:
		// An invitation counts only for the address it was sent to.
		if strings.Contains(msg, "different email address") {
			return "email"
		}
		return "code"
	case http.StatusBadRequest, http.StatusConflict:
	default:
		return ""
	}
	for _, f := range []struct{ word, field string }{
		{"org_name", "org"}, {"password", "password"}, {"email", "email"}, {"username", "username"}, {"user", "username"},
	} {
		if strings.Contains(msg, f.word) {
			return f.field
		}
	}
	return ""
}

// runSignup asks for everything, sends it, and asks again only for what was refused.
func runSignup(ctx context.Context, f *signupForm, send func(context.Context, client.SignupRequest) (*client.SignupResponse, error)) error {
	_, _ = fmt.Fprint(f.out, signupIntro)
	for _, q := range f.fields() {
		if err := f.ask(q); err != nil {
			return err
		}
	}
	if err := f.askPassword(); err != nil {
		return err
	}
	for {
		resp, err := send(ctx, f.req)
		if err == nil {
			f.printCreated(resp)
			return nil
		}
		refused := refusedField(err)
		if refused == "" {
			return fmt.Errorf("signup: %w", err)
		}
		_, _ = fmt.Fprintf(f.out, "\nNot accepted: %v\n", err)
		if err := f.askAgain(refused); err != nil {
			return err
		}
	}
}

func (f *signupForm) askAgain(field string) error {
	for _, q := range f.fields() {
		if q.name == field {
			return f.ask(q)
		}
	}
	return f.askPassword()
}

func (f *signupForm) printCreated(resp *client.SignupResponse) {
	_, _ = fmt.Fprintf(f.out, "\nAccount created successfully.\n")
	_, _ = fmt.Fprintf(f.out, "Org:     %s (ID: %s)\n", resp.Org.Name, resp.Org.ID)
	_, _ = fmt.Fprintf(f.out, "Project: %s (ID: %s)\n", resp.Project.Name, resp.Project.ID)
	if resp.ConfirmEmailSent {
		_, _ = fmt.Fprintf(f.out, "\nWe sent a mail to %s. Open the link in it to confirm the address.\n", f.req.Email)
	}
	_, _ = fmt.Fprintln(f.out, "\nRun 'heroctl login' to authenticate.")
	if resp.InvitedTo != "" {
		_, _ = fmt.Fprintf(f.out, "Then join %s with: heroctl accept-invite %s\n", resp.InvitedTo, f.req.InviteCode)
	}
}

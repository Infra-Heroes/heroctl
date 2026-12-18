package cmd

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func prompterFor(input string) (*initPrompter, *strings.Builder) {
	var out strings.Builder
	return newInitPrompter(strings.NewReader(input), &out), &out
}

func TestPrompterTextTakesTheDefaultAndAsksAgainWhenRejected(t *testing.T) {
	notX := func(s string) error {
		if s == "x" {
			return errors.New("not x")
		}
		return nil
	}
	p, out := prompterFor("\nx\n  fine  \n")
	if got, err := p.text("Q", "def", notX); err != nil || got != "def" {
		t.Fatalf("empty answer = %q, %v; want the default", got, err)
	}
	if got, err := p.text("Q", "", notX); err != nil || got != "fine" {
		t.Fatalf("answer = %q, %v; want the trimmed second answer", got, err)
	}
	if !strings.Contains(out.String(), "Q [def]: ") || !strings.Contains(out.String(), "not x") {
		t.Errorf("output %q lacks the default or the reason", out.String())
	}
}

func TestPrompterTextChecksTheDefaultToo(t *testing.T) {
	p, _ := prompterFor("\nok\n")
	got, err := p.text("Q", "BAD", func(s string) error {
		if s == "BAD" {
			return errors.New("bad")
		}
		return nil
	})
	if err != nil || got != "ok" {
		t.Fatalf("got %q, %v; an invalid default must not be taken", got, err)
	}
}

func TestPrompterNumberStaysInItsRange(t *testing.T) {
	p, out := prompterFor("0\nseven\n17\n4\n")
	n, err := p.number("vCPUs", 1, 1, 16)
	if err != nil || n != 4 {
		t.Fatalf("number = %d, %v; want 4", n, err)
	}
	if c := strings.Count(out.String(), "from 1 to 16"); c != 3 {
		t.Errorf("%d rejections explained, want 3:\n%s", c, out.String())
	}
}

func TestPrompterYesNo(t *testing.T) {
	for _, tc := range []struct {
		in   string
		def  bool
		want bool
	}{
		{"\n", true, true}, {"\n", false, false}, {"y\n", false, true}, {"YES\n", false, true},
		{"n\n", true, false}, {"No\n", true, false}, {"maybe\ny\n", false, true},
	} {
		p, _ := prompterFor(tc.in)
		if got, err := p.yesNo("Q", tc.def); err != nil || got != tc.want {
			t.Errorf("yesNo(%q, default %v) = %v, %v; want %v", tc.in, tc.def, got, err, tc.want)
		}
	}
}

func TestPrompterChoiceByNameOrNumber(t *testing.T) {
	opts := []string{"go", "node", "python"}
	for in, want := range map[string]string{"2\n": "node", "python\n": "python", "\n": "go", "9\nrust\ngo\n": "go"} {
		p, _ := prompterFor(in)
		got, err := p.choice("Language", opts, "go")
		if err != nil || initPick(opts, got) != want {
			t.Errorf("choice(%q) = %q, %v; want %s", in, got, err, want)
		}
	}
}

func TestPrompterListSkipsRejectedEntries(t *testing.T) {
	p, out := prompterFor("A\nbad one\nB\n\n")
	got, err := p.list("Names", checkInitKey)
	if err != nil || strings.Join(got, ",") != "A,B" {
		t.Fatalf("list = %v, %v; want [A B]", got, err)
	}
	if !strings.Contains(out.String(), `"bad one"`) {
		t.Errorf("the rejected entry was not explained:\n%s", out.String())
	}
}

func TestPrompterInputEnds(t *testing.T) {
	p, _ := prompterFor("")
	if _, err := p.text("Q", "d", nil); !errors.Is(err, errInitInputEnded) {
		t.Fatalf("err = %v, want errInitInputEnded", err)
	}
	// A last line without a newline is still an answer.
	p, _ = prompterFor("last")
	if got, err := p.text("Q", "", nil); err != nil || got != "last" {
		t.Fatalf("got %q, %v; want the unterminated last line", got, err)
	}
	if _, err := p.yesNo("Q", true); !errors.Is(err, errInitInputEnded) {
		t.Fatalf("yesNo after the end: err = %v", err)
	}
	if _, err := p.list("Q", checkInitKey); !errors.Is(err, errInitInputEnded) {
		t.Fatalf("list after the end: err = %v", err)
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, fmt.Errorf("disk on fire") }

func TestPrompterPassesOnReadErrors(t *testing.T) {
	p := newInitPrompter(failingReader{}, &strings.Builder{})
	if _, err := p.text("Q", "", nil); err == nil || errors.Is(err, errInitInputEnded) {
		t.Fatalf("err = %v, want the read error", err)
	}
	if _, err := p.number("Q", 1, 1, 2); err == nil {
		t.Fatal("number: want the read error")
	}
}

func TestInitChecks(t *testing.T) {
	for _, tc := range []struct {
		name  string
		check func(string) error
		ok    []string
		bad   []string
	}{
		{"name", checkInitName, []string{"a", "my-app", "app2"}, []string{"", "My-App", "-app", "app_1"}},
		{"project", checkInitProject, []string{"", "shop", "my.proj_1"}, []string{"-x", "a b"}},
		{"health path", checkInitHealthPath, []string{"/", "/healthz", "/api/health"}, []string{"healthz", "/a b", `/"x`}},
		{"key", checkInitKey, []string{"API_KEY", "_x", "k1"}, []string{"stripe-key", "1KEY", "", "A B"}},
		{"env", checkInitEnvVar, []string{"A=b", "LOG_LEVEL = debug", "EMPTY="}, []string{"novalue", "bad-key=1", "K=secret:K", "K=a\x01b"}},
	} {
		for _, s := range tc.ok {
			if err := tc.check(s); err != nil {
				t.Errorf("%s %q rejected: %v", tc.name, s, err)
			}
		}
		for _, s := range tc.bad {
			if tc.check(s) == nil {
				t.Errorf("%s %q accepted", tc.name, s)
			}
		}
	}
}

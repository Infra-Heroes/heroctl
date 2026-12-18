package cmd

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

func formKey(s string) tea.KeyPressMsg {
	codes := map[string]rune{
		"enter": tea.KeyEnter, "esc": tea.KeyEscape, "up": tea.KeyUp, "down": tea.KeyDown, "left": tea.KeyLeft,
		"right": tea.KeyRight, "tab": tea.KeyTab, "backspace": tea.KeyBackspace, "delete": tea.KeyDelete,
		"home": tea.KeyHome, "end": tea.KeyEnd, "pgup": tea.KeyPgUp, "pgdown": tea.KeyPgDown,
	}
	if c, ok := codes[s]; ok {
		return tea.KeyPressMsg{Code: c}
	}
	if rest, ok := strings.CutPrefix(s, "ctrl+"); ok {
		return tea.KeyPressMsg{Code: rune(rest[0]), Mod: tea.ModCtrl}
	}
	return tea.KeyPressMsg{Code: []rune(s)[0], Text: s}
}

func formPress(t *testing.T, m initForm, keys ...string) initForm {
	t.Helper()
	for _, k := range keys {
		next, _ := m.Update(formKey(k))
		m = next.(initForm)
	}
	return m
}

// formType types text key by key and presses enter.
func formType(t *testing.T, m initForm, text string) initForm {
	t.Helper()
	for _, r := range text {
		m = formPress(t, m, string(r))
	}
	return formPress(t, m, "enter")
}

// formUntil takes defaults until the question starts with label.
func formUntil(t *testing.T, m initForm, label string) initForm {
	t.Helper()
	for i := 0; i < 60 && m.q != nil; i++ {
		if strings.HasPrefix(m.q.label, label) {
			return m
		}
		m = formPress(t, m, "enter")
	}
	t.Fatalf("question %q never came", label)
	return m
}

func formScreen(m initForm) string { return ansi.Strip(m.render()) }

func TestInitFormDefaultsMatchLineByLine(t *testing.T) {
	for _, lang := range initLanguages() {
		m := newInitForm("shop", lang, "prod")
		for i := 0; i < 60 && m.q != nil; i++ {
			m = formPress(t, m, "enter")
		}
		p, _ := prompterFor(strings.Repeat("\n", 30))
		want, err := askInitAnswers(p, "shop", lang, "prod")
		if err != nil {
			t.Fatal(err)
		}
		if got := renderInitHeroToml(m.answers); got != renderInitHeroToml(want) {
			t.Errorf("%s: the form gives\n%s\nline by line gives\n%s", lang, got, renderInitHeroToml(want))
		}
		next, cmd := m.Update(formKey("enter"))
		if !next.(initForm).done || cmd == nil {
			t.Errorf("%s: enter on the review does not finish", lang)
		}
	}
}

func TestInitFormTakesAnswersAndExplainsRefusedOnes(t *testing.T) {
	m := newInitForm("shop", "go", "")
	m = formType(t, m, "My App")
	if m.reason == "" || len(m.given) != 0 || !strings.Contains(formScreen(m), "lower case letters") {
		t.Fatalf("a bad name was taken:\n%s", formScreen(m))
	}
	m = formType(t, formPress(t, m, "ctrl+u"), "my-app")
	if !strings.HasPrefix(m.q.label, "Language") || m.q.options[m.cursor] != "go" {
		t.Fatalf("after the name: %+v, cursor %d", m.q, m.cursor)
	}
	m = formPress(t, m, "down", "enter") // node
	m = formType(t, formUntil(t, m, "Memory"), "1024")
	m = formPress(t, formUntil(t, m, "Sleep"), "y", "enter")
	m = formType(t, formUntil(t, m, "Environment"), "A=1")
	m = formType(t, m, "B=2")
	if len(m.items) != 2 || !strings.Contains(formScreen(m), "+ A=1") {
		t.Fatalf("items %v\n%s", m.items, formScreen(m))
	}
	m = formPress(t, m, "backspace", "backspace", "3", "enter", "enter") // B=2 becomes B=3
	m = formPress(t, formUntil(t, m, "Database next"), "2", "enter")
	m = formPress(t, formUntil(t, m, "Advanced settings"), "enter")
	if m.q != nil {
		t.Fatalf("still asking %q", m.q.label)
	}
	a := m.answers
	if a.Name != "my-app" || a.Lang != "node" || a.MemoryMB != 1024 || !a.ScaleToZero || a.Database != "postgres" {
		t.Errorf("answers: %+v", a)
	}
	if got := renderInitHeroToml(a); !strings.Contains(got, `A = "1"`) || !strings.Contains(got, `B = "3"`) {
		t.Errorf("variables missing:\n%s", got)
	}
}

// Going back keeps the later answers as a proposal, also for the second job.
func TestInitFormGoesBackWithoutLosingAnswers(t *testing.T) {
	m := formUntil(t, newInitForm("shop", "go", ""), "Memory")
	m = formType(t, m, "2048")
	m = formPress(t, m, "9", "esc")
	if !strings.HasPrefix(m.q.label, "Memory") || string(m.input) != "2048" {
		t.Fatalf("back shows %q with %q", m.q.label, string(m.input))
	}
	if m = formPress(t, m, "enter"); string(m.input) != "9" {
		t.Errorf("what was typed for the next question is lost: %q", string(m.input))
	}
	m = formPress(t, m, "ctrl+u")

	m = formPress(t, formUntil(t, m, "Advanced settings"), "y", "enter")
	for _, name := range []string{"one", "two"} {
		m = formPress(t, formUntil(t, m, "Add "), "y", "enter")
		m = formType(t, m, name)
		m = formType(t, formUntil(t, m, "Command"), "run "+name)
		m = formPress(t, m, "enter")
	}
	for !strings.HasPrefix(m.q.label, "Job name") {
		m = formPress(t, m, "esc")
	}
	if string(m.input) != "two" || len(m.answers.Jobs) != 1 {
		t.Errorf("second job shows %q, jobs so far %+v", string(m.input), m.answers.Jobs)
	}
	first := newInitForm("shop", "go", "")
	if got := formPress(t, first, "esc"); got.q == nil || len(got.given) != 0 {
		t.Error("esc on the first question must do nothing")
	}
}

func TestInitFormEditsTheInput(t *testing.T) {
	m := newInitForm("shop", "go", "")
	m = formPress(t, m, "tab", "home", "x", "right", "delete", "end", "left", "left", "right", "a", "ctrl+a", "ctrl+e", "z")
	if got := string(m.input); got != "xsoapz" {
		t.Errorf("input = %q, want xsoapz", got)
	}
	if !strings.Contains(formScreen(formPress(t, m, "left")), "> xsoapz") {
		t.Error("the cursor hides a letter")
	}
}

func TestInitFormPaste(t *testing.T) {
	paste := func(m initForm, s string) initForm {
		next, _ := m.Update(tea.PasteMsg{Content: s})
		return next.(initForm)
	}
	m := paste(newInitForm("shop", "go", ""), "web\nother")
	if string(m.input) != "web" {
		t.Errorf("one-line question took %q", string(m.input))
	}
	m = paste(formUntil(t, m, "Environment"), "# comment\r\nA=1\r\n\r\nB=2\r\n")
	if strings.Join(m.items, ",") != "A=1,B=2" {
		t.Errorf("items = %v", m.items)
	}
	m = paste(m, "C=3\nbroken\nD=4")
	if strings.Join(m.items, ",") != "A=1,B=2,C=3" || !strings.Contains(m.reason, "rest of the paste") {
		t.Errorf("items = %v, reason %q", m.items, m.reason)
	}
	q := formUntil(t, newInitForm("shop", "go", ""), "Language")
	if got := paste(q, "x"); len(got.input) != 0 {
		t.Error("a choice took pasted text")
	}
}

// No screen is wider or higher than the window, at any question and size.
func TestInitFormFitsTheWindow(t *testing.T) {
	for _, size := range [][2]int{{40, 12}, {80, 24}, {120, 30}} {
		m := newInitForm("shop", "go", "prod")
		next, _ := m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		m = next.(initForm)
		check := func() {
			t.Helper()
			lines := strings.Split(formScreen(m), "\n")
			if len(lines) != size[1] {
				t.Errorf("%v: %d lines", size, len(lines))
			}
			for _, l := range lines {
				if ansi.StringWidth(l) > size[0] {
					t.Errorf("%v: line too wide: %q", size, l)
				}
			}
			if m.q != nil && !strings.Contains(strings.Join(lines, "\n"), strings.Fields(m.q.label)[0]) {
				t.Errorf("%v: the question %q is not on the screen", size, m.q.label)
			}
		}
		for i := 0; i < 60 && m.q != nil; i++ {
			check()
			if strings.HasPrefix(m.q.label, "Advanced settings") {
				m = formPress(t, m, "y")
			}
			m = formPress(t, m, "enter")
		}
		check()
		if hasPreview := strings.Contains(formScreen(formPress(t, m, "esc")), "\u2502"); hasPreview != (size[0] >= initPreviewFrom) {
			t.Errorf("%v: preview shown = %v", size, hasPreview)
		}
	}
}

func TestInitFormReviewScrolls(t *testing.T) {
	m := newInitForm("shop", "go", "")
	next, _ := m.Update(tea.WindowSizeMsg{Width: 60, Height: 9})
	m = next.(initForm)
	for i := 0; i < 60 && m.q != nil; i++ {
		m = formPress(t, m, "enter")
	}
	if !strings.Contains(formScreen(m), "[app]") {
		t.Fatalf("review does not start at the top:\n%s", formScreen(m))
	}
	if !strings.Contains(formScreen(m), "more lines below") {
		t.Error("the review does not say that it goes on")
	}
	end := formPress(t, m, "down", "pgdown", "pgdown", "pgdown")
	if !strings.Contains(formScreen(end), "LOG_LEVEL") || strings.Contains(formScreen(end), "more lines below") {
		t.Errorf("the end is out of reach:\n%s", formScreen(end))
	}
	if top := formPress(t, end, "up", "pgup", "pgup", "pgup"); top.scroll != 0 {
		t.Errorf("scroll = %d", top.scroll)
	}
}

func TestInitFormShowsAnErrorOfTheQuestions(t *testing.T) {
	m := newInitForm("shop", "cobol", "")
	if m.err == nil || !strings.Contains(formScreen(m), "cobol") {
		t.Errorf("err = %v\n%s", m.err, formScreen(m))
	}
	if m = formPress(t, m, "enter"); m.done {
		t.Error("enter finished a form with an error")
	}
}

// runInitForm drives the real bubbletea program over pipes.
func TestRunInitFormProgram(t *testing.T) {
	for name, tc := range map[string]struct {
		keys string
		want error
	}{"all defaults": {strings.Repeat("\r", 13), nil}, "ctrl+c": {"\r\x03", errInitCancelled}} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			in, w := io.Pipe()
			defer func() { _ = w.Close() }()
			go func() { _, _ = io.WriteString(w, tc.keys) }()
			a, err := runInitForm(ctx, in, io.Discard, nil, "shop", "go", "")
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if err == nil && (a.Name != "shop" || a.Lang != "go") {
				t.Errorf("answers: %+v", a)
			}
		})
	}
}

// The form opens only for a person at a terminal.
func TestInitPicksTheFormOnlyInATerminal(t *testing.T) {
	oldTerm, oldForm := interactive, runInitForm
	t.Cleanup(func() { interactive, runInitForm = oldTerm, oldForm })
	t.Setenv("TERM", "xterm")
	forms := 0
	runInitForm = func(_ context.Context, _ io.Reader, _ io.Writer, _ func() *client.Pricing, name, lang, project string) (initAnswers, error) {
		forms++
		return initDefaultsFor(name, lang)
	}
	for _, tc := range []struct {
		name, term string
		tty        bool
		args       []string
		form       int
	}{
		{"terminal", "xterm", true, nil, 1},
		{"pipe", "xterm", false, nil, 0},
		{"--plain", "xterm", true, []string{"--plain"}, 0},
		{"--json", "xterm", true, []string{"--json"}, 0},
		{"dumb terminal", "dumb", true, nil, 0},
	} {
		forms = 0
		interactive = func() bool { return tc.tty }
		t.Setenv("TERM", tc.term)
		dir := filepath.Join(t.TempDir(), "x")
		if _, _, err := runInitInput(t, strings.Repeat("\n", 30), append([]string{dir, "--no-git", "-i"}, tc.args...)...); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if forms != tc.form {
			t.Errorf("%s: form opened %d times, want %d", tc.name, forms, tc.form)
		}
	}
	interactive = func() bool { return true }
	t.Setenv("TERM", "xterm")
	runInitForm = func(context.Context, io.Reader, io.Writer, func() *client.Pricing, string, string, string) (initAnswers, error) {
		return initAnswers{}, errInitCancelled
	}
	dir := filepath.Join(t.TempDir(), "x")
	if _, _, err := runInitInput(t, "", dir, "-i"); !errors.Is(err, errInitCancelled) {
		t.Errorf("err = %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("a cancelled form wrote files")
	}
}

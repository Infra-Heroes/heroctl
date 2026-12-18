package cmd

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// initAsker is where the questions of heroctl init --interactive go: line by line
// (initPrompter) or to the full-screen form (initReplay). The questions themselves are
// in askInitAnswers, once for both. An answer has always passed its check.
type initAsker interface {
	section(name string)
	note(format string, args ...any)
	text(question, def string, check func(string) error) (string, error)
	number(question string, def, lo, hi int) (int, error)
	yesNo(question string, def bool) (bool, error)
	choice(question string, options []string, def string) (string, error)
	list(question string, check func(string) error) ([]string, error)
}

// initPrompter asks the questions of heroctl init --interactive. It reads one
// answer per line, so a terminal and a pipe (scripts, tests) work the same way.
// An empty answer takes the default; an invalid one is explained and asked again.
type initPrompter struct {
	in  *bufio.Reader
	out io.Writer
}

// errInitInputEnded is returned when the input ends before every question has an
// answer, for example a pipe with too few lines or Ctrl-D on a terminal.
var errInitInputEnded = errors.New("init: the input ended before every question was answered; nothing was written")

func newInitPrompter(in io.Reader, out io.Writer) *initPrompter {
	return &initPrompter{in: bufio.NewReader(in), out: out}
}

// section does nothing: line by line, the questions speak for themselves.
func (p *initPrompter) section(string) {}

func (p *initPrompter) note(format string, args ...any) {
	_, _ = fmt.Fprintf(p.out, "  "+format+"\n", args...)
}

// readLine prints the question and returns the trimmed answer. A last line
// without a newline still counts; input that has ended is errInitInputEnded.
func (p *initPrompter) readLine(question string) (string, error) {
	_, _ = fmt.Fprint(p.out, question)
	line, err := p.in.ReadString('\n')
	if err != nil && (!errors.Is(err, io.EOF) || line == "") {
		if errors.Is(err, io.EOF) {
			_, _ = fmt.Fprintln(p.out)
			return "", errInitInputEnded
		}
		return "", err
	}
	return strings.TrimSpace(line), nil
}

// text asks until check accepts the answer. The default is shown in brackets and
// taken on an empty answer; it is checked like any other answer.
func (p *initPrompter) text(question, def string, check func(string) error) (string, error) {
	prompt := question + ": "
	if def != "" {
		prompt = fmt.Sprintf("%s [%s]: ", question, def)
	}
	for {
		answer, err := p.readLine(prompt)
		if err != nil {
			return "", err
		}
		if answer == "" {
			answer = def
		}
		if check == nil {
			return answer, nil
		}
		if cerr := check(answer); cerr != nil {
			_, _ = fmt.Fprintf(p.out, "  %v\n", cerr)
			continue
		}
		return answer, nil
	}
}

// number asks for a whole number between lo and hi.
func (p *initPrompter) number(question string, def, lo, hi int) (int, error) {
	answer, err := p.text(question, strconv.Itoa(def), checkInitNumber(lo, hi))
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(answer)
}

func checkInitNumber(lo, hi int) func(string) error {
	return func(s string) error {
		if n, err := strconv.Atoi(s); err != nil || n < lo || n > hi {
			return fmt.Errorf("enter a whole number from %d to %d", lo, hi)
		}
		return nil
	}
}

// yesNo asks a yes/no question; y, yes, n and no in any case are understood.
func (p *initPrompter) yesNo(question string, def bool) (bool, error) {
	shown := "y/N"
	if def {
		shown = "Y/n"
	}
	for {
		answer, err := p.readLine(fmt.Sprintf("%s [%s]: ", question, shown))
		if err != nil {
			return false, err
		}
		switch strings.ToLower(answer) {
		case "":
			return def, nil
		case "y", "yes":
			return true, nil
		case "n", "no":
			return false, nil
		}
		_, _ = fmt.Fprintln(p.out, "  answer y or n")
	}
}

// choice asks for one of options, by name or by its number in the list.
func (p *initPrompter) choice(question string, options []string, def string) (string, error) {
	_, _ = fmt.Fprintln(p.out, question+":")
	for i, o := range options {
		_, _ = fmt.Fprintf(p.out, "  %d) %s\n", i+1, o)
	}
	answer, err := p.text("  Choose", def, func(s string) error {
		if n, err := strconv.Atoi(s); err == nil && n >= 1 && n <= len(options) {
			return nil
		}
		for _, o := range options {
			if s == o {
				return nil
			}
		}
		return fmt.Errorf("choose one of: %s (or its number)", strings.Join(options, ", "))
	})
	return initPick(options, answer), err
}

// initPick resolves an answer of choice to the option itself.
func initPick(options []string, answer string) string {
	if n, err := strconv.Atoi(answer); err == nil && n >= 1 && n <= len(options) {
		return options[n-1]
	}
	return answer
}

// list asks for entries one per line until an empty line. Every entry has to pass
// check; a rejected one is explained and the list goes on.
func (p *initPrompter) list(question string, check func(string) error) ([]string, error) {
	_, _ = fmt.Fprintf(p.out, "%s (one per line, empty line to finish)\n", question)
	var items []string
	for {
		answer, err := p.readLine("  > ")
		if err != nil {
			return nil, err
		}
		if answer == "" {
			return items, nil
		}
		if cerr := check(answer); cerr != nil {
			_, _ = fmt.Fprintf(p.out, "  %v\n", cerr)
			continue
		}
		items = append(items, answer)
	}
}

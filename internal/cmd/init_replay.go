package cmd

import (
	"errors"
	"fmt"
	"strconv"
)

// errInitPending stops the questions at the first one without an answer.
var errInitPending = errors.New("init: waiting for an answer")

type initKind int

const (
	initText initKind = iota
	initChoice
	initYesNo
	initList
)

// initQuestion is one question as the form shows it.
type initQuestion struct {
	kind           initKind
	section, label string
	def            string
	options        []string
	check          func(string) error
	notes          []string
	// nth counts the questions with this label, so that the second job's name is
	// not taken for the first one's.
	nth int
}

func (q initQuestion) key() string { return fmt.Sprintf("%s#%d", q.label, q.nth) }

// initGiven is an answer with its question: text for all kinds but a list.
type initGiven struct {
	q     initQuestion
	text  string
	items []string
}

// initReplay is an initAsker that answers from a list and stops at the first
// question without an answer, which it keeps in next. Running askInitAnswers again
// after every answer gives the form its next question and the hero.toml so far, and
// going back is leaving out the last answer. While it waits it returns the default,
// so that the preview never shows a zero.
type initReplay struct {
	given []initGiven
	next  *initQuestion

	pos   int
	sect  string
	notes []string
	seen  map[string]int
}

func (r *initReplay) section(name string) { r.sect = name }

func (r *initReplay) note(format string, args ...any) {
	r.notes = append(r.notes, fmt.Sprintf(format, args...))
}

func (r *initReplay) ask(q initQuestion) (initGiven, error) {
	if r.seen == nil {
		r.seen = map[string]int{}
	}
	r.seen[q.label]++
	q.nth, q.section, q.notes = r.seen[q.label], r.sect, r.notes
	r.notes = nil
	if r.pos < len(r.given) {
		r.pos++
		return r.given[r.pos-1], nil
	}
	r.next = &q
	return initGiven{text: q.def}, errInitPending
}

func (r *initReplay) text(question, def string, check func(string) error) (string, error) {
	g, err := r.ask(initQuestion{kind: initText, label: question, def: def, check: check})
	return g.text, err
}

func (r *initReplay) number(question string, def, lo, hi int) (int, error) {
	g, err := r.ask(initQuestion{kind: initText, label: question, def: strconv.Itoa(def), check: checkInitNumber(lo, hi)})
	if err != nil {
		return def, err
	}
	return strconv.Atoi(g.text)
}

const initYes, initNo = "Yes", "No"

func (r *initReplay) yesNo(question string, def bool) (bool, error) {
	d := initNo
	if def {
		d = initYes
	}
	g, err := r.ask(initQuestion{kind: initYesNo, label: question, def: d, options: []string{initYes, initNo}})
	return g.text == initYes, err
}

func (r *initReplay) choice(question string, options []string, def string) (string, error) {
	g, err := r.ask(initQuestion{kind: initChoice, label: question, def: def, options: options})
	return g.text, err
}

func (r *initReplay) list(question string, check func(string) error) ([]string, error) {
	g, err := r.ask(initQuestion{kind: initList, label: question, check: check})
	return g.items, err
}

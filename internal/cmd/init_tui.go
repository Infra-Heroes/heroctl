package cmd

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// errInitCancelled is returned when the form is left with ctrl+c.
var errInitCancelled = errors.New("init: cancelled; nothing was written")

// initForm is the full-screen form of heroctl init --interactive: one question at a
// time, the answers so far above it and the hero.toml they make beside it.
type initForm struct {
	name, lang, project string

	given []initGiven
	// before remembers answers that were taken back, so that going back and forth
	// loses nothing.
	before map[string]initGiven
	// q is the open question; nil when all are answered and the review is shown.
	q       *initQuestion
	answers initAnswers
	err     error // askInitAnswers failed, which no answer can repair

	input  []rune
	pos    int
	items  []string
	cursor int
	reason string // why the last answer was refused
	scroll int    // first line of the review

	// loadRates reads the public price list; rates is its result, nil until then and
	// when it cannot be read.
	loadRates func() *client.Pricing
	rates     *client.Pricing

	width, height   int
	done, cancelled bool
}

func newInitForm(name, lang, project string) initForm {
	m := initForm{name: name, lang: lang, project: project, before: map[string]initGiven{}, width: 80, height: 24}
	return m.advance()
}

// advance asks askInitAnswers for the next question after the given answers.
func (m initForm) advance() initForm {
	r := &initReplay{given: m.given}
	a, err := askInitAnswers(r, m.name, m.lang, m.project)
	m.answers, m.q, m.err, m.reason, m.scroll = a, r.next, nil, "", 0
	m.input, m.pos, m.items, m.cursor = nil, 0, nil, 0
	if err != nil && !errors.Is(err, errInitPending) {
		m.err = err
		return m
	}
	if m.q == nil {
		return m
	}
	selected := m.q.def
	if b, ok := m.before[m.q.key()]; ok {
		m.items = slices.Clone(b.items)
		if slices.Contains(m.q.options, b.text) {
			selected = b.text
		}
		if b.text != m.q.def {
			m.input = []rune(b.text)
			m.pos = len(m.input)
		}
	}
	m.cursor = max(slices.Index(m.q.options, selected), 0)
	return m
}

func (m initForm) answer(text string, items []string) initForm {
	g := initGiven{q: *m.q, text: text, items: items}
	m.before[m.q.key()] = g
	m.given = append(slices.Clone(m.given), g)
	return m.advance()
}

// back takes the last answer back; what was typed for the open question is kept.
func (m initForm) back() initForm {
	if len(m.given) == 0 {
		return m
	}
	if m.q != nil && (len(m.items) > 0 || len(m.input) > 0) {
		m.before[m.q.key()] = initGiven{q: *m.q, text: string(m.input), items: m.items}
	}
	m.given = m.given[:len(m.given)-1]
	return m.advance()
}

// initRatesMsg carries the price list once it was read.
type initRatesMsg struct{ rates *client.Pricing }

func (m initForm) Init() tea.Cmd {
	if m.loadRates == nil {
		return nil
	}
	return func() tea.Msg { return initRatesMsg{m.loadRates()} }
}

func (m initForm) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case initRatesMsg:
		m.rates = msg.rates
	case tea.PasteMsg:
		return m.paste(msg.Content), nil
	case tea.KeyPressMsg:
		return m.key(msg)
	}
	return m, nil
}

func (m initForm) key(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "ctrl+c":
		m.cancelled = true
		return m, tea.Quit
	case "esc", "shift+tab":
		return m.back(), nil
	}
	switch {
	case m.err != nil:
		return m, nil
	case m.q == nil:
		return m.reviewKey(k)
	case len(m.q.options) > 0:
		return m.optionKey(k), nil
	}
	return m.inputKey(k), nil
}

func (m initForm) reviewKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "enter":
		m.done = true
		return m, tea.Quit
	case "up", "k":
		m.scroll--
	case "down", "j":
		m.scroll++
	case "pgup":
		m.scroll -= m.reviewRows()
	case "pgdown", "space":
		m.scroll += m.reviewRows()
	}
	m.scroll = max(0, min(m.scroll, len(m.previewLines())-m.reviewRows()))
	return m, nil
}

func (m initForm) optionKey(k tea.KeyPressMsg) initForm {
	n := len(m.q.options)
	switch s := k.String(); {
	case s == "up" || s == "k" || s == "left":
		m.cursor = (m.cursor + n - 1) % n
	case s == "down" || s == "j" || s == "right" || s == "tab":
		m.cursor = (m.cursor + 1) % n
	case s == "enter":
		return m.answer(m.q.options[m.cursor], nil)
	case m.q.kind == initYesNo && (s == "y" || s == "n"):
		m.cursor = strings.Index("yn", s)
	case len(s) == 1 && s[0] >= '1' && int(s[0]-'0') <= n:
		m.cursor = int(s[0] - '1')
	}
	return m
}

func (m initForm) inputKey(k tea.KeyPressMsg) initForm {
	switch k.String() {
	case "enter":
		return m.submit()
	case "left":
		m.pos = max(m.pos-1, 0)
	case "right":
		m.pos = min(m.pos+1, len(m.input))
	case "home", "ctrl+a":
		m.pos = 0
	case "end", "ctrl+e":
		m.pos = len(m.input)
	case "ctrl+u":
		m.input, m.pos = nil, 0
	case "tab": // take the default over to change it
		if len(m.input) == 0 {
			m.input = []rune(m.q.def)
			m.pos = len(m.input)
		}
	case "backspace":
		switch {
		case m.pos > 0:
			m.input = slices.Delete(slices.Clone(m.input), m.pos-1, m.pos)
			m.pos--
		case len(m.input) == 0 && len(m.items) > 0: // the last entry, to correct it
			last := len(m.items) - 1
			m.input = []rune(m.items[last])
			m.items, m.pos = m.items[:last], len(m.input)
		}
	case "delete":
		if m.pos < len(m.input) {
			m.input = slices.Delete(slices.Clone(m.input), m.pos, m.pos+1)
		}
	default:
		m = m.insert(k.Text)
	}
	return m
}

func (m initForm) insert(s string) initForm {
	r := []rune(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s))
	if len(r) > 0 {
		m.input = slices.Insert(slices.Clone(m.input), m.pos, r...)
		m.pos += len(r)
		m.reason = ""
	}
	return m
}

// paste adds every full line to a list, such as the lines of an .env file, and stops
// at the first that is refused. Elsewhere only the first line counts.
func (m initForm) paste(s string) initForm {
	if m.q == nil || len(m.q.options) > 0 || m.err != nil {
		return m
	}
	lines := strings.Split(strings.TrimRight(strings.ReplaceAll(s, "\r", "\n"), "\n"), "\n")
	if m.q.kind != initList || len(lines) == 1 {
		return m.insert(lines[0])
	}
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		m = m.insert(l).submit()
		if m.reason != "" {
			m.reason += " (the rest of the paste was left out)"
			return m
		}
	}
	return m
}

// submit takes the typed text: the answer, or one more entry of a list, which an
// empty line ends.
func (m initForm) submit() initForm {
	text := strings.TrimSpace(string(m.input))
	if m.q.kind == initList && text == "" {
		return m.answer("", m.items)
	}
	if text == "" {
		text = m.q.def
	}
	if m.q.check != nil {
		if err := m.q.check(text); err != nil {
			m.reason = err.Error()
			return m
		}
	}
	if m.q.kind != initList {
		return m.answer(text, nil)
	}
	m.items = append(slices.Clone(m.items), text)
	m.input, m.pos, m.reason = nil, 0, ""
	return m
}

// runInitForm shows the form and returns the answers; a variable so tests can
// replace it.
var runInitForm = func(ctx context.Context, in io.Reader, out io.Writer, rates func() *client.Pricing, name, lang, project string) (initAnswers, error) {
	form := newInitForm(name, lang, project)
	form.loadRates = rates
	last, err := tea.NewProgram(form, tea.WithContext(ctx), tea.WithInput(in), tea.WithOutput(out)).Run()
	if err != nil {
		return initAnswers{}, err
	}
	m, ok := last.(initForm)
	if !ok || !m.done {
		return initAnswers{}, errInitCancelled
	}
	return m.answers, nil
}

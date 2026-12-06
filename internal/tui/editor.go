package tui

import (
	"regexp"
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
)

// placeholderRe finds the parts of a prefilled command line a person has to
// fill in: upper-case words such as NAME, KEY or KEY=VALUE.
var placeholderRe = regexp.MustCompile(`\b[A-Z][A-Z_]{2,}(=[A-Z_]+)?\b`)

const maxHistory = 200

// editLine opens the command editor on line, with the first placeholder
// selected so that typing replaces it.
func editLine(line string) palette {
	p := palette{open: true, editing: true, line: line, hist: -1}
	p.pos = len([]rune(line))
	p.selectPlaceholder(0)
	return p
}

// selectPlaceholder selects the first placeholder at or after rune offset
// from, wrapping around; it reports whether there was one.
func (p *palette) selectPlaceholder(from int) bool {
	runes := []rune(p.line)
	byteAt := len(string(runes[:min(from, len(runes))]))
	locs := placeholderRe.FindAllStringIndex(p.line, -1)
	for _, round := range []int{byteAt, 0} {
		for _, l := range locs {
			if l[0] >= round {
				p.selFrom = len([]rune(p.line[:l[0]]))
				p.selTo = len([]rune(p.line[:l[1]]))
				p.pos = p.selTo
				return true
			}
		}
	}
	p.selFrom, p.selTo = 0, 0
	return false
}

func (p *palette) hasSel() bool { return p.selTo > p.selFrom }

// replaceSel puts s in place of the selection, or at the cursor.
func (p *palette) insert(s string) {
	r := []rune(p.line)
	from, to := p.pos, p.pos
	if p.hasSel() {
		from, to = p.selFrom, p.selTo
	}
	p.line = string(r[:from]) + s + string(r[to:])
	p.pos = from + len([]rune(s))
	p.selFrom, p.selTo = 0, 0
}

func (p *palette) deleteBack() {
	if p.hasSel() {
		p.insert("")
		return
	}
	if p.pos == 0 {
		return
	}
	r := []rune(p.line)
	p.line = string(r[:p.pos-1]) + string(r[p.pos:])
	p.pos--
}

func (p *palette) deleteForward() {
	if p.hasSel() {
		p.insert("")
		return
	}
	r := []rune(p.line)
	if p.pos >= len(r) {
		return
	}
	p.line = string(r[:p.pos]) + string(r[p.pos+1:])
}

func (p *palette) deleteWord() {
	r := []rune(p.line)
	i := p.pos
	for i > 0 && unicode.IsSpace(r[i-1]) {
		i--
	}
	for i > 0 && !unicode.IsSpace(r[i-1]) {
		i--
	}
	p.line = string(r[:i]) + string(r[p.pos:])
	p.pos, p.selFrom, p.selTo = i, 0, 0
}

func (p *palette) moveTo(i int) {
	p.pos = max(0, min(i, len([]rune(p.line))))
	p.selFrom, p.selTo = 0, 0
}

// editKey handles a key in the command editor. It reports true when the line
// is to be run.
func (m Model) editKey(k tea.KeyMsg) (Model, bool) {
	p := &m.pal
	switch k.String() {
	case "enter":
		return m, true
	case "esc":
		p.editing = false
	case "left", "ctrl+b":
		p.moveTo(p.pos - 1)
	case "right", "ctrl+f":
		p.moveTo(p.pos + 1)
	case "home", "ctrl+a":
		p.moveTo(0)
	case "end", "ctrl+e":
		p.moveTo(len([]rune(p.line)))
	case "backspace":
		p.deleteBack()
	case "delete", "ctrl+d":
		p.deleteForward()
	case "ctrl+u":
		p.line, p.pos, p.selFrom, p.selTo = "", 0, 0, 0
	case "ctrl+w":
		p.deleteWord()
	case "tab":
		p.selectPlaceholder(p.pos)
	case "up":
		if len(m.history) > 0 {
			if p.hist < 0 {
				p.draft, p.hist = p.line, len(m.history)
			}
			p.hist = max(0, p.hist-1)
			p.line = m.history[p.hist]
			p.moveTo(len([]rune(p.line)))
		}
	case "down":
		if p.hist >= 0 {
			p.hist++
			if p.hist >= len(m.history) {
				p.line, p.hist = p.draft, -1
			} else {
				p.line = m.history[p.hist]
			}
			p.moveTo(len([]rune(p.line)))
		}
	default:
		if k.Type == tea.KeyRunes || k.Type == tea.KeySpace {
			p.insert(string(k.Runes))
		}
	}
	return m, false
}

// remember adds a command line to the history, newest last, without
// repeating the previous one, and saves it.
func (m Model) remember(line string) Model {
	line = strings.TrimSpace(line)
	if line == "" || (len(m.history) > 0 && m.history[len(m.history)-1] == line) {
		return m
	}
	m.history = append(append([]string{}, m.history...), line)
	if len(m.history) > maxHistory {
		m.history = m.history[len(m.history)-maxHistory:]
	}
	if m.opt.SaveHistory != nil {
		m.opt.SaveHistory(m.history)
	}
	return m
}

// renderLine draws the editor line with its cursor and selection.
func (p palette) renderLine() string {
	r := []rune(p.line)
	if p.hasSel() {
		return string(r[:p.selFrom]) + selStyle.Render(string(r[p.selFrom:p.selTo])) + string(r[p.selTo:])
	}
	cur := " "
	rest := ""
	if p.pos < len(r) {
		cur, rest = string(r[p.pos]), string(r[p.pos+1:])
	}
	return string(r[:p.pos]) + selStyle.Render(cur) + rest
}

// Package termfix stops every heroctl start from asking the terminal for its
// background colour.
//
// Bubble Tea's init asks Lip Gloss whether the background is dark, and Lip
// Gloss asks the terminal (OSC 11) and waits up to five seconds for an answer.
// Terminals that do not answer made every command, not only the TUI, start
// slowly, and an answer arriving late could swallow the first keys. The TUI
// uses fixed colours, so the answer is not needed: this package says "dark"
// before Bubble Tea's init runs. Go initialises packages in import path
// order where dependencies allow, and "github.com/Infra-Heroes/..." sorts
// before "github.com/charmbracelet/bubbletea".
package termfix

import "github.com/charmbracelet/lipgloss"

func init() { lipgloss.SetHasDarkBackground(true) }

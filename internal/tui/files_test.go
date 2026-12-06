package tui

import (
	"strings"
	"testing"
)

func TestFilesBrowser(t *testing.T) {
	c := newCapturer()
	c.out["volumes ls web: --project shop"] = "TYPE  SIZE  MODIFIED          NAME\ndir   -     2026-12-01 10:00  up loads\nfile  12    2026-12-01 10:00  a.txt\n"
	c.out["volumes ls web:up loads --project shop"] = "TYPE  SIZE  MODIFIED          NAME\ndir   -     2026-12-01 10:00  img\n"
	m := start(newFake(), c.opts())
	m = press(m, "enter", "enter", "8")
	has(t, m, "up loads", "a.txt", "g download")
	m = press(m, "down", "enter") // a file: nothing happens
	if m.filesDir() != "" {
		t.Fatal("entered a file")
	}
	m = press(m, "d")
	has(t, m, "volumes rm web:a.txt -r --project shop? (y/n)")
	m = press(m, "n", "up", "enter")
	has(t, m, "Folder web:up loads", "img")
	m = press(m, "u")
	if m.pal.line != "volumes cp LOCAL_FILE web:up loads/ --project shop " {
		t.Fatalf("upload %q", m.pal.line)
	}
	m = press(m, "esc", "esc", "enter")
	if m.filesDir() != "up loads/img" {
		t.Fatalf("dir %q", m.filesDir())
	}
	m = press(m, "bs", "bs")
	if m.filesDir() != "" || m.remoteDest() != "web:" {
		t.Fatalf("up to the top: %q", m.filesDir())
	}
	m = press(m, "bs")
	m.files = filesState{app: "web", dir: "/data"}
	m = press(m, "bs", "bs")
	if m.filesDir() != "/" {
		t.Fatalf("absolute up %q", m.filesDir())
	}
	m.app.AppName = "other"
	if m.filesDir() != "" {
		t.Fatal("folder carried over to another app")
	}
	if strings.Count(strings.Join(c.got, "\n"), "volumes ls") < 4 {
		t.Fatalf("listings %v", c.got)
	}
	vs := fileRows(viewState{rows: []viewRow{{text: "short"}}})
	if vs.rows[0].key != "" {
		t.Fatal("short row")
	}
}

package cmd

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// detected is what init --existing found out about an app from its files.
type detected struct {
	Lang string // node, python, go, static, or docker when only a Dockerfile tells
	Why  string // the file or framework the language was recognised by
	// Port and Health say where they were found, so that a wrong guess is easy to see.
	Port       int
	PortFrom   string
	Health     string // "" when the source names no such path: the check then only connects
	HealthFrom string
	MemoryMB   int
	Dockerfile string // "" when the app has one already
}

// appFiles reads an app's directory; nothing in it is ever run.
type appFiles struct {
	dir    string
	source []sourceFile
}

type sourceFile struct{ rel, text string }

// The limits keep a large repository from making init slow: the port of an app is near
// the top of it.
const (
	detectMaxFiles = 400
	detectMaxBytes = 256 << 10
	detectMaxDepth = 4
)

var detectSkipDirs = map[string]bool{"node_modules": true, "vendor": true, "dist": true, "build": true, "venv": true, "env": true,
	"__pycache__": true, "test": true, "tests": true, "testdata": true, "docs": true, "examples": true, "coverage": true, "target": true}

var detectExtensions = map[string]bool{".js": true, ".mjs": true, ".cjs": true, ".ts": true, ".mts": true, ".tsx": true, ".jsx": true, ".py": true, ".go": true}

// readAppFiles collects the source files of dir, the ones nearest to the top first.
func readAppFiles(dir string) (*appFiles, error) {
	a := &appFiles{dir: dir}
	var rels []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == dir {
				return err
			}
			return nil // a part that cannot be read does not stop the rest
		}
		rel, _ := filepath.Rel(dir, path)
		if d.IsDir() {
			if rel != "." && (detectSkipDirs[d.Name()] || strings.HasPrefix(d.Name(), ".") || strings.Count(rel, string(filepath.Separator)) >= detectMaxDepth) {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() && detectExtensions[filepath.Ext(rel)] && !isTestFile(d.Name()) && !strings.ContainsFunc(rel, unicode.IsControl) {
			rels = append(rels, rel)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(rels, func(i, j int) bool {
		return strings.Count(rels[i], string(filepath.Separator)) < strings.Count(rels[j], string(filepath.Separator))
	})
	for _, rel := range rels[:min(len(rels), detectMaxFiles)] {
		if text := a.read(rel); text != "" {
			a.source = append(a.source, sourceFile{filepath.ToSlash(rel), text})
		}
	}
	return a, nil
}

func isTestFile(name string) bool {
	return strings.HasSuffix(name, "_test.go") || strings.HasPrefix(name, "test_") || strings.Contains(name, ".test.") ||
		strings.Contains(name, ".spec.") || strings.Contains(name, ".config.")
}

// read returns a file's text, "" when it is not there, not a plain file or too large.
func (a *appFiles) read(rel string) string {
	path := filepath.Join(a.dir, rel)
	if st, err := os.Stat(path); err != nil || !st.Mode().IsRegular() || st.Size() > detectMaxBytes {
		return ""
	}
	b, err := os.ReadFile(path) // #nosec G304 -- a file of the directory the user names
	if err != nil {
		return ""
	}
	return string(b)
}

func (a *appFiles) has(rel string) bool {
	st, err := os.Stat(filepath.Join(a.dir, rel))
	return err == nil && st.Mode().IsRegular()
}

// firstOf returns the first of the files that is there, or "".
func (a *appFiles) firstOf(rels ...string) string {
	for _, r := range rels {
		if a.has(r) {
			return r
		}
	}
	return ""
}

// detectApp finds the language, port and health check path of the app in dir.
func detectApp(dir string) (*detected, error) {
	a, err := readAppFiles(dir)
	if err != nil {
		return nil, err
	}
	own := a.has("Dockerfile")
	var d *detected
	switch {
	case a.has("go.mod"):
		d, err = detectGo(a)
	case a.has("package.json"):
		d, err = detectNode(a)
	case a.firstOf("requirements.txt", "pyproject.toml", "manage.py") != "":
		d, err = detectPython(a)
	case a.has("index.html"):
		d = &detected{Lang: "static", Why: "index.html", Port: 80, PortFrom: "the web server of the image", Health: "/", HealthFrom: "index.html",
			MemoryMB: 256, Dockerfile: staticDockerfile}
	case own:
		d = &detected{Lang: "docker", MemoryMB: 512}
	default:
		return nil, errors.New("no app found here: init --existing looks for go.mod, package.json, requirements.txt, pyproject.toml, manage.py, index.html or a Dockerfile. " +
			"For an app in another language write a Dockerfile first; to start a new app leave --existing out")
	}
	if err != nil && !own {
		return nil, err
	}
	if !own {
		return d, nil
	}
	// The app's own Dockerfile decides how it runs; what init would have written is moot.
	if d == nil {
		d = &detected{Lang: "docker", MemoryMB: 512}
	}
	if d.Lang == "static" || d.Port == 0 {
		d.Port, d.PortFrom = 8080, "a guess: the Dockerfile has no EXPOSE"
	}
	if d.Lang == "docker" || d.Lang == "static" {
		d.Why, d.Health, d.HealthFrom = "Dockerfile", "", ""
	}
	d.Dockerfile = ""
	if p := exposedPort(a.read("Dockerfile")); p != 0 {
		d.Port, d.PortFrom = p, "EXPOSE in Dockerfile"
	}
	return d, nil
}

var exposeRe = regexp.MustCompile(`(?im)^\s*EXPOSE\s+(\d{1,5})(/tcp)?(\s|$)`)

// exposedPort is the port of the last EXPOSE, which is the one of the final stage.
func exposedPort(dockerfile string) int {
	all := exposeRe.FindAllStringSubmatch(dockerfile, -1)
	if len(all) == 0 {
		return 0
	}
	return validPort(all[len(all)-1][1])
}

func validPort(s string) int {
	if p, err := strconv.Atoi(s); err == nil && p > 0 && p <= 65535 {
		return p
	}
	return 0
}

// portRes are the ways a server names its port, the surest first: the fallback of the
// PORT variable, then a fixed one. Four and five digits only, so that a timeout or a
// status code is not taken for a port.
var portRes = []*regexp.Regexp{
	regexp.MustCompile(`\bPORT\b[^\n\d]{0,40}(\d{4,5})\b`),
	regexp.MustCompile(`(?s)Getenv\("PORT"\).{0,120}?"(\d{4,5})"`),
	regexp.MustCompile(`\.listen\(\s*(\d{4,5})\b`),
	regexp.MustCompile(`"(?:0\.0\.0\.0)?:(\d{4,5})"`),
	regexp.MustCompile(`(?i)\bport\s*[:=]{1,2}\s*(\d{4,5})\b`),
}

// findPort looks for the port in the source; def is the framework's own.
func (a *appFiles) findPort(def int, from string) (int, string) {
	for _, re := range portRes {
		for _, f := range a.source {
			if m := re.FindStringSubmatch(f.text); m != nil {
				if p := validPort(m[1]); p != 0 {
					return p, f.rel
				}
			}
		}
	}
	return def, from
}

// Most telling first.
var healthPaths = []string{"healthz", "health", "api/healthz", "api/health", "livez", "readyz", "up", "ping"}

// nextRouteRe is a health route of Next.js, which has its path in the file's name.
var nextRouteRe = regexp.MustCompile(`(?:^|/)(?:app|pages)/(api/healthz?)(?:/route)?\.[jt]sx?$`)

// findHealth looks for the health check path. It counts only as a whole string literal,
// the way routes are written: "/health", "GET /health", or "health/" in Django, which
// leaves the slash in front out.
func (a *appFiles) findHealth() (path, from string) {
	for _, p := range healthPaths {
		re := regexp.MustCompile("[\"'`](?:GET )?(/?)" + p + "(/?)[\"'`]")
		for _, f := range a.source {
			for _, m := range re.FindAllStringSubmatch(f.text, -1) {
				if m[1] != "" || m[2] != "" {
					return "/" + p + m[2], f.rel
				}
			}
		}
	}
	for _, f := range a.source {
		if m := nextRouteRe.FindStringSubmatch(f.rel); m != nil {
			return "/" + m[1], f.rel
		}
	}
	return "", ""
}

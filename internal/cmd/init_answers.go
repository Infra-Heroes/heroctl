package cmd

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/Infra-Heroes/heroctl/internal/toml"
)

// The bounds the API accepts for an app (hero-api store_apps.go); an organisation
// may have lower limits, which the deploy then reports.
const (
	initMaxCPU      = 16
	initMinMemoryMB = 128
	initMaxMemoryMB = 16384
)

// initKeyRe is what the API accepts as a secret name, and the same rule keeps the
// names of environment variables portable.
var initKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

// initDefaultHealthPath is the path every starter's server answers the health check on.
const initDefaultHealthPath = "/healthz"

// initDatabases are the engines of [[databases]]; "none" asks for no database.
var initDatabases = []string{"none", "postgres", "mysql", "redis"}

// initEnvVar is one plain environment variable of the app.
type initEnvVar struct{ Key, Value string }

// initAnswers is everything heroctl init --interactive asks for. The hero.toml is
// written from it; the other files of the starter come from the language template.
type initAnswers struct {
	Name, Lang, Project string
	CPU, MemoryMB, Port int
	HealthPath          string
	ScaleToZero         bool
	Env                 []initEnvVar
	Secrets             []string // names; the values are set with heroctl secrets set
	Database            string   // an engine, or "" for none
}

// initDefaultsFor reads the defaults of a language's starter from its hero.toml, so
// that pressing Enter everywhere gives the same file as heroctl init without -i.
// A "secret:NAME" under the key NAME is a secret; anything else stays a variable.
func initDefaultsFor(name, lang string) (initAnswers, error) {
	t, ok := initTemplates[lang]
	if !ok {
		return initAnswers{}, fmt.Errorf("--lang %q is not one of: %s", lang, strings.Join(initLanguages(), ", "))
	}
	raw := initFiles(name, "", t)["hero.toml"]
	cfg, err := toml.Parse(strings.NewReader(raw))
	if err != nil {
		return initAnswers{}, fmt.Errorf("internal error: the %s template's hero.toml is invalid: %w", lang, err)
	}
	a := initAnswers{
		Name: name, Lang: lang,
		CPU: cfg.Deploy.CPU, MemoryMB: cfg.Deploy.MemoryMB, Port: cfg.Deploy.Port,
		HealthPath: cfg.Deploy.HealthPath, ScaleToZero: cfg.Deploy.ScaleToZero,
	}
	keys := make([]string, 0, len(cfg.Env))
	for k := range cfg.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if cfg.Env[k] == "secret:"+k {
			a.Secrets = append(a.Secrets, k)
		} else {
			a.Env = append(a.Env, initEnvVar{k, cfg.Env[k]})
		}
	}
	if len(cfg.Databases) > 0 {
		a.Database = cfg.Databases[0].Engine
	}
	return a, nil
}

// askInitAnswers walks through the questions. name, lang and project are the
// answers so far (from the flags or the directory); every question shows its
// default and takes it on Enter.
func askInitAnswers(p *initPrompter, name, lang, project string) (initAnswers, error) {
	_, _ = fmt.Fprintln(p.out, "Creating a starter app. Press Enter to take the default in brackets.")
	_, _ = fmt.Fprintln(p.out)
	var a initAnswers
	var err error
	if name, err = p.text("App name (lower case letters, digits, hyphens)", name, checkInitName); err != nil {
		return a, err
	}
	langs := initLanguages()
	if lang, err = p.choice("Language", langs, lang); err != nil {
		return a, err
	}
	if a, err = initDefaultsFor(name, initPick(langs, lang)); err != nil {
		return a, err
	}
	if a.Project, err = p.text("Project to deploy to (empty: decide later)", project, checkInitProject); err != nil {
		return a, err
	}
	if err = askInitDeploy(p, &a); err != nil {
		return a, err
	}
	if err = askInitEnv(p, &a); err != nil {
		return a, err
	}
	db, err := p.choice("Database next to the app", initDatabases, initOrNone(a.Database))
	if err != nil {
		return a, err
	}
	if a.Database = initPick(initDatabases, db); a.Database == "none" {
		a.Database = ""
	}
	return a, nil
}

func askInitDeploy(p *initPrompter, a *initAnswers) error {
	var err error
	if a.CPU, err = p.number("vCPUs", a.CPU, 1, initMaxCPU); err != nil {
		return err
	}
	if a.MemoryMB, err = p.number("Memory in MB", a.MemoryMB, initMinMemoryMB, initMaxMemoryMB); err != nil {
		return err
	}
	if initTemplates[a.Lang].fixedServer {
		_, _ = fmt.Fprintf(p.out, "Port %d and health check path %s: the %s starter always serves these\n", a.Port, a.HealthPath, a.Lang)
	} else {
		def := a.Port
		if a.Port, err = p.number("Port the app listens on", a.Port, 1, toml.MaxPort); err != nil {
			return err
		}
		// The starter's server reads PORT and falls back to its default; the
		// platform does not set it, so another port has to be in the environment.
		if a.Port != def {
			a.Env = setInitEnv(a.Env, "PORT", strconv.Itoa(a.Port))
		}
		if a.HealthPath, err = p.text("Health check path", a.HealthPath, checkInitHealthPath); err != nil {
			return err
		}
	}
	a.ScaleToZero, err = p.yesNo("Sleep when idle and wake on the next request (scale to zero)", a.ScaleToZero)
	return err
}

// initApplyAnswers puts the answers into the starter's files: the hero.toml, and
// the health check path into the server's source and README, which answer on
// /healthz as written.
func initApplyAnswers(files map[string]string, t initTemplate, a initAnswers) {
	files["hero.toml"] = renderInitHeroToml(a)
	if t.fixedServer || a.HealthPath == initDefaultHealthPath {
		return
	}
	for rel := range t.source {
		files[rel] = strings.ReplaceAll(files[rel], initDefaultHealthPath, a.HealthPath)
	}
	files["README.md"] = strings.ReplaceAll(files["README.md"], initDefaultHealthPath, a.HealthPath)
}

// askInitEnv shows the template's variables and secrets and asks for more. A
// variable given again replaces the one before; secrets only get a name here.
func askInitEnv(p *initPrompter, a *initAnswers) error {
	for _, e := range a.Env {
		_, _ = fmt.Fprintf(p.out, "  already set: %s=%s\n", e.Key, e.Value)
	}
	vars, err := p.list("Environment variables as KEY=value", checkInitEnvVar)
	if err != nil {
		return err
	}
	for _, v := range vars {
		k, val, _ := strings.Cut(v, "=")
		a.Env = setInitEnv(a.Env, strings.TrimSpace(k), strings.TrimSpace(val))
	}
	for _, s := range a.Secrets {
		_, _ = fmt.Fprintf(p.out, "  already a secret: %s\n", s)
	}
	names, err := p.list("Secret names, only the name: the value is set later with heroctl secrets set", func(s string) error {
		if err := checkInitKey(s); err != nil {
			return err
		}
		for _, e := range a.Env {
			if e.Key == s {
				return fmt.Errorf("%s is a variable already", s)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, n := range names {
		if !initContains(a.Secrets, n) {
			a.Secrets = append(a.Secrets, n)
		}
	}
	return nil
}

func setInitEnv(env []initEnvVar, key, value string) []initEnvVar {
	for i := range env {
		if env[i].Key == key {
			env[i].Value = value
			return env
		}
	}
	return append(env, initEnvVar{key, value})
}

func initContains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func initOrNone(engine string) string {
	if engine == "" {
		return "none"
	}
	return engine
}

func checkInitName(s string) error {
	if !initNameRe.MatchString(s) {
		return fmt.Errorf("%q: use lower case letters, digits and hyphens (1 to 40 characters)", s)
	}
	return nil
}

func checkInitProject(s string) error {
	if s != "" && !ciProjectRe.MatchString(s) {
		return fmt.Errorf("%q is not a project name (letters, digits, '.', '_' and '-')", s)
	}
	return nil
}

func checkInitHealthPath(s string) error {
	if !strings.HasPrefix(s, "/") || strings.ContainsAny(s, " \t\"") {
		return fmt.Errorf("%q: the path starts with / and has no spaces or quotes, for example /healthz", s)
	}
	return nil
}

func checkInitKey(s string) error {
	if !initKeyRe.MatchString(s) {
		return fmt.Errorf("%q: use letters, digits and _ and do not start with a digit, for example API_KEY", s)
	}
	return nil
}

func checkInitEnvVar(s string) error {
	k, v, ok := strings.Cut(s, "=")
	if !ok {
		return fmt.Errorf("%q: write KEY=value", s)
	}
	if err := checkInitKey(strings.TrimSpace(k)); err != nil {
		return err
	}
	if strings.HasPrefix(strings.TrimSpace(v), "secret:") {
		return fmt.Errorf("add %s as a secret below instead", strings.TrimSpace(k))
	}
	if strings.IndexFunc(v, unicode.IsControl) >= 0 {
		return fmt.Errorf("the value of %s has a control character", strings.TrimSpace(k))
	}
	return nil
}

// renderInitHeroToml writes the hero.toml of the answers. Values are quoted with
// strconv.Quote, which TOML reads the same way for the characters allowed here.
func renderInitHeroToml(a initAnswers) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[app]\nname = %q\n\n", a.Name)
	fmt.Fprintf(&b, "[deploy]\ncpu = %d\nmemory_mb = %d\nport = %d\nhealth_path = %q\n", a.CPU, a.MemoryMB, a.Port, a.HealthPath)
	if a.ScaleToZero {
		b.WriteString("# Asleep while nothing happens; the next request wakes it.\nscale_to_zero = true\n")
	}
	if len(a.Env) > 0 || len(a.Secrets) > 0 {
		b.WriteString("\n[env]\n")
	}
	for _, e := range a.Env {
		fmt.Fprintf(&b, "%s = %s\n", e.Key, strconv.Quote(e.Value))
	}
	if len(a.Secrets) > 0 {
		b.WriteString("# Secrets are never written here. Set each value once:\n")
		for _, s := range a.Secrets {
			fmt.Fprintf(&b, "#   heroctl secrets set %s --project %s\n", s, projectOrPlaceholder(a.Project))
		}
		for _, s := range a.Secrets {
			fmt.Fprintf(&b, "%s = \"secret:%s\"\n", s, s)
		}
	}
	if a.Database != "" {
		fmt.Fprintf(&b, "\n# Created on the first deploy; the app gets its address as %s.\n", initDatabaseEnv(a.Database))
		fmt.Fprintf(&b, "[[databases]]\nname = \"db\"\nengine = %q\n", a.Database)
	}
	return b.String()
}

func initDatabaseEnv(engine string) string {
	if engine == "redis" {
		return "REDIS_URL"
	}
	return "DATABASE_URL"
}

func projectOrPlaceholder(project string) string {
	if project == "" {
		return "<project>"
	}
	return project
}

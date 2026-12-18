package cmd

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/Infra-Heroes/heroctl/internal/toml"
)

// The bounds the API accepts for an app (hero-api store_apps.go); an organisation
// may have lower limits, which the deploy then reports.
const (
	initMaxCPU      = 16
	initMinMemoryMB = 128
	initMaxMemoryMB = 16384
)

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

	initAdvanced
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
// answers so far (from the flags or the directory); every question has a default.
// When p fails, the answers up to there come with the error: the TUI shows them.
func askInitAnswers(p initAsker, name, lang, project string) (initAnswers, error) {
	p.section("App")
	a, err := initDefaultsFor(name, lang)
	if err != nil {
		return a, err
	}
	a.Project = project
	if name, err = p.text("App name (lower case letters, digits, hyphens)", name, checkInitName); err != nil {
		return a, err
	}
	a.Name = name
	if lang, err = p.choice("Language", initLanguages(), lang); err != nil {
		return a, err
	}
	if a, err = initDefaultsFor(name, lang); err != nil {
		return a, err
	}
	a.Project = project
	if project, err = p.text("Project to deploy to (empty: decide later)", project, checkInitProject); err != nil {
		return a, err
	}
	a.Project = project
	p.section("Deployment")
	if err = askInitDeploy(p, &a); err != nil {
		return a, err
	}
	p.section("Environment")
	if err = askInitEnv(p, &a); err != nil {
		return a, err
	}
	p.section("Database")
	db, err := p.choice("Database next to the app", initDatabases, initOrNone(a.Database))
	if err != nil {
		return a, err
	}
	if a.Database = db; db == "none" {
		a.Database = ""
	}
	p.section("Advanced")
	more, err := p.yesNo("Advanced settings (replicas, health check type, domains, volumes, jobs, network)", false)
	if err != nil || !more {
		return a, err
	}
	err = askInitAdvanced(p, &a)
	return a, err
}

func askInitDeploy(p initAsker, a *initAnswers) error {
	var err error
	if a.CPU, err = p.number("vCPUs", a.CPU, 1, initMaxCPU); err != nil {
		return err
	}
	if a.MemoryMB, err = p.number("Memory in MB", a.MemoryMB, initMinMemoryMB, initMaxMemoryMB); err != nil {
		return err
	}
	if initTemplates[a.Lang].fixedServer {
		p.note("Port %d and health check path %s: the %s starter always serves these", a.Port, a.HealthPath, a.Lang)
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
func askInitEnv(p initAsker, a *initAnswers) error {
	for _, e := range a.Env {
		p.note("already set: %s=%s", e.Key, e.Value)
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
		p.note("already a secret: %s", s)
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

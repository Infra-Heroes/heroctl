package cmd

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/Infra-Heroes/heroctl/internal/managed"
	"github.com/Infra-Heroes/heroctl/internal/toml"
)

// The checks of the answers heroctl init --interactive takes. Where hero.toml has a
// rule already (jobs, databases, network) the check asks that rule, so the two
// cannot drift apart.

// initKeyRe is what the API accepts as a secret name, and the same rule keeps the
// names of environment variables portable.
var initKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

// initHostRe is what the API accepts as a custom domain.
var initHostRe = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$`)

// initVolumeNameRe keeps volume names to what is safe in hero.toml and on a command line.
var initVolumeNameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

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

func checkInitDomain(s string) error {
	if !initHostRe.MatchString(s) || len(s) > 253 || strings.Trim(s, "0123456789.") == "" {
		return fmt.Errorf("%q: write only the host name in lower case, for example www.example.org", s)
	}
	for _, d := range []string{"infra-heroes.de", "heroapp.run"} {
		if s == d || strings.HasSuffix(s, "."+d) {
			return fmt.Errorf("%q belongs to the platform; the app gets its own address there without asking", s)
		}
	}
	return nil
}

// checkInitVolume checks NAME=/mount/path.
func checkInitVolume(s string) error {
	v, ok := initParseVolume(s)
	switch {
	case !ok:
		return fmt.Errorf("%q: write NAME=/mount/path, for example data=/data", s)
	case !initVolumeNameRe.MatchString(v.Name):
		return fmt.Errorf("volume name %q: use lower case letters, digits and hyphens", v.Name)
	case !strings.HasPrefix(v.Mount, "/") || v.Mount == "/" || strings.IndexFunc(v.Mount, unicode.IsSpace) >= 0:
		return fmt.Errorf("mount %q: use an absolute path below /, without spaces, for example /data", v.Mount)
	}
	return nil
}

func initParseVolume(s string) (toml.VolumeConfig, bool) {
	name, mount, ok := strings.Cut(s, "=")
	return toml.VolumeConfig{Name: strings.TrimSpace(name), Mount: strings.TrimSpace(mount)}, ok
}

func checkInitRule(s string) error {
	_, err := parseRule(s)
	return err
}

// checkInitDBVersion asks the rule deploy applies to [[databases]].
func checkInitDBVersion(engine string) func(string) error {
	return func(v string) error {
		_, err := managed.Validate("app", []managed.Spec{{Name: initDBName, Engine: engine, Version: v}})
		return err
	}
}

// checkInitJob puts the answer into a job that is valid otherwise and asks the rules
// of hero.toml, with the jobs there are already.
func checkInitJob(a *initAnswers, set func(*toml.JobConfig, string)) func(string) error {
	return func(s string) error {
		if strings.IndexFunc(s, unicode.IsControl) >= 0 {
			return errors.New("the answer has a control character")
		}
		job := toml.JobConfig{Name: initFreeJobName(a.Jobs), Schedule: "0 3 * * *", Command: "true"}
		set(&job, s)
		b := initAnswers{Name: a.Name, CPU: 1, MemoryMB: 256, Port: 8080, HealthPath: "/"}
		b.Jobs = append(append(b.Jobs, a.Jobs...), job)
		if _, err := toml.Parse(strings.NewReader(renderInitHeroToml(b))); err != nil {
			return errors.New(strings.TrimPrefix(err.Error(), toml.DefaultFile+": "))
		}
		return nil
	}
}

// initFreeJobName returns a job name that is not taken.
func initFreeJobName(jobs []toml.JobConfig) string {
	for i := 1; ; i++ {
		name, taken := fmt.Sprintf("job-%d", i), false
		for _, j := range jobs {
			taken = taken || j.Name == name
		}
		if !taken {
			return name
		}
	}
}

// checkInitTimezone looks the name up. A machine without time zone data knows no
// names at all; the server checks it on deploy in any case.
func checkInitTimezone(s string) error {
	if _, err := time.LoadLocation("Europe/Berlin"); err != nil {
		return nil
	}
	if _, err := time.LoadLocation(s); err != nil || s == "" || s == "Local" {
		return fmt.Errorf("%q is not a time zone name such as Europe/Berlin or UTC", s)
	}
	return nil
}

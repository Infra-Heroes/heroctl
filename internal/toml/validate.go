package toml

import (
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
)

// DefaultFile is the name used in messages when Parse is not told another.
const DefaultFile = "hero.toml"

// MaxPort is the highest port the platform accepts.
const MaxPort = 65535

var (
	validAppName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*[a-z0-9]$|^[a-z0-9]$`)
	jobNameRe    = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$`)
)

// checker collects the problems of one file, each message starting with the file's
// name, so that one run shows everything that is wrong.
type checker struct {
	file  string
	errs  []error
	warns []string
}

func (c *checker) errf(format string, args ...any) {
	c.errs = append(c.errs, fmt.Errorf("%s: %s", c.file, fmt.Sprintf(format, args...)))
}

func (c *checker) err() error { return errors.Join(c.errs...) }

func (c *checker) warnf(format string, args ...any) {
	c.warns = append(c.warns, fmt.Sprintf("%s: %s", c.file, fmt.Sprintf(format, args...)))
}

// Parse reads and validates a hero.toml from r. Problems are reported under the
// name "hero.toml"; use ParseNamed when the file has another name.
func Parse(r io.Reader) (*HeroConfig, error) { return ParseNamed(DefaultFile, r) }

// ParseNamed reads and validates the hero.toml in r, which was read from file.
// Unknown keys and invalid values are errors, and every problem is reported, one
// per line, each naming file and the exact key. Keys the platform dropped (see
// removedKeys) are warnings in cfg.Warnings. Unset values get their defaults.
func ParseNamed(file string, r io.Reader) (*HeroConfig, error) {
	raw, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("%s: read: %w", file, err)
	}
	c := &checker{file: file}
	var cfg HeroConfig
	if err := toml.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("%s: %s", file, decodeProblem(err))
	}
	var doc map[string]any
	if err := toml.Unmarshal(raw, &doc); err == nil {
		c.checkUnknownKeys(doc)
	}
	c.validate(&cfg)
	if err := c.err(); err != nil {
		return nil, err
	}
	cfg.Warnings = c.warns
	return &cfg, nil
}

var typeMismatch = regexp.MustCompile(`cannot decode TOML (\w[\w ]*?) into (?:struct field \S+ of type )?(\S+)`)

// decodeProblem words a decoder error: where it is, which key, and what was
// expected, without the names of Go types.
func decodeProblem(err error) string {
	var de *toml.DecodeError
	if !errors.As(err, &de) {
		return strings.TrimPrefix(err.Error(), "toml: ")
	}
	line, _ := de.Position()
	msg := strings.TrimPrefix(de.Error(), "toml: ")
	if m := typeMismatch.FindStringSubmatch(de.Error()); m != nil && len(de.Key()) > 0 {
		key := strings.Join(de.Key(), ".")
		if strings.HasSuffix(m[2], "Config") { // one of the structs in hero.go: a section of the file
			header := "[" + key + "]"
			if strings.HasPrefix(m[2], "[]") {
				header = "[" + header + "]"
			}
			return fmt.Sprintf("line %d: %s is a section: write %s on a line of its own and its settings below it", line, key, header)
		}
		msg = fmt.Sprintf("%s must be %s, not %s", strings.Join(de.Key(), "."), wantedType(m[2]), articled(m[1]))
	}
	return fmt.Sprintf("line %d: %s", line, msg)
}

func wantedType(goType string) string {
	switch goType {
	case "int", "int64":
		return "an integer"
	case "string":
		return "a string"
	case "bool":
		return "true or false"
	case "[]string":
		return "a list of strings"
	}
	return "of type " + goType
}

func articled(kind string) string {
	if strings.ContainsAny(kind[:1], "aeiou") {
		return "an " + strings.ToLower(kind)
	}
	return "a " + strings.ToLower(kind)
}

// validate checks the rules of the file, one place for deploy and validate, and
// fills in defaults.
func (c *checker) validate(cfg *HeroConfig) {
	c.checkApp(&cfg.App)
	c.checkDeploy(cfg)
	if cfg.Env == nil {
		cfg.Env = make(map[string]string)
	}
	if cfg.Labels == nil {
		cfg.Labels = make(map[string]string)
	}
	c.checkJobs(cfg.App.Name, cfg.Jobs)
	c.checkNetwork(cfg.Network)
	c.checkVolumes(cfg.Volumes)
}

func (c *checker) checkApp(a *AppConfig) {
	switch {
	case a.Name == "":
		c.errf("[app] name is required")
	case !validAppName.MatchString(a.Name):
		c.errf("[app] name must be lowercase alphanumeric with hyphens (no leading/trailing hyphens) (got %q)", a.Name)
	}
}

func (c *checker) checkDeploy(cfg *HeroConfig) {
	d := &cfg.Deploy
	for _, f := range []struct {
		key string
		v   *int
		def int
	}{
		{"cpu", &d.CPU, 1},
		{"memory_mb", &d.MemoryMB, 512},
		{"min_replicas", &d.MinReplicas, 1},
		{"max_replicas", &d.MaxReplicas, 1},
	} {
		if *f.v < 0 {
			c.errf("[deploy] %s must not be negative (got %d); leave it out for the default of %d", f.key, *f.v, f.def)
		} else if *f.v == 0 {
			*f.v = f.def
		}
	}
	if d.MaxReplicas < d.MinReplicas {
		d.MaxReplicas = d.MinReplicas
	}

	switch {
	case d.Port == 0:
		d.Port = 8080
	case d.Port < 0 || d.Port > MaxPort:
		c.errf("[deploy] port must be between 1 and %d (got %d); leave it out for the default of 8080", MaxPort, d.Port)
	}
	if d.HealthCheckPort < 0 || d.HealthCheckPort > MaxPort {
		c.errf("[deploy] health_check_port must be between 0 and %d (got %d); 0 checks the app's port", MaxPort, d.HealthCheckPort)
	}

	if d.Worker {
		if err := cfg.makeWorker(); err != nil {
			c.errs = append(c.errs, fmt.Errorf("%s: %w", c.file, err))
		}
	}

	switch d.HealthCheckType {
	case "", "http", "tcp":
	case "none":
		// Only a worker has none, and makeWorker is what gives it.
		if !d.Worker {
			c.errf("[deploy] health_check_type \"none\" is for workers: set worker = true instead")
		}
	default:
		c.errf("[deploy] health_check_type must be \"http\" or \"tcp\" (got %q)", d.HealthCheckType)
	}

	// A worker has no health check; makeWorker has settled its path.
	if d.Worker {
		return
	}
	switch {
	case d.HealthPath == "":
		c.errf("[deploy] health_path is required")
	case d.HealthCheckType != "tcp" && d.HealthCheckType != "none" && !strings.HasPrefix(d.HealthPath, "/"):
		c.errf("[deploy] health_path must start with / for an HTTP health check (got %q), for example \"/healthz\"", d.HealthPath)
	}
}

// makeWorker settles a [deploy] worker = true: it refuses what a worker cannot be
// and fills in what the platform needs to store it. Its errors carry no file name.
func (cfg *HeroConfig) makeWorker() error {
	d := &cfg.Deploy
	switch {
	case d.ScaleToZero:
		return fmt.Errorf("[deploy] a worker cannot scale_to_zero: nothing would ever start it again")
	case len(cfg.App.CustomDomains) > 0:
		return fmt.Errorf("[app] a worker has no address, so custom_domains does not apply")
	case d.HealthCheckType != "" || d.HealthCheckPort != 0:
		return fmt.Errorf("[deploy] a worker has no health check: remove health_check_type and health_check_port")
	}
	d.HealthCheckType = "none"
	d.Private = true
	d.HealthPath = "/"
	return nil
}

func (c *checker) checkNetwork(n *NetworkConfig) {
	if n == nil {
		return
	}
	switch n.Mode {
	case "allow", "deny", "off":
	case "":
		c.errf("[network] mode is required: allow, deny or off")
	default:
		c.errf("[network] mode must be allow, deny or off (got %q)", n.Mode)
	}
	if len(n.Rules) > MaxNetworkRules {
		c.errf("[network] has %d rules, at most %d are allowed", len(n.Rules), MaxNetworkRules)
	}
	for i, r := range n.Rules {
		if strings.TrimSpace(r) == "" {
			c.errf("[network] rules[%d] is empty", i)
		}
	}
}

func (c *checker) checkVolumes(volumes []VolumeConfig) {
	seenMounts := make(map[string]bool)
	for i, v := range volumes {
		switch {
		case v.Name == "":
			c.errf("[[volumes]][%d] name is required", i)
		case v.Mount == "":
			c.errf("[[volumes]][%d] mount is required", i)
		case v.Mount[0] != '/':
			c.errf("[[volumes]][%d] mount must be an absolute path (start with /)", i)
		case seenMounts[v.Mount]:
			c.errf("[[volumes]] duplicate mount path %q", v.Mount)
		}
		seenMounts[v.Mount] = true
	}
}

// checkJobs checks [[jobs]] as far as the file alone can tell. The server checks
// the cron expression and the timezone for real; this catches the slips that make a
// deploy fail late.
func (c *checker) checkJobs(app string, jobs []JobConfig) {
	seen := map[string]bool{}
	for i, j := range jobs {
		where := fmt.Sprintf("[[jobs]][%d]", i)
		switch {
		case j.Name == "":
			c.errf("%s name is required", where)
		case !jobNameRe.MatchString(j.Name):
			c.errf("%s name %q must be lowercase letters, digits and hyphens, up to 32 characters", where, j.Name)
		case seen[j.Name]:
			c.errf("%s name %q is used twice", where, j.Name)
		case len(j.AppName(app)) > 63:
			c.errf("%s name %q makes the deployment name %q longer than 63 characters", where, j.Name, j.AppName(app))
		}
		seen[j.Name] = true
		if n := len(strings.Fields(j.Schedule)); n != 5 {
			c.errf("%s schedule %q must have five fields (minute hour day month weekday), for example \"0 3 * * *\"", where, j.Schedule)
		}
		if strings.TrimSpace(j.Command) == "" {
			c.errf("%s command is required", where)
		}
		if j.Timeout != "" {
			d, err := time.ParseDuration(j.Timeout)
			if err != nil || d < time.Minute || d > 24*time.Hour {
				c.errf("%s timeout %q must be a duration between 1m and 24h, such as 30m", where, j.Timeout)
			}
		}
		if j.CPU < 0 || j.MemoryMB < 0 {
			c.errf("%s cpu and memory_mb cannot be negative", where)
		}
	}
}

package toml

import (
	"strings"
	"testing"
)

const appHead = "[app]\nname = \"web\"\n"

func deployBody(body string) string { return appHead + "[deploy]\n" + body }

func TestParseNamed_RejectsInvalidFiles(t *testing.T) {
	tests := []struct {
		name string
		toml string
		want []string // every one must be in the error
	}{
		{"misspelled key suggests the right one", deployBody("memroy_mb = 256\nhealth_path = \"/\"\n"),
			[]string{"x.toml: unknown key deploy.memroy_mb", "did you mean memory_mb?"}},
		{"misspelled app key", "[app]\nnmae = \"web\"\nname = \"web\"\n[deploy]\nhealth_path = \"/\"\n",
			[]string{"unknown key app.nmae", "did you mean name?"}},
		{"misspelled section", appHead + "[deploi]\nhealth_path = \"/\"\n[deploy]\nhealth_path = \"/\"\n",
			[]string{"unknown key deploi", "did you mean deploy?"}},
		{"hyphen instead of underscore", deployBody("memory-mb = 256\nhealth_path = \"/\"\n"),
			[]string{"unknown key deploy.memory-mb", "did you mean memory_mb?"}},
		{"deploy key under app", "[app]\nname = \"web\"\nport = 80\n[deploy]\nhealth_path = \"/\"\n",
			[]string{"unknown key app.port", "port belongs under [deploy], not [app]"}},
		{"deploy key at top level", "port = 80\n" + appHead + "[deploy]\nhealth_path = \"/\"\n",
			[]string{"unknown key port", "port belongs under [deploy]"}},
		{"app key under deploy", deployBody("health_path = \"/\"\ncustom_domains = [\"a.example.org\"]\n"),
			[]string{"unknown key deploy.custom_domains", "belongs under [app], not [deploy]"}},
		{"nothing close", deployBody("health_path = \"/\"\nzzzzzz = 1\n"),
			[]string{"unknown key deploy.zzzzzz", "not a supported key in [deploy]"}},
		{"unknown table", deployBody("health_path = \"/\"\n[extras]\nx = 1\n"),
			[]string{"unknown key extras"}},
		{"unknown key in jobs", deployBody("health_path = \"/\"\n[[jobs]]\nname = \"a\"\nschedule = \"* * * * *\"\ncomand = \"x\"\n"),
			[]string{"unknown key jobs[0].comand", "did you mean command?"}},
		{"unknown key in second job", deployBody("health_path = \"/\"\n[[jobs]]\nname = \"a\"\nschedule = \"* * * * *\"\ncommand = \"x\"\n[[jobs]]\nname = \"b\"\nschedule = \"* * * * *\"\ncommand = \"x\"\ntimout = \"5m\"\n"),
			[]string{"unknown key jobs[1].timout", "did you mean timeout?"}},
		{"unknown key in volumes", deployBody("health_path = \"/\"\n[[volumes]]\nname = \"v\"\nmoun = \"/d\"\nmount = \"/d\"\n"),
			[]string{"unknown key volumes[0].moun", "did you mean mount?"}},
		{"unknown key in databases", deployBody("health_path = \"/\"\n[[databases]]\nname = \"db\"\nengine = \"postgres\"\nsize = 5\n"),
			[]string{"unknown key databases[0].size"}},
		{"unknown key in network", deployBody("health_path = \"/\"\n[network]\nmode = \"off\"\nrule = []\n"),
			[]string{"unknown key network.rule", "did you mean rules?"}},
		{"port too high", deployBody("port = 99999\nhealth_path = \"/\"\n"),
			[]string{"x.toml: [deploy] port must be between 1 and 65535 (got 99999)"}},
		{"port 65536", deployBody("port = 65536\nhealth_path = \"/\"\n"),
			[]string{"[deploy] port must be between 1 and 65535 (got 65536)"}},
		{"port negative", deployBody("port = -1\nhealth_path = \"/\"\n"),
			[]string{"[deploy] port must be between 1 and 65535 (got -1)"}},
		{"health_check_port too high", deployBody("health_path = \"/\"\nhealth_check_port = 70000\n"),
			[]string{"[deploy] health_check_port must be between 0 and 65535 (got 70000)"}},
		{"health_check_port negative", deployBody("health_path = \"/\"\nhealth_check_port = -1\n"),
			[]string{"[deploy] health_check_port must be between 0 and 65535 (got -1)"}},
		{"http path without slash", deployBody("health_path = \"healthz\"\nhealth_check_type = \"http\"\n"),
			[]string{`[deploy] health_path must start with / for an HTTP health check (got "healthz")`, `"/healthz"`}},
		{"default type path without slash", deployBody("health_path = \"healthz\"\n"),
			[]string{`[deploy] health_path must start with /`}},
		{"path missing", deployBody("port = 80\n"), []string{"[deploy] health_path is required"}},
		{"tcp still needs a path", deployBody("health_check_type = \"tcp\"\n"), []string{"[deploy] health_path is required"}},
		{"negative cpu", deployBody("cpu = -1\nhealth_path = \"/\"\n"), []string{"[deploy] cpu must not be negative (got -1)"}},
		{"negative memory", deployBody("memory_mb = -256\nhealth_path = \"/\"\n"), []string{"[deploy] memory_mb must not be negative (got -256)"}},
		{"negative min replicas", deployBody("min_replicas = -1\nhealth_path = \"/\"\n"), []string{"[deploy] min_replicas must not be negative"}},
		{"negative max replicas", deployBody("max_replicas = -2\nhealth_path = \"/\"\n"), []string{"[deploy] max_replicas must not be negative"}},
		{"none outside a worker", deployBody("health_path = \"/\"\nhealth_check_type = \"none\"\n"), []string{`health_check_type "none" is for workers`}},
		{"unknown health type", deployBody("health_path = \"/\"\nhealth_check_type = \"grpc\"\n"), []string{`health_check_type must be "http" or "tcp"`}},
		{"worker still rejects scale_to_zero", deployBody("worker = true\nscale_to_zero = true\n"), []string{"a worker cannot scale_to_zero"}},
		{"worker port out of range", deployBody("worker = true\nport = 99999\n"), []string{"port must be between 1 and 65535 (got 99999)"}},
		{"port is a string", deployBody("port = \"8080\"\nhealth_path = \"/\"\n"), []string{"x.toml: line 4: deploy.port must be an integer, not a string"}},
		{"custom_domains is a string", appHead + "custom_domains = \"a.example.org\"\n[deploy]\nhealth_path = \"/\"\n", []string{"app.custom_domains must be a list of strings"}},
		{"env value is a number", deployBody("health_path = \"/\"\n[env]\nA = 1\n"), []string{"env.A must be a string, not an integer"}},
		{"syntax error", "[app\nname = 1\n", []string{"x.toml: line 1"}},
		{"name missing", "[deploy]\nhealth_path = \"/\"\n", []string{"[app] name is required"}},
		{"name invalid", "[app]\nname = \"My_App\"\n[deploy]\nhealth_path = \"/\"\n", []string{"[app] name must be lowercase"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := ParseNamed("x.toml", strings.NewReader(tt.toml))
			if err == nil {
				t.Fatalf("accepted: %+v", cfg)
			}
			if !strings.HasPrefix(err.Error(), "x.toml: ") {
				t.Errorf("error does not start with the file name: %q", err)
			}
			if strings.Contains(err.Error(), "hero.toml") {
				t.Errorf("error names hero.toml although the file is x.toml: %q", err)
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q lacks %q", err, want)
				}
			}
		})
	}
}

func TestParse_NamesHeroTomlByDefault(t *testing.T) {
	_, err := Parse(strings.NewReader(deployBody("memroy_mb = 1\nhealth_path = \"/\"\n")))
	if err == nil || !strings.HasPrefix(err.Error(), "hero.toml: unknown key deploy.memroy_mb") {
		t.Fatalf("err = %v", err)
	}
}

func TestParse_ReportsAllAuditMistakesTogether(t *testing.T) {
	_, err := ParseNamed("hero.toml", strings.NewReader(appHead+"[deploy]\nmemroy_mb = 256\nport = 99999\nhealth_path = \"healthz\"\n"))
	if err == nil {
		t.Fatal("accepted")
	}
	lines := strings.Split(err.Error(), "\n")
	if len(lines) != 3 {
		t.Fatalf("want one line per problem, got %d:\n%v", len(lines), err)
	}
	for _, want := range []string{"deploy.memroy_mb", "did you mean memory_mb?", "[deploy] port must be between 1 and 65535 (got 99999)", "[deploy] health_path must start with /"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q:\n%v", want, err)
		}
	}
	for _, l := range lines {
		if !strings.HasPrefix(l, "hero.toml: ") {
			t.Errorf("line without file name: %q", l)
		}
	}
}

func TestParse_AcceptsValidFiles(t *testing.T) {
	tests := []struct {
		name  string
		toml  string
		check func(t *testing.T, c *HeroConfig)
	}{
		{"port unset defaults to 8080", deployBody("health_path = \"/\"\n"), func(t *testing.T, c *HeroConfig) {
			if c.Deploy.Port != 8080 || c.Deploy.CPU != 1 || c.Deploy.MemoryMB != 512 || c.Deploy.MinReplicas != 1 || c.Deploy.MaxReplicas != 1 {
				t.Errorf("defaults: %+v", c.Deploy)
			}
		}},
		{"port 0 is unset", deployBody("port = 0\nhealth_path = \"/\"\n"), func(t *testing.T, c *HeroConfig) {
			if c.Deploy.Port != 8080 {
				t.Errorf("port = %d", c.Deploy.Port)
			}
		}},
		{"port 1", deployBody("port = 1\nhealth_path = \"/\"\n"), func(t *testing.T, c *HeroConfig) {
			if c.Deploy.Port != 1 {
				t.Errorf("port = %d", c.Deploy.Port)
			}
		}},
		{"port 65535", deployBody("port = 65535\nhealth_path = \"/\"\n"), func(t *testing.T, c *HeroConfig) {
			if c.Deploy.Port != 65535 {
				t.Errorf("port = %d", c.Deploy.Port)
			}
		}},
		{"health_check_port 65535", deployBody("health_path = \"/\"\nhealth_check_port = 65535\n"), nil},
		{"tcp check with a bare path and its own port", deployBody("health_path = \"healthz\"\nhealth_check_type = \"tcp\"\nhealth_check_port = 9090\n"), func(t *testing.T, c *HeroConfig) {
			if c.Deploy.HealthCheckType != "tcp" || c.Deploy.HealthCheckPort != 9090 {
				t.Errorf("deploy: %+v", c.Deploy)
			}
		}},
		{"tcp check with a slash path", deployBody("health_path = \"/\"\nhealth_check_type = \"tcp\"\n"), nil},
		{"http check spelled out", deployBody("health_path = \"/up\"\nhealth_check_type = \"http\"\n"), nil},
		{"worker without port or health_path", appHead + "[deploy]\nworker = true\n", func(t *testing.T, c *HeroConfig) {
			d := c.Deploy
			if d.HealthCheckType != "none" || !d.Private || d.HealthPath != "/" || d.Port != 8080 {
				t.Errorf("worker: %+v", d)
			}
		}},
		{"max below min is raised", deployBody("health_path = \"/\"\nmin_replicas = 3\nmax_replicas = 2\n"), func(t *testing.T, c *HeroConfig) {
			if c.Deploy.MaxReplicas != 3 {
				t.Errorf("max = %d", c.Deploy.MaxReplicas)
			}
		}},
		{"custom env and label keys", deployBody("health_path = \"/\"\n[env]\nLOG_LEVEL = \"info\"\n_PRIVATE = \"x\"\nDB_PASS = \"secret:db-pass\"\n[labels]\n\"hero.autoscaler/target-cpu\" = \"70\"\n\"example.org/team\" = \"core\"\nodd-name_1 = \"v\"\n"), func(t *testing.T, c *HeroConfig) {
			if c.Env["DB_PASS"] != "secret:db-pass" || c.Labels["hero.autoscaler/target-cpu"] != "70" || c.Labels["odd-name_1"] != "v" || len(c.Env) != 3 || len(c.Labels) != 3 {
				t.Errorf("env %v labels %v", c.Env, c.Labels)
			}
		}},
		{"databases with numeric and string versions", deployBody("health_path = \"/\"\n[[databases]]\nname = \"db\"\nengine = \"postgres\"\nversion = 17\n[[databases]]\nname = \"cache\"\nengine = \"redis\"\nversion = \"7.2\"\nsize_gb = 1\nenv = \"CACHE_URL\"\n"), func(t *testing.T, c *HeroConfig) {
			if len(c.Databases) != 2 || c.Databases[0].VersionString() != "17" || c.Databases[1].VersionString() != "7.2" {
				t.Errorf("databases: %+v", c.Databases)
			}
		}},
		{"jobs, volumes, network and app options", appHead + "custom_domains = [\"www.example.org\"]\nverify_domains = true\n[deploy]\nhealth_path = \"/\"\n[[jobs]]\nname = \"nightly\"\nschedule = \"0 3 * * *\"\ncommand = \"./run\"\ntimezone = \"Europe/Berlin\"\ntimeout = \"30m\"\ncpu = 1\nmemory_mb = 128\n[[volumes]]\nname = \"data\"\nmount = \"/data\"\n[network]\nmode = \"allow\"\nrules = [\"api.example.org:443\"]\n", func(t *testing.T, c *HeroConfig) {
			if len(c.Jobs) != 1 || len(c.Volumes) != 1 || c.Network == nil {
				t.Errorf("cfg: %+v", c)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := Parse(strings.NewReader(tt.toml))
			if err != nil {
				t.Fatalf("rejected: %v", err)
			}
			if tt.check != nil {
				tt.check(t, cfg)
			}
		})
	}
}

func TestEditDistance(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{{"memroy_mb", "memory_mb", 1}, {"cpuu", "cpu", 1}, {"", "abc", 3}, {"abc", "abc", 0}, {"kitten", "sitting", 3}} {
		if got := editDistance(c.a, c.b); got != c.want {
			t.Errorf("editDistance(%q,%q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestParseNamed_RemovedKeyIsAWarning(t *testing.T) {
	cfg, err := ParseNamed("x.toml", strings.NewReader(deployBody("health_path = \"/\"\npublic = true\n")))
	if err != nil {
		t.Fatalf("a removed key failed the file: %v", err)
	}
	if len(cfg.Warnings) != 1 {
		t.Fatalf("warnings = %q, want one", cfg.Warnings)
	}
	for _, want := range []string{"x.toml: deploy.public is no longer supported and is ignored", "private = true"} {
		if !strings.Contains(cfg.Warnings[0], want) {
			t.Errorf("warning %q lacks %q", cfg.Warnings[0], want)
		}
	}
}

func TestParseNamed_NoWarningsForAValidFile(t *testing.T) {
	cfg, err := ParseNamed("x.toml", strings.NewReader(deployBody("health_path = \"/\"\n")))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Warnings) != 0 {
		t.Errorf("warnings = %q, want none", cfg.Warnings)
	}
}

func TestParseNamed_RemovedKeyDoesNotHideErrors(t *testing.T) {
	_, err := ParseNamed("x.toml", strings.NewReader(deployBody("health_path = \"/\"\npublic = true\nmemroy_mb = 1\n")))
	if err == nil || !strings.Contains(err.Error(), "unknown key deploy.memroy_mb") {
		t.Fatalf("err = %v, want the misspelled key", err)
	}
}

package cmd

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Infra-Heroes/heroctl/internal/toml"
)

// initBasics answers everything before the advanced settings of the go starter.
const initBasics = "shop\ngo\nprod\n\n\n\n\n\n\n\n"

func TestInitAdvancedWritesEverySetting(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "x")
	input := initBasics + strings.Join([]string{
		"postgres", "y",
		"n", "https://www.example.org", "www.example.org", "www.example.org", "", "", // address
		"tcp", "9090", // health check
		"1", "1", // replicas
		"new", "16", "0", "20", // database
		"data", "data=/", "data=/data", "new=/data", "", // volumes: the second one on /data wins
		"y", "Nightly!", "nightly", "every day", "0 3 * * *", "Mars/Base", "Europe/Berlin", "", "/app cleanup", "5s", "30m",
		"y", "nightly", "", "", "", "/app report", "",
		"n",
		"allow", "api.openai.com:99999", "api.openai.com:443", "10.0.0.0/8", "",
	}, "\n") + "\n"
	stdout, _, err := runInitInput(t, input, dir, "--no-git", "-i")
	if err != nil {
		t.Fatalf("%v\n%s", err, stdout)
	}
	cfg, raw := readHeroToml(t, dir)
	if !reflect.DeepEqual(cfg.App.CustomDomains, []string{"www.example.org"}) || !cfg.App.VerifyDomains {
		t.Errorf("domains: %+v", cfg.App)
	}
	if d := cfg.Deploy; d.HealthCheckType != "tcp" || d.HealthCheckPort != 9090 || d.Private || d.MaxReplicas != 1 {
		t.Errorf("deploy: %+v", d)
	}
	if db := cfg.Databases[0]; db.VersionString() != "16" || db.SizeGB != 20 {
		t.Errorf("database: %+v", db)
	}
	if want := []toml.VolumeConfig{{Name: "new", Mount: "/data"}}; !reflect.DeepEqual(cfg.Volumes, want) {
		t.Errorf("volumes = %+v, want %+v", cfg.Volumes, want)
	}
	wantJobs := []toml.JobConfig{
		{Name: "nightly", Schedule: "0 3 * * *", Timezone: "Europe/Berlin", Command: "/app cleanup", Timeout: "30m"},
		{Name: "job-1", Schedule: "0 3 * * *", Timezone: "UTC", Command: "/app report", Timeout: "1h"},
	}
	if !reflect.DeepEqual(cfg.Jobs, wantJobs) {
		t.Errorf("jobs = %+v\nwant %+v", cfg.Jobs, wantJobs)
	}
	if n := cfg.Network; n == nil || n.Mode != "allow" || !reflect.DeepEqual(n.Rules, []string{"api.openai.com:443", "10.0.0.0/8"}) {
		t.Errorf("network: %+v\n%s", n, raw)
	}
	for _, want := range []string{
		"write only the host name", "must be a number such as", "NAME=/mount/path", "below /", "must have five fields",
		"not a time zone name", "must be a duration", "used twice", "port must be 1 to 65535", "command is required",
		"heroctl volumes create new --size 5 --project prod", "heroctl domains challenge www.example.org --project prod",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("the output lacks %q", want)
		}
	}
}

// Settings that exclude each other are not asked for together: the platform would
// refuse the deploy.
func TestInitAdvancedLeavesOutWhatExcludesEachOther(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "x")
	input := initBasics + "none\ny\ny\n\n\n2\n1\n4\nn\n\n"
	stdout, _, err := runInitInput(t, input, dir, "--no-git", "-i")
	if err != nil {
		t.Fatalf("%v\n%s", err, stdout)
	}
	cfg, _ := readHeroToml(t, dir)
	if d := cfg.Deploy; !d.Private || d.MinReplicas != 2 || d.MaxReplicas != 4 || cfg.Network != nil {
		t.Errorf("deploy %+v, network %+v", d, cfg.Network)
	}
	for _, no := range []string{"Custom domains, for", "Volumes as NAME", "Database version"} {
		if strings.Contains(stdout, no) {
			t.Errorf("%q was asked", no)
		}
	}
	if !strings.Contains(stdout, "No volumes: ") || !strings.Contains(stdout, "from 2 to 100") {
		t.Errorf("no reason given:\n%s", stdout)
	}
}

// Every default of the advanced settings is the platform's: hero.toml means the same.
func TestInitAdvancedDefaultsChangeNothing(t *testing.T) {
	a, err := initDefaultsFor("shop", "go")
	if err != nil {
		t.Fatal(err)
	}
	before := renderInitHeroToml(a)
	p, _ := prompterFor(strings.Repeat("\n", 20))
	if err := askInitAdvanced(p, &a); err != nil {
		t.Fatal(err)
	}
	if after := renderInitHeroToml(a); after != before {
		t.Errorf("hero.toml changed:\n%s", after)
	}
}

func TestCheckInitDomain(t *testing.T) {
	for in, ok := range map[string]bool{
		"www.example.org": true, "a-b.example.org": true,
		"localhost": false, "10.0.0.1": false, "WWW.example.org": false, "example.org/x": false, "*.example.org": false,
		"shop.heroapp.run": false, "infra-heroes.de": false, strings.Repeat("a.", 130) + "de": false,
	} {
		if err := checkInitDomain(in); (err == nil) != ok {
			t.Errorf("%q: %v", in, err)
		}
	}
}

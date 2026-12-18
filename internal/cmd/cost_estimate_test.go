package cmd

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Infra-Heroes/heroctl/internal/client"
	"github.com/Infra-Heroes/heroctl/internal/toml"
)

const bigToml = webToml + `min_replicas = 2
max_replicas = 4

[[databases]]
name = "db"
engine = "mysql"
size_gb = 10

[[volumes]]
name = "data"
mount = "/data"

[[jobs]]
name = "nightly"
schedule = "0 3 * * *"
command = "true"
`

func parseHero(t *testing.T, s string) *toml.HeroConfig {
	t.Helper()
	cfg, err := toml.Parse(strings.NewReader(s))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestCostOfCountsReplicasDatabasesAndStorage(t *testing.T) {
	c, err := costOf(parseHero(t, bigToml), 20)
	if err != nil {
		t.Fatal(err)
	}
	// The database is counted once (1 vCPU, 1024 MB, 10 GB), the app per replica.
	want := heroCost{Min: costShape{3, 1536, 30}, Max: costShape{5, 2048, 30}, MinReplicas: 2, MaxReplicas: 4}
	if c != want {
		t.Errorf("cost = %+v, want %+v", c, want)
	}
	if c, _ = costOf(parseHero(t, webToml), 0); c.Min != c.Max || c.Min != (costShape{1, 256, 0}) || c.MaxReplicas != 1 {
		t.Errorf("one replica: %+v", c)
	}
	bad := parseHero(t, webToml)
	bad.Databases = []toml.DatabaseConfig{{Name: "db", Engine: "oracle"}}
	if _, err := costOf(bad, 0); err == nil {
		t.Error("an unknown engine was priced")
	}
}

// priceAPI prices like hero-api, with round numbers: 10000 per vCPU, 10 per MB, 100 per GB.
func priceAPI(t *testing.T) (*appAPI, *[]string) {
	t.Helper()
	a := newAppAPI(t)
	var queries []string
	inner := a.srv.Config.Handler
	a.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/billing/estimate" {
			q := r.URL.Query()
			queries = append(queries, r.URL.RawQuery)
			n := func(k string) int { v, _ := strconv.Atoi(q.Get(k)); return v }
			hourly := n("vcpu")*10000 + n("memory_mb")*10 + n("storage_gb")*100
			_, _ = w.Write([]byte(`{"hourly_micro_eur":` + strconv.Itoa(hourly) + `,"monthly_micro_eur":` + strconv.Itoa(hourly*730) + `}`))
			return
		}
		inner.ServeHTTP(w, r)
	})
	a.on("GET /api/v1/projects/proj-1/volumes", []map[string]any{{"id": "v1", "name": "data", "size_gb": 20}})
	return a, &queries
}

func heroFile(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "hero.toml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestEstimateCommand(t *testing.T) {
	a, queries := priceAPI(t)
	out, err := runAPI(t, a, estimateCmd, heroFile(t, bigToml), "--project", "app")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, "estimate", out, "2 to 4", "3 vCPU, 1536 MB, 30 GB storage to 5 vCPU", "0.048360 to 0.073480 EUR", "35.30 to 53.64 EUR", "jobs are not counted")
	mustNotContain(t, "estimate", out, "Volumes not counted")
	if len(*queries) != 2 {
		t.Errorf("one request per end: %v", *queries)
	}
	if out, err = runAPI(t, a, estimateCmd, heroFile(t, bigToml)); err != nil || !strings.Contains(out, "Volumes not counted: data (give --project") {
		t.Errorf("without a project: %v\n%s", err, out)
	}
	a.on("GET /api/v1/projects/proj-1/volumes", []any{})
	if out, err = runAPI(t, a, estimateCmd, heroFile(t, bigToml), "--project", "app"); err != nil || !strings.Contains(out, "has none of that name") {
		t.Errorf("a volume the project lacks: %v\n%s", err, out)
	}
	sleepy := strings.Replace(webToml, "cpu = 1", "cpu = 1\nscale_to_zero = true", 1)
	if out, err = runAPI(t, a, estimateCmd, heroFile(t, sleepy)); err != nil || !strings.Contains(out, "while awake") {
		t.Errorf("scale to zero: %v\n%s", err, out)
	}
}

func TestEstimateFailures(t *testing.T) {
	a, _ := priceAPI(t)
	badDB := webToml + "\n[[databases]]\nname = \"db\"\nengine = \"oracle\"\n"
	for name, args := range map[string][]string{
		"no file": {filepath.Join(t.TempDir(), "none.toml")}, "invalid file": {heroFile(t, "[app]\n")}, "unknown engine": {heroFile(t, badDB)},
		"unknown project": {heroFile(t, bigToml), "--project", "nope"},
	} {
		if _, err := runAPI(t, a, estimateCmd, args...); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	a.routes["GET /api/v1/projects/proj-1/volumes"] = appRoute{status: 500, body: map[string]any{"error": "down"}}
	if _, err := runAPI(t, a, estimateCmd, heroFile(t, bigToml), "--project", "app"); err == nil || !strings.Contains(err.Error(), "list volumes") {
		t.Errorf("volumes that cannot be read: %v", err)
	}
}

func TestDeployCostLine(t *testing.T) {
	a, _ := priceAPI(t)
	deps := newTestDeps(a.srv)
	line := deployCostLine(context.Background(), deps, "proj-1", parseHero(t, bigToml))
	mustContain(t, "line", line, "35.30 to 53.64 EUR per month", "while it runs")
	sleepy := parseHero(t, webToml)
	sleepy.Deploy.ScaleToZero = true
	mustContain(t, "asleep", deployCostLine(context.Background(), deps, "proj-1", sleepy), "asleep only its storage costs")

	// It never stands in the way of a deploy.
	a.routes["GET /api/v1/projects/proj-1/volumes"] = appRoute{status: 500, body: map[string]any{"error": "down"}}
	if got := deployCostLine(context.Background(), deps, "proj-1", parseHero(t, bigToml)); got != "" {
		t.Errorf("without the volumes: %q", got)
	}
	bad := parseHero(t, webToml)
	bad.Databases = []toml.DatabaseConfig{{Name: "db", Engine: "oracle"}}
	if got := deployCostLine(context.Background(), deps, "proj-1", bad); got != "" {
		t.Errorf("an unknown engine: %q", got)
	}
	a.srv.Close()
	if got := deployCostLine(context.Background(), deps, "proj-1", parseHero(t, webToml)); got != "" {
		t.Errorf("without the API: %q", got)
	}
}

var testRates = &client.Pricing{VCPUHourMicroEUR: 10000, GBRAMHourMicroEUR: 4000, GBDiskHourMicroEUR: 100}

func TestInitCostLine(t *testing.T) {
	if got := initCostLine(testRates, webToml); got != "about 8.03 EUR per month" { // 730 * (10000 + 1000)
		t.Errorf("line = %q", got)
	}
	if got := initCostLine(testRates, strings.Replace(webToml, "cpu = 1", "cpu = 1\nscale_to_zero = true", 1)); !strings.HasSuffix(got, "if it never sleeps") {
		t.Errorf("scale to zero: %q", got)
	}
	for name, got := range map[string]string{"no rates": initCostLine(nil, webToml), "a file that is not finished": initCostLine(testRates, "[app"),
		"unknown engine": initCostLine(testRates, webToml+"\n[[databases]]\nname = \"db\"\nengine = \"oracle\"\n")} {
		if got != "" {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestInitReadsThePublicPricesWithoutALogin(t *testing.T) {
	var auth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = append(auth, r.URL.RequestURI()+r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"vcpu_hour_micro_eur":10000,"gb_ram_hour_micro_eur":4000,"gb_disk_hour_micro_eur":100}`))
	}))
	defer srv.Close()
	dir := filepath.Join(t.TempDir(), "shop")
	var errOut strings.Builder
	cmd := initCmd(&Deps{ServerURL: srv.URL})
	cmd.SetIn(strings.NewReader(strings.Repeat("\n", 30)))
	cmd.SetOut(&errOut)
	cmd.SetArgs([]string{dir, "-i", "--plain", "--no-git"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	mustContain(t, "init", errOut.String(), "Cost: about 8.03 EUR per month")
	if len(auth) != 1 || auth[0] != "/api/v1/pricing" {
		t.Errorf("requests: %v", auth)
	}
	srv.Close()
	if initPricing(context.Background(), &Deps{ServerURL: srv.URL}) != nil || initPricing(context.Background(), &Deps{}) != nil {
		t.Error("offline there are no rates")
	}
}

func TestInitFormShowsTheCostOnceTheRatesAreThere(t *testing.T) {
	m := newInitForm("shop", "go", "")
	if m.Init() != nil {
		t.Error("without a loader nothing is loaded")
	}
	m.loadRates = func() *client.Pricing { return testRates }
	mustNotContain(t, "before", formScreen(m), "EUR")
	next, _ := m.Update(m.Init()())
	m = next.(initForm)
	mustContain(t, "after", formScreen(m), "about 8.03 EUR per month")
	m = formType(t, formUntil(t, m, "vCPUs"), "2")
	mustContain(t, "with two vCPUs", formScreen(m), "about 15.33 EUR per month")
}

func TestDeployPrintsTheEstimate(t *testing.T) {
	fastWaits(t)
	w := &waitAPI{script: []readinessAnswer{answer("ready", "", "")}}
	srv := w.server(t)
	inner := srv.Config.Handler
	srv.Config.Handler = http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/billing/estimate" {
			_, _ = rw.Write([]byte(`{"hourly_micro_eur":14000,"monthly_micro_eur":10220000}`))
			return
		}
		inner.ServeHTTP(rw, r)
	})
	out, err := deployWith(t, context.Background(), srv)
	if err != nil || !strings.Contains(out, "Estimated cost: 10.22 EUR per month (0.014000 EUR per hour)") {
		t.Errorf("deploy: %v\n%s", err, out)
	}
}

package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

type fakeAPI struct {
	projects  []client.Project
	apps      []client.Deployment
	status    *client.DeploymentStatus
	logs      []client.LogLine
	events    []client.DeploymentEvent
	metrics   *client.DeploymentMetrics
	err       error
	extraErr  error
	orgErr    error
	balErr    error
	spendable *int64
	restarted []string
	orgs      []client.MyOrg
	execSet   []string
	execErr   error
	stream    string
	streamErr error
}

func (f *fakeAPI) StreamLogs(ctx context.Context, _, _ string, _ bool) (io.ReadCloser, error) {
	if f.streamErr != nil {
		return nil, f.streamErr
	}
	if f.stream == "" {
		return io.NopCloser(strings.NewReader("")), nil
	}
	return io.NopCloser(strings.NewReader(f.stream)), nil
}

func (f *fakeAPI) ListMyOrgs(context.Context) ([]client.MyOrg, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.orgs, nil
}
func (f *fakeAPI) SetExecEnabled(_ context.Context, pid, app string, on bool) error {
	if f.execErr != nil {
		return f.execErr
	}
	f.execSet = append(f.execSet, fmt.Sprintf("%s/%s=%t", pid, app, on))
	return nil
}

func (f *fakeAPI) GetOrg(context.Context) (*client.Org, error) {
	if f.orgErr != nil {
		return nil, f.orgErr
	}
	return &client.Org{ID: "o1", Name: "acme"}, nil
}
func (f *fakeAPI) GetBalance(context.Context, string) (*client.Balance, error) {
	if f.balErr != nil {
		return nil, f.balErr
	}
	return &client.Balance{MicroEUR: 12_500_000, SpendableMicroEUR: f.spendable}, nil
}
func (f *fakeAPI) ListProjects(context.Context) ([]client.Project, error) { return f.projects, f.err }
func (f *fakeAPI) ListDeployments(context.Context, string) ([]client.Deployment, error) {
	return f.apps, f.err
}
func (f *fakeAPI) GetDeploymentStatus(context.Context, string, string) (*client.DeploymentStatus, error) {
	return f.status, f.err
}
func (f *fakeAPI) GetLogHistory(context.Context, string, string, string, string, string, int) (*client.LogHistory, error) {
	if f.extraErr != nil {
		return nil, f.extraErr
	}
	return &client.LogHistory{Lines: f.logs}, nil
}
func (f *fakeAPI) ListDeploymentEvents(context.Context, string, string, int) (*client.DeploymentEvents, error) {
	if f.extraErr != nil {
		return nil, f.extraErr
	}
	return &client.DeploymentEvents{Events: f.events}, nil
}
func (f *fakeAPI) GetDeploymentMetrics(context.Context, string, string, string) (*client.DeploymentMetrics, error) {
	if f.extraErr != nil {
		return nil, f.extraErr
	}
	return f.metrics, nil
}
func (f *fakeAPI) RestartDeployment(_ context.Context, pid, app string) (*client.DeploymentCreated, error) {
	if f.err != nil {
		return nil, f.err
	}
	f.restarted = append(f.restarted, pid+"/"+app)
	return &client.DeploymentCreated{}, nil
}

func newFake() *fakeAPI {
	return &fakeAPI{
		projects: []client.Project{{ID: "p1", Name: "shop"}, {ID: "p2", Name: "blog"}},
		apps: []client.Deployment{
			{AppName: "web", Status: "running", Hostname: "web.heroapp.run", CPU: 1, MemoryMB: 512, ExecEnabled: true},
			{AppName: "db", Status: "failed", Kind: "sandbox"},
		},
		status: &client.DeploymentStatus{NomadStatus: "running", Healthy: true},
		logs:   []client.LogLine{{Time: time.Unix(0, 0), Text: "listening on :8080"}, {Text: "GET /health 200"}},
		events: []client.DeploymentEvent{
			{Action: "deploy", Outcome: "success", Detail: "v2", Actor: "ci", CreatedAt: "2026-12-06T10:00:00Z"},
			{Action: "restart", Outcome: "failed", CreatedAt: "garbage"},
			{Action: "scale", Outcome: "queued"},
		},
		metrics: &client.DeploymentMetrics{Range: "1h", Allocations: 1, Series: []client.MetricSeries{
			{Name: "cpu_percent", Unit: "percent", Points: []client.MetricPoint{{V: 1}, {V: 42}}},
			{Name: "empty"},
		}},
	}
}

// drain feeds msg to m and runs the commands it returns, batches included,
// until none is left. Ticks are dropped so tests do not wait.
func drain(m Model, msg tea.Msg) Model {
	queue := []tea.Msg{msg}
	for len(queue) > 0 {
		msg, queue = queue[0], queue[1:]
		next, cmd := m.Update(msg)
		m = next.(Model)
		queue = append(queue, run(cmd)...)
	}
	return m
}

func run(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	select {
	case msg := <-done:
		if b, ok := msg.(tea.BatchMsg); ok {
			var out []tea.Msg
			for _, c := range b {
				out = append(out, run(c)...)
			}
			return out
		}
		if _, tick := msg.(tickMsg); tick {
			return nil
		}
		if _, quit := msg.(tea.QuitMsg); quit || msg == nil {
			return nil
		}
		return []tea.Msg{msg}
	case <-time.After(50 * time.Millisecond):
		return nil // a tick
	}
}

func key(s string) tea.KeyPressMsg {
	codes := map[string]rune{
		"enter": tea.KeyEnter, "esc": tea.KeyEscape, "up": tea.KeyUp, "down": tea.KeyDown,
		"left": tea.KeyLeft, "right": tea.KeyRight, "tab": tea.KeyTab, "bs": tea.KeyBackspace,
		"pgdown": tea.KeyPgDown, "pgup": tea.KeyPgUp, "home": tea.KeyHome, "end": tea.KeyEnd,
		"delete": tea.KeyDelete,
	}
	if s == "shift+tab" {
		return tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	}
	if c, ok := codes[s]; ok {
		return tea.KeyPressMsg{Code: c}
	}
	if mod, rest, ok := strings.Cut(s, "ctrl+"); ok && mod == "" {
		return tea.KeyPressMsg{Code: []rune(rest)[0], Mod: tea.ModCtrl}
	}
	if s == " " {
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	}
	return tea.KeyPressMsg{Code: []rune(s)[0], Text: s}
}

func press(m Model, keys ...string) Model {
	for _, k := range keys {
		m = drain(m, key(k))
	}
	return m
}

func start(f *fakeAPI, opt Options) Model {
	m := New(f, opt)
	m = drain(m, tea.WindowSizeMsg{Width: 120, Height: 40})
	for _, msg := range run(m.Init()) {
		m = drain(m, msg)
	}
	return m
}

func has(t *testing.T, m Model, want ...string) {
	t.Helper()
	v := plain(m)
	for _, w := range want {
		if !strings.Contains(v, w) {
			t.Errorf("view lacks %q:\n%s", w, v)
		}
	}
}

func TestBrowseToAppAndBack(t *testing.T) {
	m := start(newFake(), Options{})
	has(t, m, "shop", "blog", "acme", "balance 12.50 EUR", "› projects")
	m = press(m, "down", "down", "up", "enter")
	if m.screen != screenApps || m.project.Name != "shop" {
		t.Fatalf("screen = %v project = %q", m.screen, m.project.Name)
	}
	has(t, m, "web.heroapp.run", "sandbox", "› shop")
	m = press(m, "pgdown", "enter")
	if m.app.AppName != "db" {
		t.Fatalf("opened %q", m.app.AppName)
	}
	has(t, m, "healthy", "listening on :8080", "1 Logs", "R restart", "updated ")
	m = press(m, "esc")
	if m.screen != screenApps || m.cursor != 1 {
		t.Fatalf("back to apps: screen %v cursor %d", m.screen, m.cursor)
	}
	m = press(m, "pgup", "esc")
	if m.screen != screenProjects || m.cursor != 0 {
		t.Fatalf("back to projects: screen %v cursor %d", m.screen, m.cursor)
	}
}

func TestTabsShowEventsAndMetrics(t *testing.T) {
	m := start(newFake(), Options{
		Format: func(v float64, unit string) string { return fmt.Sprintf("%.0f %s", v, unit) },
		Spark:  func(vals []float64, _ int) string { return fmt.Sprintf("spark%d", len(vals)) },
	})
	m = press(m, "enter", "enter", "tab")
	has(t, m, "deploy", "success", "v2", "by ci", "2026-12-06", "garbage", "queued")
	m = press(m, "tab")
	has(t, m, "cpu_percent", "42 percent", "spark2", "last 1h, 1 replica(s)")
	if strings.Contains(plain(m), "empty") {
		t.Error("a series without points is shown")
	}
	for range len(m.tabNames()) - 2 {
		m = press(m, "tab")
	}
	if m.tab != tabLogs {
		t.Fatalf("tab wraps to %d", m.tab)
	}
	for range len(m.tabNames()) - 2 {
		m = press(m, "shift+tab")
	}
	if m.tab != tabMetrics {
		t.Fatalf("shift+tab = %d", m.tab)
	}
	m = press(m, "2")
	if m.tab != tabEvents {
		t.Fatalf("2 = %d", m.tab)
	}
}

func TestEmptyTabs(t *testing.T) {
	f := newFake()
	f.extraErr = errors.New("nope")
	m := start(f, Options{})
	m = press(m, "enter", "enter")
	has(t, m, "No logs.")
	m = press(m, "2")
	has(t, m, "No events.")
	m = press(m, "3")
	has(t, m, "No metrics.")
	if m.err != nil {
		t.Fatalf("missing extras are an error: %v", m.err)
	}
}

func TestFilter(t *testing.T) {
	m := start(newFake(), Options{})
	m = press(m, "/", "b", "l", "x", "bs")
	has(t, m, "/bl")
	if !m.filtering || len(m.visibleProjects()) != 1 {
		t.Fatalf("filter = %q shows %d", m.filter, len(m.visibleProjects()))
	}
	m = press(m, "enter")
	has(t, m, "filter: bl")
	m = press(m, "enter")
	if m.project.Name != "blog" || m.filter != "" {
		t.Fatalf("opened %q with filter %q", m.project.Name, m.filter)
	}
	m = press(m, "/", "s", "a", "n", "d", "esc")
	if m.filter != "" || m.filtering {
		t.Fatal("esc keeps the filter")
	}
	m = press(m, "/", "d", "b", "enter", "enter")
	if m.app.AppName != "db" {
		t.Fatalf("opened %q", m.app.AppName)
	}
	m = press(m, "/", "h", "e", "a", "l", "t", "h", "enter")
	if logs := m.visibleLogs(); len(logs) != 1 || logs[0].Text != "GET /health 200" {
		t.Fatalf("log filter = %v", logs)
	}
	m = press(m, "2")
	has(t, m, "No events.")
	m = press(m, "esc")
	if m.filter != "" || m.screen != screenApp {
		t.Fatal("first esc should only clear the filter")
	}
	m = press(m, "/", "bs", "esc")
	if m.filter != "" {
		t.Fatal("backspace on empty filter")
	}
}

func TestRestartNeedsConfirmation(t *testing.T) {
	f := newFake()
	m := start(f, Options{})
	m = press(m, "R")
	if m.confirm != "" {
		t.Fatal("restart asked on the project list")
	}
	m = press(m, "enter", "enter", "R")
	has(t, m, "Restart web? (y/n)")
	m = press(m, "n")
	if len(f.restarted) != 0 {
		t.Fatalf("restarted without yes: %v", f.restarted)
	}
	has(t, m, "Cancelled")
	m = press(m, "R", "y")
	if fmt.Sprint(f.restarted) != "[p1/web]" {
		t.Fatalf("restarted = %v", f.restarted)
	}
	has(t, m, "Restart requested")
}

func TestConsoleAndOpen(t *testing.T) {
	var opened, console string
	m := start(newFake(), Options{
		Console: func(project, app, kind string) *exec.Cmd {
			console = project + "/" + app + "/" + kind
			return exec.Command("true")
		},
		Open: func(url string) error { opened = url; return nil },
	})
	m = press(m, "enter", "enter")
	_, cmd := m.Update(key("c"))
	if console != "shop/web/" || cmd == nil {
		t.Fatalf("console = %q", console)
	}
	m = drain(m, consoleDoneMsg{err: errors.New("exit 1")})
	has(t, m, "console: exit 1")
	m = drain(m, consoleDoneMsg{})
	m = press(m, "o")
	if opened != "https://web.heroapp.run" {
		t.Fatalf("opened %q", opened)
	}
	has(t, m, "Opened https://web.heroapp.run")

	bad := start(newFake(), Options{Open: func(string) error { return errors.New("no browser") }})
	bad = press(bad, "enter", "enter", "o", "c")
	has(t, bad, "no browser")
	bad = press(bad, "esc", "down", "enter", "o")
	has(t, bad, "no public address")
}

// plain is the screen as text, without colours.
func plain(m Model) string { return ansi.Strip(m.View().Content) }

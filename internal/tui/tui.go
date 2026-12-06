// Package tui is the interactive terminal view of heroctl: projects, their
// apps and sandboxes, an app's status, logs, events and metrics, with restart,
// console and browser on a key.
package tui

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// API is the part of the hero-api client the TUI uses.
type API interface {
	GetOrg(ctx context.Context) (*client.Org, error)
	GetBalance(ctx context.Context, orgID string) (*client.Balance, error)
	ListProjects(ctx context.Context) ([]client.Project, error)
	ListDeployments(ctx context.Context, projectID string) ([]client.Deployment, error)
	GetDeploymentStatus(ctx context.Context, projectID, appName string) (*client.DeploymentStatus, error)
	GetLogHistory(ctx context.Context, projectID, appName, since, until, search string, limit int) (*client.LogHistory, error)
	ListDeploymentEvents(ctx context.Context, projectID, app string, limit int) (*client.DeploymentEvents, error)
	GetDeploymentMetrics(ctx context.Context, projectID, app, rangeKey string) (*client.DeploymentMetrics, error)
	RestartDeployment(ctx context.Context, projectID, appName string) (*client.DeploymentCreated, error)
	ListMyOrgs(ctx context.Context) ([]client.MyOrg, error)
	SetExecEnabled(ctx context.Context, projectID, appName string, enabled bool) error
	StreamLogs(ctx context.Context, projectID, appName string, follow bool) (io.ReadCloser, error)
}

// Options are the pieces the TUI borrows from the rest of heroctl.
type Options struct {
	// Console builds the command that opens a shell in an app or sandbox
	// (kind "sandbox").
	Console func(project, app, kind string) *exec.Cmd
	// SwitchOrg makes the client and later commands use another org.
	SwitchOrg func(o client.MyOrg) error
	// Open shows a URL in the browser.
	Open func(url string) error
	// Format renders a metric value in its unit; Spark draws a sparkline.
	Format func(v float64, unit string) string
	Spark  func(vals []float64, width int) string
	// Commands are all heroctl commands for the palette; Run builds the
	// process that runs one with the given arguments.
	Commands []Command
	Run      func(args []string) *exec.Cmd
	// Capture runs heroctl with the arguments and returns what it printed,
	// for the command views.
	Capture func(args []string) (string, error)
	// Tables load views from the API by view name; a view without one shows
	// what its command prints.
	Tables map[string]TableFunc
	// History holds earlier command lines; SaveHistory keeps them for the
	// next start.
	History     []string
	SaveHistory func([]string)
	// Copy puts text on the clipboard.
	Copy func(text string) error
	// Refresh is how often the app screen reloads by itself.
	Refresh time.Duration
}

type screen int

const (
	screenProjects screen = iota
	screenApps
	screenApp
)

// Tabs of the app screen.
const (
	tabLogs = iota
	tabEvents
	tabMetrics
)

const (
	logLines   = 500
	eventLimit = 50
)

// Model is the bubbletea model of the TUI.
type Model struct {
	api    API
	opt    Options
	screen screen
	width  int
	height int

	org      string
	balance  string
	projects []client.Project
	apps     []client.Deployment
	cursor   int
	project  client.Project
	app      client.Deployment
	status   *client.DeploymentStatus
	logs     []client.LogLine
	events   []client.DeploymentEvent
	metrics  *client.DeploymentMetrics
	tab      int
	scroll   int
	auto     bool
	updated  time.Time

	filter    string
	filtering bool
	pal       palette
	vw        viewState
	pending   []string // the command a "run" confirmation is about
	all       []allRow
	follow    *follower

	metricRange  string
	searching    bool
	searchInput  string
	logSearch    string
	files        filesState
	replica      string
	activity     []activity
	showActivity bool
	ticks        int
	history      []string

	loading  bool
	confirm  string // "restart" or "console" while a question is open
	showHelp bool
	orgs     orgPicker
	notice   string
	err      error
}

type headerMsg struct{ org, balance string }
type projectsMsg []client.Project
type appsMsg []client.Deployment
type appMsg struct {
	status  *client.DeploymentStatus
	logs    []client.LogLine
	events  []client.DeploymentEvent
	metrics *client.DeploymentMetrics
}
type restartedMsg struct{}
type consoleDoneMsg struct{ err error }
type tickMsg struct{}
type errMsg struct{ err error }

// New returns the TUI model on the project list.
func New(api API, opt Options) Model {
	if opt.Format == nil {
		opt.Format = func(v float64, _ string) string { return fmt.Sprintf("%.2f", v) }
	}
	if opt.Spark == nil {
		opt.Spark = func([]float64, int) string { return "" }
	}
	if opt.Refresh <= 0 {
		opt.Refresh = 5 * time.Second
	}
	return Model{api: api, opt: opt, loading: true, auto: true, metricRange: metricRanges[0], history: opt.History}
}

// Init loads the header and the projects.
func (m Model) Init() tea.Cmd { return tea.Batch(m.loadHeader(), m.loadProjects(), m.tick()) }

func (m Model) loadHeader() tea.Cmd {
	return func() tea.Msg {
		ctx := context.Background()
		org, err := m.api.GetOrg(ctx)
		if err != nil {
			return headerMsg{}
		}
		b, err := m.api.GetBalance(ctx, org.ID)
		if err != nil {
			return headerMsg{org: org.Name}
		}
		micro := b.MicroEUR
		if b.SpendableMicroEUR != nil {
			micro = *b.SpendableMicroEUR
		}
		return headerMsg{org: org.Name, balance: fmt.Sprintf("%.2f EUR", float64(micro)/1e6)}
	}
}

func (m Model) loadProjects() tea.Cmd {
	return func() tea.Msg {
		ps, err := m.api.ListProjects(context.Background())
		if err != nil {
			return errMsg{err}
		}
		return projectsMsg(ps)
	}
}

func (m Model) loadApps() tea.Cmd {
	id := m.project.ID
	return func() tea.Msg {
		ds, err := m.api.ListDeployments(context.Background(), id)
		if err != nil {
			return errMsg{err}
		}
		return appsMsg(ds)
	}
}

func (m Model) loadApp() tea.Cmd {
	pid, name, rng := m.project.ID, m.app.AppName, m.metricRange
	return func() tea.Msg {
		ctx := context.Background()
		st, err := m.api.GetDeploymentStatus(ctx, pid, name)
		if err != nil {
			return errMsg{err}
		}
		out := appMsg{status: st}
		// Logs, events and metrics are extras: an app without them keeps
		// the status view.
		if h, err := m.api.GetLogHistory(ctx, pid, name, "1h", "", "", logLines); err == nil {
			out.logs = h.Lines
		}
		if ev, err := m.api.ListDeploymentEvents(ctx, pid, name, eventLimit); err == nil {
			out.events = ev.Events
		}
		if mt, err := m.api.GetDeploymentMetrics(ctx, pid, name, rng); err == nil {
			out.metrics = mt
		}
		return out
	}
}

func (m Model) restart() tea.Cmd {
	pid, name := m.project.ID, m.app.AppName
	return func() tea.Msg {
		if _, err := m.api.RestartDeployment(context.Background(), pid, name); err != nil {
			return errMsg{err}
		}
		return restartedMsg{}
	}
}

func (m Model) tick() tea.Cmd {
	return tea.Tick(m.opt.Refresh, func(time.Time) tea.Msg { return tickMsg{} })
}

func (m Model) reload() tea.Cmd {
	if _, ok := m.currentView(); ok {
		return m.loadView()
	}
	if m.screen == screenProjects && m.tab == 1 {
		return m.loadAll()
	}
	switch m.screen {
	case screenApps:
		return m.loadApps()
	case screenApp:
		return m.loadApp()
	default:
		return tea.Batch(m.loadHeader(), m.loadProjects())
	}
}

// Update handles messages and keys.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case headerMsg:
		m.org, m.balance = msg.org, msg.balance
	case projectsMsg:
		m.projects, m.loading, m.err = msg, false, nil
		m.cursor = clamp(m.cursor, len(m.visibleProjects()))
	case appsMsg:
		m.apps, m.loading, m.err = latestPerApp(msg), false, nil
		m.cursor = clamp(m.cursor, len(m.visibleApps()))
	case appMsg:
		m.status, m.events, m.metrics = msg.status, msg.events, msg.metrics
		if m.follow == nil && m.logSearch == "" {
			m.logs = msg.logs
		}
		m.loading, m.err, m.updated = false, nil, time.Now()
	case restartedMsg:
		m.notice, m.loading = "Restart requested", true
		return m, m.loadApp()
	case searchMsg:
		m.logs, m.logSearch, m.loading, m.err = msg.lines, msg.query, false, nil
		m.tab, m.scroll, m.replica = tabLogs, 0, ""
	case commandDoneMsg:
		m = m.finish(msg.err)
		if msg.err != nil {
			m.err = fmt.Errorf("command: %w", msg.err)
			return m, nil
		}
		m.err, m.loading = nil, true
		return m, m.reload()
	case consoleDoneMsg:
		m.err = nil
		if msg.err != nil {
			m.err = fmt.Errorf("console: %w", msg.err)
		}
	case tickMsg:
		// The app screen reloads every tick, other screens every third, and
		// nothing reloads under a question, an editor or a filter.
		m.ticks++
		next := m.tick()
		busy := m.loading || m.confirm != "" || m.pal.open || m.filtering || m.searching || m.orgs.open
		if !m.auto || busy || (m.screen != screenApp && m.ticks%3 != 0) {
			return m, next
		}
		if _, isView := m.currentView(); m.screen == screenApp && !isView {
			return m, tea.Batch(m.loadApp(), next)
		}
		return m, tea.Batch(m.reload(), next)
	case orgsMsg:
		m.orgs = orgPicker{open: true, list: msg}
		for i, o := range msg {
			if o.Current {
				m.orgs.cursor = i
			}
		}
		m.loading, m.err = false, nil
	case switchedMsg:
		m.screen, m.cursor, m.apps, m.projects = screenProjects, 0, nil, nil
		m.project, m.app, m.filter = client.Project{}, client.Deployment{}, ""
		m.notice, m.loading, m.err = "Now in org "+msg.name, true, nil
		return m, tea.Batch(m.loadHeader(), m.loadProjects())
	case execOnMsg:
		m.app.ExecEnabled = true
		m.loading = false
		return m, m.console()
	case viewMsg:
		if v, ok := m.currentView(); ok && v.name == msg.name {
			vs := parseView(msg.name, msg.out, msg.err)
			if msg.name == filesView {
				vs = fileRows(vs)
			}
			if msg.table != nil && msg.err == nil {
				vs = tableView(msg.name, *msg.table)
			}
			if m.vw.name == msg.name {
				vs.cursor = clamp(m.vw.cursor, len(vs.rows))
			}
			m.vw = vs
		}
		m.loading = false
	case allMsg:
		m.all, m.loading, m.err = msg, false, nil
		m.cursor = clamp(m.cursor, len(m.visibleAll()))
	case logLineMsg:
		return m.onLogLine(msg)
	case followEndMsg:
		return m.onFollowEnd(msg)
	case tea.MouseMsg:
		return m.mouse(msg)
	case errMsg:
		m.err, m.loading = msg.err, false
	case tea.KeyMsg:
		return m.key(msg)
	}
	return m, nil
}

// latestPerApp keeps the newest deployment of each app: the API lists every
// revision, the screen wants one row per app.
func latestPerApp(ds []client.Deployment) []client.Deployment {
	idx := map[string]int{}
	var out []client.Deployment
	for _, d := range ds {
		i, seen := idx[d.AppName]
		switch {
		case !seen:
			idx[d.AppName] = len(out)
			out = append(out, d)
		case d.CreatedAt > out[i].CreatedAt:
			out[i] = d
		}
	}
	return out
}

// Run starts the TUI on the alternate screen and blocks until it ends.
func Run(api API, opt Options) error {
	// Without this, the first render asks the terminal for its background
	// colour and waits for the answer on stdin. Terminals that do not answer
	// then swallow the first keys, the arrows among them.
	lipgloss.SetHasDarkBackground(true)
	_, err := tea.NewProgram(New(api, opt), tea.WithAltScreen(), tea.WithMouseCellMotion()).Run()
	return err
}

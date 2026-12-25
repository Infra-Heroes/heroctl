package cmd

import (
	"time"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// The JSON results of the deployment commands that change or show one app:
// stop, delete, start, restart, update, promote, discard, console-access, the
// alerts, env, events, metrics, schedule and staged. They are built field by field
// and never from the client types: a client.Deployment carries the environment.

// appActionJSON is the result of stop, promote and discard.
type appActionJSON struct {
	AppName string `json:"app_name"`
	Project string `json:"project"`
	Action  string `json:"action"`
}

// appDeletedJSON is the result of deployments delete.
type appDeletedJSON struct {
	AppName string `json:"app_name"`
	Project string `json:"project"`
	Deleted bool   `json:"deleted"`
	// TrashUntil is until when it can be restored; null when it was final.
	TrashUntil *string `json:"trash_until"`
}

// consoleAccessJSON is the result of console-access.
type consoleAccessJSON struct {
	AppName     string `json:"app_name"`
	Project     string `json:"project"`
	ExecEnabled bool   `json:"exec_enabled"`
}

// deploymentStartedJSON is the result of start and restart.
type deploymentStartedJSON struct {
	DeploymentID *string `json:"deployment_id"`
	AppName      string  `json:"app_name"`
	Project      string  `json:"project"`
	Status       *string `json:"status"`
	URL          *string `json:"url"`
}

func newDeploymentStarted(d *client.DeploymentCreated, app, project string) deploymentStartedJSON {
	return deploymentStartedJSON{
		DeploymentID: strOrNil(d.ID), AppName: firstNonEmpty(d.AppName, app), Project: project,
		Status: strOrNil(d.Status), URL: urlOf(d.Hostname),
	}
}

// deploymentUpdatedJSON is the result of update.
type deploymentUpdatedJSON struct {
	DeploymentID *string `json:"deployment_id"`
	AppName      string  `json:"app_name"`
	Project      string  `json:"project"`
	Status       *string `json:"status"`
	CPU          int64   `json:"cpu"`
	MemoryMB     int64   `json:"memory_mb"`
	URL          *string `json:"url"`
}

// alertJSON is one alert rule. Threshold is as the API gives it (memory in bytes);
// Channels is null when the rule goes to all channels.
type alertJSON struct {
	AlertID       string   `json:"alert_id"`
	AppName       string   `json:"app_name"`
	Metric        string   `json:"metric"`
	Unit          *string  `json:"unit"`
	Threshold     float64  `json:"threshold"`
	ForSeconds    int32    `json:"for_seconds"`
	Enabled       bool     `json:"enabled"`
	State         *string  `json:"state"`
	BreachedSince *string  `json:"breached_since"`
	Channels      []string `json:"channels"`
}

func newAlertJSON(a client.DeploymentAlert, app string) alertJSON {
	return alertJSON{
		AlertID: a.ID, AppName: app, Metric: a.Metric, Unit: strOrNil(a.Unit), Threshold: a.Threshold,
		ForSeconds: a.ForSeconds, Enabled: a.Enabled, State: strOrNil(a.State),
		BreachedSince: strOrNil(a.BreachedSince), Channels: a.Channels,
	}
}

// alertSavedJSON is the result of alerts set: the alert and the project it is in.
type alertSavedJSON struct {
	alertJSON
	Project string `json:"project"`
}

// alertDeletedJSON is the result of alerts delete.
type alertDeletedJSON struct {
	AlertID string `json:"alert_id"`
	AppName string `json:"app_name"`
	Project string `json:"project"`
	Deleted bool   `json:"deleted"`
}

// envVarJSON is one variable of env list: the one place values are printed, as the
// API returns them (plain, a secret:KEY reference or ***).
type envVarJSON struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// envChangedJSON is the result of env set and env unset. It never holds values.
type envChangedJSON struct {
	AppName       string   `json:"app_name"`
	Project       string   `json:"project"`
	ChangedKeys   []string `json:"changed_keys"`
	VariableCount int      `json:"variable_count"`
	Redeploying   bool     `json:"redeploying"`
}

// eventJSON is one event of a deployment.
type eventJSON struct {
	EventID    string  `json:"event_id"`
	Action     string  `json:"action"`
	Outcome    string  `json:"outcome"`
	Detail     *string `json:"detail"`
	VCPU       *int    `json:"vcpu"`
	MemoryMB   *int    `json:"memory_mb"`
	Actor      *string `json:"actor"`
	ActorEmail *string `json:"actor_email"`
	CreatedAt  *string `json:"created_at"`
}

// eventsJSON is the result of events.
type eventsJSON struct {
	Total  int64       `json:"total"`
	Events []eventJSON `json:"events"`
}

func newEventsJSON(got *client.DeploymentEvents) eventsJSON {
	out := eventsJSON{Total: got.Total, Events: make([]eventJSON, 0, len(got.Events))}
	for _, e := range got.Events {
		out.Events = append(out.Events, eventJSON{
			EventID: e.ID, Action: e.Action, Outcome: e.Outcome, Detail: strOrNil(e.Detail),
			VCPU: e.VCPU, MemoryMB: e.MemoryMB, Actor: strOrNil(e.Actor),
			ActorEmail: strOrNil(e.ActorEmail), CreatedAt: strOrNil(e.CreatedAt),
		})
	}
	return out
}

// metricPointJSON is one sample; Time is RFC 3339 UTC.
type metricPointJSON struct {
	Time  string  `json:"time"`
	Value float64 `json:"value"`
}

// metricSeriesJSON is one measured quantity. Now, Average and Max are computed as
// the text does and null when there are no points.
type metricSeriesJSON struct {
	Name    string            `json:"name"`
	Unit    *string           `json:"unit"`
	Now     *float64          `json:"now"`
	Average *float64          `json:"average"`
	Max     *float64          `json:"max"`
	Points  []metricPointJSON `json:"points"`
}

// metricsJSON is the result of metrics.
type metricsJSON struct {
	AppName     string             `json:"app_name"`
	Project     string             `json:"project"`
	Range       string             `json:"range"`
	StepSeconds int                `json:"step_seconds"`
	Allocations int                `json:"allocations"`
	Series      []metricSeriesJSON `json:"series"`
}

// metricStats are the latest value, the average and the highest of a series, as the
// text shows them; ok is false without points.
func metricStats(points []client.MetricPoint) (now, avg, max float64, ok bool) {
	if len(points) == 0 {
		return 0, 0, 0, false
	}
	var sum float64
	for _, p := range points {
		sum += p.V
		if p.V > max {
			max = p.V
		}
	}
	return points[len(points)-1].V, sum / float64(len(points)), max, true
}

func newMetricsJSON(app, project string, m *client.DeploymentMetrics) metricsJSON {
	out := metricsJSON{
		AppName: app, Project: project, Range: m.Range, StepSeconds: m.StepSeconds, Allocations: m.Allocations,
		Series: make([]metricSeriesJSON, 0, len(m.Series)),
	}
	for _, s := range m.Series {
		row := metricSeriesJSON{Name: s.Name, Unit: strOrNil(s.Unit), Points: make([]metricPointJSON, 0, len(s.Points))}
		if now, avg, max, ok := metricStats(s.Points); ok {
			row.Now, row.Average, row.Max = &now, &avg, &max
		}
		for _, p := range s.Points {
			row.Points = append(row.Points, metricPointJSON{Time: time.Unix(p.T, 0).UTC().Format(time.RFC3339), Value: p.V})
		}
		out.Series = append(out.Series, row)
	}
	return out
}

// scheduleJSON is the result of schedule, shown, set or removed.
type scheduleJSON struct {
	AppName     string  `json:"app_name"`
	Project     string  `json:"project"`
	Enabled     bool    `json:"enabled"`
	StartCron   *string `json:"start_cron"`
	StopCron    *string `json:"stop_cron"`
	Timezone    *string `json:"timezone"`
	NextStartAt *string `json:"next_start_at"`
	NextStopAt  *string `json:"next_stop_at"`
	Removed     bool    `json:"removed"`
}

func newScheduleJSON(app, project string, s *client.DeploymentSchedule) scheduleJSON {
	out := scheduleJSON{
		AppName: app, Project: project, Enabled: s.Enabled, StartCron: strOrNil(s.StartCron),
		StopCron: strOrNil(s.StopCron), Timezone: strOrNil(s.Timezone),
		NextStartAt: s.NextStartAt, NextStopAt: s.NextStopAt,
	}
	if out.NextStartAt != nil && *out.NextStartAt == "" {
		out.NextStartAt = nil
	}
	if out.NextStopAt != nil && *out.NextStopAt == "" {
		out.NextStopAt = nil
	}
	return out
}

// stagedVersionJSON is the result of staged.
type stagedVersionJSON struct {
	DeploymentID *string `json:"deployment_id"`
	AppName      string  `json:"app_name"`
	Project      string  `json:"project"`
	Image        *string `json:"image"`
	LiveImage    *string `json:"live_image"`
	NextURL      *string `json:"next_url"`
	Since        *string `json:"since"`
}

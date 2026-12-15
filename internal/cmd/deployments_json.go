package cmd

import (
	"fmt"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// The JSON results of `deployments list` and `deployments get`. They are built
// field by field and never from the client types: a client.Deployment carries the
// environment, which can hold plain values and is not for output.

// urlOf is the https URL of a hostname; nil for none (a private app has no
// hostname).
func urlOf(hostname string) *string {
	if hostname == "" {
		return nil
	}
	u := "https://" + hostname
	return &u
}

// deploymentRowJSON is one deployment as `deployments list` shows it.
type deploymentRowJSON struct {
	AppName      string  `json:"app_name"`
	DeploymentID *string `json:"deployment_id"`
	Status       *string `json:"status"`
	URL          *string `json:"url"`
	Hostname     *string `json:"hostname"`
	// ServiceScope is "public" or "internal" ("public" when the API says nothing).
	ServiceScope string  `json:"service_scope"`
	Image        *string `json:"image"`
	CPU          int32   `json:"cpu"`
	MemoryMB     int32   `json:"memory_mb"`
	Port         int32   `json:"port"`
	Replicas     int32   `json:"replicas"`
	MinReplicas  int32   `json:"min_replicas"`
	MaxReplicas  int32   `json:"max_replicas"`
	CreatedAt    *string `json:"created_at"`
}

func newDeploymentRow(d client.Deployment) deploymentRowJSON {
	return deploymentRowJSON{
		AppName: d.AppName, DeploymentID: strOrNil(d.ID), Status: strOrNil(d.Status),
		URL: urlOf(d.Hostname), Hostname: strOrNil(d.Hostname), ServiceScope: scopeOf(d), Image: strOrNil(d.Image),
		CPU: d.CPU, MemoryMB: d.MemoryMB, Port: d.Port,
		Replicas: d.Replicas, MinReplicas: d.MinReplicas, MaxReplicas: d.MaxReplicas,
		CreatedAt: strOrNil(d.CreatedAt),
	}
}

// appRowJSON is one app of `deployments list`: the deployment that stands for it.
type appRowJSON struct {
	deploymentRowJSON
	// IsServing: the row serves production; false when nothing does and the row is
	// the app's latest attempt.
	IsServing    bool `json:"is_serving"`
	AttemptCount int  `json:"attempt_count"`
	// LatestAttempt is a newer deploy than the row shown that did not take over.
	LatestAttempt *attemptJSON `json:"latest_attempt"`
	// Staged is the version waiting beside production.
	Staged *stagedJSON `json:"staged"`
}

type attemptJSON struct {
	DeploymentID *string `json:"deployment_id"`
	Status       *string `json:"status"`
	Image        *string `json:"image"`
	CreatedAt    *string `json:"created_at"`
	UpdatedAt    *string `json:"updated_at"`
}

type stagedJSON struct {
	DeploymentID *string `json:"deployment_id"`
	Status       *string `json:"status"`
	Image        *string `json:"image"`
	CreatedAt    *string `json:"created_at"`
	NextURL      *string `json:"next_url"`
}

func newAttemptJSON(a *client.DeploymentAttempt) *attemptJSON {
	if a == nil {
		return nil
	}
	return &attemptJSON{DeploymentID: strOrNil(a.ID), Status: strOrNil(a.Status), Image: strOrNil(a.Image),
		CreatedAt: strOrNil(a.CreatedAt), UpdatedAt: strOrNil(a.UpdatedAt)}
}

func newStagedJSON(a *client.DeploymentAttempt) *stagedJSON {
	if a == nil {
		return nil
	}
	return &stagedJSON{DeploymentID: strOrNil(a.ID), Status: strOrNil(a.Status), Image: strOrNil(a.Image),
		CreatedAt: strOrNil(a.CreatedAt), NextURL: strOrNil(a.NextURL)}
}

// appsJSON is the result of `deployments list`: one object per app, [] for none.
func appsJSON(apps []client.AppSummary) []appRowJSON {
	out := make([]appRowJSON, 0, len(apps))
	for _, a := range apps {
		out = append(out, appRowJSON{
			deploymentRowJSON: newDeploymentRow(a.Deployment),
			IsServing:         a.IsServing,
			AttemptCount:      a.AttemptCount,
			LatestAttempt:     newAttemptJSON(a.LatestAttempt),
			Staged:            newStagedJSON(a.Staged),
		})
	}
	return out
}

// historyJSON is the result of `deployments list --history`: one object per attempt.
func historyJSON(ds []client.Deployment) []deploymentRowJSON {
	out := make([]deploymentRowJSON, 0, len(ds))
	for _, d := range ds {
		out = append(out, newDeploymentRow(d))
	}
	return out
}

// getAttemptJSON is the newer attempt of `deployments get`.
type getAttemptJSON struct {
	DeploymentID *string `json:"deployment_id"`
	Status       *string `json:"status"`
	Image        *string `json:"image"`
	CreatedAt    *string `json:"created_at"`
	// Readiness is the platform's word, null when it could not be read.
	Readiness *string `json:"readiness"`
}

// getResult is the JSON result of `deployments get`: the deployment that serves
// the app or, when none does, its latest attempt.
type getResult struct {
	AppName string `json:"app_name"`
	Project string `json:"project"`
	// Serving is true when the described deployment serves, false when nothing
	// does (the latest attempt is described), null when the API does not say.
	Serving            *bool   `json:"serving"`
	DeploymentID       *string `json:"deployment_id"`
	LiveRevisionID     *string `json:"live_revision_id"`
	LiveRevisionReason *string `json:"live_revision_reason"`
	Status             *string `json:"status"`
	// The readiness of the deployment, as the platform reported it by ID. All null
	// when that could not be read; ReadinessError says why and Healthy is the
	// app-name health flag, if that could be read.
	VM             *string `json:"vm"`
	Readiness      *string `json:"readiness"`
	Ready          *bool   `json:"ready"`
	Terminal       *bool   `json:"terminal"`
	Reason         *string `json:"reason"`
	Check          *string `json:"check"`
	Failure        *string `json:"failure"`
	ReadinessError *string `json:"readiness_error"`
	Healthy        *bool   `json:"healthy"`

	URL             *string           `json:"url"`
	Hostname        *string           `json:"hostname"`
	ServiceScope    string            `json:"service_scope"`
	Image           *string           `json:"image"`
	CPU             int32             `json:"cpu"`
	MemoryMB        int32             `json:"memory_mb"`
	Port            int32             `json:"port"`
	Replicas        int32             `json:"replicas"`
	MinReplicas     int32             `json:"min_replicas"`
	MaxReplicas     int32             `json:"max_replicas"`
	HealthPath      *string           `json:"health_path"`
	HealthCheckType *string           `json:"health_check_type"`
	Labels          map[string]string `json:"labels"`
	CreatedAt       *string           `json:"created_at"`
	LogsCommand     string            `json:"logs_command"`
	// LatestAttempt is a newer attempt that did not take over, next to a serving
	// deployment.
	LatestAttempt *getAttemptJSON `json:"latest_attempt"`
	Staged        *stagedJSON     `json:"staged"`
}

func newGetResult(v deploymentDetailView, project string) getResult {
	s := v.subject
	r := getResult{
		AppName: s.AppName, Project: project,
		DeploymentID: strOrNil(s.ID), Status: strOrNil(s.Status),
		URL: urlOf(s.Hostname), Hostname: strOrNil(s.Hostname), ServiceScope: scopeOf(s), Image: strOrNil(s.Image),
		CPU: s.CPU, MemoryMB: s.MemoryMB, Port: s.Port,
		Replicas: s.Replicas, MinReplicas: s.MinReplicas, MaxReplicas: s.MaxReplicas,
		HealthPath: strOrNil(s.HealthPath), HealthCheckType: strOrNil(s.HealthCheckType),
		Labels: map[string]string{}, CreatedAt: strOrNil(s.CreatedAt),
		LogsCommand: fmt.Sprintf("heroctl logs %s --project %s", s.AppName, project),
		Staged:      newStagedJSON(v.detail.Staged),
	}
	for k, val := range s.Labels {
		r.Labels[k] = val
	}
	if v.detail.Serving.Present {
		serving := v.detail.Serving.Deployment != nil
		r.Serving = &serving
	}
	if sd := v.detail.Serving.Deployment; sd != nil && v.label == "serving" {
		r.LiveRevisionID = sd.LiveRevisionID
		r.LiveRevisionReason = strOrNil(sd.LiveRevisionReason)
	}
	if st := v.readiness.ByID; st != nil {
		r.VM, r.Readiness = strOrNil(st.VM), strOrNil(st.Readiness)
		r.Ready, r.Terminal = &st.Ready, &st.Terminal
		r.Reason, r.Check, r.Failure = strOrNil(st.Reason), strOrNil(st.Check), strOrNil(st.Failure)
	} else {
		if v.readiness.Err != nil {
			r.ReadinessError = strOrNil(v.readiness.Err.Error())
		}
		if f := v.readiness.Flag; f != nil {
			r.Healthy = &f.Healthy
		}
	}
	if a := v.detail.LatestAttempt; a != nil && v.label == "serving" {
		att := &getAttemptJSON{DeploymentID: strOrNil(a.ID), Status: strOrNil(a.Status), Image: strOrNil(a.Image), CreatedAt: strOrNil(a.CreatedAt)}
		if st := v.attemptReadiness; st != nil {
			att.Readiness = strOrNil(st.Readiness)
		}
		r.LatestAttempt = att
	}
	return r
}

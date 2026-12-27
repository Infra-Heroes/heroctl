package client

// Project represents a hero-api project.
// ID is the UUID string — the canonical project identifier.
// VNI is the VXLAN network identifier (separate from project identity).
type Project struct {
	ID        string `json:"id"`
	OrgID     string `json:"org_id"`
	Name      string `json:"name"`
	VNI       int    `json:"vni"`
	CreatedAt string `json:"created_at"`
}

// Deployment represents a deployment returned from list/get endpoints.
// ID is the UUID — the canonical deployment identifier (not shown to users).
// Users interact with deployments by AppName within a project.
type Deployment struct {
	ID           string            `json:"id"`
	ProjectID    string            `json:"project_id"`
	AppName      string            `json:"app_name"`
	Kind         string            `json:"kind,omitempty"` // "sandbox" or "app"
	Image        string            `json:"image"`
	Status       string            `json:"status"`
	CPU          int32             `json:"cpu"`
	MemoryMB     int32             `json:"memory_mb"`
	Port         int32             `json:"port"`
	Hostname     string            `json:"hostname"`
	ServiceScope string            `json:"service_scope"`
	Labels       map[string]string `json:"labels,omitempty"`
	CreatedAt    string            `json:"created_at"`
	MinReplicas  int32             `json:"min_replicas"`
	MaxReplicas  int32             `json:"max_replicas"`
	// ExecEnabled says whether console and exec are allowed in the app.
	ExecEnabled bool  `json:"exec_enabled"`
	Replicas    int32 `json:"replicas"`
	// Env is the environment as it was set: a "secret:KEY" stays a reference. A
	// deployment that predates stored references comes back with "***" for every
	// value, which is a mask and not something to write back.
	Env map[string]string `json:"env,omitempty"`
	// HealthPath and HealthCheckType are the configured health check. get
	// returns them; the list does not.
	HealthPath      string `json:"health_path,omitempty"`
	HealthCheckType string `json:"health_check_type,omitempty"`
}

// DeploymentCreated is the response from POST /api/v1/projects/{id}/deployments.
type DeploymentCreated struct {
	ID         string `json:"id"`
	ProjectID  string `json:"project_id"`
	AppName    string `json:"app_name"`
	Image      string `json:"image"`
	Status     string `json:"status"`
	NomadJobID string `json:"nomad_job_id"`
	CPU        int64  `json:"cpu"`
	MemoryMB   int64  `json:"memory_mb"`
	Port       int64  `json:"port"`
	Hostname   string `json:"hostname"`
	// NextURL is set for a staged deploy: where the waiting version answers.
	NextURL     string            `json:"next_url,omitempty"`
	Labels      map[string]string `json:"labels,omitempty"`
	MinReplicas int64             `json:"min_replicas"`
	MaxReplicas int64             `json:"max_replicas"`
	Replicas    int64             `json:"replicas"`
}

// VolumeAttachment describes a volume to attach to a deployment.
type VolumeAttachment struct {
	VolumeID  string `json:"volume_id"`
	MountPath string `json:"mount_path"`
}

// CreateDeploymentRequest is the body for POST /api/v1/projects/{id}/deployments.
type CreateDeploymentRequest struct {
	AppName         string             `json:"app_name"`
	Image           string             `json:"image"`
	CPU             int                `json:"cpu"`
	MemoryMB        int                `json:"memory_mb"`
	Port            int                `json:"port"`
	Env             map[string]string  `json:"env"`
	Labels          map[string]string  `json:"labels,omitempty"`
	HealthPath      string             `json:"health_path"`
	ScaleToZero     bool               `json:"scale_to_zero"`
	ServiceScope    string             `json:"service_scope,omitempty"`
	HealthCheckType string             `json:"health_check_type,omitempty"`
	HealthCheckPort int                `json:"health_check_port,omitempty"`
	Volumes         []VolumeAttachment `json:"volumes,omitempty"`
	MinReplicas     int                `json:"min_replicas"`
	MaxReplicas     int                `json:"max_replicas"`
	// VerifyDomains asks hero-api to check the TXT records of the custom domains
	// first. Omitted when false, so the request is the one older servers expect.
	VerifyDomains bool `json:"verify_domains,omitempty"`
	// Staged starts the new version beside production on <app>--next.<domain>
	// instead of replacing it. Omitted when false.
	Staged bool `json:"staged,omitempty"`
}

// DeploymentStatus is the response from GET /api/v1/projects/{id}/deployments/{id}/status.
type DeploymentStatus struct {
	NomadStatus string `json:"nomad_status"`
	Healthy     bool   `json:"healthy"`
	// ServingDeploymentID is the deployment the platform really serves. After
	// a rollout Nomad gave up on, it is the previous one, while Healthy is
	// true (the previous version is healthy). Empty from an older hero-api.
	ServingDeploymentID string `json:"serving_deployment_id"`
	RolloutSettled      bool   `json:"rollout_settled"`
}

// RolloutOutcome says what a status means for the deployment with id that was
// just submitted: "ready" once it serves and is healthy, "reverted" once the
// platform settled on another version, "" while it is still undecided.
func (s DeploymentStatus) RolloutOutcome(id string) string {
	serving := s.ServingDeploymentID
	if serving != "" && id != "" && serving != id {
		if s.RolloutSettled {
			return "reverted"
		}
		return ""
	}
	if s.NomadStatus == "running" && s.Healthy {
		return "ready"
	}
	return ""
}

// DeploymentReadiness is the response from
// GET /api/v1/projects/{id}/deployment-status/{deploymentID}.
type DeploymentReadiness struct {
	DeploymentID string `json:"deployment_id"`
	AppName      string `json:"app_name"`
	// Status is the deployment's recorded status, as `deployments get` has always shown it.
	Status string `json:"status"`
	// Readiness is starting, ready, unhealthy, failed, superseded, stopped,
	// staged or discarded. A value this client does not know is read through
	// Terminal.
	Readiness string `json:"readiness"`
	Ready     bool   `json:"ready"`
	// Terminal: waiting longer cannot change the answer. False only while
	// starting or unhealthy.
	Terminal bool `json:"terminal"`
	// VM is running, starting, stopped, exited or none.
	VM     string `json:"vm"`
	Reason string `json:"reason"`
	// Check is the configured health check ("GET /healthz"). Failure is its latest
	// failure when the platform knows it; empty means unknown, not "none".
	Check        string `json:"check"`
	Failure      string `json:"failure"`
	SupersededBy string `json:"superseded_by"`
	Healthy      bool   `json:"healthy"`
	// ImageProblemPermanent: the image could not be fetched or started, and trying
	// again with the same one cannot help (Failure says why). The deployment is
	// not terminal then: the scheduler goes on until its own deadline.
	ImageProblemPermanent bool `json:"image_problem_permanent"`
}

// Secret represents a secret key (value is never returned by the API).
type Secret struct {
	ID        string `json:"id"`
	Key       string `json:"key"`
	CreatedAt string `json:"created_at"`
}

// RegistryCreds holds the short-lived credentials for docker login.
type RegistryCreds struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// SignupRequest is the body for POST /api/v1/signup.
type SignupRequest struct {
	Email       string `json:"email"`
	Username    string `json:"username"`
	Password    string `json:"password"`
	OrgName     string `json:"org_name"`
	ProjectName string `json:"project_name,omitempty"`
	InviteCode  string `json:"invite_code"`
}

// SignupResponse is the response from POST /api/v1/signup.
type SignupResponse struct {
	Org     Org     `json:"org"`
	Project Project `json:"project"`
	// ConfirmEmailSent: the address has to be confirmed first, the link is on its way.
	ConfirmEmailSent bool `json:"confirm_email_sent"`
	// InvitedTo is the organisation whose invitation was used and is still to be accepted.
	InvitedTo string `json:"invited_to"`
}

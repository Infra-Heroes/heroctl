// Package client provides a typed HTTP client for the hero-api.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Infra-Heroes/heroctl/internal/auth"
)

// Client is a typed HTTP client for the hero-api.
type Client struct {
	baseURL      string
	authDomain   string
	clientID     string
	httpClient   *http.Client
	streamClient *http.Client
	token        *auth.Token
	// approval is sent as X-Hero-Approval when the context names none.
	approval string
}

// New creates a Client with the given server URL, auth domain, and token.
func New(serverURL, authDomain, clientID string, tok *auth.Token) *Client {
	return &Client{
		baseURL:      serverURL,
		authDomain:   authDomain,
		clientID:     clientID,
		httpClient:   &http.Client{Timeout: 60 * time.Second},
		streamClient: &http.Client{},
		token:        tok,
	}
}

// Org represents a hero-api organisation.
type Org struct {
	ID          string `json:"ID"`
	ZitadelID   string `json:"ZitadelID"`
	Name        string `json:"Name"`
	VmCap       int32  `json:"VmCap"`
	RunningVMs  int64  `json:"RunningVMs"`
	MaxProjects int32  `json:"MaxProjects"`
	CreatedAt   string `json:"CreatedAt"`
}

// Balance is the response from GET /api/v1/orgs/{id}/balance.
//
// hero-api stores prepaid balances as micro-euro (1 EUR = 1 000 000) so
// sub-cent usage is billed with integer arithmetic, and sends both that
// integer and a float for display. MicroEUR is the authoritative one; EUR is
// only ever a fallback for a response that omits it.
type Balance struct {
	MicroEUR int64   `json:"balance_micro_eur"`
	EUR      float64 `json:"balance_eur"`
	// Newer APIs keep customer-paid balance separate from promotional credit.
	// A pointer distinguishes a genuine zero spendable balance from an older
	// API response that does not expose the credit breakdown yet.
	BillingMode         string `json:"billing_mode"`
	PromotionalMicroEUR int64  `json:"promotional_credit_micro_eur"`
	SpendableMicroEUR   *int64 `json:"spendable_credit_micro_eur"`
	// GraceUntil is present only while the org is inside the grace window that
	// follows a balance hitting zero. Empty means not in grace, so its absence
	// needs no separate check.
	GraceUntil string `json:"grace_until"`
}

// LedgerEntry is one row of the balance history.
type LedgerEntry struct {
	ID            string  `json:"id"`
	DeltaMicroEUR int64   `json:"delta_micro_eur"`
	DeltaEUR      float64 `json:"delta_eur"`
	Reason        string  `json:"reason"`
	CreatedAt     string  `json:"created_at"`
}

// Ledger is the response from GET /api/v1/balance/ledger.
type Ledger struct {
	Entries []LedgerEntry `json:"entries"`
	Total   int64         `json:"total"`
	Limit   int32         `json:"limit"`
	Offset  int32         `json:"offset"`
}

// Pricing is the response from GET /api/v1/pricing: the rates the billing
// worker actually charges by, read from the same constants, plus the bounds on
// a top-up.
//
// Only the integer micro-euro fields are taken. The endpoint also sends *_eur
// floats for display, but formatting those here would reintroduce exactly the
// rounding the integers exist to avoid.
type Pricing struct {
	VCPUHourMicroEUR   int64 `json:"vcpu_hour_micro_eur"`
	GBRAMHourMicroEUR  int64 `json:"gb_ram_hour_micro_eur"`
	GBDiskHourMicroEUR int64 `json:"gb_disk_hour_micro_eur"`
	MinTopUpMicroEUR   int64 `json:"min_topup_micro_eur"`
	MaxTopUpMicroEUR   int64 `json:"max_topup_micro_eur"`
}

// Payment is one row of the payment history.
//
// Status is what the customer needs to know rather than Mollie's own field: a
// refund or chargeback leaves Mollie on "paid", and hero-api reports
// "refunded" for those instead.
type Payment struct {
	ID       string `json:"id"`
	MollieID string `json:"mollie_id"`
	// AmountEUR is a decimal string, not a float: it is the gross amount that
	// went on an invoice, and must be reproduced exactly as invoiced.
	AmountEUR     string `json:"amount_eur"`
	Status        string `json:"status"`
	CheckoutURL   string `json:"checkout_url"`
	InvoiceNumber string `json:"invoice_number"`
	CreatedAt     string `json:"created_at"`
}

// Checkout is the response from POST /api/v1/payments/checkout.
type Checkout struct {
	PaymentID   string `json:"payment_id"`
	CheckoutURL string `json:"checkout_url"`
	AmountEUR   string `json:"amount_eur"`
}

// BillingProfile is the org's invoiceable identity. hero-api requires one
// before it will open a checkout, because every sale must be invoiced and the
// VAT treatment follows the recipient's country and business status.
type BillingProfile struct {
	RecipientType      string `json:"recipient_type"`
	Name               string `json:"name"`
	Email              string `json:"email"`
	Street             string `json:"street"`
	PostalCode         string `json:"postal_code"`
	City               string `json:"city"`
	Country            string `json:"country"`
	VATNumber          string `json:"vat_number"`
	OrganizationNumber string `json:"organization_number"`
	// Derived by hero-api from the fields above; read-only.
	VATRate          string `json:"vat_rate,omitempty"`
	VATReverseCharge bool   `json:"vat_reverse_charge,omitempty"`
}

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
	Replicas     int32             `json:"replicas"`
	// Env is the environment as it was set: a "secret:KEY" stays a reference. A
	// deployment that predates stored references comes back with "***" for every
	// value, which is a mask and not something to write back.
	Env map[string]string `json:"env,omitempty"`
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
}

// Signup creates a new account without requiring authentication.
func (c *Client) Signup(ctx context.Context, req SignupRequest) (*SignupResponse, error) {
	var out SignupResponse
	return &out, c.doOpen(ctx, http.MethodPost, "/api/v1/signup", req, &out)
}

// GetOrg fetches the authenticated user's org.
func (c *Client) GetOrg(ctx context.Context) (*Org, error) {
	var out Org
	return &out, c.do(ctx, http.MethodGet, "/api/v1/orgs/me", nil, &out)
}

// CreateOrg creates (or returns the existing) org for the authenticated user.
func (c *Client) CreateOrg(ctx context.Context, name string) (*Org, error) {
	var out Org
	return &out, c.do(ctx, http.MethodPost, "/api/v1/orgs", map[string]string{"name": name}, &out)
}

// GetBalance returns the current prepaid balance for the given internal org ID.
func (c *Client) GetBalance(ctx context.Context, orgID string) (*Balance, error) {
	var out Balance
	return &out, c.do(ctx, http.MethodGet, "/api/v1/orgs/"+orgID+"/balance", nil, &out)
}

// GetLedger returns the org's balance history, newest first.
func (c *Client) GetLedger(ctx context.Context, limit, offset int) (*Ledger, error) {
	q := url.Values{}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if offset > 0 {
		q.Set("offset", strconv.Itoa(offset))
	}
	path := "/api/v1/balance/ledger"
	if encoded := q.Encode(); encoded != "" {
		path += "?" + encoded
	}
	var out Ledger
	return &out, c.do(ctx, http.MethodGet, path, nil, &out)
}

// GetPricing returns the published rates and top-up bounds. hero-api owns
// every one of these numbers; nothing here may invent or cache a price.
func (c *Client) GetPricing(ctx context.Context) (*Pricing, error) {
	var out Pricing
	return &out, c.do(ctx, http.MethodGet, "/api/v1/pricing", nil, &out)
}

// ListPayments returns the org's payment history.
func (c *Client) ListPayments(ctx context.Context) ([]Payment, error) {
	var out struct {
		Payments []Payment `json:"payments"`
	}
	return out.Payments, c.do(ctx, http.MethodGet, "/api/v1/payments", nil, &out)
}

// CreateCheckout opens a Mollie checkout for a top-up of amountEUR and returns
// where to send the browser.
//
// amountEUR is a decimal string rather than a number because that is what
// hero-api and Mollie both want, and because a float64 cannot hold "25.00"
// exactly — the one place a cent may not be lost is the amount being charged.
func (c *Client) CreateCheckout(ctx context.Context, amountEUR string) (*Checkout, error) {
	var out Checkout
	body := map[string]string{"amount_eur": amountEUR}
	return &out, c.do(ctx, http.MethodPost, "/api/v1/payments/checkout", body, &out)
}

// GetBillingProfile returns the org's billing identity.
func (c *Client) GetBillingProfile(ctx context.Context) (*BillingProfile, error) {
	var out BillingProfile
	return &out, c.do(ctx, http.MethodGet, "/api/v1/billing/profile", nil, &out)
}

// PutBillingProfile creates or replaces the org's billing identity.
func (c *Client) PutBillingProfile(ctx context.Context, p BillingProfile) (*BillingProfile, error) {
	var out BillingProfile
	return &out, c.do(ctx, http.MethodPut, "/api/v1/billing/profile", p, &out)
}

// OrgLimits is the response from PATCH /api/v1/orgs/{id}/limits.
type OrgLimits struct {
	ID          string `json:"ID"`
	Name        string `json:"Name"`
	MaxProjects int32  `json:"MaxProjects"`
	VmCap       int32  `json:"VmCap"`
	MaxCpu      int32  `json:"MaxCpu"`
	MaxMemoryMb int32  `json:"MaxMemoryMb"`
}

// UpdateOrgLimits updates org limits (platform admins only). Nil fields are
// left unchanged.
func (c *Client) UpdateOrgLimits(ctx context.Context, orgID string, maxProjects, vmCap, maxCPU, maxMemoryMB *int32) (*OrgLimits, error) {
	body := map[string]any{}
	if maxProjects != nil {
		body["max_projects"] = *maxProjects
	}
	if vmCap != nil {
		body["vm_cap"] = *vmCap
	}
	if maxCPU != nil {
		body["max_cpu"] = *maxCPU
	}
	if maxMemoryMB != nil {
		body["max_memory_mb"] = *maxMemoryMB
	}
	var out OrgLimits
	return &out, c.do(ctx, http.MethodPatch, "/api/v1/orgs/"+orgID+"/limits", body, &out)
}

// ListProjects returns all projects for the authenticated org.
func (c *Client) ListProjects(ctx context.Context) ([]Project, error) {
	var out []Project
	if err := c.do(ctx, http.MethodGet, "/api/v1/projects", nil, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []Project{}
	}
	return out, nil
}

// CreateProject creates a new project.
func (c *Client) CreateProject(ctx context.Context, name string) (*Project, error) {
	var out Project
	return &out, c.do(ctx, http.MethodPost, "/api/v1/projects", map[string]string{"name": name}, &out)
}

// DeleteProject deletes a project by its UUID.
func (c *Client) DeleteProject(ctx context.Context, projectID string) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/projects/"+projectID, nil, nil)
}

// ListDeployments returns all deployments for a project.
func (c *Client) ListDeployments(ctx context.Context, projectID string) ([]Deployment, error) {
	var out []Deployment
	if err := c.do(ctx, http.MethodGet, "/api/v1/projects/"+projectID+"/deployments", nil, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []Deployment{}
	}
	return out, nil
}

// GetDeployment fetches the most recent deployment for the named app within a project.
func (c *Client) GetDeployment(ctx context.Context, projectID, appName string) (*Deployment, error) {
	var out Deployment
	return &out, c.do(ctx, http.MethodGet,
		"/api/v1/projects/"+projectID+"/deployments/"+appName,
		nil, &out)
}

// GetDeploymentStatus returns the live status for the active deployment of an app.
func (c *Client) GetDeploymentStatus(ctx context.Context, projectID, appName string) (*DeploymentStatus, error) {
	var out DeploymentStatus
	if err := c.do(ctx, http.MethodGet,
		"/api/v1/projects/"+projectID+"/deployments/"+appName+"/status",
		nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CreateDeployment submits a new deployment.
func (c *Client) CreateDeployment(ctx context.Context, projectID string, req CreateDeploymentRequest) (*DeploymentCreated, error) {
	var out DeploymentCreated
	return &out, c.do(ctx, http.MethodPost,
		"/api/v1/projects/"+projectID+"/deployments",
		req, &out)
}

// CreateSandboxRequest is the body for creating a sandbox. Unset sizes are omitted so
// the server applies its defaults.
type CreateSandboxRequest struct {
	AppName  string            `json:"app_name"`
	CPU      int               `json:"cpu,omitempty"`
	MemoryMB int               `json:"memory_mb,omitempty"`
	DiskGB   int               `json:"disk_gb,omitempty"`
	Env      map[string]string `json:"env,omitempty"`
}

// CreateSandbox creates a deployment of kind sandbox.
func (c *Client) CreateSandbox(ctx context.Context, projectID string, req CreateSandboxRequest) (*DeploymentCreated, error) {
	var out DeploymentCreated
	return &out, c.do(ctx, http.MethodPost,
		"/api/v1/projects/"+projectID+"/deployments",
		struct {
			Kind string `json:"kind"`
			CreateSandboxRequest
		}{"sandbox", req}, &out)
}

// ResetDeployment re-creates a stopped sandbox's root disk from the current base image.
func (c *Client) ResetDeployment(ctx context.Context, projectID, appName string) error {
	return c.do(ctx, http.MethodPost,
		"/api/v1/projects/"+projectID+"/deployments/"+appName+"/reset",
		nil, nil)
}

// StopDeployment stops the active deployment for the named app within a project.
func (c *Client) StopDeployment(ctx context.Context, projectID, appName string) error {
	return c.do(ctx, http.MethodPost,
		"/api/v1/projects/"+projectID+"/deployments/"+appName+"/stop",
		nil, nil)
}

// DeleteDeployment hard-purges a deployment (stops if running, then deletes the DB row).
func (c *Client) DeleteDeployment(ctx context.Context, projectID, appName string) error {
	return c.do(ctx, http.MethodDelete,
		"/api/v1/projects/"+projectID+"/deployments/"+appName,
		nil, nil)
}

// StartDeployment brings a stopped or failed deployment back online.
func (c *Client) StartDeployment(ctx context.Context, projectID, appName string) (*DeploymentCreated, error) {
	var out DeploymentCreated
	return &out, c.do(ctx, http.MethodPost,
		"/api/v1/projects/"+projectID+"/deployments/"+appName+"/start",
		nil, &out)
}

// StagedDeployment is a version waiting beside production.
type StagedDeployment struct {
	ID        string `json:"id"`
	Image     string `json:"image"`
	LiveImage string `json:"live_image"`
	NextURL   string `json:"next_url"`
	Since     string `json:"since"`
}

// GetStagedDeployment returns the version waiting beside production.
func (c *Client) GetStagedDeployment(ctx context.Context, projectID, appName string) (*StagedDeployment, error) {
	var out StagedDeployment
	return &out, c.do(ctx, http.MethodGet,
		"/api/v1/projects/"+projectID+"/deployments/"+appName+"/staged", nil, &out)
}

// DecideStagedDeployment promotes ("promote") or discards ("discard") it.
func (c *Client) DecideStagedDeployment(ctx context.Context, projectID, appName, decision string) error {
	return c.do(ctx, http.MethodPost,
		"/api/v1/projects/"+projectID+"/deployments/"+appName+"/"+decision, nil, nil)
}

// RestartDeployment stops a running deployment and immediately re-submits it.
func (c *Client) RestartDeployment(ctx context.Context, projectID, appName string) (*DeploymentCreated, error) {
	var out DeploymentCreated
	return &out, c.do(ctx, http.MethodPost,
		"/api/v1/projects/"+projectID+"/deployments/"+appName+"/restart",
		nil, &out)
}

// UpdateDeploymentResources updates CPU and memory resource allocations for the named app's deployment.
func (c *Client) UpdateDeploymentResources(ctx context.Context, projectID, appName string, cpu, memoryMB int) (*DeploymentCreated, error) {
	var out DeploymentCreated
	req := map[string]int{
		"cpu":       cpu,
		"memory_mb": memoryMB,
	}
	return &out, c.do(ctx, http.MethodPost,
		"/api/v1/projects/"+projectID+"/deployments/"+appName+"/resources",
		req, &out)
}

// SetSecret creates or updates a secret for a project.
func (c *Client) SetSecret(ctx context.Context, projectID, key, value string) error {
	return c.do(ctx, http.MethodPost, "/api/v1/projects/"+projectID+"/secrets",
		map[string]string{"key": key, "value": value}, nil)
}

// ListSecrets returns all secret keys for a project (values are never returned).
func (c *Client) ListSecrets(ctx context.Context, projectID string) ([]Secret, error) {
	var out []Secret
	if err := c.do(ctx, http.MethodGet, "/api/v1/projects/"+projectID+"/secrets", nil, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []Secret{}
	}
	return out, nil
}

// DeleteSecret removes a secret by key from a project.
func (c *Client) DeleteSecret(ctx context.Context, projectID, key string) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/projects/"+projectID+"/secrets/"+key, nil, nil)
}

// RegistryCredentials obtains short-lived docker registry credentials.
func (c *Client) RegistryCredentials(ctx context.Context) (*RegistryCreds, error) {
	var out RegistryCreds
	return &out, c.do(ctx, http.MethodPost, "/api/v1/registry/credentials", nil, &out)
}

// PAT represents a personal access token metadata.
type PAT struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	Scope      string  `json:"scope"`
	CreatedAt  string  `json:"created_at"`
	LastUsedAt string  `json:"last_used_at,omitempty"`
	ExpiresAt  *string `json:"expires_at"`
	Expired    bool    `json:"expired"`
	ProjectID  *string `json:"project_id"`
	Agent      *string `json:"agent"`
}

// PATCreated represents a newly created PAT, containing the raw token.
type PATCreated struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Scope     string  `json:"scope"`
	Token     string  `json:"token"`
	CreatedAt string  `json:"created_at"`
	ExpiresAt *string `json:"expires_at"`
	ProjectID *string `json:"project_id"`
	Agent     *string `json:"agent"`
}

// PATOptions narrows a new token: an end date in days (0: none) and a
// project it is held to (empty: the whole organisation).
type PATOptions struct {
	ExpiresInDays int
	ProjectID     string
	// Agent makes it an agent token: short-lived, never scope all, named in
	// the audit log and revocable with RevokeAgentTokens.
	Agent string
}

// CreatePAT creates a new Personal Access Token.
func (c *Client) CreatePAT(ctx context.Context, name, scope string, opts ...PATOptions) (*PATCreated, error) {
	body := map[string]any{"name": name, "scope": scope}
	if len(opts) > 0 {
		if opts[0].ExpiresInDays > 0 {
			body["expires_in_days"] = opts[0].ExpiresInDays
		}
		if opts[0].ProjectID != "" {
			body["project_id"] = opts[0].ProjectID
		}
		if opts[0].Agent != "" {
			body["agent"] = opts[0].Agent
		}
	}
	var out PATCreated
	return &out, c.do(ctx, http.MethodPost, "/api/v1/tokens", body, &out)
}

// RevokeAgentTokens deletes every token the caller handed to one agent and
// returns how many there were.
func (c *Client) RevokeAgentTokens(ctx context.Context, agent string) (int, error) {
	var out struct {
		Revoked int `json:"revoked"`
	}
	err := c.do(ctx, http.MethodDelete, "/api/v1/tokens/agents/"+url.PathEscape(agent), nil, &out)
	return out.Revoked, err
}

// TransferOwnership hands the organisation to another member; the caller,
// its owner, stays on as an admin.
func (c *Client) TransferOwnership(ctx context.Context, principalID string) error {
	return c.do(ctx, http.MethodPost, "/api/v1/orgs/me/owner",
		map[string]string{"principal_id": principalID}, nil)
}

// ── Teams ─────────────────────────────────────────────────────────────────────

// TeamMember is someone in a team.
type TeamMember struct {
	PrincipalID string `json:"principal_id"`
	Email       string `json:"email"`
}

// TeamProject is a project a team may reach, and how.
type TeamProject struct {
	ProjectID   string `json:"project_id"`
	ProjectName string `json:"project_name"`
	Role        string `json:"role"`
}

// Team is a group of members sharing project access.
type Team struct {
	ID       string        `json:"id"`
	Name     string        `json:"name"`
	Members  []TeamMember  `json:"members"`
	Projects []TeamProject `json:"projects"`
}

// ListTeams returns every team of the organisation.
func (c *Client) ListTeams(ctx context.Context) ([]Team, error) {
	var out struct {
		Teams []Team `json:"teams"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/v1/teams", nil, &out); err != nil {
		return nil, err
	}
	return out.Teams, nil
}

// CreateTeam makes a team.
func (c *Client) CreateTeam(ctx context.Context, name string) (*Team, error) {
	var out Team
	return &out, c.do(ctx, http.MethodPost, "/api/v1/teams", map[string]string{"name": name}, &out)
}

// DeleteTeam deletes a team and the project access it gave.
func (c *Client) DeleteTeam(ctx context.Context, teamID string) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/teams/"+url.PathEscape(teamID), nil, nil)
}

// SetTeamMember puts someone into a team (in) or takes them out.
func (c *Client) SetTeamMember(ctx context.Context, teamID, principalID string, in bool) error {
	method := http.MethodPut
	if !in {
		method = http.MethodDelete
	}
	return c.do(ctx, method, "/api/v1/teams/"+url.PathEscape(teamID)+"/members/"+url.PathEscape(principalID), nil, nil)
}

// SetTeamProject gives a team a role on a project, or (role "") takes it away.
func (c *Client) SetTeamProject(ctx context.Context, teamID, projectID, role string) error {
	path := "/api/v1/projects/" + url.PathEscape(projectID) + "/teams/" + url.PathEscape(teamID)
	if role == "" {
		return c.do(ctx, http.MethodDelete, path, nil, nil)
	}
	return c.do(ctx, http.MethodPut, path, map[string]string{"role": role}, nil)
}

// ListPATs returns all Personal Access Tokens for the user.
func (c *Client) ListPATs(ctx context.Context) ([]PAT, error) {
	var out []PAT
	if err := c.do(ctx, http.MethodGet, "/api/v1/tokens", nil, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []PAT{}
	}
	return out, nil
}

// DeletePAT deletes/revokes a Personal Access Token by ID.
func (c *Client) DeletePAT(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/tokens/"+id, nil, nil)
}

// ── Volumes ───────────────────────────────────────────────────────────────────

// Volume represents a Ceph RBD volume owned by a project.
type Volume struct {
	ID                   string  `json:"id"`
	Name                 string  `json:"name"`
	SizeGB               int     `json:"size_gb"`
	Status               string  `json:"status"`
	AttachedDeploymentID *string `json:"attached_deployment_id"`
	MountPath            *string `json:"mount_path"`
	CreatedAt            string  `json:"created_at"`
}

// CreateVolumeRequest is the body for POST /api/v1/projects/{id}/volumes.
type CreateVolumeRequest struct {
	Name   string `json:"name"`
	SizeGB int    `json:"size_gb"`
}

// CreateVolume creates a new volume in the given project.
func (c *Client) CreateVolume(ctx context.Context, projectID string, req CreateVolumeRequest) (*Volume, error) {
	var out Volume
	return &out, c.do(ctx, http.MethodPost, "/api/v1/projects/"+projectID+"/volumes", req, &out)
}

// ListVolumes returns all volumes for a project.
func (c *Client) ListVolumes(ctx context.Context, projectID string) ([]Volume, error) {
	var out []Volume
	if err := c.do(ctx, http.MethodGet, "/api/v1/projects/"+projectID+"/volumes", nil, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []Volume{}
	}
	return out, nil
}

// DeleteVolume permanently deletes a volume by its UUID.
func (c *Client) DeleteVolume(ctx context.Context, projectID, volumeID string) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/projects/"+projectID+"/volumes/"+volumeID, nil, nil)
}

// ── Volume snapshots ──────────────────────────────────────────────────────────

// Snapshot is one recovery point of a volume.
type Snapshot struct {
	Name      string `json:"name"`
	SizeBytes int64  `json:"size_bytes"`
}

// SnapshotPolicy is a volume's automatic-snapshot schedule. LastRunAt,
// LastStatus and LastError describe the most recent automatic run.
type SnapshotPolicy struct {
	Configured bool    `json:"configured"`
	Enabled    bool    `json:"enabled"`
	HourUTC    int     `json:"hour_utc"`
	Keep       int     `json:"keep"`
	LastRunAt  *string `json:"last_run_at,omitempty"`
	LastStatus *string `json:"last_status,omitempty"`
	LastError  *string `json:"last_error,omitempty"`
}

// SnapshotPolicyRequest is the body for PUT .../snapshot-policy. Nil fields are
// left to hero-api's defaults.
type SnapshotPolicyRequest struct {
	Enabled *bool `json:"enabled,omitempty"`
	HourUTC *int  `json:"hour_utc,omitempty"`
	Keep    *int  `json:"keep,omitempty"`
}

func snapshotsPath(projectID, volumeID string) string {
	return "/api/v1/projects/" + projectID + "/volumes/" + volumeID + "/snapshots"
}

// ListSnapshots returns a volume's recovery points.
func (c *Client) ListSnapshots(ctx context.Context, projectID, volumeID string) ([]Snapshot, error) {
	var out struct {
		Snapshots []Snapshot `json:"snapshots"`
	}
	if err := c.do(ctx, http.MethodGet, snapshotsPath(projectID, volumeID), nil, &out); err != nil {
		return nil, err
	}
	if out.Snapshots == nil {
		out.Snapshots = []Snapshot{}
	}
	return out.Snapshots, nil
}

// CreateSnapshot takes a recovery point and returns the name it was given.
// An empty name lets hero-api choose a sortable one.
func (c *Client) CreateSnapshot(ctx context.Context, projectID, volumeID, name string) (string, error) {
	body := map[string]string{}
	if name != "" {
		body["name"] = name
	}
	var out struct {
		Name string `json:"name"`
	}
	if err := c.do(ctx, http.MethodPost, snapshotsPath(projectID, volumeID), body, &out); err != nil {
		return "", err
	}
	return out.Name, nil
}

// DeleteSnapshot removes a recovery point.
func (c *Client) DeleteSnapshot(ctx context.Context, projectID, volumeID, name string) error {
	return c.do(ctx, http.MethodDelete, snapshotsPath(projectID, volumeID)+"/"+name, nil, nil)
}

// RestoreSnapshot rolls a volume back to a recovery point. hero-api refuses it
// while the volume is attached to a deployment.
func (c *Client) RestoreSnapshot(ctx context.Context, projectID, volumeID, name string) error {
	return c.do(ctx, http.MethodPost, snapshotsPath(projectID, volumeID)+"/"+name+"/restore", nil, nil)
}

// GetSnapshotPolicy reads the automatic-snapshot schedule (defaults when unset).
func (c *Client) GetSnapshotPolicy(ctx context.Context, projectID, volumeID string) (*SnapshotPolicy, error) {
	var out SnapshotPolicy
	path := "/api/v1/projects/" + projectID + "/volumes/" + volumeID + "/snapshot-policy"
	return &out, c.do(ctx, http.MethodGet, path, nil, &out)
}

// PutSnapshotPolicy creates or changes the automatic-snapshot schedule.
func (c *Client) PutSnapshotPolicy(ctx context.Context, projectID, volumeID string, req SnapshotPolicyRequest) (*SnapshotPolicy, error) {
	var out SnapshotPolicy
	path := "/api/v1/projects/" + projectID + "/volumes/" + volumeID + "/snapshot-policy"
	return &out, c.do(ctx, http.MethodPut, path, req, &out)
}

// ── Members ───────────────────────────────────────────────────────────────────

// OrgMember is a member of an org as returned by the API.
type OrgMember struct {
	ID            string `json:"id"`
	PrincipalID   string `json:"principal_id"`
	PrincipalType string `json:"principal_type"`
	Email         string `json:"email"`
	Role          string `json:"role"`
	CreatedAt     string `json:"created_at"`
}

// ProjectMember is a project-level member as returned by the API.
type ProjectMember struct {
	ID            string `json:"id"`
	PrincipalID   string `json:"principal_id"`
	PrincipalType string `json:"principal_type"`
	Role          string `json:"role"`
	CreatedAt     string `json:"created_at"`
}

// Invitation is a pending org membership invitation.
type Invitation struct {
	ID        string `json:"id"`
	Email     string `json:"email"`
	OrgRole   string `json:"org_role"`
	InvitedBy string `json:"invited_by"`
	ExpiresAt string `json:"expires_at"`
	CreatedAt string `json:"created_at"`
}

// ProjectRoleEntry is one element of project_roles in an invitation request.
type ProjectRoleEntry struct {
	ProjectID string `json:"project_id"`
	Role      string `json:"role"`
}

// CreateInvitationRequest is the body for POST /api/v1/invitations.
type CreateInvitationRequest struct {
	Email        string             `json:"email"`
	OrgRole      string             `json:"org_role"`
	ProjectRoles []ProjectRoleEntry `json:"project_roles"`
}

// InvitationCreated is the response from POST /api/v1/invitations.
type InvitationCreated struct {
	ID        string `json:"id"`
	Token     string `json:"token"`
	Email     string `json:"email"`
	OrgRole   string `json:"org_role"`
	ExpiresAt string `json:"expires_at"`
	// EmailSent is true when hero-api mailed the invitation to the invited address. An older
	// hero-api does not say, which reads as false: the token is then passed on by hand.
	EmailSent bool `json:"email_sent"`
}

// ListOrgMembers returns all members of the authenticated org.
func (c *Client) ListOrgMembers(ctx context.Context) ([]OrgMember, error) {
	var out []OrgMember
	if err := c.do(ctx, http.MethodGet, "/api/v1/members", nil, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []OrgMember{}
	}
	return out, nil
}

// UpdateMemberRole changes an org member's role.
func (c *Client) UpdateMemberRole(ctx context.Context, principalID, role string) error {
	return c.do(ctx, http.MethodPost, "/api/v1/members/"+principalID+"/role",
		map[string]string{"role": role}, nil)
}

// RemoveOrgMember removes a member from the org.
func (c *Client) RemoveOrgMember(ctx context.Context, principalID string) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/members/"+principalID, nil, nil)
}

// ListProjectMembers returns all explicit project members.
func (c *Client) ListProjectMembers(ctx context.Context, projectID string) ([]ProjectMember, error) {
	var out []ProjectMember
	if err := c.do(ctx, http.MethodGet, "/api/v1/projects/"+projectID+"/members", nil, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []ProjectMember{}
	}
	return out, nil
}

// UpsertProjectMember adds or updates a project-level member.
func (c *Client) UpsertProjectMember(ctx context.Context, projectID, principalID, role string) error {
	return c.do(ctx, http.MethodPut, "/api/v1/projects/"+projectID+"/members/"+principalID,
		map[string]string{"role": role}, nil)
}

// RemoveProjectMember removes a project-level member.
func (c *Client) RemoveProjectMember(ctx context.Context, projectID, principalID string) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/projects/"+projectID+"/members/"+principalID, nil, nil)
}

// CreateInvitation creates a new org membership invitation.
func (c *Client) CreateInvitation(ctx context.Context, req CreateInvitationRequest) (*InvitationCreated, error) {
	var out InvitationCreated
	return &out, c.do(ctx, http.MethodPost, "/api/v1/invitations", req, &out)
}

// ListInvitations returns pending invitations for the org.
func (c *Client) ListInvitations(ctx context.Context) ([]Invitation, error) {
	var out []Invitation
	if err := c.do(ctx, http.MethodGet, "/api/v1/invitations", nil, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []Invitation{}
	}
	return out, nil
}

// RevokeInvitation revokes a pending invitation.
func (c *Client) RevokeInvitation(ctx context.Context, invitationID string) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/invitations/"+invitationID, nil, nil)
}

// AcceptInvitation accepts an invitation using a token. Requires authentication.
func (c *Client) AcceptInvitation(ctx context.Context, token string) error {
	return c.do(ctx, http.MethodPost, "/api/v1/invitations/"+token+"/accept", nil, nil)
}

// ExecSessionRequest is the body for POST .../deployments/{app}/exec-sessions.
type ExecSessionRequest struct {
	PublicKey string `json:"public_key"`
	Replica   string `json:"replica,omitempty"`
}

// ExecSession carries everything needed to open one exec connection. Certificate and
// Ticket are credentials: never print or log them.
type ExecSession struct {
	GatewayURL  string `json:"gateway_url"`
	Ticket      string `json:"ticket"`
	Certificate string `json:"certificate"`
	HostKey     string `json:"host_key"`
	User        string `json:"user"`
	ExpiresAt   string `json:"expires_at"`
}

// ReplicaChoiceError is the 409 answer to an exec request when several replicas run and
// none was chosen.
type ReplicaChoiceError struct {
	Message  string
	Replicas []string
}

func (e *ReplicaChoiceError) Error() string {
	return fmt.Sprintf("%s\nrunning replicas:\n  %s\npass one with --replica <id>",
		e.Message, strings.Join(e.Replicas, "\n  "))
}

// IssueExecSession asks hero-api for a certificate and a connection ticket for one exec
// session.
func (c *Client) IssueExecSession(ctx context.Context, projectID, appName string, req ExecSessionRequest) (*ExecSession, error) {
	var out ExecSession
	path := fmt.Sprintf("/api/v1/projects/%s/deployments/%s/exec-sessions", projectID, url.PathEscape(appName))
	if err := c.do(ctx, http.MethodPost, path, req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// StreamLogs opens a streaming connection to the logs endpoint and returns the
// response body. The caller must close it. follow=true tails live output.
func (c *Client) StreamLogs(ctx context.Context, projectID, appName string, follow bool) (io.ReadCloser, error) {
	if err := c.ensureToken(ctx); err != nil {
		return nil, err
	}
	path := fmt.Sprintf("%s/api/v1/projects/%s/deployments/%s/logs", c.baseURL, projectID, appName)
	if follow {
		path += "?follow=true"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token.AccessToken)
	resp, err := c.streamClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("logs: status %d", resp.StatusCode)
	}
	return resp.Body, nil
}

// LogLine is one line of an app's log history.
type LogLine struct {
	Time   time.Time `json:"time"`
	Stream string    `json:"stream"`
	Alloc  string    `json:"alloc"`
	Text   string    `json:"line"`
}

// LogHistory is the answer of the log-history endpoint.
type LogHistory struct {
	From      time.Time `json:"from"`
	To        time.Time `json:"to"`
	Lines     []LogLine `json:"lines"`
	Runs      int       `json:"runs"`
	Truncated bool      `json:"truncated"`
}

// GetLogHistory reads what an app logged in the past, across restarts. since and
// until are RFC 3339 timestamps or a time ago ("90m", "2d"); search is a regular
// expression; limit 0 leaves the default to the server.
func (c *Client) GetLogHistory(ctx context.Context, projectID, appName, since, until, search string, limit int) (*LogHistory, error) {
	q := url.Values{}
	if since != "" {
		q.Set("since", since)
	}
	if until != "" {
		q.Set("until", until)
	}
	if search != "" {
		q.Set("q", search)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	path := fmt.Sprintf("/api/v1/projects/%s/deployments/%s/logs/history?%s", projectID, url.PathEscape(appName), q.Encode())
	var out LogHistory
	if err := c.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) do(ctx context.Context, method, path string, body any, out any) error {
	if err := c.ensureToken(ctx); err != nil {
		return err
	}

	var bodyReader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("marshal request body: %w", err)
		}
		bodyReader = bytes.NewReader(b)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token.AccessToken)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if id := c.approvalFor(ctx); id != "" {
		req.Header.Set(ApprovalHeader, id)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("request %s %s: %w", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 400 {
		var errResp struct {
			Error              string            `json:"error"`
			DomainVerification []DomainChallenge `json:"domain_verification"`
			Replicas           []string          `json:"replicas"`
			ApprovalID         string            `json:"approval_id"`
			Action             string            `json:"action"`
			ExpiresAt          time.Time         `json:"expires_at"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&errResp)
		if resp.StatusCode == http.StatusPreconditionRequired && errResp.ApprovalID != "" {
			return &ApprovalRequiredError{ID: errResp.ApprovalID, Action: errResp.Action, ExpiresAt: errResp.ExpiresAt}
		}
		if resp.StatusCode == http.StatusConflict && len(errResp.Replicas) > 0 {
			return &ReplicaChoiceError{Message: errResp.Error, Replicas: errResp.Replicas}
		}
		if len(errResp.DomainVerification) > 0 {
			return &DomainVerificationError{Message: errResp.Error, Pending: errResp.DomainVerification}
		}
		if errResp.Error != "" {
			return fmt.Errorf("%s", errResp.Error)
		}
		return fmt.Errorf("server returned HTTP %d", resp.StatusCode)
	}

	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return fmt.Errorf("decode response: %w", err)
		}
	}
	return nil
}

func (c *Client) doOpen(ctx context.Context, method, path string, body any, out any) error {
	var bodyReader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("marshal request body: %w", err)
		}
		bodyReader = bytes.NewReader(b)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("request %s %s: %w", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 400 {
		var errResp struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&errResp)
		if errResp.Error != "" {
			return fmt.Errorf("%s", errResp.Error)
		}
		return fmt.Errorf("server returned HTTP %d", resp.StatusCode)
	}

	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return fmt.Errorf("decode response: %w", err)
		}
	}
	return nil
}

func (c *Client) ensureToken(ctx context.Context) error {
	if !c.token.IsExpired() {
		return nil
	}
	newTok, err := auth.Refresh(ctx, c.authDomain, c.clientID, c.token.RefreshToken)
	if err != nil {
		return fmt.Errorf("token refresh failed (%w) — run 'heroctl login' again", err)
	}
	if err := auth.Save(newTok); err != nil {
		return fmt.Errorf("save refreshed token: %w", err)
	}
	c.token = newTok
	return nil
}

// ── Custom domain verification ───────────────────────────────────────────────

// DomainChallenge is the TXT record that proves control of a domain, and whether
// it has been seen.
type DomainChallenge struct {
	Domain      string `json:"domain"`
	RecordType  string `json:"record_type"`
	RecordName  string `json:"record_name"`
	RecordValue string `json:"record_value"`
	Verified    bool   `json:"verified"`
}

// DomainVerificationError is a deploy refused because custom domains are not
// verified yet. It carries the records to add, so the message can name them.
type DomainVerificationError struct {
	Message string
	Pending []DomainChallenge
}

func (e *DomainVerificationError) Error() string {
	var b strings.Builder
	b.WriteString(e.Message)
	b.WriteString("\n")
	for _, c := range e.Pending {
		fmt.Fprintf(&b, "\n  %s  %s  %s", c.RecordType, c.RecordName, c.RecordValue)
	}
	b.WriteString("\n\nAdd the record(s) at your DNS provider, check with: heroctl domains verify <domain> --project <project>, then deploy again.")
	return b.String()
}

// DomainChallenge returns the record to publish for a domain.
func (c *Client) DomainChallenge(ctx context.Context, projectID, domain string) (*DomainChallenge, error) {
	var out DomainChallenge
	path := "/api/v1/projects/" + projectID + "/domains/challenge?domain=" + url.QueryEscape(domain)
	return &out, c.do(ctx, http.MethodGet, path, nil, &out)
}

// VerifyDomain looks the record up now and returns the result.
func (c *Client) VerifyDomain(ctx context.Context, projectID, domain string) (*DomainChallenge, error) {
	var out DomainChallenge
	path := "/api/v1/projects/" + projectID + "/domains/verify"
	return &out, c.do(ctx, http.MethodPost, path, map[string]string{"domain": domain}, &out)
}

// ── Deployment schedules ─────────────────────────────────────────────────────

// DeploymentSchedule is a deployment's timetable: when it is stopped and started.
// Both are cron expressions in Timezone; either may be empty.
type DeploymentSchedule struct {
	Enabled     bool    `json:"enabled"`
	StartCron   string  `json:"start_cron"`
	StopCron    string  `json:"stop_cron"`
	Timezone    string  `json:"timezone"`
	NextStartAt *string `json:"next_start_at,omitempty"`
	NextStopAt  *string `json:"next_stop_at,omitempty"`
}

// DeploymentScheduleRequest is the body for PUT .../schedule. It replaces the whole
// timetable, so a caller that changes one side sends the other as it was.
type DeploymentScheduleRequest struct {
	StartCron string `json:"start_cron"`
	StopCron  string `json:"stop_cron"`
	Timezone  string `json:"timezone,omitempty"`
	Enabled   *bool  `json:"enabled,omitempty"`
}

func schedulePath(projectID, app string) string {
	return "/api/v1/projects/" + projectID + "/deployments/" + app + "/schedule"
}

// GetDeploymentSchedule reads a deployment's timetable; one that has none comes
// back empty and disabled.
func (c *Client) GetDeploymentSchedule(ctx context.Context, projectID, app string) (*DeploymentSchedule, error) {
	var out DeploymentSchedule
	return &out, c.do(ctx, http.MethodGet, schedulePath(projectID, app), nil, &out)
}

// PutDeploymentSchedule sets a deployment's timetable.
func (c *Client) PutDeploymentSchedule(ctx context.Context, projectID, app string, req DeploymentScheduleRequest) (*DeploymentSchedule, error) {
	var out DeploymentSchedule
	return &out, c.do(ctx, http.MethodPut, schedulePath(projectID, app), req, &out)
}

// DeleteDeploymentSchedule removes a deployment's timetable.
func (c *Client) DeleteDeploymentSchedule(ctx context.Context, projectID, app string) error {
	return c.do(ctx, http.MethodDelete, schedulePath(projectID, app), nil, nil)
}

// DeploymentRevision is one entry of a deployment's history: what a deploy put
// into service.
type DeploymentRevision struct {
	ID        string `json:"id"`
	Image     string `json:"image"`
	CPU       int32  `json:"cpu"`
	MemoryMB  int32  `json:"memory_mb"`
	Replicas  int32  `json:"replicas"`
	Current   bool   `json:"current"`
	CreatedBy string `json:"created_by"`
	CreatedAt string `json:"created_at"`
}

// DeploymentRevisions is one page of a deployment's history, newest first.
type DeploymentRevisions struct {
	Revisions []DeploymentRevision `json:"revisions"`
	Total     int64                `json:"total"`
}

// RollbackResult is what the server answers to a rollback.
type RollbackResult struct {
	AppName  string `json:"app_name"`
	Image    string `json:"image"`
	Status   string `json:"status"`
	RolledTo string `json:"rolled_to"`
}

func revisionsPath(projectID, app string) string {
	return "/api/v1/projects/" + projectID + "/deployments/" + app + "/revisions"
}

// ListDeploymentRevisions reads up to limit revisions of a deployment, newest first.
func (c *Client) ListDeploymentRevisions(ctx context.Context, projectID, app string, limit int) (*DeploymentRevisions, error) {
	var out DeploymentRevisions
	path := revisionsPath(projectID, app)
	if limit > 0 {
		path += "?limit=" + strconv.Itoa(limit)
	}
	return &out, c.do(ctx, http.MethodGet, path, nil, &out)
}

// RollbackDeployment puts a revision back into service.
func (c *Client) RollbackDeployment(ctx context.Context, projectID, app, revisionID string) (*RollbackResult, error) {
	var out RollbackResult
	return &out, c.do(ctx, http.MethodPost, revisionsPath(projectID, app)+"/"+revisionID+"/rollback", nil, &out)
}

// ImageChange is what POST .../deployments/{app}/image answers.
type ImageChange struct {
	ID            string `json:"id"`
	AppName       string `json:"app_name"`
	PreviousImage string `json:"previous_image"`
	Image         string `json:"image"`
}

// SetDeploymentImage redeploys the running app with another image and keeps
// everything else (resources, environment, volumes, domains).
func (c *Client) SetDeploymentImage(ctx context.Context, projectID, app, image string) (*ImageChange, error) {
	var out ImageChange
	return &out, c.do(ctx, http.MethodPost, "/api/v1/projects/"+projectID+"/deployments/"+app+"/image",
		map[string]string{"image": image}, &out)
}

// JobRun is one run of a scheduled job.
type JobRun struct {
	Run      string     `json:"run"`
	Started  time.Time  `json:"started"`
	Ended    *time.Time `json:"ended,omitempty"`
	Seconds  *int64     `json:"seconds,omitempty"`
	ExitCode *int       `json:"exit_code,omitempty"`
}

// RunJob starts a run of a scheduled job now, outside its schedule.
func (c *Client) RunJob(ctx context.Context, projectID, app string) error {
	return c.do(ctx, http.MethodPost,
		"/api/v1/projects/"+projectID+"/deployments/"+url.PathEscape(app)+"/run", nil, nil)
}

// ListJobRuns returns the newest runs of a scheduled job, newest first.
func (c *Client) ListJobRuns(ctx context.Context, projectID, app string, limit int) ([]JobRun, error) {
	var out struct {
		Runs []JobRun `json:"runs"`
	}
	path := fmt.Sprintf("/api/v1/projects/%s/deployments/%s/runs?limit=%d", projectID, url.PathEscape(app), limit)
	if err := c.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return out.Runs, nil
}

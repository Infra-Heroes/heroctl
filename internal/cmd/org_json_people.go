package cmd

import (
	"github.com/Infra-Heroes/heroctl/internal/client"
)

// ── agents and approvals ─────────────────────────────────────────────────────

// agentBudgetJSON is one budget of agents budget list.
type agentBudgetJSON struct {
	Agent         string   `json:"agent"`
	DailyLimitEUR *float64 `json:"daily_limit_eur"`
	MaxVMs        *int     `json:"max_vms"`
	SpentTodayEUR float64  `json:"spent_today_eur"`
	RunningVMs    int      `json:"running_vms"`
	UpdatedBy     *string  `json:"updated_by"`
	UpdatedAt     *string  `json:"updated_at"`
}

// agentBudgetSetJSON is the result of agents budget set. hero-api does not answer what
// the agent spent or runs when it sets a budget, so those are not in it.
type agentBudgetSetJSON struct {
	Agent         string   `json:"agent"`
	DailyLimitEUR *float64 `json:"daily_limit_eur"`
	MaxVMs        *int     `json:"max_vms"`
	UpdatedBy     *string  `json:"updated_by"`
	UpdatedAt     *string  `json:"updated_at"`
}

type agentBudgetRemovedJSON struct {
	Agent   string `json:"agent"`
	Removed bool   `json:"removed"`
}

type agentKilledJSON struct {
	Agent         string `json:"agent"`
	RevokedTokens int    `json:"revoked_tokens"`
	StoppedVMs    int    `json:"stopped_vms"`
	Blocked       bool   `json:"blocked"`
}

type agentUnblockedJSON struct {
	Agent     string `json:"agent"`
	Unblocked bool   `json:"unblocked"`
}

type agentApprovalJSON struct {
	Agent           string `json:"agent"`
	RequireApproval bool   `json:"require_approval"`
}

// approvalJSON is one approval, as approvals list, get, approve and deny show it.
type approvalJSON struct {
	ApprovalID  string  `json:"approval_id"`
	Agent       string  `json:"agent"`
	Action      string  `json:"action"`
	Method      string  `json:"method"`
	Path        string  `json:"path"`
	Status      string  `json:"status"`
	RequestedBy string  `json:"requested_by"`
	CreatedAt   *string `json:"created_at"`
	ExpiresAt   *string `json:"expires_at"`
	DecidedBy   *string `json:"decided_by"`
	DecidedAt   *string `json:"decided_at"`
	UsedAt      *string `json:"used_at"`
}

func newApprovalJSON(a client.Approval) approvalJSON {
	return approvalJSON{
		ApprovalID: a.ID, Agent: a.Agent, Action: a.Action, Method: a.Method, Path: a.Path, Status: a.Status,
		RequestedBy: a.RequestedBy, CreatedAt: timeOrNil(a.CreatedAt), ExpiresAt: timeOrNil(a.ExpiresAt),
		DecidedBy: a.DecidedBy, DecidedAt: optTimeOrNil(a.DecidedAt), UsedAt: optTimeOrNil(a.UsedAt),
	}
}

// auditEntryJSON is one entry of audit.
type auditEntryJSON struct {
	Action     string  `json:"action"`
	Actor      *string `json:"actor"`
	ActorEmail *string `json:"actor_email"`
	Agent      *string `json:"agent"`
	Target     *string `json:"target"`
	Detail     *string `json:"detail"`
	CreatedAt  *string `json:"created_at"`
}

// ── members, invitations, notifications ──────────────────────────────────────

type orgMemberJSON struct {
	PrincipalID   string  `json:"principal_id"`
	PrincipalType string  `json:"principal_type"`
	Email         *string `json:"email"`
	Role          string  `json:"role"`
	CreatedAt     *string `json:"created_at"`
}

// invitationCreatedJSON is the result of members invite. Token is the secret the invited
// person accepts with; this is the only time it is shown.
type invitationCreatedJSON struct {
	InvitationID string  `json:"invitation_id"`
	Token        string  `json:"token"`
	Email        string  `json:"email"`
	OrgRole      string  `json:"org_role"`
	ExpiresAt    *string `json:"expires_at"`
	EmailSent    bool    `json:"email_sent"`
}

type invitationJSON struct {
	InvitationID string  `json:"invitation_id"`
	Email        string  `json:"email"`
	OrgRole      string  `json:"org_role"`
	InvitedBy    *string `json:"invited_by"`
	ExpiresAt    *string `json:"expires_at"`
	CreatedAt    *string `json:"created_at"`
}

type invitationRevokedJSON struct {
	InvitationID string `json:"invitation_id"`
	Revoked      bool   `json:"revoked"`
}

type memberRemovedJSON struct {
	PrincipalID string `json:"principal_id"`
	Removed     bool   `json:"removed"`
}

type memberRoleJSON struct {
	PrincipalID string `json:"principal_id"`
	Role        string `json:"role"`
}

type ownerTransferredJSON struct {
	PrincipalID string `json:"principal_id"`
	Email       string `json:"email"`
	Role        string `json:"role"`
}

type invitationAcceptedJSON struct {
	OrgID   string `json:"org_id"`
	OrgRole string `json:"org_role"`
	Email   string `json:"email"`
}

// channelJSON is one alert channel of notifications list. Its address and signing key
// are never in it.
type channelJSON struct {
	ChannelID  string  `json:"channel_id"`
	Name       string  `json:"name"`
	Kind       string  `json:"kind"`
	Enabled    bool    `json:"enabled"`
	LastSentAt *string `json:"last_sent_at"`
	LastError  *string `json:"last_error"`
}

// channelAddedJSON is the result of notifications add. SigningKey is the secret of a
// webhook, shown only now; null for the other kinds. The address is never repeated.
type channelAddedJSON struct {
	ChannelID  string  `json:"channel_id"`
	Name       string  `json:"name"`
	Kind       string  `json:"kind"`
	Enabled    bool    `json:"enabled"`
	SigningKey *string `json:"signing_key"`
}

type channelTestedJSON struct {
	ChannelID string `json:"channel_id"`
	Name      string `json:"name"`
	Delivered bool   `json:"delivered"`
}

type channelDeletedJSON struct {
	ChannelID string `json:"channel_id"`
	Name      string `json:"name"`
	Deleted   bool   `json:"deleted"`
}

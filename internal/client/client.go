// Package client provides a typed HTTP client for the hero-api.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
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
	// org is sent as X-Hero-Org; empty means the token's own organisation.
	org string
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

func (c *Client) do(ctx context.Context, method, path string, body any, out any) error {
	resp, err := c.request(ctx, method, path, body)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return fmt.Errorf("decode response: %w", err)
		}
	}
	return nil
}

// request sends one request with the client's login and returns the answer, whose
// body the caller closes. An answer of 400 or above is an error, never a response.
func (c *Client) request(ctx context.Context, method, path string, body any) (*http.Response, error) {
	if err := c.ensureToken(ctx); err != nil {
		return nil, err
	}

	var bodyReader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("marshal request body: %w", err)
		}
		bodyReader = bytes.NewReader(b)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token.AccessToken)
	if c.org != "" {
		req.Header.Set(OrgHeader, c.org)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if id := c.approvalFor(ctx); id != "" {
		req.Header.Set(ApprovalHeader, id)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request %s %s: %w", method, path, err)
	}
	if resp.StatusCode >= 400 {
		defer func() { _ = resp.Body.Close() }()
		return nil, responseError(resp)
	}
	return resp, nil
}

// responseError reads the error of an answer of 400 or above.
func responseError(resp *http.Response) error {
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
	return &StatusError{Code: resp.StatusCode, Message: errResp.Error}
}

// StatusError is an HTTP error answer from hero-api. Its text is the API's own
// message (or the bare status), as it always was; the code is there for callers
// that must tell "no such thing" from "try again", like a wait that should not
// keep polling for a deployment the project does not have.
type StatusError struct {
	Code int
	// Message is the API's {"error": ...}; empty when the answer was not hero-api's
	// own JSON, which is how a server that lacks a route answers.
	Message string
}

func (e *StatusError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("server returned HTTP %d", e.Code)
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

package client

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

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
	path := fmt.Sprintf("%s/api/v1/projects/%s/deployments/%s/logs", c.baseURL, projectID, url.PathEscape(appName))
	if follow {
		path += "?follow=true"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token.AccessToken)
	if c.org != "" {
		req.Header.Set(OrgHeader, c.org)
	}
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

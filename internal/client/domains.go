package client

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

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

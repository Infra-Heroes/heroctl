package client

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// UsageQuery selects a cost and usage report. Zero times leave the period to the
// server: the running month.
type UsageQuery struct {
	From, To    time.Time
	Granularity string   // hour, day or month
	GroupBy     []string // project, deployment, usage_type, resource, line_type, agent, label:KEY
}

func (q UsageQuery) values() url.Values {
	v := url.Values{}
	if !q.From.IsZero() {
		v.Set("from", q.From.UTC().Format(time.RFC3339))
	}
	if !q.To.IsZero() {
		v.Set("to", q.To.UTC().Format(time.RFC3339))
	}
	if q.Granularity != "" {
		v.Set("granularity", q.Granularity)
	}
	for _, g := range q.GroupBy {
		v.Add("group_by", g)
	}
	return v
}

// UsageRow is one period of one group. The fields of a group the query did not ask
// for are empty; UsageAmount and Unit are set only when the row holds one usage type.
type UsageRow struct {
	PeriodStart  string            `json:"period_start"`
	PeriodEnd    string            `json:"period_end"`
	ProjectName  string            `json:"project_name"`
	AppName      string            `json:"app_name"`
	ResourceKind string            `json:"resource_kind"`
	ResourceID   string            `json:"resource_id"`
	UsageType    string            `json:"usage_type"`
	LineType     string            `json:"line_type"`
	Agent        *string           `json:"agent"`
	Labels       map[string]string `json:"labels"`
	UsageAmount  *float64          `json:"usage_amount"`
	Unit         string            `json:"unit"`
	CostMicroEUR int64             `json:"cost_micro_eur"`
}

// UsageReport is the answer of GET /api/v1/billing/usage.
type UsageReport struct {
	From        string     `json:"from"`
	To          string     `json:"to"`
	Granularity string     `json:"granularity"`
	GroupBy     []string   `json:"group_by"`
	Rows        []UsageRow `json:"rows"`
	Totals      struct {
		CostMicroEUR      int64 `json:"cost_micro_eur"`
		SettledMicroEUR   int64 `json:"settled_micro_eur"`
		UnsettledMicroEUR int64 `json:"unsettled_micro_eur"`
	} `json:"totals"`
}

// GetUsage returns the organisation's cost and usage report.
func (c *Client) GetUsage(ctx context.Context, q UsageQuery) (*UsageReport, error) {
	var out UsageReport
	return &out, c.do(ctx, http.MethodGet, "/api/v1/billing/usage?"+q.values().Encode(), nil, &out)
}

// GetUsageCSV returns the same report as CSV.
func (c *Client) GetUsageCSV(ctx context.Context, q UsageQuery) ([]byte, error) {
	v := q.values()
	v.Set("format", "csv")
	return c.download(ctx, "/api/v1/billing/usage?"+v.Encode())
}

// CostEstimate is what resources cost while they run, at today's prices.
type CostEstimate struct {
	HourlyMicroEUR  int64 `json:"hourly_micro_eur"`
	MonthlyMicroEUR int64 `json:"monthly_micro_eur"`
}

// EstimateCost asks what the given resources cost. The price list and the formula
// are the API's, so the estimate and the bill cannot disagree.
func (c *Client) EstimateCost(ctx context.Context, vcpu, memoryMB, storageGB int) (*CostEstimate, error) {
	q := url.Values{
		"vcpu": {strconv.Itoa(vcpu)}, "memory_mb": {strconv.Itoa(memoryMB)}, "storage_gb": {strconv.Itoa(storageGB)},
	}
	var out CostEstimate
	return &out, c.do(ctx, http.MethodGet, "/api/v1/billing/estimate?"+q.Encode(), nil, &out)
}

// GetPublicPricing returns the published rates without a login.
func (c *Client) GetPublicPricing(ctx context.Context) (*Pricing, error) {
	var out Pricing
	return &out, c.doOpen(ctx, http.MethodGet, "/api/v1/pricing", nil, &out)
}

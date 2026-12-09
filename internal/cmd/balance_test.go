package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestFormatEuro(t *testing.T) {
	tests := []struct {
		name string
		in   int64
		want string
	}{
		{"whole euros", 12_000_000, "12.00"},
		{"cents", 12_500_000, "12.50"},
		{"rounds half away from zero", 12_505_000, "12.51"},
		{"sub-cent rounds down", 12_504_999, "12.50"},
		{"negative", -1_500_000, "-1.50"},
		{"zero", 0, "0.00"},
		// A balance of a few micro-euro rounds to zero. It must not print as
		// "-0.00", which reads like a bug rather than like nothing.
		{"negative rounding to zero has no sign", -400, "0.00"},
		{"large", 1_234_567_890, "1234.57"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatEuro(tc.in); got != tc.want {
				t.Errorf("formatEuro(%d) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestFormatEuroMicro(t *testing.T) {
	tests := []struct {
		name string
		in   int64
		want string
	}{
		{"whole euros", 25_000_000, "25.000000"},
		// One usage tick is a fraction of a cent. Rounding it to cents would
		// print 0.00 and tell the reader nothing.
		{"sub-cent usage charge", -15_300, "-0.015300"},
		{"one micro-euro", 1, "0.000001"},
		{"rate", 7_500, "0.007500"},
		{"zero", 0, "0.000000"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatEuroMicro(tc.in); got != tc.want {
				t.Errorf("formatEuroMicro(%d) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// The sign is what distinguishes a top-up from a usage charge at a glance, so
// a positive amount carries one explicitly.
func TestSignedEuroMicro(t *testing.T) {
	if got, want := signedEuroMicro(25_000_000), "+25.000000"; got != want {
		t.Errorf("signedEuroMicro = %q, want %q", got, want)
	}
	if got, want := signedEuroMicro(-15_300), "-0.015300"; got != want {
		t.Errorf("signedEuroMicro = %q, want %q", got, want)
	}
	if got, want := signedEuroMicro(0), "+0.000000"; got != want {
		t.Errorf("signedEuroMicro = %q, want %q", got, want)
	}
}

// Amounts are formatted from the integer micro-euro field, never from the
// float64 the API also sends: 0.01 has no exact binary representation and a
// balance is not a place to inherit rounding error.
func TestFormatEuroDoesNotGoThroughFloat(t *testing.T) {
	// 8.70 EUR: float64(8_700_000)/1e6 formats fine, but the sum that produces
	// it in float arithmetic (0.1+0.2 style) does not. The integer path is
	// exact by construction.
	if got, want := formatEuro(8_700_000), "8.70"; got != want {
		t.Errorf("formatEuro = %q, want %q", got, want)
	}
	if got, want := formatEuro(2_999_999), "3.00"; got != want {
		t.Errorf("formatEuro = %q, want %q", got, want)
	}
}

func TestNormalizeEuroAmount(t *testing.T) {
	ok := map[string]string{
		"25":      "25.00",
		"25.5":    "25.50",
		"25.50":   "25.50",
		"7.05":    "7.05",
		"  10  ":  "10.00",
		"0.01":    "0.01",
		"1000":    "1000.00",
		"1000.00": "1000.00",
	}
	for in, want := range ok {
		t.Run("accepts "+in, func(t *testing.T) {
			got, err := normalizeEuroAmount(in)
			if err != nil {
				t.Fatalf("normalizeEuroAmount(%q): %v", in, err)
			}
			if got != want {
				t.Errorf("normalizeEuroAmount(%q) = %q, want %q", in, got, want)
			}
		})
	}

	// Shape only. Bounds belong to hero-api and are published by
	// "heroctl pricing"; a limit hardcoded here would disagree with the server
	// the day it changes.
	bad := []string{"", "  ", "25.", "25.505", "-5", "abc", "2,50", ".50", "25 EUR", "€25", "1e3"}
	for _, in := range bad {
		t.Run("rejects "+in, func(t *testing.T) {
			if _, err := normalizeEuroAmount(in); err == nil {
				t.Errorf("normalizeEuroAmount(%q) should have been rejected", in)
			}
		})
	}
}

// An amount outside the limits is hero-api's call, not the CLI's — it must
// reach the server rather than being second-guessed locally.
func TestNormalizeEuroAmountDoesNotEnforceBounds(t *testing.T) {
	for _, in := range []string{"1", "0.01", "99999"} {
		if _, err := normalizeEuroAmount(in); err != nil {
			t.Errorf("normalizeEuroAmount(%q) = %v; bounds are the server's to enforce", in, err)
		}
	}
}

func TestBalanceCmd(t *testing.T) {
	var gotPaths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPaths = append(gotPaths, r.URL.Path)
		switch r.URL.Path {
		case "/api/v1/orgs/me":
			_ = json.NewEncoder(w).Encode(map[string]any{"ID": "org-1", "Name": "demo"})
		case "/api/v1/orgs/org-1/balance":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"balance_micro_eur": 12_500_000, "balance_eur": 12.5,
				"burn_micro_eur_hour": 15_000, "hours_left": 833.3,
			})
		default:
			t.Errorf("unexpected path %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	var out bytes.Buffer
	cmd := balanceCmd(newTestDeps(srv))
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute: %v", err)
	}

	got := out.String()
	for _, want := range []string{"demo", "org-1", "12.50 EUR", "Per hour:  0.02 EUR", "about 34 days"} {
		if !strings.Contains(got, want) {
			t.Errorf("output %q missing %q", got, want)
		}
	}
	if len(gotPaths) != 2 {
		t.Errorf("requested %v, want the org then its balance", gotPaths)
	}
}

func TestDeploymentError(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantHint string
	}{
		{
			name:     "vm cap points at the deployment list",
			err:      errors.New("org vm cap reached"),
			wantHint: "heroctl deployments list --project demo",
		},
		{
			// This is hero-api's exact wording since billing moved to euros.
			// The old match was on "credit", which no longer appears anywhere
			// in the response, so this case silently lost its hint.
			name:     "insufficient balance points at the balance",
			err:      errors.New("insufficient balance"),
			wantHint: "heroctl balance",
		},
		{
			name:     "balance wording varies and is matched case-insensitively",
			err:      errors.New("Not enough Balance for this deployment"),
			wantHint: "heroctl balance",
		},
		{
			name:     "the hint names how to fix it, not just where to look",
			err:      errors.New("insufficient balance"),
			wantHint: "heroctl balance topup",
		},
		{
			name:     "anything else keeps the generic prefix",
			err:      errors.New("boom"),
			wantHint: "create deployment: boom",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := deploymentError(tc.err, "demo").Error()
			if !strings.Contains(got, tc.wantHint) {
				t.Errorf("deploymentError = %q, want it to contain %q", got, tc.wantHint)
			}
			// The server's own message must survive in every branch.
			if !strings.Contains(strings.ToLower(got), strings.ToLower(tc.err.Error())) {
				t.Errorf("deploymentError = %q dropped the original message %q", got, tc.err)
			}
		})
	}
}

// The generic branch must keep wrapping so errors.Is/As still work upstream.
func TestDeploymentErrorWrapsUnknownErrors(t *testing.T) {
	sentinel := errors.New("sentinel")
	if !errors.Is(deploymentError(sentinel, "demo"), sentinel) {
		t.Error("generic branch must wrap the original error")
	}
}

// runCmd executes a command against a stub server and returns what it printed.
func runCmd(t *testing.T, srv *httptest.Server, build func(*Deps) *cobra.Command, args ...string) string {
	t.Helper()
	cmd := build(newTestDeps(srv))
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute: %v", err)
	}
	return out.String()
}

func TestRoughDuration(t *testing.T) {
	if got := roughDuration(30.5); got != "30 hours" {
		t.Errorf("30.5h = %q", got)
	}
	if got := roughDuration(100); got != "4 days" {
		t.Errorf("100h = %q", got)
	}
}

package client

import "testing"

func TestRolloutOutcome(t *testing.T) {
	for name, c := range map[string]struct {
		s    DeploymentStatus
		want string
	}{
		"new version serves and is healthy": {DeploymentStatus{NomadStatus: "running", Healthy: true, ServingDeploymentID: "new", RolloutSettled: true}, "ready"},
		"older hero-api, no serving id":     {DeploymentStatus{NomadStatus: "running", Healthy: true}, "ready"},
		"still rolling, old one healthy":    {DeploymentStatus{NomadStatus: "running", Healthy: true, ServingDeploymentID: "old"}, ""},
		"settled on the old one":            {DeploymentStatus{NomadStatus: "running", Healthy: true, ServingDeploymentID: "old", RolloutSettled: true}, "reverted"},
		"new version not healthy yet":       {DeploymentStatus{NomadStatus: "running", ServingDeploymentID: "new"}, ""},
		"pending":                           {DeploymentStatus{NomadStatus: "pending"}, ""},
	} {
		if got := c.s.RolloutOutcome("new"); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	// Without an id of its own a caller cannot tell; it falls back to healthy.
	if got := (DeploymentStatus{NomadStatus: "running", Healthy: true, ServingDeploymentID: "old", RolloutSettled: true}).RolloutOutcome(""); got != "ready" {
		t.Errorf("no id: %q", got)
	}
}

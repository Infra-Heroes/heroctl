package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// maintenanceHorizon is how far ahead an announced window is worth a warning.
const maintenanceHorizon = 7 * 24 * time.Hour

// warnMaintenance prints running and upcoming maintenance windows to stderr,
// so a person or a CI log sees them before a deploy is refused. It never
// fails a command: no answer within a second means no warning.
// HERO_NO_MAINTENANCE_WARNING=1 turns it off.
func warnMaintenance(ctx context.Context, w io.Writer, serverURL string) {
	if os.Getenv("HERO_NO_MAINTENANCE_WARNING") != "" {
		return
	}
	windows, err := client.FetchMaintenance(ctx, serverURL, time.Second)
	if err != nil {
		return
	}
	writeMaintenanceWarnings(w, windows, time.Now())
}

func writeMaintenanceWarnings(w io.Writer, windows []client.MaintenanceWindow, now time.Time) {
	for _, m := range windows {
		if !m.EndsAt.After(now) || m.StartsAt.Sub(now) > maintenanceHorizon {
			continue
		}
		if !m.StartsAt.After(now) {
			_, _ = fmt.Fprintf(w, "Warning: maintenance until %s, no new deployments are accepted: %s\n",
				m.EndsAt.Local().Format("Mon 02.01. 15:04"), m.Message)
			continue
		}
		_, _ = fmt.Fprintf(w, "Warning: maintenance planned %s to %s, no new deployments then: %s\n",
			m.StartsAt.Local().Format("Mon 02.01. 15:04"), m.EndsAt.Local().Format("Mon 02.01. 15:04"), m.Message)
	}
}

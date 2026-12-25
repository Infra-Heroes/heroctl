package cmd

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"
)

// How long a delete can be undone, as hero-api keeps it. Only for help and
// questions: the date after a delete is the server's.
const (
	trashTime        = "7 days"
	trashTimeSandbox = "3 days"
)

// permanentFlag adds --permanent.
func permanentFlag(cmd *cobra.Command) *bool {
	return cmd.Flags().Bool("permanent", false, "Delete for good, now: do not keep it in the trash")
}

// deleteFlags are the flags of the command that was given, for the hint to run it
// again.
func deleteFlags(permanent bool) string {
	if permanent {
		return " --permanent --yes"
	}
	return " --yes"
}

// undoHint ends a question: what becomes of the thing.
func undoHint(permanent bool, days string) string {
	if permanent {
		return "This is final and cannot be undone."
	}
	return "What is deleted stays in the trash for " + days + " (heroctl trash restore brings it back)."
}

// trashHelp is the paragraph in the help of every command that deletes into the trash.
func trashHelp(days string) string {
	return "It goes to the trash and can be restored for " + days + " with \"heroctl trash restore\"; then it is\nremoved for good. The trash costs nothing. --permanent deletes it for good right away, which\nAI agents and deploy tokens may not do."
}

// untilText is a server time for people, in their own time zone.
func untilText(t time.Time) string { return t.Local().Format("2006-01-02 15:04") }

// restoreHint is the line after a delete that says how to undo it; empty when it
// was final.
func restoreHint(until time.Time, name, project string) string {
	if until.IsZero() {
		return ""
	}
	in := ""
	if project != "" {
		in = " --project " + project
	}
	return fmt.Sprintf("In the trash until %s. To get it back: heroctl trash restore %s%s\n", untilText(until), name, in)
}

// resetHint is restoreHint for the disk a reset replaced.
func resetHint(until time.Time, name, project string) string {
	if until.IsZero() {
		return ""
	}
	return fmt.Sprintf("The old disk is in the trash until %s. To get it back: heroctl trash restore %s --project %s\n", untilText(until), name, project)
}

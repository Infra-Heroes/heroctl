package cmd

import (
	"fmt"
	"io"
	"text/tabwriter"
)

func vcpuText(n int) string { return fmt.Sprintf("%d vCPU", n) }

func mbText(n int) string { return fmt.Sprintf("%d MB", n) }

// replicaText is "2" or "1 to 3"; like the API it takes 0 for 1.
func replicaText(least, most int) string {
	least = max(least, 1)
	most = max(most, least)
	if least == most {
		return fmt.Sprint(least)
	}
	return fmt.Sprintf("%d to %d", least, most)
}

func healthText(kind, path string) string {
	switch kind {
	case "none", "tcp":
		return kind
	}
	return "http " + path
}

func scopeText(scope string) string {
	if scope == "internal" {
		return "private"
	}
	return "public"
}

func switchText(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// printPlan writes the plan for a person: + new, ~ changed, - removed.
func printPlan(w io.Writer, p *deployPlan) {
	_, _ = fmt.Fprint(w, "Dry run: nothing is built, submitted or changed.\n\n")
	if p.Action == "create" {
		_, _ = fmt.Fprintf(w, "%s would be created in project %s:\n", p.AppName, p.Project)
	} else {
		_, _ = fmt.Fprintf(w, "%s in project %s would be updated:\n", p.AppName, p.Project)
	}
	if len(p.Changes) == 0 {
		_, _ = fmt.Fprintln(w, "  no setting changes; the deploy starts the same configuration again")
	}
	marks := map[string]string{"add": "+", "change": "~", "remove": "-"}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, c := range p.Changes {
		text := ""
		switch {
		case c.From != nil && c.To != nil:
			text = *c.From + " -> " + *c.To
		case c.To != nil:
			text = *c.To
		case c.From != nil:
			text = *c.From
		}
		_, _ = fmt.Fprintf(tw, "  %s %s\t%s\n", marks[c.Op], c.What, text)
	}
	_ = tw.Flush()
	if c := p.Cost; c != nil {
		to := euroRange(c.ToMin, c.ToMax, formatEuro)
		switch {
		case c.FromMin == nil:
			_, _ = fmt.Fprintf(w, "\nCost: %s per month while it runs\n", to)
		case euroRange(*c.FromMin, *c.FromMax, formatEuro) == to:
			_, _ = fmt.Fprintf(w, "\nCost: unchanged, %s per month while it runs\n", to)
		default:
			_, _ = fmt.Fprintf(w, "\nCost: %s -> %s per month while it runs\n", euroRange(*c.FromMin, *c.FromMax, formatEuro), to)
		}
	}
	printPlanList(w, "Notes", p.Notes)
	printPlanList(w, "Problems", p.Problems)
}

func printPlanList(w io.Writer, title string, lines []string) {
	if len(lines) == 0 {
		return
	}
	_, _ = fmt.Fprintf(w, "\n%s:\n", title)
	for _, l := range lines {
		_, _ = fmt.Fprintf(w, "  %s\n", l)
	}
}

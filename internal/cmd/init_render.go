package cmd

import (
	"fmt"
	"strconv"
	"strings"
)

// renderInitHeroToml writes the hero.toml of the answers. Values are quoted with
// strconv.Quote, which TOML reads the same way for the characters allowed here.
func renderInitHeroToml(a initAnswers) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[app]\nname = %q\n", a.Name)
	if len(a.Domains) > 0 {
		b.WriteString("# Each needs DNS records at your provider; see: heroctl domains --help\n")
		fmt.Fprintf(&b, "custom_domains = %s\n", initTomlList(a.Domains))
	}
	if a.VerifyDomains {
		b.WriteString("verify_domains = true\n")
	}
	b.WriteString("\n")
	fmt.Fprintf(&b, "[deploy]\ncpu = %d\nmemory_mb = %d\nport = %d\nhealth_path = %q\n", a.CPU, a.MemoryMB, a.Port, a.HealthPath)
	if a.ScaleToZero {
		b.WriteString("# Asleep while nothing happens; the next request wakes it.\nscale_to_zero = true\n")
	}
	renderInitDeployExtras(&b, a)
	if len(a.Env) > 0 || len(a.Secrets) > 0 {
		b.WriteString("\n[env]\n")
	}
	for _, e := range a.Env {
		fmt.Fprintf(&b, "%s = %s\n", e.Key, strconv.Quote(e.Value))
	}
	if len(a.Secrets) > 0 {
		b.WriteString("# Secrets are never written here. Set each value once:\n")
		for _, s := range a.Secrets {
			fmt.Fprintf(&b, "#   heroctl secrets set %s --project %s\n", s, projectOrPlaceholder(a.Project))
		}
		for _, s := range a.Secrets {
			fmt.Fprintf(&b, "%s = \"secret:%s\"\n", s, s)
		}
	}
	if a.Database != "" {
		fmt.Fprintf(&b, "\n# Created on the first deploy; the app gets its address as %s.\n", initDatabaseEnv(a.Database))
		fmt.Fprintf(&b, "[[databases]]\nname = %q\nengine = %q\n", initDBName, a.Database)
		if a.DBVersion != "" {
			fmt.Fprintf(&b, "version = %q\n", a.DBVersion)
		}
		if a.DBSizeGB != 0 {
			fmt.Fprintf(&b, "size_gb = %d\n", a.DBSizeGB)
		}
	}
	renderInitTables(&b, a)
	return b.String()
}

func initDatabaseEnv(engine string) string {
	if engine == "redis" {
		return "REDIS_URL"
	}
	return "DATABASE_URL"
}

func projectOrPlaceholder(project string) string {
	if project == "" {
		return "<project>"
	}
	return project
}

// renderInitDeployExtras writes the keys of [deploy] that differ from the platform's
// defaults, so a starter without advanced settings stays short.
func renderInitDeployExtras(b *strings.Builder, a initAnswers) {
	if a.Private {
		b.WriteString("# No public address: only apps of the same project reach it.\nprivate = true\n")
	}
	if a.HealthCheckType != "" && a.HealthCheckType != initHealthHTTP {
		fmt.Fprintf(b, "health_check_type = %q\n", a.HealthCheckType)
	}
	if a.HealthCheckPort != 0 {
		fmt.Fprintf(b, "health_check_port = %d\n", a.HealthCheckPort)
	}
	if a.MinReplicas > 1 || a.MaxReplicas > 1 {
		fmt.Fprintf(b, "min_replicas = %d\nmax_replicas = %d\n", max(a.MinReplicas, 1), max(a.MaxReplicas, 1))
	}
}

// renderInitTables writes [[volumes]], [[jobs]] and [network].
func renderInitTables(b *strings.Builder, a initAnswers) {
	if len(a.Volumes) > 0 {
		b.WriteString("\n# A volume has to exist before the first deploy:\n")
		for _, v := range a.Volumes {
			fmt.Fprintf(b, "#   %s\n", initVolumeCommand(v.Name, a.Project))
		}
	}
	for i, v := range a.Volumes {
		if i > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(b, "[[volumes]]\nname = %q\nmount = %s\n", v.Name, strconv.Quote(v.Mount))
	}
	for _, j := range a.Jobs {
		fmt.Fprintf(b, "\n[[jobs]]\nname = %q\nschedule = %s\ncommand = %s\n", j.Name, strconv.Quote(j.Schedule), strconv.Quote(j.Command))
		if j.Timezone != "" {
			fmt.Fprintf(b, "timezone = %s\n", strconv.Quote(j.Timezone))
		}
		if j.Timeout != "" {
			fmt.Fprintf(b, "timeout = %s\n", strconv.Quote(j.Timeout))
		}
	}
	if a.NetworkMode != "" {
		b.WriteString("\n# Outbound connections. The list belongs to the project: every app in it shares it.\n")
		fmt.Fprintf(b, "[network]\nmode = %q\nrules = %s\n", a.NetworkMode, initTomlList(a.NetworkRules))
	}
}

func initVolumeCommand(name, project string) string {
	return fmt.Sprintf("heroctl volumes create %s --size 5 --project %s", name, projectOrPlaceholder(project))
}

func initTomlList(items []string) string {
	quoted := make([]string, len(items))
	for i, s := range items {
		quoted[i] = strconv.Quote(s)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

// Package toml parses hero.toml project deployment configuration files.
package toml

import (
	"fmt"
	"strconv"
)

// HeroConfig is the parsed representation of a hero.toml file.
type HeroConfig struct {
	// Warnings are problems that do not stop a deploy, such as a removed key.
	Warnings []string `toml:"-"`

	App     AppConfig         `toml:"app"`
	Deploy  DeployConfig      `toml:"deploy"`
	Env     map[string]string `toml:"env"`
	Labels  map[string]string `toml:"labels"`
	Volumes []VolumeConfig    `toml:"volumes"`
	// Databases are provisioned by heroctl as private deployments of their own.
	Databases []DatabaseConfig `toml:"databases"`
	// Jobs run a command of the app's image on a schedule.
	Jobs []JobConfig `toml:"jobs"`
	// Network sets the project's outbound list on deploy. It belongs to the
	// project, not the app: every app in the project shares it, and the last
	// deploy that carries a [network] section wins. Without the section the
	// list is left as it is.
	Network *NetworkConfig `toml:"network"`
}

// DatabaseConfig asks for a managed database next to the app.
type DatabaseConfig struct {
	// Name identifies the database within the app ("db", "cache").
	Name string `toml:"name"`
	// Engine is postgres, mysql or redis.
	Engine string `toml:"engine"`
	// Version is the engine's major version. A bare number (17, 8.4) is accepted
	// as well as a string.
	Version any `toml:"version"`
	// SizeGB is the size of the data volume (default 5).
	SizeGB int `toml:"size_gb"`
	// Env is the variable the connection URL is handed to the app under; the
	// default is DATABASE_URL (postgres, mysql) or REDIS_URL.
	Env string `toml:"env"`
}

// JobConfig is a scheduled run of the app's image with another command. Each job
// becomes a deployment of its own, <app>-<name>, that costs nothing between runs.
type JobConfig struct {
	// Name identifies the job within the app ("cleanup", "report").
	Name string `toml:"name"`
	// Schedule is a five-field cron expression: minute hour day month weekday.
	Schedule string `toml:"schedule"`
	// Command is run through sh in place of the image's own command.
	Command string `toml:"command"`
	// Timezone is an IANA name such as Europe/Berlin; the default is UTC.
	Timezone string `toml:"timezone"`
	// Timeout stops a run that takes longer (default 1h, at most 24h).
	Timeout string `toml:"timeout"`
	// CPU and MemoryMB default to the app's.
	CPU      int `toml:"cpu"`
	MemoryMB int `toml:"memory_mb"`
}

// AppName is the name of the deployment that runs the job of app.
func (j JobConfig) AppName(app string) string { return app + "-" + j.Name }

// VersionString returns the version as written, however it was typed.
func (d DatabaseConfig) VersionString() string {
	switch v := d.Version.(type) {
	case nil:
		return ""
	case string:
		return v
	case int64:
		return strconv.FormatInt(v, 10)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return fmt.Sprint(d.Version)
}

// NetworkConfig is the [network] section: a mode and a list of destinations.
type NetworkConfig struct {
	// Mode is allow (only the rules), deny (everything but the rules) or off.
	Mode string `toml:"mode"`
	// Rules are "target[:port][/tcp|/udp]"; heroctl checks their form, the
	// platform resolves hostnames.
	Rules []string `toml:"rules"`
}

// MaxNetworkRules matches the platform's limit.
const MaxNetworkRules = 100

// VolumeConfig declares a volume attachment for a deployment.
type VolumeConfig struct {
	// Name is the volume's name within this project. Must already exist (created via heroctl volumes create).
	Name string `toml:"name"`
	// Mount is the absolute path inside the VM where the volume will be mounted.
	Mount string `toml:"mount"`
}

// AppConfig holds the application identity configuration.
type AppConfig struct {
	// Name is the app name used as the public subdomain (e.g. "my-app" → my-app.infra-heroes.de).
	// Must be lowercase and contain only letters, digits, and hyphens.
	Name string `toml:"name"`
	// CustomDomains are the app's own domains: nil keeps the ones it has, an empty
	// list removes them.
	CustomDomains []string `toml:"custom_domains"`
	// VerifyDomains asks the platform to check that the organisation controls each
	// custom domain, by a TXT record, before deploying. Off unless set: without it
	// custom domains are routed as they always were.
	VerifyDomains bool `toml:"verify_domains"`
}

// DeployConfig holds deployment resource configuration.
type DeployConfig struct {
	// CPU is the number of vCPUs (default 1).
	CPU int `toml:"cpu"`
	// MemoryMB is the memory allocation in megabytes (default 512).
	MemoryMB int `toml:"memory_mb"`
	// Port is the guest port the application listens on: 1 to 65535, default 8080
	// when it is not set.
	Port int `toml:"port"`
	// HealthPath is the path the health check requests. It is required, and for an
	// HTTP check it must start with "/". A TCP check does not request it.
	HealthPath string `toml:"health_path"`
	// ScaleToZero enables automatic shutdown of the app when idle (default false).
	ScaleToZero bool `toml:"scale_to_zero"`
	// Worker marks a background process: it listens on nothing, has no address and no
	// health check, and runs until it is stopped. port, health_path and the other
	// health settings do not apply to it, and it cannot be public or scale to zero.
	Worker bool `toml:"worker"`
	// Private marks the deployment as internal-only (no public relay, no Traefik route).
	// Default false (public).
	Private bool `toml:"private"`
	// HealthCheckType is the Nomad health check protocol: "http" or "tcp".
	// Empty string defaults to "http".
	HealthCheckType string `toml:"health_check_type"`
	// HealthCheckPort is the port used for health checks: 0 to 65535, where 0
	// means use the Port field.
	HealthCheckPort int `toml:"health_check_port"`
	// MinReplicas is the minimum number of replicas (default 1).
	MinReplicas int `toml:"min_replicas"`
	// MaxReplicas is the maximum number of replicas (default 1).
	MaxReplicas int `toml:"max_replicas"`
}

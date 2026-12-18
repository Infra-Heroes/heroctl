package cmd

import (
	"github.com/Infra-Heroes/heroctl/internal/toml"
)

const (
	initHealthHTTP = "http"
	initDBName     = "db"
	// initNetworkKeep leaves the project's outbound list as it is: no [network].
	initNetworkKeep = "unchanged"
	// initMaxReplicas only catches typing errors. What an organisation may run is
	// the API's to say, and the deploy reports it.
	initMaxReplicas = 100
)

// initAdvanced are the settings behind the question for advanced settings. The zero
// value writes nothing to hero.toml. [labels], the size of a single job and workers
// are left out: a starter is a server, and they are rare enough to add by hand.
type initAdvanced struct {
	Private         bool
	Domains         []string
	VerifyDomains   bool
	HealthCheckType string
	HealthCheckPort int
	MinReplicas     int
	MaxReplicas     int
	DBVersion       string
	DBSizeGB        int
	Volumes         []toml.VolumeConfig
	Jobs            []toml.JobConfig
	NetworkMode     string
	NetworkRules    []string
}

func askInitAdvanced(p initAsker, a *initAnswers) error {
	for _, ask := range []func(initAsker, *initAnswers) error{
		askInitAddress, askInitHealth, askInitReplicas, askInitDatabase, askInitVolumes, askInitJobs, askInitNetwork,
	} {
		if err := ask(p, a); err != nil {
			return err
		}
	}
	return nil
}

func askInitAddress(p initAsker, a *initAnswers) error {
	p.section("Advanced: address")
	private, err := p.yesNo("Private: no public address, only apps of the same project reach it", false)
	if err != nil {
		return err
	}
	if a.Private = private; private {
		return nil // custom domains need a public address
	}
	domains, err := p.list("Custom domains, for example www.example.org", checkInitDomain)
	if err != nil {
		return err
	}
	for _, d := range domains {
		if !initContains(a.Domains, d) {
			a.Domains = append(a.Domains, d)
		}
	}
	if len(a.Domains) == 0 {
		return nil
	}
	verify, err := p.yesNo("Require a DNS TXT record that proves the domains are yours (recommended)", true)
	if err != nil {
		return err
	}
	a.VerifyDomains = verify
	return nil
}

func askInitHealth(p initAsker, a *initAnswers) error {
	p.section("Advanced: health check")
	kind, err := p.choice("Health check type (http requests the path, tcp only connects)", []string{initHealthHTTP, "tcp"}, initHealthHTTP)
	if err != nil {
		return err
	}
	a.HealthCheckType = kind
	port, err := p.number("Health check port (0: the app's port)", 0, 0, toml.MaxPort)
	if err != nil {
		return err
	}
	a.HealthCheckPort = port
	return nil
}

func askInitReplicas(p initAsker, a *initAnswers) error {
	p.section("Advanced: replicas")
	lo, err := p.number("Replicas, at least", 1, 1, initMaxReplicas)
	if err != nil {
		return err
	}
	a.MinReplicas = lo
	hi, err := p.number("Replicas, at most (more than the minimum: scales with the load)", lo, lo, initMaxReplicas)
	if err != nil {
		return err
	}
	a.MaxReplicas = hi
	return nil
}

func askInitDatabase(p initAsker, a *initAnswers) error {
	if a.Database == "" {
		return nil
	}
	p.section("Advanced: database")
	version, err := p.text("Database version (empty: the platform's default)", "", checkInitDBVersion(a.Database))
	if err != nil {
		return err
	}
	a.DBVersion = version
	size, err := p.number("Database volume in GB", 5, 1, 1000)
	if err != nil {
		return err
	}
	a.DBSizeGB = size
	return nil
}

func askInitVolumes(p initAsker, a *initAnswers) error {
	p.section("Advanced: volumes")
	if a.MaxReplicas > 1 {
		p.note("No volumes: a volume attaches to one machine, and this app has up to %d replicas", a.MaxReplicas)
		return nil
	}
	mounts := map[string]bool{}
	entries, err := p.list("Volumes as NAME=/mount/path, for example data=/data", checkInitVolume)
	if err != nil {
		return err
	}
	for _, e := range entries {
		// The last word on a mount path wins, as with the variables.
		v, _ := initParseVolume(e)
		if mounts[v.Mount] {
			for i := range a.Volumes {
				if a.Volumes[i].Mount == v.Mount {
					a.Volumes[i] = v
				}
			}
			continue
		}
		mounts[v.Mount] = true
		a.Volumes = append(a.Volumes, v)
	}
	return nil
}

func askInitJobs(p initAsker, a *initAnswers) error {
	p.section("Advanced: scheduled jobs")
	question := "Add a scheduled job (the app's image with another command)"
	for {
		more, err := p.yesNo(question, false)
		if err != nil || !more {
			return err
		}
		job, err := askInitJob(p, a)
		if err != nil {
			return err
		}
		a.Jobs = append(a.Jobs, job)
		question = "Add another scheduled job"
	}
}

func askInitJob(p initAsker, a *initAnswers) (toml.JobConfig, error) {
	var j toml.JobConfig
	var err error
	if j.Name, err = p.text("Job name", initFreeJobName(a.Jobs), checkInitJob(a, func(j *toml.JobConfig, s string) { j.Name = s })); err != nil {
		return j, err
	}
	if j.Schedule, err = p.text("Schedule (minute hour day month weekday)", "0 3 * * *", checkInitJob(a, func(j *toml.JobConfig, s string) { j.Schedule = s })); err != nil {
		return j, err
	}
	if j.Timezone, err = p.text("Time zone", "UTC", checkInitTimezone); err != nil {
		return j, err
	}
	if j.Command, err = p.text("Command", "", checkInitJob(a, func(j *toml.JobConfig, s string) { j.Command = s })); err != nil {
		return j, err
	}
	j.Timeout, err = p.text("Stop a run after (1m to 24h)", "1h", checkInitJob(a, func(j *toml.JobConfig, s string) { j.Timeout = s }))
	return j, err
}

func askInitNetwork(p initAsker, a *initAnswers) error {
	p.section("Advanced: outbound network")
	mode, err := p.choice("Outbound connections of the whole project (allow: only the listed, deny: all but the listed)",
		[]string{initNetworkKeep, "allow", "deny"}, initNetworkKeep)
	if err != nil || mode == initNetworkKeep {
		return err
	}
	a.NetworkMode = mode
	question := "Destinations to deny, for example 10.0.0.0/8 or example.org:25"
	if mode == "allow" {
		question = "Destinations to allow, for example api.openai.com:443 (none: nothing outside the project is reachable)"
	}
	rules, err := p.list(question, checkInitRule)
	if err != nil {
		return err
	}
	a.NetworkRules = rules
	return nil
}

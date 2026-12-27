package cmd

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/Infra-Heroes/heroctl/internal/client"
	"github.com/Infra-Heroes/heroctl/internal/toml"
)

// checkHeroFile is the one validation of a hero.toml, shared by "heroctl
// validate" and "heroctl deploy": the file's syntax, unknown keys and invalid
// values (internal/toml), then what the command line adds to it: the app name's
// length, environment and label keys, the names of secrets, and the [network] rules. file is the name
// the messages use. The returned rules are the checked [network] rules.
// Warnings, which do not fail the check, go to w.
func checkHeroFile(w io.Writer, file string, r io.Reader) (*toml.HeroConfig, []client.EgressRule, error) {
	cfg, err := toml.ParseNamed(file, r)
	if err != nil {
		return nil, nil, err
	}
	for _, warning := range cfg.Warnings {
		_, _ = fmt.Fprintf(w, "Warning: %s\n", warning)
	}
	for _, d := range cfg.App.CustomDomains {
		if isApex(d) {
			_, _ = fmt.Fprintf(w, "Warning: %s is a bare domain; it cannot be a CNAME to %s. Use a subdomain such as www.%s.\n", d, strings.TrimSuffix(IngressHost, "."), d)
		}
	}
	var errs []error
	if err := validateAppName(cfg.App.Name); err != nil {
		errs = append(errs, fmt.Errorf("%s: [app] name: %w", file, err))
	}
	if err := validateEnv(cfg.Env); err != nil {
		errs = append(errs, fmt.Errorf("%s: [env]: %w", file, err))
	}
	if err := validateSecretRefs(cfg.Env); err != nil {
		errs = append(errs, fmt.Errorf("%s: [env]: %w", file, err))
	}
	if err := validateLabels(cfg.Labels); err != nil {
		errs = append(errs, fmt.Errorf("%s: [labels]: %w", file, err))
	}
	rules, err := networkRules(cfg.Network)
	if err != nil {
		errs = append(errs, fmt.Errorf("%s: %w", file, err))
	}
	if len(errs) > 0 {
		return nil, nil, errors.Join(errs...)
	}
	return cfg, rules, nil
}

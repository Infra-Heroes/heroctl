package cmd

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/Infra-Heroes/heroctl/internal/managed"
	"github.com/Infra-Heroes/heroctl/internal/toml"
)

// secretRef returns the name in a "secret:NAME" value of [env].
func secretRef(value string) (string, bool) { return strings.CutPrefix(value, "secret:") }

// validateSecretRefs checks the names of the secrets [env] refers to, by the rule the API
// refuses them with when it deploys.
func validateSecretRefs(env map[string]string) error {
	var bad []error
	for _, key := range sortedKeys(env) {
		if name, ok := secretRef(env[key]); ok && !initKeyRe.MatchString(name) {
			bad = append(bad, fmt.Errorf("%s refers to the secret %q, which is not a secret name: it must start with a letter or underscore and contain only letters, digits and underscores (at most 128)", key, name))
		}
	}
	return errors.Join(bad...)
}

// checkAgainstProject checks what only the project knows: that the secrets and volumes
// hero.toml refers to are there. The names are what the deploy would stop on.
func checkAgainstProject(ctx context.Context, deps *Deps, file, projectName string, cfg *toml.HeroConfig) error {
	project, err := resolveProject(ctx, deps, projectName)
	if err != nil {
		return err
	}
	var problems []error
	wanted := map[string][]string{} // secret -> the variables that use it
	for _, key := range sortedKeys(cfg.Env) {
		if name, ok := secretRef(cfg.Env[key]); ok {
			wanted[name] = append(wanted[name], key)
		}
	}
	// The deploy creates these itself, together with the database.
	for _, d := range cfg.Databases {
		n := managed.NamesFor(cfg.App.Name, d.Name)
		delete(wanted, n.PasswordKey)
		delete(wanted, n.URLKey)
	}
	if len(wanted) > 0 {
		secrets, err := deps.Client.ListSecrets(ctx, project.ID)
		if err != nil {
			return fmt.Errorf("list secrets: %w", err)
		}
		for _, s := range secrets {
			delete(wanted, s.Key)
		}
		names := make([]string, 0, len(wanted))
		for n := range wanted {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			problems = append(problems, fmt.Errorf("%s: [env] %s: project %q has no secret %s; set it with: heroctl secrets set %s --project %s",
				file, strings.Join(wanted[n], ", "), projectName, n, n, projectName))
		}
	}
	_, missing, err := volumeSizes(ctx, deps, project.ID, cfg)
	if err != nil {
		return err
	}
	for _, v := range missing {
		problems = append(problems, fmt.Errorf("%s: [[volumes]] %s: project %q has no such volume; create it with: heroctl volumes create %s --size <gb> --project %s",
			file, v, projectName, v, projectName))
	}
	return errors.Join(problems...)
}

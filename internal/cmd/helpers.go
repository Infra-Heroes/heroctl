package cmd

import (
	"context"
	"fmt"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// mayCreateProjects reports whether the caller may create projects in the
// organisation they act in: owners and admins may, plain members may not. When
// the role cannot be read the answer is yes, and hero-api decides.
func mayCreateProjects(ctx context.Context, deps *Deps) bool {
	orgs, err := deps.Client.ListMyOrgs(ctx)
	if err != nil {
		return true
	}
	for _, o := range orgs {
		if o.Current {
			return o.Role != "member"
		}
	}
	return true
}

// resolveProject looks up a project by name and returns it.
// Returns a descriptive error if not found.
func resolveProject(ctx context.Context, deps *Deps, projectName string) (*client.Project, error) {
	projects, err := deps.Client.ListProjects(ctx)
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	for i := range projects {
		if projects[i].Name == projectName {
			return &projects[i], nil
		}
	}
	names := make([]string, len(projects))
	for i := range projects {
		names[i] = projects[i].Name
	}
	return nil, projectNotFound(projectName, names, mayCreateProjects(ctx, deps))
}

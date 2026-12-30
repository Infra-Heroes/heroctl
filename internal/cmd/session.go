package cmd

import (
	"errors"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/auth"
	"github.com/Infra-Heroes/heroctl/internal/build"
	"github.com/Infra-Heroes/heroctl/internal/client"
	"github.com/Infra-Heroes/heroctl/internal/workspace"
)

// session turns the root's flags, the environment and the active workspace into the
// client every command uses.
type session struct {
	deps                            *Deps
	token, approval, workspace, org string
}

// open picks the workspace and with it the server. It needs no login.
func (s *session) open(cmd *cobra.Command) (workspace.Workspace, error) {
	ws, err := activateWorkspace(cmd, s.workspace)
	if err != nil {
		return ws, err
	}
	s.deps.ServerURL = build.ServerURL
	if ws.Server != "" {
		s.deps.ServerURL = ws.Server
	}
	if envURL := os.Getenv("HERO_API_URL"); envURL != "" {
		s.deps.ServerURL = envURL
	}
	return ws, nil
}

// connect loads the login and makes the client.
func (s *session) connect(cmd *cobra.Command, ws workspace.Workspace) error {
	// HERO_TOKEN lets an MCP client or CI hand over a token without
	// putting it on the command line, where every process can read it.
	if s.token == "" {
		s.token = os.Getenv("HERO_TOKEN")
	}
	if s.token != "" {
		s.deps.Token = &auth.Token{
			AccessToken: s.token,
			TokenType:   "Bearer",
			Expiry:      time.Now().Add(365 * 24 * time.Hour),
		}
	} else {
		tok, err := auth.Load()
		if err != nil {
			return err
		}
		s.deps.Token = tok
	}
	if s.approval == "" {
		s.approval = os.Getenv("HERO_APPROVAL")
	}
	c := client.New(s.deps.ServerURL, build.AuthDomain, build.ClientID, s.deps.Token)
	c.SetApproval(s.approval)
	if err := selectOrg(cmd.Context(), c, s.org, ws.Org); err != nil {
		return err
	}
	s.deps.Client = c
	return nil
}

// login is open and connect, for a command that runs without a login and turns out to
// need one: deploy once hero.toml is checked, validate with --project, and the completion
// of names.
func (s *session) login(cmd *cobra.Command) error {
	ws, err := s.open(cmd)
	if err != nil {
		return err
	}
	return s.connect(cmd, ws)
}

// ensureClient makes sure there is a client, logging in if the command did not need to.
func (d *Deps) ensureClient(cmd *cobra.Command) error {
	if d.Client != nil {
		return nil
	}
	if d.login == nil {
		return errors.New("not logged in")
	}
	return d.login(cmd)
}

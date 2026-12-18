package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/toml"
)

// heroctl init writes a starter app for an existing Infra-Heroes project: everything a
// deployable app needs next to its code. The project is chosen with --project; it only
// shapes the printed instructions, the README and the GitHub workflows, and is never
// stored (hero.toml has no project key). Without it the starter has no workflows and
// the instructions use a <project> placeholder.
// It never talks to the API and never overwrites a file that is already there.

// initNoWorkspaceProject marks a command whose --project must not be filled from the
// active workspace: the project of a starter is written into files, so only an explicit
// choice may end up there.
const initNoWorkspaceProject = "heroctl/no-workspace-project"

var initNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,38}[a-z0-9]$|^[a-z0-9]$`)

func initCmd(deps *Deps) *cobra.Command {
	var name, lang, project string
	var force, noGit, ask, plain, existing bool

	cmd := &cobra.Command{
		Use:         "init [directory]",
		Short:       "Create a starter app, or set up an existing one with --existing",
		Annotations: map[string]string{initNoWorkspaceProject: "true"},
		Long: `Creates a starter app in a directory (default: the current one), ready for its first deploy
to an existing Infra-Heroes project:

  hero.toml                      the deployment: size, port, health check, environment
  Dockerfile, .dockerignore      a small image for the chosen language
  a hello-world server           with /healthz, standard library only
  README.md                      how to deploy and develop
  .pre-commit-config.yaml        whitespace, YAML/TOML, private-key and Dockerfile checks
  .gitignore
  .github/workflows/             with --project: deploy.yml (deploy on push) and preview.yml
                                 (pull requests), both targeting that project

and runs git init unless it is already a repository. Existing files are never overwritten
unless you pass --force. Nothing is sent anywhere; the project is not stored, it only
appears in the printed instructions, the README and the workflows. Without --project the
instructions say <project>, and "heroctl ci github --project <project> --preview" writes
the workflows later. Languages: static, go, node, python.

With --interactive (-i) init asks for the settings of hero.toml instead: name, language,
project, vCPUs, memory, port, health check path, scale to zero, environment variables,
the names of secrets and a database; on request also the advanced ones: private, custom
domains, health check type and port, replicas, database version and size, volumes,
scheduled jobs and the outbound network. Taking every default gives what init writes
without -i. Secret values are never asked for or written; init prints the heroctl secrets
set command for each. It also shows what the app will cost; for that it reads the public
price list, and works without it when offline.

In a terminal -i opens a full-screen form: it shows the hero.toml as it grows, esc goes
back to the question before, and nothing is written until you confirm at the end. With
--plain, --json, TERM=dumb or input from a pipe the questions come line by line.

Already have an app? Run init --existing in its directory. It reads the files, finds the
language, the port and the health check path and writes only hero.toml and, when there is
none, a Dockerfile with a .dockerignore. It says where it found each value; look at them
before you deploy. It never overwrites a file, runs nothing of the app and sends nothing.
It knows Go, Node (also Next.js and sites built with Vite, Astro or Create React App),
Python (FastAPI, Flask, Django) and plain HTML; with a Dockerfile of your own any language.

  heroctl init my-app --lang go --project my-project
  heroctl init --lang python          in the current directory
  heroctl init my-app -i              asks for the settings
  heroctl init --existing             sets up the app in the current directory`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := "."
			if len(args) == 1 {
				dir = args[0]
			}
			abs, err := filepath.Abs(dir)
			if err != nil {
				return err
			}
			if name == "" {
				name = initSafeName(filepath.Base(abs))
			}
			if !initNameRe.MatchString(name) {
				return fmt.Errorf("--name %q must be lower case letters, digits and hyphens (1 to 40 characters)", name)
			}
			if existing {
				if err := checkExistingFlags(cmd); err != nil {
					return err
				}
				if project != "" && !ciProjectRe.MatchString(project) {
					return fmt.Errorf("--project %q is not a project name (letters, digits, '.', '_' and '-')", project)
				}
				return runInitExisting(cmd, dir, abs, name, project)
			}
			tmpl, ok := initTemplates[lang]
			if !ok {
				return fmt.Errorf("--lang %q is not one of: %s", lang, strings.Join(initLanguages(), ", "))
			}

			if project != "" && !ciProjectRe.MatchString(project) {
				return fmt.Errorf("--project %q is not a project name (letters, digits, '.', '_' and '-')", project)
			}

			var answers *initAnswers
			if ask {
				a, err := runInitQuestions(cmd, deps, plain, name, lang, project)
				if err != nil {
					return err
				}
				answers = &a
				name, lang, project, tmpl = a.Name, a.Lang, a.Project, initTemplates[a.Lang]
			}

			files := initFiles(name, project, tmpl)
			if answers != nil {
				initApplyAnswers(files, tmpl, *answers)
			}
			// The generated hero.toml has to be one the CLI itself accepts.
			if _, err := toml.Parse(strings.NewReader(files["hero.toml"])); err != nil {
				return fmt.Errorf("internal error: the generated hero.toml is invalid: %w", err)
			}

			if !force {
				var clashes []string
				for rel := range files {
					if _, err := os.Stat(filepath.Join(abs, rel)); err == nil {
						clashes = append(clashes, rel)
					}
				}
				if len(clashes) > 0 {
					sort.Strings(clashes)
					return fmt.Errorf("these files exist already: %s (use --force to overwrite them, or --existing to set up the app that is here)", strings.Join(clashes, ", "))
				}
			}

			names := make([]string, 0, len(files))
			for rel := range files {
				names = append(names, rel)
			}
			sort.Strings(names)
			progress := progressOut(cmd)
			result := initJSON{Name: name, Lang: lang, Directory: abs, Project: strOrNil(project), Files: []string{}}
			// A failure after the first file leaves part of a starter behind: the result then
			// says which files were written.
			fail := func(err error) error {
				if jsonMode(cmd) && len(result.Files) > 0 {
					msg := err.Error()
					result.Error = &msg
					if werr := writeJSON(cmd, result); werr != nil {
						return werr
					}
				}
				return err
			}
			for _, rel := range names {
				path := filepath.Join(abs, rel)
				// The files are copied into the app's image and read there by a non-root
				// user (nginx, USER node, USER app), so they must be world-readable.
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { // #nosec G301 -- starter directories must be traversable by the image's non-root user
					return fail(err)
				}
				if err := os.WriteFile(path, []byte(files[rel]), 0o644); err != nil { // #nosec G306 -- starter source files must be readable by the image's non-root user
					return fail(err)
				}
				// WriteFile keeps the mode of a file that exists (--force) and applies the
				// umask to a new one; set the mode itself so both end up 0644.
				if err := os.Chmod(path, 0o644); err != nil { // #nosec G302 -- starter source files must be readable by the image's non-root user
					return fail(err)
				}
				result.Files = append(result.Files, filepath.ToSlash(rel))
				_, _ = fmt.Fprintf(progress, "Wrote %s\n", rel)
			}

			if !noGit {
				if _, err := os.Stat(filepath.Join(abs, ".git")); err != nil {
					if git, lookErr := exec.LookPath("git"); lookErr == nil {
						c := exec.CommandContext(cmd.Context(), git, "init", "-q") // #nosec G204 -- fixed program and arguments
						c.Dir = abs
						if out, runErr := c.CombinedOutput(); runErr != nil {
							_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "git init failed: %v: %s\n", runErr, strings.TrimSpace(string(out)))
						} else {
							result.GitInitialized = true
							_, _ = fmt.Fprintln(progress, "Ran git init")
						}
					}
				}
			}

			out := progress
			_, _ = fmt.Fprintln(out, "\nNext:")
			if dir != "." {
				_, _ = fmt.Fprintf(out, "  cd %s\n", dir)
			}
			if project == "" {
				_, _ = fmt.Fprint(out, "  heroctl login\n  heroctl deploy --project <project>\n\n")
				_, _ = fmt.Fprint(out, "<project> is the name of an existing Infra-Heroes project (see: heroctl projects list).\n")
			} else {
				_, _ = fmt.Fprintf(out, "  heroctl login\n  heroctl deploy --project %s\n", project)
			}
			if answers != nil {
				printInitPreparation(out, *answers)
				if cost := initCostLine(initPricing(cmd.Context(), deps), files["hero.toml"]); cost != "" {
					_, _ = fmt.Fprintf(out, "\nCost: %s (see: heroctl estimate).\n", cost)
				}
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, result)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "App name (default: the directory name)")
	cmd.Flags().StringVar(&project, "project", "", "Existing Infra-Heroes project the app deploys to; used in the instructions, README and GitHub workflows only (default: none, no workflows)")
	cmd.Flags().StringVar(&lang, "lang", "static", "Language of the starter app: "+strings.Join(initLanguages(), ", "))
	cmd.Flags().BoolVar(&force, "force", false, "Overwrite files that exist already")
	cmd.Flags().BoolVar(&noGit, "no-git", false, "Do not run git init")
	cmd.Flags().BoolVarP(&ask, "interactive", "i", false, "Ask for the settings of hero.toml (size, port, health check, variables, secrets, database, advanced)")
	cmd.Flags().BoolVar(&plain, "plain", false, "With -i: ask line by line instead of in a full-screen form")
	cmd.Flags().BoolVar(&existing, "existing", false, "Set up the app that is already in the directory: write only hero.toml and a missing Dockerfile")
	return withJSON(cmd, "one object: name, lang, directory (absolute), project (null: none), files (what was written, relative to the directory) and\n"+
		"git_initialized (whether this run ran git init). If it fails after it wrote some files, they are in the result, with an error. The\n"+
		"file names and the next steps go to stderr. With --existing there is also detected: reason, port, port_source, health_path and\n"+
		"health_source (null: none found), dockerfile (written or kept); lang is then docker when only a Dockerfile told.")
}

func initLanguages() []string {
	langs := make([]string, 0, len(initTemplates))
	for l := range initTemplates {
		langs = append(langs, l)
	}
	sort.Strings(langs)
	return langs
}

// initSafeName turns a directory name into an app name: lower case, hyphens for anything else.
func initSafeName(base string) string {
	var b strings.Builder
	lastHyphen := true
	for _, r := range strings.ToLower(base) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastHyphen = false
		case !lastHyphen:
			b.WriteByte('-')
			lastHyphen = true
		}
	}
	name := strings.Trim(b.String(), "-")
	if len(name) > 40 {
		name = strings.Trim(name[:40], "-")
	}
	if name == "" {
		return "my-app"
	}
	return name
}

// initFiles is every file of a starter app, by relative path. The project, when given,
// must already be valid (ciProjectRe): it goes straight into the workflow YAML. Without
// one there are no workflow files.
func initFiles(name, project string, t initTemplate) map[string]string {
	fill := strings.NewReplacer("@NAME@", name, "@PORT@", fmt.Sprint(t.port))
	heroToml := initHeroToml
	if t.heroToml != "" {
		heroToml = t.heroToml
	}
	readme := initReadmeFor(project)
	if t.readme != "" {
		readme = agentReadmeFor(t.readme, project)
	}
	files := map[string]string{
		"hero.toml":               fill.Replace(heroToml),
		"Dockerfile":              t.dockerfile,
		".dockerignore":           t.ignore,
		".gitignore":              initGitignore,
		"README.md":               fill.Replace(readme),
		".pre-commit-config.yaml": initPreCommit,
	}
	if project != "" {
		files[filepath.Join(".github", "workflows", "deploy.yml")] = ciWorkflow(deployWorkflow, project, "main", "")
		files[filepath.Join(".github", "workflows", "preview.yml")] = ciWorkflow(previewWorkflow, project, "main", "")
	}
	for rel, content := range t.source {
		files[rel] = fill.Replace(content)
	}
	return files
}

// agentReadmeFor fills in the project of an agent starter's README.
func agentReadmeFor(readme, project string) string {
	if project == "" {
		return strings.NewReplacer("@PROJECT@", "<project>", "@PROJECTNOTE@", initProjectNote).
			Replace(readme + "\n## Deploy from CI\n\n" + initReadmeCINoWorkflows)
	}
	return strings.NewReplacer("@PROJECT@", project, "@PROJECTNOTE@", "").
		Replace(readme + "\n## Deploy from CI\n\n" + initReadmeCIWorkflows)
}

// initReadmeFor is the README with @NAME@ still to fill in.
func initReadmeFor(project string) string {
	if project == "" {
		return strings.NewReplacer("@PROJECT@", "<project>", "@PROJECTNOTE@", initProjectNote).
			Replace(initReadmeRun + initReadmeCINoWorkflows + initReadmeDevelop)
	}
	return strings.NewReplacer("@PROJECT@", project, "@PROJECTNOTE@", "").
		Replace(initReadmeRun + initReadmeCIWorkflows + initReadmeDevelop)
}

package cmd

import (
	"strings"
	"testing"
)

func TestWhatWasTypedWrongIsNamed(t *testing.T) {
	for name, tc := range map[string]struct {
		args []string
		want []string
		not  string
	}{
		"both arguments missing": {[]string{"members", "set-role"}, []string{"missing <principalID> and <admin|member>", "Usage:\n  heroctl members set-role"}, "arg(s)"},
		"the second missing":     {[]string{"members", "set-role", "u1"}, []string{"missing <admin|member>"}, "principalID> and"},
		"a word, no placeholder": {[]string{"deployments", "console-access", "web"}, []string{"missing on|off"}, "arg(s)"},
		"one too many":           {[]string{"logs", "web", "api"}, []string{`did not expect "api"`, "heroctl logs <app>"}, "arg(s)"},
		"more than it can take":  {[]string{"validate", "a.toml", "b.toml"}, []string{`did not expect "b.toml"`}, "arg(s)"},
		"takes none":             {[]string{"version", "web"}, []string{`heroctl version takes no arguments, got "web"`}, "unknown command"},
		"a typo in a flag":       {[]string{"logs", "web", "--projekt", "p"}, []string{"unknown flag: --projekt", "Did you mean this?\n\t--project"}, ""},
		"an unknown flag":        {[]string{"deploy", "--colour", "red"}, []string{"unknown flag: --colour", "heroctl deploy --help"}, "Did you mean"},
		"a value that is no number": {[]string{"volumes", "create", "v", "--size", "abc", "--project", "p"},
			[]string{`"abc"`, "heroctl volumes create --help"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			got := runRoot(t, tc.args...).Error()
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Errorf("%q does not contain %q", got, want)
				}
			}
			if tc.not != "" && strings.Contains(got, tc.not) {
				t.Errorf("%q still says %q", got, tc.not)
			}
		})
	}
}

func TestAMissingProjectSaysWhereToFindOne(t *testing.T) {
	t.Setenv("HERO_TOKEN", "x")
	got := runRoot(t, "logs", "web").Error()
	for _, want := range []string{"missing --project", "heroctl projects list", "heroctl workspace set"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q does not contain %q", got, want)
		}
	}
	if got := runRoot(t, "volumes", "create", "v").Error(); !strings.Contains(got, "--project") || !strings.Contains(got, "--size") {
		t.Errorf("not every missing flag is named: %q", got)
	}
}

// A typo below a group printed the help and exited 0.
func TestAnUnknownSubcommandIsAnError(t *testing.T) {
	for line, want := range map[string]string{
		"deployments lst": "\theroctl deployments list",
		"volumes xyzzy":   "heroctl volumes --help",
	} {
		err := checkSubcommand(newRootCmd(), strings.Fields(line))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", line, err, want)
		}
	}
	for _, line := range []string{"", "deployments", "deployments --help", "deployments help", "deployments list", "deployments list --project p",
		"logs web", "xyzzy", "--workspace w deployments list", "completion bash"} {
		if err := checkSubcommand(newRootCmd(), strings.Fields(line)); err != nil {
			t.Errorf("%q: %v", line, err)
		}
	}
}

func TestAnUnknownProjectNamesTheOnesThereAre(t *testing.T) {
	many := strings.Fields("a1 b2 c3 d4 e5 f6 g7 h8 i9")
	for name, tc := range map[string]struct {
		typed    string
		existing []string
		want     string
	}{
		"typo":  {"shpo", []string{"blog", "shop"}, "Did you mean shop?"},
		"other": {"xyzzy", []string{"shop", "blog"}, "Your projects: blog, shop."},
		"none":  {"shop", nil, "no projects yet"},
		"many":  {"xyzzy", many, "heroctl projects list"},
	} {
		got := projectNotFound(tc.typed, tc.existing, true).Error()
		if !strings.Contains(got, tc.want) || !strings.Contains(got, "heroctl projects create "+tc.typed) {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestEditDistance(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want int
	}{{"", "abc", 3}, {"abc", "", 3}, {"list", "list", 0}, {"lst", "list", 1}, {"projekt", "project", 1}, {"kitten", "sitting", 3}} {
		if got := editDistance(tc.a, tc.b); got != tc.want {
			t.Errorf("%s/%s = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
	if alike("app", "db") || alike("x", "y2") || !alike("memory", "memory-mb") {
		t.Error("alike is off")
	}
}

func TestAnUnknownAppSaysHowToSeeTheApps(t *testing.T) {
	err := withHint(newRootCmd(), errText(`logs: no deployment found for app "web"`))
	if !strings.Contains(err.Error(), "heroctl deployments list") {
		t.Errorf("%v", err)
	}
}

type errText string

func (e errText) Error() string { return string(e) }

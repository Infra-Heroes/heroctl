package toml

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
)

// sectionTypes maps the structured sections of hero.toml to the struct that
// decides which keys they know. [env] and [labels] are free-form on purpose: their
// keys are the user's own and are never checked here.
var sectionTypes = map[string]reflect.Type{
	"app":       reflect.TypeOf(AppConfig{}),
	"deploy":    reflect.TypeOf(DeployConfig{}),
	"volumes":   reflect.TypeOf(VolumeConfig{}),
	"databases": reflect.TypeOf(DatabaseConfig{}),
	"jobs":      reflect.TypeOf(JobConfig{}),
	"network":   reflect.TypeOf(NetworkConfig{}),
}

// removedKeys are keys heroctl once read and the platform dropped. A file that
// still has one deployed fine before, so it is a warning, not an error: the key
// is ignored. The value says what to do instead.
var removedKeys = map[string]string{
	"deploy.public": "every web app is public now; set private = true for an app without a public address",
}

// tomlKeys lists the keys a struct reads, from its toml tags.
func tomlKeys(t reflect.Type) []string {
	var keys []string
	for i := 0; i < t.NumField(); i++ {
		tag, _, _ := strings.Cut(t.Field(i).Tag.Get("toml"), ",")
		if tag != "" && tag != "-" {
			keys = append(keys, tag)
		}
	}
	sort.Strings(keys)
	return keys
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// checkUnknownKeys reports every key of the decoded document that HeroConfig does
// not read. A key that is silently ignored, such as a port written under [app] or
// memory_mb misspelled, leaves the app on its default and the deploy waiting for a
// health check that can never pass, so it is an error, not a warning.
func (c *checker) checkUnknownKeys(doc map[string]any) {
	top := tomlKeys(reflect.TypeOf(HeroConfig{}))
	for _, k := range sortedKeys(doc) {
		if !contains(top, k) {
			c.unknownKey(k, "", k, top)
			continue
		}
		typ, structured := sectionTypes[k]
		if !structured {
			continue // [env] and [labels]
		}
		switch v := doc[k].(type) {
		case map[string]any:
			c.checkSectionKeys(k, k, typ, v)
		case []any:
			for i, el := range v {
				if m, ok := el.(map[string]any); ok {
					c.checkSectionKeys(fmt.Sprintf("%s[%d]", k, i), k, typ, m)
				}
			}
		}
	}
}

func (c *checker) checkSectionKeys(path, section string, typ reflect.Type, m map[string]any) {
	known := tomlKeys(typ)
	for _, k := range sortedKeys(m) {
		if hint, removed := removedKeys[section+"."+k]; removed {
			c.warnf("%s.%s is no longer supported and is ignored: %s", path, k, hint)
			continue
		}
		if !contains(known, k) {
			c.unknownKey(path+"."+k, section, k, known)
		}
	}
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// unknownKey records one unknown key. path is the full dotted key, section the
// table it sits in ("" at the top of the file), key its last element and known the
// keys that table supports.
func (c *checker) unknownKey(path, section, key string, known []string) {
	// A key of [app] or [deploy] written in the wrong place: say where it goes.
	for _, home := range []string{"app", "deploy"} {
		if home == section || !contains(tomlKeys(sectionTypes[home]), key) {
			continue
		}
		if section == "" {
			c.errf("unknown key %s: %s belongs under [%s], not at the top of the file", path, key, home)
		} else {
			c.errf("unknown key %s: %s belongs under [%s], not %s", path, key, home, tableName(section))
		}
		return
	}
	where := "at the top of the file"
	if section != "" {
		where = "in [" + section + "]"
	}
	if s := nearest(key, known); s != "" {
		c.errf("unknown key %s: did you mean %s? (supported %s: %s)", path, s, where, strings.Join(known, ", "))
		return
	}
	c.errf("unknown key %s: not a supported key %s (supported: %s)", path, where, strings.Join(known, ", "))
}

// tableName writes a section as the file does: [deploy], [[jobs]].
func tableName(section string) string {
	switch section {
	case "volumes", "databases", "jobs":
		return "[[" + section + "]]"
	}
	return "[" + section + "]"
}

// nearest returns the supported key closest to key, or "" when none is close.
// Case and "-" versus "_" do not count as a difference; a swap of two letters
// counts as one.
func nearest(key string, known []string) string {
	norm := func(s string) string { return strings.ReplaceAll(strings.ToLower(s), "-", "_") }
	k := norm(key)
	limit := len(k) / 3
	if limit < 1 {
		limit = 1
	}
	if limit > 3 {
		limit = 3
	}
	best, bestDist := "", limit+1
	for _, cand := range known {
		if d := editDistance(k, norm(cand)); d < bestDist {
			best, bestDist = cand, d
		}
	}
	return best
}

// editDistance is the optimal-string-alignment distance: insertions, deletions,
// substitutions and swaps of neighbouring letters.
func editDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	d := make([][]int, len(ra)+1)
	for i := range d {
		d[i] = make([]int, len(rb)+1)
		d[i][0] = i
	}
	for j := range d[0] {
		d[0][j] = j
	}
	for i := 1; i <= len(ra); i++ {
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			d[i][j] = min(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+cost)
			if i > 1 && j > 1 && ra[i-1] == rb[j-2] && ra[i-2] == rb[j-1] {
				d[i][j] = min(d[i][j], d[i-2][j-2]+1)
			}
		}
	}
	return d[len(ra)][len(rb)]
}

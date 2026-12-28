package codex

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

// distrust is the option that marks the working directory and every directory above it as
// not trusted, for one run. Codex starts the tool servers and hooks that a trusted project
// has in .codex/config.toml, and starts them outside the sandbox. The person may trust the
// project for their own work, but an agent can have written that file in an earlier run.
//
// Codex asks for the trust of each directory between the working directory and the root of
// the project by its real path and then by the path as given. The first entry decides, so
// each of them needs its own one here. The option goes before the settings of the person.
func distrust(cwd string) (string, error) {
	starts := []string{filepath.Clean(cwd)}
	if p, err := filepath.EvalSymlinks(cwd); err == nil {
		starts = append(starts, p)
	}
	if p, err := diskPath(cwd); err == nil && filepath.IsAbs(p) {
		starts = append(starts, p)
	}
	var dirs []string
	for _, d := range starts {
		if !utf8.ValidString(d) {
			return "", errors.New("the path of the working directory is not valid UTF-8")
		}
		for {
			if !slices.Contains(dirs, d) {
				dirs = append(dirs, d)
			}
			up := filepath.Dir(d)
			if up == d {
				break
			}
			d = up
		}
	}
	var b strings.Builder
	for i, d := range dirs {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(tomlString(d) + `={trust_level="untrusted"}`)
	}
	return "projects={" + b.String() + "}", nil
}

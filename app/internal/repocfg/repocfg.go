// Package repocfg is the repositories section: the settings of each repo under the repos dir.
package repocfg

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

type (
	// Config maps a repo's path under the repos dir to its settings.
	Config map[string]Repo

	// Repo is what the site sets for one repo.
	Repo struct {
		Worktree Worktree `json:"worktree,omitzero" yaml:"worktree,omitempty" doc:"how a new worktree of the repo is set up"`
		Make     Make     `json:"make,omitzero"     yaml:"make,omitempty"     doc:"the repo's own make settings"`
		Docker   Docker   `json:"docker,omitzero"   yaml:"docker,omitempty"   doc:"how the repo's steps use docker"`
	}

	// Worktree: Setup, when set, makes the first Copy name instead of copying it (a `make TARGET` only where the Makefile has it).
	Worktree struct {
		Copy    []string   `json:"copy,omitempty"    yaml:"copy,omitempty"    doc:"ignored names copied in, joined with .worktreeinclude"`
		Setup   []string   `json:"setup,omitempty"   yaml:"setup,omitempty"   doc:"argv that remakes copy[0] when missing or older than after"`
		After   string     `json:"after,omitempty"   yaml:"after,omitempty"   doc:"the file the first copy name's age is compared with"`
		Refresh [][]string `json:"refresh,omitempty" yaml:"refresh,omitempty" doc:"argv lists run in a moved checkout; set per repo only"`
		Mirror  []Mirror   `json:"mirror,omitempty"  yaml:"mirror,omitempty"  doc:"ignored dirs replaced from a dir under the repos dir"`
	}

	// Mirror: the ignored dir Path of the repo is replaced in a worktree by the dir From under the repos dir.
	Mirror struct {
		Path string `json:"path" yaml:"path" doc:"the ignored dir inside the repo"`
		From string `json:"from" yaml:"from" doc:"the dir under the repos dir that replaces it"`
	}

	Make struct {
		Targets   []string `json:"targets,omitempty"    yaml:"targets,omitempty"    doc:"the repo's extra targets for patrol make"`
		DiffTests []string `json:"diff_tests,omitempty" yaml:"diff_tests,omitempty" doc:"targets whose FILTER takes JS/TS test paths"`
	}

	Docker struct {
		Without bool `json:"without,omitempty" yaml:"without,omitempty" doc:"true runs the repo's steps without waiting for docker"`
	}
)

var (
	ErrConfig = errors.New("repositories config")

	plainTarget = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
)

// PlainTarget says t is a Makefile target name patrol runs: lower-case letters, digits and dashes.
func PlainTarget(t string) bool { return plainTarget.MatchString(t) }

// Validate refuses a path outside the repos dir, a bad worktree setting and a target that is no plain name.
func (c Config) Validate() error {
	for repo := range c {
		r := c[repo]
		if !filepath.IsLocal(repo) {
			return fmt.Errorf("%w: %s is not a path under the repos dir", ErrConfig, repo)
		}

		if err := r.Worktree.Validate(); err != nil {
			return fmt.Errorf("%w: %s: worktree: %w", ErrConfig, repo, err)
		}

		if i := slices.IndexFunc(r.Make.Targets, func(t string) bool { return !PlainTarget(t) }); i >= 0 {
			return fmt.Errorf("%w: %s: tasks.make.targets: %q is not a plain target name", ErrConfig, repo, r.Make.Targets[i])
		}

		if i := slices.IndexFunc(r.Make.DiffTests, func(t string) bool { return !PlainTarget(t) }); i >= 0 {
			return fmt.Errorf("%w: %s: tasks.make.diff_tests: %q is not a plain target name", ErrConfig, repo, r.Make.DiffTests[i])
		}
	}

	return nil
}

func (w *Worktree) Validate() error {
	for _, f := range append([]string{w.After}, w.Copy...) {
		if f != "" && !filepath.IsLocal(f) {
			return fmt.Errorf("%q is not a path inside the repo", f)
		}
	}

	if len(w.Setup) > 0 && len(w.Copy) == 0 {
		return errors.New("setup needs copy, whose first name it makes")
	}

	for _, argv := range w.Refresh {
		if len(argv) == 0 {
			return errors.New("refresh holds an empty command")
		}
	}

	for _, m := range w.Mirror {
		if !filepath.IsLocal(m.Path) {
			return fmt.Errorf("mirror path %q is not a path inside the repo", m.Path)
		}

		if !filepath.IsLocal(m.From) {
			return fmt.Errorf("mirror from %q is not a path under the repos dir", m.From)
		}
	}

	return nil
}

// Of is the settings of the repo at path repo under the repos dir; none for an unlisted one.
func (c Config) Of(repo string) Repo {
	repo = path.Clean(repo)

	for k := range c {
		if path.Clean(k) == repo {
			return c[k]
		}
	}

	return Repo{}
}

// At is the listed repo holding dir, a checkout or any directory under it, a worktree included; repos and dir are
// resolved absolute paths.
func (c Config) At(repos, dir string) (repo string, ok bool) {
	rel, err := filepath.Rel(repos, dir)
	if err != nil || !filepath.IsLocal(rel) {
		return "", false
	}

	rel = filepath.ToSlash(rel)

	for k := range c {
		k = path.Clean(k)
		if (rel == k || strings.HasPrefix(rel, k+"/")) && len(k) > len(repo) {
			repo, ok = k, true
		}
	}

	return repo, ok
}

// Targets are the make targets of every repo, each once.
func (c Config) Targets() []string {
	var out []string

	for k := range c {
		for _, t := range c[k].Make.Targets {
			if !slices.Contains(out, t) {
				out = append(out, t)
			}
		}
	}

	slices.Sort(out)

	return out
}

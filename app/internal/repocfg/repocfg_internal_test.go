package repocfg

import (
	"errors"
	"path/filepath"
	"testing"

	"patrol/internal/config"
)

func read(t *testing.T, doc string) (Config, error) {
	t.Helper()

	y := &config.YAML{Data: []byte(doc), Strict: true}

	c, err := config.ReadOptional(y, "repositories", new(Config))
	if err != nil {
		return nil, err
	}

	return *c, nil
}

func TestConfig(t *testing.T) {
	t.Parallel()

	c, err := read(t, `repositories:
  grp/svc:
    worktree: {refresh: [[make, env]], mirror: [{path: .claude/rules/acme, from: grp/acme/rules}]}
    make: {targets: [check], diff_tests: [check]}
    docker: {without: true}
`)
	if err != nil {
		t.Fatal(err)
	}

	r := c.Of("grp/svc/")
	if len(r.Worktree.Refresh) != 1 || r.Worktree.Mirror[0] != (Mirror{Path: ".claude/rules/acme", From: "grp/acme/rules"}) || r.Make.Targets[0] != "check" || len(r.Make.DiffTests) != 1 || !r.Docker.Without {
		t.Errorf("Of = %+v", r)
	}

	if got := c.Of("grp/other"); got.Docker.Without || got.Make.Targets != nil {
		t.Errorf("Of unlisted = %+v, want none", got)
	}

	for name, doc := range map[string]string{
		"non-local path":        "repositories: {../x: {docker: {without: true}}}",
		"absolute path":         "repositories: {/x: {docker: {without: true}}}",
		"bad target":            "repositories: {grp/svc: {make: {targets: [Check]}}}",
		"target path":           "repositories: {grp/svc: {make: {targets: ['a/b']}}}",
		"bad diff test":         "repositories: {grp/svc: {make: {diff_tests: ['a/b']}}}",
		"setup no copy":         "repositories: {grp/svc: {worktree: {setup: [make, env]}}}",
		"empty refresh":         "repositories: {grp/svc: {worktree: {refresh: [[]]}}}",
		"copy outside":          "repositories: {grp/svc: {worktree: {copy: ['../x']}}}",
		"mirror non-local path": "repositories: {grp/svc: {worktree: {mirror: [{path: '../x', from: a/b}]}}}",
		"mirror empty from":     "repositories: {grp/svc: {worktree: {mirror: [{path: x}]}}}",
		"mirror absolute from":  "repositories: {grp/svc: {worktree: {mirror: [{path: x, from: /a/b}]}}}",
	} {
		if _, err = read(t, doc); !errors.Is(err, ErrConfig) {
			t.Errorf("%s: err = %v, want ErrConfig", name, err)
		}
	}
}

func TestAt(t *testing.T) {
	t.Parallel()

	repos := filepath.Join(t.TempDir(), "repos")
	c := Config{"grp/svc": {}, "grp/svc/sub": {}, "solo": {}}

	for dir, want := range map[string]string{
		filepath.Join(repos, "grp", "svc"):                                   "grp/svc",
		filepath.Join(repos, "grp", "svc", ".claude", "worktrees", "b"):      "grp/svc",
		filepath.Join(repos, "grp", "svc", ".claude", "worktrees", "b", "x"): "grp/svc",
		filepath.Join(repos, "grp", "svc", "sub"):                            "grp/svc/sub",
		filepath.Join(repos, "solo"):                                         "solo",
		filepath.Join(repos, "grp"):                                          "",
		filepath.Join(repos, "grp", "svcx"):                                  "",
		filepath.Join(repos, "other"):                                        "",
		filepath.Dir(repos):                                                  "",
		repos:                                                                "",
	} {
		got, ok := c.At(repos, dir)
		if got != want || ok != (want != "") {
			t.Errorf("At(%s) = %q, %v; want %q", dir, got, ok, want)
		}
	}
}

func TestTargets(t *testing.T) {
	t.Parallel()

	c := Config{"a": {Make: Make{Targets: []string{"x", "y"}}}, "b": {Make: Make{Targets: []string{"y", "w"}}}}

	if got := c.Targets(); len(got) != 3 || got[0] != "w" || got[1] != "x" || got[2] != "y" {
		t.Errorf("Targets = %v", got)
	}
}

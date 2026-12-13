package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStrictKey(t *testing.T) {
	t.Parallel()

	var c struct {
		RolloutEnvs string `yaml:"rollout_envs"`
	}

	err := (&YAML{Data: []byte("patrol: {rollout_env: x}\n"), Strict: true}).Parse(&c, "patrol")
	if err == nil || !strings.Contains(err.Error(), "rollout_env") {
		t.Errorf("a misspelled key: %v", err)
	}
}

func TestUnknownKeyPath(t *testing.T) {
	t.Parallel()

	type (
		inner struct {
			Every string `yaml:"every"`
		}
		shared struct {
			Name string `yaml:"name"`
		}
		section struct {
			shared `yaml:",inline"`

			Rollout inner            `yaml:"rollout"`
			Sources map[string]inner `yaml:"sources"`
			Checks  []inner          `yaml:"checks"`
			Skip    string           `yaml:"-"`
		}
	)

	for data, want := range map[string]string{
		"rel: {name: a, rollout: {every: 1m}, sources: {x: {every: 1m}}, checks: [{every: 1m}]}\n": "",
		"rel: {rollout: {evry: 1m}}\n":           "rel.rollout.evry",
		"rel: {sources: {jira: {evry: 1m}}}\n":   "rel.sources.jira.evry",
		"rel: {checks: [{every: 1m}, {x: 1}]}\n": "rel.checks[1].x",
		"rel: {skip: x}\n":                       "rel.skip",
	} {
		err := (&YAML{Data: []byte(data), Strict: true}).Parse(new(section), "rel")

		switch {
		case want == "" && err != nil:
			t.Errorf("%q: %v", data, err)
		case want != "" && (!errors.Is(err, ErrUnknownKey) || !strings.Contains(err.Error(), "unknown key "+want)):
			t.Errorf("%q: %v, want %s", data, err, want)
		}
	}
}

func TestFile(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if got := File(dir); got != filepath.Join(dir, FileName) {
		t.Errorf("without config.yml: %s", got)
	}

	if err := os.WriteFile(filepath.Join(dir, FileName), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if got := File(dir); got != filepath.Join(dir, FileName) {
		t.Errorf("with config.yml: %s", got)
	}
}

func TestFileOfLinkedWorktree(t *testing.T) {
	t.Parallel()

	main, tree := t.TempDir(), t.TempDir()
	gitdir := filepath.Join(main, ".git", "worktrees", "lane")

	if err := os.WriteFile(filepath.Join(tree, ".git"), []byte("gitdir: "+gitdir+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if got := File(tree); got != filepath.Join(tree, FileName) {
		t.Errorf("main checkout has no config.yml: %s", got)
	}

	if err := os.WriteFile(filepath.Join(main, FileName), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if got := File(tree); got != filepath.Join(main, FileName) {
		t.Errorf("worktree without config.yml: %s, want the main checkout's", got)
	}

	if err := os.WriteFile(filepath.Join(tree, FileName), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if got := File(tree); got != filepath.Join(tree, FileName) {
		t.Errorf("worktree with its own config.yml: %s", got)
	}
}

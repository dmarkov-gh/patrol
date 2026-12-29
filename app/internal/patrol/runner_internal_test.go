package patrol

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"patrol/internal/confine"
	"patrol/internal/paths"
	"patrol/internal/preview"
	"patrol/internal/proc"
	"patrol/internal/testkit"
)

func TestNpmCIUsesHostCaches(t *testing.T) {
	home := t.TempDir()
	log := filepath.Join(home, "npm.log")
	ctx := testkit.FakeBin(t.Context(), t, "npm", "#!/bin/sh\necho \"$1 $npm_config_cache $NPM_CONFIG_CACHE\" > '"+log+"'\n")

	t.Setenv("HOME", home)
	t.Setenv("npm_config_cache", "/shared/npm")
	t.Setenv("NPM_CONFIG_CACHE", "/shared/npm")

	pp := &paths.Paths{Root: home, Work: filepath.Join(home, "_work")}
	p := &Patrol{paths: pp, previews: preview.New(pp, nil, nil)}

	// A lane goes through the sandbox, which takes no linked tree.
	lane := filepath.Join(pp.Work, "issues", "lanes", "i1")
	noErr(t, os.MkdirAll(filepath.Dir(lane), 0o755))
	noErr(t, os.Symlink(t.TempDir(), lane))

	if err := p.npmCI(ctx, filepath.Join(lane, "ui")); !errors.Is(err, confine.ErrConfine) {
		t.Errorf("a linked lane: %v, want it refused", err)
	}

	if _, err := os.Stat(log); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("npm ran for the refused lane: %v", err)
	}

	noErr(t, p.npmCI(ctx, t.TempDir()))

	data, err := os.ReadFile(log)
	noErr(t, err)

	cache := filepath.Join(home, proc.HostCacheHome, string(proc.BuildCaches), "npm")
	if want := "ci " + cache + " " + cache + "\n"; string(data) != want {
		t.Errorf("npm got %q, want %q", data, want)
	}
}

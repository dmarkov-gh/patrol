package patrol

import (
	"os"
	"path/filepath"
	"testing"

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

	noErr(t, npmCI(ctx, t.TempDir()))

	data, err := os.ReadFile(log)
	noErr(t, err)

	cache := filepath.Join(home, proc.HostCacheHome, string(proc.BuildCaches), "npm")
	if want := "ci " + cache + " " + cache + "\n"; string(data) != want {
		t.Errorf("npm got %q, want %q", data, want)
	}
}

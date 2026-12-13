package proc

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func envValue(env []string, key string) string {
	v := ""

	for _, kv := range env {
		if k, val, ok := strings.Cut(kv, "="); ok && k == key {
			v = val
		}
	}

	return v
}

func TestHostCacheVarsOverrideInherited(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	root := filepath.Join(home, HostCacheHome)

	build, err := HostCacheVars(BuildCaches)
	if err != nil {
		t.Fatal(err)
	}

	checks, err := HostCacheVars(ChecksCaches)
	if err != nil {
		t.Fatal(err)
	}

	for _, key := range hostCacheKeys {
		env := append([]string{key + "=/shared"}, build...)
		b, c := envValue(env, key), envValue(checks, key)

		if !underRoot(filepath.Join(root, "build"), b) || !underRoot(filepath.Join(root, "checks"), c) {
			t.Errorf("%s: build %q, checks %q, want under %s/{build,checks}", key, b, c, root)
		}
	}

	if fi, serr := os.Stat(filepath.Join(root, "checks")); serr != nil || fi.Mode().Perm() != hostCacheDirMode {
		t.Errorf("checks dir: %v %v", fi, serr)
	}
}

func TestHostCacheVarsNeedHome(t *testing.T) { //nolint:paralleltest // sets HOME
	for _, home := range []string{"", "relative"} {
		t.Setenv("HOME", home)

		if _, err := HostCacheVars(BuildCaches); !errors.Is(err, errHostCache) {
			t.Errorf("HOME %q: got %v", home, err)
		}

		if err := UseHostCaches(ChecksCaches); !errors.Is(err, errHostCache) {
			t.Errorf("HOME %q: UseHostCaches got %v", home, err)
		}
	}
}

func TestWithoutHostCaches(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	root := filepath.Join(home, HostCacheHome)
	env := []string{
		"GOCACHE=" + filepath.Join(root, "checks", "go-build"),
		"npm_config_cache=" + filepath.Join(root, "build", "npm"),
		"PATROL_UI_CACHE=" + filepath.Join(root, "checks", "ui"),
		"GOMODCACHE=/shared/mod",
		"GOPATH=" + filepath.Join(root, "build"),
		"GOLANGCI_LINT_CACHE=" + root + "-other",
	}

	got := WithoutHostCaches(env)
	want := env[3:]

	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}

	t.Setenv("GOCACHE", envValue(env[:1], "GOCACHE"))
	t.Setenv("GOMODCACHE", "/shared/mod")

	if err := UnsetHostCaches(); err != nil {
		t.Fatal(err)
	}

	if v, ok := os.LookupEnv("GOCACHE"); ok || os.Getenv("GOMODCACHE") != "/shared/mod" {
		t.Errorf("GOCACHE %q (%v), GOMODCACHE %q", v, ok, os.Getenv("GOMODCACHE"))
	}
}

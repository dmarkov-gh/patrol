package cli

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/proc"
)

func TestMakeCachesSkipHostCaches(t *testing.T) {
	home, err := os.MkdirTemp("", "TestMakeCachesSkipHostCaches") //nolint:usetesting // t.TempDir cleanup does not retry
	if err != nil {
		t.Fatal(err)
	}

	// go env writes telemetry into HOME in the background; retry until it stops.
	t.Cleanup(func() {
		for range 20 {
			if os.RemoveAll(home) == nil {
				return
			}

			time.Sleep(50 * time.Millisecond)
		}

		t.Errorf("cannot remove %s", home)
	})
	t.Setenv("HOME", home)

	root := filepath.Join(home, proc.HostCacheHome)
	t.Setenv("GOCACHE", filepath.Join(root, string(proc.ChecksCaches), "go-build"))
	t.Setenv("GOMODCACHE", filepath.Join(root, string(proc.ChecksCaches), "go-mod"))

	gopath, gomod := goPathEnv(t.Context())
	if gopath == "" || gomod == "" {
		t.Fatalf("go env gave GOPATH %q, GOMODCACHE %q", gopath, gomod)
	}

	for _, p := range append(makeCaches(t.Context()), gopath, gomod) {
		if rel, err := filepath.Rel(root, p); err == nil && filepath.IsLocal(rel) {
			t.Errorf("%s lies under the host cache root", p)
		}
	}
}

func TestSplitMakeVars(t *testing.T) {
	t.Parallel()

	allowed := []string{"FILTER", "OTHER"}

	for _, c := range []struct {
		args       []string
		rest, vars []string
	}{
		{[]string{"T"}, []string{"T"}, nil},
		{[]string{"T", "FILTER=x"}, []string{"T"}, []string{"FILTER=x"}},
		{[]string{"/w", "T", "FILTER=x", "OTHER="}, []string{"/w", "T"}, []string{"FILTER=x", "OTHER="}},
	} {
		rest, vars, err := splitMakeVars(c.args, allowed)
		if err != nil || !slices.Equal(rest, c.rest) || !slices.Equal(vars, c.vars) {
			t.Errorf("%v: rest %v vars %v err %v", c.args, rest, vars, err)
		}
	}
}

func TestSplitMakeVarsRefusesUnlisted(t *testing.T) {
	t.Parallel()

	_, _, err := splitMakeVars([]string{"/w", "T", "FILTER=x", "PATH=/tmp"}, []string{"FILTER", "OTHER"})
	if !errors.Is(err, errUsage) {
		t.Fatalf("unlisted name: %v", err)
	}

	for _, want := range []string{"tasks.make.vars", "PATH", "FILTER", "OTHER"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q omits %q", err, want)
		}
	}

	_, _, err = splitMakeVars([]string{"T", "FILTER=x"}, nil)
	if !errors.Is(err, errUsage) || !strings.Contains(err.Error(), "none") {
		t.Errorf("empty list: %v", err)
	}
}

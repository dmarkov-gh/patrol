package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/proc"
	"patrol/internal/testkit"
)

func TestBuildCheckDropsSession(t *testing.T) {
	app := filepath.Join(t.TempDir(), "app")
	if err := os.MkdirAll(filepath.Join(app, "cmd", "patrol"), 0o700); err != nil {
		t.Fatal(err)
	}

	for name, data := range map[string]string{
		"go.mod": "module stub\n\ngo 1.27\n",
		"cmd/patrol/main.go": `package main

import "os"

func main() {
	if _, ok := os.LookupEnv("PATROL_SESSION"); ok {
		os.Exit(1)
	}
}
`,
	} {
		if err := os.WriteFile(filepath.Join(app, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// The build fills a host cache root of its own, never the user's.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATROL_SESSION", "area:steward:1")

	if err := BuildCheck(t.Context(), app, []byte("log: {}\n")); err != nil {
		t.Fatal(err)
	}
}

func TestRunBuildEnv(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "patrol")

	if err := os.WriteFile(bin, []byte("#!/bin/sh\nenv\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HOME", dir)
	t.Setenv("TMPDIR", dir)
	t.Setenv("PATROL_SESSION", "area:steward:1")
	t.Setenv("GOCACHE", "/shared/go-build")

	out, err := RunBuild(t.Context(), bin, dir, nil, "audit", "judge")
	if err != nil {
		t.Fatal(err)
	}

	got := map[string]bool{}

	for l := range strings.Lines(string(out)) {
		if k, _, ok := strings.Cut(l, "="); ok {
			got[k] = true
		}
	}

	for k, want := range map[string]bool{"HOME": true, "PATH": true, "TMPDIR": true, "PATROL_SESSION": false, "GOCACHE": false} {
		if got[k] != want {
			t.Errorf("%s passed %t, want %t: %q", k, got[k], want, out)
		}
	}
}

func TestBuildCheckUsesHostCaches(t *testing.T) {
	home := t.TempDir()
	envFile := filepath.Join(home, "env")
	ctx := testkit.FakeBin(t.Context(), t, "go", "#!/bin/sh\nenv > '"+envFile+"'\nexit 1\n")

	t.Setenv("HOME", home)
	t.Setenv("GOCACHE", "/shared/go-build")

	if err := BuildCheck(ctx, t.TempDir(), nil); err == nil {
		t.Fatal("want the failed build's error")
	}

	out, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}

	got := ""

	for l := range strings.Lines(string(out)) {
		if v, ok := strings.CutPrefix(strings.TrimSpace(l), "GOCACHE="); ok {
			got = v
		}
	}

	if want := filepath.Join(home, proc.HostCacheHome, string(proc.BuildCaches), "go-build"); got != want {
		t.Errorf("GOCACHE = %q, want %q", got, want)
	}
}

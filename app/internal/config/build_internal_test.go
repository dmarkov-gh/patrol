package config

import (
	"context"
	"errors"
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

func TestCheckWithRefusal(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	ended, cancel := context.WithCancel(t.Context())
	cancel()

	for name, tc := range map[string]struct {
		ctx             context.Context //nolint:containedctx // the row's ctx
		script          string
		passed, refused bool
	}{
		"accepts":          {ctx: t.Context(), script: "exit 0", passed: true},
		"refuses":          {ctx: t.Context(), script: "echo 'patrol: unknown key'; exit 1", refused: true},
		"killed":           {ctx: t.Context(), script: "kill -9 $$"},
		"no binary":        {ctx: t.Context()},
		"the caller ended": {ctx: ended, script: "exit 1"},
	} {
		bin := filepath.Join(dir, strings.ReplaceAll(name, " ", "-"))

		if tc.script != "" {
			if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+tc.script+"\n"), 0o700); err != nil {
				t.Fatal(err)
			}
		}

		if err := CheckWith(tc.ctx, bin, []byte("log: {}\n")); (err == nil) != tc.passed || errors.Is(err, ErrRefused) != tc.refused {
			t.Errorf("%s: %v; want passed %t, refused %t", name, err, tc.passed, tc.refused)
		}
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

	for name, from := range map[string]Origin{"zero": {}, "worktree without a box": Worktree(nil)} {
		if out, err := RunBuild(t.Context(), bin, dir, from, nil); !errors.Is(err, errNoOrigin) || out != nil {
			t.Errorf("%s origin: %q, %v; want nothing run", name, out, err)
		}
	}

	out, err := RunBuild(t.Context(), bin, dir, Own(), nil, "audit", "judge")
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

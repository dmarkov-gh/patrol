package store_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"patrol/internal/proc"
	"patrol/internal/repotest"
)

const (
	oldBuild = "#!/bin/sh\necho old build\n"
	// The stub go and npm log each call with the caches and GOWORK it gets.
	stubGo  = "#!/bin/sh\necho \"go $1 $2 $3 $4 $GOCACHE $GOMODCACHE $GOWORK\" >>\"$GO_CALLS\"\n"
	stubNpm = "#!/bin/sh\necho \"npm $1\" >>\"$GO_CALLS\"\n"
)

type scriptRepo struct {
	t                      *testing.T
	root, stub, call, home string
}

func newScriptRepo(t *testing.T) *scriptRepo {
	t.Helper()

	if _, err := exec.LookPath("zsh"); err != nil {
		t.Skip("zsh is not installed")
	}

	dir := t.TempDir()
	r := &scriptRepo{t: t, root: filepath.Join(dir, "main"), stub: filepath.Join(dir, "stub"), call: filepath.Join(dir, "calls"),
		home: filepath.Join(dir, "home")}
	r.write(filepath.Join(r.stub, "go"), stubGo, 0o700)
	r.write(filepath.Join(r.stub, "npm"), stubNpm, 0o700)

	for _, name := range []string{"patrol", "start"} {
		script, err := os.ReadFile(repotest.Path("scripts", name))
		if err != nil {
			t.Fatal(err)
		}

		r.write(filepath.Join(r.root, "scripts", name), string(script), 0o700)
	}

	return r
}

func (r *scriptRepo) write(path, text string, mode os.FileMode) {
	r.t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		r.t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(text), mode); err != nil { //nolint:gosec // a temp dir
		r.t.Fatal(err)
	}
}

// run runs scripts/name with the stubs first on PATH and the env extra over it.
func (r *scriptRepo) run(name string, extra ...string) (stdout, stderr string, code int) {
	r.t.Helper()

	if err := os.RemoveAll(r.call); err != nil {
		r.t.Fatal(err)
	}

	var out, errOut strings.Builder

	cmd := exec.CommandContext(r.t.Context(), "zsh", "-f", filepath.Join(r.root, "scripts", name))
	cmd.Env = append(append(os.Environ(), "PATH="+r.stub+string(os.PathListSeparator)+os.Getenv("PATH"),
		"GO_CALLS="+r.call, "PATROL_SESSION=", "HOME="+r.home), extra...)
	cmd.Stdout, cmd.Stderr = &out, &errOut

	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			r.t.Fatal(err)
		}

		code = exit.ExitCode()
	}

	return out.String(), errOut.String(), code
}

func (r *scriptRepo) calls() string {
	r.t.Helper()

	data, err := os.ReadFile(r.call)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		r.t.Fatal(err)
	}

	return string(data)
}

func TestScriptExecsWithoutBuilding(t *testing.T) {
	t.Parallel()

	r := newScriptRepo(t)
	bin := filepath.Join(r.root, "bin", "patrol")
	r.write(bin, oldBuild, 0o700)

	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(bin, past, past); err != nil {
		t.Fatal(err)
	}

	for _, rel := range []string{"app/main.go", "ui/src/a.ts", "ui/package-lock.json", "local/features/x/x.go", "config.yml"} {
		r.write(filepath.Join(r.root, rel), "new\n", 0o600)
	}

	out, errOut, code := r.run("patrol", "version")
	if calls := r.calls(); code != 0 || out != "old build\n" || calls != "" || errOut != "" {
		t.Fatalf("code %d, stdout %q, go/npm calls %q, stderr %q", code, out, calls, errOut)
	}
}

func TestScriptMissingBinaryNamesStart(t *testing.T) {
	t.Parallel()

	r := newScriptRepo(t)

	for _, session := range []string{"", "patrol-x"} {
		_, errOut, code := r.run("patrol", "PATROL_SESSION="+session)
		if calls := r.calls(); code == 0 || !strings.Contains(errOut, "scripts/start") || calls != "" {
			t.Errorf("session %q: code %d, stderr %q, go/npm calls %q", session, code, errOut, calls)
		}
	}
}

func TestStartScriptUsesHostCaches(t *testing.T) {
	r := newScriptRepo(t)

	t.Setenv("HOME", r.home)

	vars, err := proc.HostCacheVars(proc.BuildCaches)
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]string{}

	for _, kv := range vars {
		k, v, _ := strings.Cut(kv, "=")
		want[k] = v
	}

	// The checks step's own caches must not pass for ones the script set.
	out, errOut, code := r.run("start", "GOCACHE=", "GOMODCACHE=", "GOWORK=")

	// The script names its root with the links resolved.
	root, err := filepath.EvalSymlinks(r.root)
	if err != nil {
		t.Fatal(err)
	}

	call := "go run -C " + filepath.Join(root, "app") + " ./cmd/start " + want["GOCACHE"] + " " + want["GOMODCACHE"] + " off\n"

	if got := r.calls(); code != 0 || got != call {
		t.Fatalf("code %d, stdout %q, calls %q, want %q, stderr %q", code, out, got, call, errOut)
	}

	if _, errOut, code = r.run("start", "PATROL_SESSION=patrol-x"); code == 0 || r.calls() != "" {
		t.Errorf("in a session: code %d, calls %q, stderr %q", code, r.calls(), errOut)
	}
}

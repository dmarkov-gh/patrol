package checks

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"testing"
	"time"

	"patrol/internal/tracker"
)

// dockerTree is a worktree whose ./internal/db calls repotest.Docker in a test and ./internal/x only quotes the call.
func dockerTree(t *testing.T) string {
	t.Helper()

	wt := t.TempDir()
	put(t, filepath.Join(wt, "app", "internal", "db", "pg_test.go"),
		"package db\n\nfunc start(t *testing.T) { repotest.Docker(t) }\n")
	put(t, filepath.Join(wt, "app", "internal", "x", "x_test.go"),
		"package x\n\nfunc TestX(t *testing.T) { t.Log(\"repotest.Docker(t)\") }\n")

	return wt
}

func TestNeedsDocker(t *testing.T) {
	t.Parallel()

	wt := dockerTree(t)

	for _, tc := range []struct {
		argv []string
		wt   string
		want bool
	}{
		{argv: []string{"make", "-C", wt, "app-test"}, want: true},
		{argv: []string{"make", "-C", wt, "check-app"}, want: true},
		{argv: []string{"make", "-C", wt, "app-test", "PKGS=./internal/x ./internal/db"}, want: true},
		{argv: []string{"make", "-C", wt, "app-test", "PKGS=./internal/x"}},
		{argv: []string{"make", "-C", wt, "app-vet", "app-lint", "PKGS=./internal/db"}},
		{argv: []string{"make", "-C", wt, "ui-check"}},
		{argv: []string{"go", "-C", filepath.Join(wt, "app"), "test", "patrol/internal/db"}, want: true},
		{argv: []string{"go", "test", "./internal/db"}, want: true},
		{argv: []string{"go", "test", "./internal/..."}, want: true},
		{argv: []string{"go", "test", "./internal/x"}},
		{argv: []string{"go", "test", "./internal/dbx"}},
		{argv: []string{"npm", "run", "test"}},
		{argv: []string{"make", "app-test"}, wt: t.TempDir()},
	} {
		dir := wt
		if tc.wt != "" {
			dir = tc.wt
		}

		if got := needsDocker(dir, tc.argv); got != tc.want {
			t.Errorf("needsDocker(%q) = %v, want %v", tc.argv, got, tc.want)
		}
	}
}

func TestCheckExecAsksForDocker(t *testing.T) {
	t.Parallel()

	r, i, _ := blameRunner(t, 0, 0)
	wt := dockerTree(t)

	asked, ran := 0, 0
	r.Exec = func(context.Context, string, []string, io.Writer) (int, error) {
		ran++

		return 0, nil
	}

	var down error

	stubOf(r).docker = func() error {
		asked++

		return down
	}

	app, lint := Cmd{Argv: []string{"make", appTestTarget}}, Cmd{Argv: []string{"make", lintTarget}}

	if end, _, _ := r.checkRun1(t.Context(), i, wt, []Cmd{lint, app}, time.Minute); end.Result != tracker.ResPassed || asked != 1 || ran != 2 {
		t.Errorf("docker up: %s, asked %d times, ran %d commands", end.Result, asked, ran)
	}

	down = errors.New("docker is down")

	end, _, _ := r.checkRun1(t.Context(), i, wt, []Cmd{app}, time.Minute)
	if end.Result != tracker.ResBlocked || asked != 2 || ran != 2 {
		t.Errorf("docker down: %s, asked %d times, ran %d commands", end.Result, asked, ran)
	}

	mustContain(t, "the report", end.Output.Report, down.Error())
}

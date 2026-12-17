// Package flowtest is the harness the flows' tests drive the engine with: a git template, fake sessions, stubbed engine
// deps and an engine built on them. It imports engine and no flow.
package flowtest

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"patrol/internal/engine"
	"patrol/internal/features"
	"patrol/internal/proc"
	"patrol/internal/repotest"
	"patrol/internal/roles"
	"patrol/internal/tracker"
)

var roleTable = sync.OnceValue(func() *roles.Table { //nolint:gochecknoglobals // one frozen table per test binary
	man, err := features.NewManifest(features.Set{
		"stub-runtime": {Role: features.RoleRuntime},
		"stub-cluster": {Role: features.RoleCluster},
		"stub-grants": {
			Seats:  []features.Seat{{Agent: "designer"}},
			Grants: []features.Grant{{Verb: "preview diff", To: []string{features.GrantSeat("designer", "stub-grants")}}},
		},
	}, nil)
	if err != nil {
		panic(err)
	}

	tb, err := roles.New(man)
	if err != nil {
		panic(err)
	}

	return tb
})

// Roles is a grant table of the runtime and cluster rows and the designer's real `preview diff` grant, so a flow
// package's tests read the roles.
func Roles() *roles.Table { return roleTable() }

// Repos are the template's committed repo, and a part repo's bare origin and its seeded clone.
type Repos struct {
	Repo, Origin, Clone string

	lane laneTemplate
}

var template Repos //nolint:gochecknoglobals // one template per test binary, read-only after Main builds it

// Template is the repos Main built.
func Template() Repos { return template }

const (
	filePerm = 0o600
	dirPerm  = 0o700
	// fileA is the text of the template's one tracked file in each repo.
	fileA = "a\n"
)

// Main keeps the user's and the system's git config, and a commit signer, out of the tests, with no auto maintenance,
// whose lock file races the template copy; it builds the template, runs m and returns its exit code.
func Main(m *testing.M) int {
	if err := setenv("GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_SYSTEM="+os.DevNull, "GIT_CONFIG_COUNT=3",
		"GIT_CONFIG_KEY_0=commit.gpgsign", "GIT_CONFIG_VALUE_0=false",
		"GIT_CONFIG_KEY_1=maintenance.auto", "GIT_CONFIG_VALUE_1=false",
		"GIT_CONFIG_KEY_2=gc.auto", "GIT_CONFIG_VALUE_2=0",
		"GIT_AUTHOR_NAME=t", "GIT_COMMITTER_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_EMAIL=t@t",
	); err != nil {
		panic(err)
	}

	code, err := runWithTemplate(m)
	if err != nil {
		panic(err)
	}

	return code
}

// setenv sets each KEY=VALUE of pairs.
func setenv(pairs ...string) error {
	for _, kv := range pairs {
		k, v, _ := strings.Cut(kv, "=")
		if err := os.Setenv(k, v); err != nil {
			return fmt.Errorf("env %s: %w", k, err)
		}
	}

	return nil
}

func runWithTemplate(m *testing.M) (int, error) {
	dir, err := os.MkdirTemp("", "flow-template")
	if err != nil {
		return 0, fmt.Errorf("template dir: %w", err)
	}

	defer os.RemoveAll(dir)

	// Check commands under test fill a host cache root of their own, never the user's.
	if herr := setenv("HOME=" + filepath.Join(dir, "home")); herr != nil {
		return 0, herr
	}

	ctx := context.Background() //nolint:forbidigo // TestMain has no ctx, and the template's git needs no proc.Host

	template.Repo = filepath.Join(dir, "repo")

	if err := buildPartRepo(ctx, dir); err != nil {
		return 0, err
	}

	if err := writeFiles(template.Repo, map[string]string{".gitignore": "_work/\n", "docs/a.md": fileA}); err != nil {
		return 0, err
	}

	if err := run(ctx, template.Repo, "init", "-q", "-b", "main"); err != nil {
		return 0, err
	}

	if err := commitAll(ctx, template.Repo); err != nil {
		return 0, err
	}

	if err := buildLane(ctx, dir); err != nil {
		return 0, err
	}

	return repotest.Run(m), nil
}

// writeFiles writes each file under dir, making its dirs.
func writeFiles(dir string, files map[string]string) error {
	for rel, text := range files {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), dirPerm); err != nil {
			return fmt.Errorf("template: %w", err)
		}

		if err := os.WriteFile(path, []byte(text), filePerm); err != nil {
			return fmt.Errorf("template: %w", err)
		}
	}

	return nil
}

// buildPartRepo points git at an empty template dir, so no init or clone writes hook samples, then seeds
// template.Origin with main and clones it to template.Clone.
func buildPartRepo(ctx context.Context, dir string) error {
	tmpl := filepath.Join(dir, "git-template")
	if err := os.MkdirAll(tmpl, dirPerm); err != nil {
		return fmt.Errorf("git template: %w", err)
	}

	if err := setenv("GIT_CONFIG_COUNT=4", "GIT_CONFIG_KEY_3=init.templateDir", "GIT_CONFIG_VALUE_3="+tmpl); err != nil {
		return err
	}

	template.Origin = filepath.Join(dir, "origin.git")
	template.Clone = filepath.Join(dir, "clone")

	if err := run(ctx, dir, "init", "-q", "--bare", "-b", "main", template.Origin); err != nil {
		return err
	}

	if err := run(ctx, dir, "clone", "-q", template.Origin, template.Clone); err != nil {
		return err
	}

	if err := writeFiles(template.Clone, map[string]string{"CLAUDE.md": "Run `make check` before a commit.\n", "a.txt": fileA}); err != nil {
		return err
	}

	if err := commitAll(ctx, template.Clone); err != nil {
		return err
	}

	for _, args := range []string{"push -q origin main", "remote set-head origin main"} {
		if err := run(ctx, template.Clone, strings.Fields(args)...); err != nil {
			return err
		}
	}

	return nil
}

// commitAll commits every file of dir as init.
func commitAll(ctx context.Context, dir string) error {
	if err := run(ctx, dir, "add", "-A"); err != nil {
		return err
	}

	return run(ctx, dir, "commit", "-q", "-m", "init")
}

// run is git in dir.
func run(ctx context.Context, dir string, args ...string) error {
	_, err := proc.Git(ctx, dir, args...)

	return err
}

// Git runs git in dir and returns its trimmed stdout; a failure fails tb.
func Git(tb testing.TB, dir string, args ...string) string {
	tb.Helper()

	out, err := proc.Git(tb.Context(), dir, args...)
	if err != nil {
		tb.Fatal(err)
	}

	return out
}

// Put writes text to path, making its dirs.
func Put(tb testing.TB, path, text string) {
	tb.Helper()

	if err := os.MkdirAll(filepath.Dir(path), dirPerm); err != nil {
		tb.Fatal(err)
	}

	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		tb.Fatal(err)
	}

	defer func() { _ = root.Close() }()

	if err := root.WriteFile(filepath.Base(path), []byte(text), filePerm); err != nil {
		tb.Fatal(err)
	}
}

// NoErr fails tb on err.
func NoErr(tb testing.TB, err error) {
	tb.Helper()

	if err != nil {
		tb.Fatal(err)
	}
}

// Ans answers every step of a role with result and out.
func Ans(result string, out *tracker.Output) func(string) (engine.Answer, func()) {
	return func(string) (engine.Answer, func()) { return engine.Answer{Result: result, Output: *out}, nil }
}

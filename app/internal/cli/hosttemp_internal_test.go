package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"patrol/internal/proc"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

var errNoUserTemp = errors.New("no user temp")

func TestHostCommandsNeedUserTemp(t *testing.T) { //nolint:paralleltest // sets the session env
	a, _ := profileRepo(t)

	id, err := a.Tracker.File(t.Context(), &tracker.NewItem{
		Category: tracker.CategoryFriction, Origin: tracker.OriginUser, Title: "an issue",
	})
	if err != nil {
		t.Fatal(err)
	}

	lead := tracker.StepSession(id, tracker.RoleLead, 1)
	putSessions(t, a.Sessions, session.Session{Name: lead, Kind: session.KindStep, State: session.StateRunning})

	coder := caller{session: "item:5:coder:1"}

	for name, c := range map[string]struct {
		env string
		run func(*Ctx) error
	}{
		"checks vitest":  {lead, (&ChecksVitest{Files: []string{"src/a.test.ts"}, Runs: 1}).Run},
		"checks profile": {coder.session, (&ChecksProfile{Package: "./p", Mode: modeBoth, Runs: 1}).Run},
		"checks lint":    {coder.session, (&ChecksLint{Packages: []string{"./p"}}).Run},
		"testoverlap":    {coder.session, (&TestoverlapCmd{Package: "./p"}).Run},
		"localtest":      {coder.session, (&LocalTestCmd{Name: "dotfiles"}).Run},
		"feature check":  {"", (&FeatureCheckCmd{Name: "dotfiles"}).Run},
	} {
		t.Setenv(session.Env, c.env)

		k := &Ctx{Context: t.Context(), app: a, hostTemp: func(context.Context) error { return errNoUserTemp }}
		if err := c.run(k); !errors.Is(err, errNoUserTemp) {
			t.Errorf("%s: got %v, want the temp error", name, err)
		}
	}
}

func TestHostEnvSetsChecksCaches(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("TMPDIR", os.Getenv("TMPDIR"))
	t.Setenv("GOTMPDIR", "")

	for _, k := range []string{"GOCACHE", "GOMODCACHE", "npm_config_cache", "NPM_CONFIG_CACHE", "GOLANGCI_LINT_CACHE"} {
		t.Setenv(k, "/shared")
	}

	if err := (&Ctx{Context: t.Context()}).useHostEnv(t.Context()); err != nil {
		t.Fatal(err)
	}

	root := filepath.Join(home, proc.HostCacheHome, string(proc.ChecksCaches))
	for k, want := range map[string]string{
		"GOCACHE": "go-build", "GOMODCACHE": "go-mod", "npm_config_cache": "npm", "GOLANGCI_LINT_CACHE": "golangci-lint",
	} {
		if got := os.Getenv(k); got != filepath.Join(root, want) {
			t.Errorf("%s = %q, want under %s", k, got, root)
		}
	}
}

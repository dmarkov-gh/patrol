package patrol

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/config"
	"patrol/internal/gate"
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/store/storetest"
	"patrol/internal/tracker"
)

const (
	replayDrop   = "scripts/patrol issue drop 4"
	replayStatus = "git status"
	replayPush   = "git push"
)

// replayPatrol is a Patrol whose audit holds four calls with session facts, two of one command, and one without, and
// whose bin holds a killed replay's candidate; wt is the worktree it replays.
func replayPatrol(t *testing.T) (p *Patrol, wt string) {
	t.Helper()

	dir := t.TempDir()
	root := filepath.Join(dir, "root")

	if err := os.MkdirAll(filepath.Join(root, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}

	stale, old := filepath.Join(root, "bin", "patrol.judge.killed"), time.Now().Add(-gateBuildTimeout-gateBuildTimeout)
	if err := os.WriteFile(stale, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}

	db, err := storetest.Open(t, &paths.Paths{Root: dir, DB: filepath.Join(dir, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	snap := &gate.Snapshot{Cwd: root}

	calls := []gate.Call{
		{Session: "item:1:coder:1", Command: replayDrop, Verdict: gate.Deny, Env: snap},
		{Session: "item:2:coder:1", Command: replayDrop, Verdict: gate.Deny, Env: snap},
		{Session: "chat-agent-coder", Command: replayStatus, Verdict: gate.Allow, Env: snap},
		{Session: "chat-agent-coder", Command: replayPush, Verdict: gate.Deny, Env: snap},
		{Session: "DEMO-1", Command: replayPush, Verdict: gate.Allow},
	}
	for i := range calls {
		if err = gate.NewAudit(db).Record(t.Context(), calls[i]); err != nil {
			t.Fatal(err)
		}
	}

	return &Patrol{manifest: testManifest(), db: db, paths: &paths.Paths{Root: root}, buildRev: "abc"}, filepath.Join(dir, "lane")
}

// replayJudge judges as the running build (root's bin/patrol) and the worktree's, whose verdicts the reply func may
// rewrite; it keeps the settings each worktree run got and fails when only one of the two is patrol's own.
func replayJudge(t *testing.T, p *Patrol, reply func([]gate.Verdict) []gate.Verdict, settings *[]string) {
	t.Helper()

	running := filepath.Join(p.paths.Root, "bin", "patrol")
	was := map[string]string{replayDrop: gate.Deny, replayStatus: gate.Allow, replayPush: gate.Deny}
	now := map[string]string{replayDrop: gate.Allow, replayStatus: gate.Deny, replayPush: gate.Deny}

	p.gateJudge = func(_ context.Context, bin string, from config.Origin, calls []gate.Call, s string) ([]gate.Verdict, error) {
		if own := reflect.DeepEqual(from, config.Own()); own != (bin == running) {
			t.Errorf("%s runs as patrol's own: %t", bin, own)
		}

		by := now
		if bin == running {
			by = was
		} else {
			*settings = append(*settings, s)
		}

		out := make([]gate.Verdict, 0, len(calls))
		for i := range calls {
			out = append(out, gate.Verdict{ID: calls[i].ID, Verdict: by[calls[i].Command]})
		}

		if bin != running && reply != nil {
			out = reply(out)
		}

		return out, nil
	}
}

func TestGateReplayLists(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		changed     []string
		buildErr    error
		cancel      bool                                // the build's parent context ends during the build
		reply       func([]gate.Verdict) []gate.Verdict // rewrites the worktree build's reply
		errWant     string
		interrupted error // returned instead of a stored failure
	}{
		"lists, deduplicated": {changed: []string{"app/internal/roles/x.go"}},
		"settings changed":    {changed: []string{".claude/settings.json"}},
		"fewer verdicts":      {reply: func(v []gate.Verdict) []gate.Verdict { return v[:1] }, errWant: "verdicts"},
		"more verdicts":       {reply: func(v []gate.Verdict) []gate.Verdict { return append(v, gate.Verdict{ID: 99}) }, errWant: "verdicts"},
		"mismatched ids": {reply: func(v []gate.Verdict) []gate.Verdict {
			v[0].ID, v[1].ID = v[1].ID, v[0].ID

			return v
		}, errWant: "verdicts"},
		"failed build":    {buildErr: errors.New("boom"), errWant: "boom"},
		"stopped build":   {buildErr: fmt.Errorf("go build: %w", proc.ErrStopped), interrupted: proc.ErrStopped},
		"timed-out build": {buildErr: fmt.Errorf("go build: %w", context.DeadlineExceeded), interrupted: context.DeadlineExceeded},
		"cancelled build": {buildErr: errors.New("signal: killed"), cancel: true, interrupted: context.Canceled},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			p, wt := replayPatrol(t)

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			var built, settings []string

			p.gateBuild = func(_ context.Context, appDir, bin string) error {
				built = append(built, appDir, filepath.Dir(bin))

				if c.cancel {
					cancel()
				}

				return c.buildErr
			}
			replayJudge(t, p, c.reply, &settings)

			got, err := p.gateReplay(ctx, wt, c.changed)

			if got.Commit != "abc" || got.Judged != 4 || got.Skipped != 1 {
				t.Errorf("counts %+v", got)
			}

			bin := filepath.Join(p.paths.Root, "bin")
			if left, _ := filepath.Glob(filepath.Join(bin, gateJudgeBinGlob)); len(left) != 0 || !slices.Equal(built, []string{filepath.Join(wt, "app"), bin}) {
				t.Errorf("built %q, left %q", built, left)
			}

			wantReplay(t, wt, c.changed, c.errWant, c.interrupted, &got, err, settings)
		})
	}
}

// The replay compares the defaults on the candidate it built, with no second build of the worktree.
func TestGateReplayDefaults(t *testing.T) {
	t.Parallel()

	p, _ := replayPatrol(t)

	wt, run, _ := buildRepo(t)
	run("branch", "-M", "main")
	run("commit", "-q", "--allow-empty", "-m", "base")
	head := strings.TrimSpace(run("rev-parse", "HEAD"))

	var (
		built, read []string
		settings    []string
	)

	p.gateBuild = func(_ context.Context, _, bin string) error {
		built = append(built, bin)

		return nil
	}
	replayJudge(t, p, nil, &settings)
	p.fileState = func(string) (string, bool, error) { return head, false, nil }
	p.SetSettingReads(defaultReads())

	running := filepath.Join(p.paths.Root, "bin", "patrol")
	p.settings.By.Run = func(_ context.Context, bin string, doc []byte) ([]byte, error) {
		read = append(read, bin)

		value := "2"
		if bin == running {
			value = "1"
		}

		return buildShows(map[string]string{"a.n": value}, doc)
	}

	got, err := p.gateReplay(t.Context(), wt, []string{"app/internal/roles/x.go"})
	if err != nil || got.DefaultsError != "" || !slices.Equal(defaultLines(got.Defaults), []string{"a.n 1>2"}) {
		t.Fatalf("replay %+v, %v", got, err)
	}

	if len(built) != 1 || !slices.Equal(read, []string{running, built[0]}) {
		t.Errorf("built %q, read %q", built, read)
	}
}

func wantReplay(t *testing.T, wt string, changed []string, errWant string, interrupted error, got *tracker.GateReplay, err error, settings []string) {
	t.Helper()

	if interrupted != nil {
		if !errors.Is(err, interrupted) || got.Error != "" {
			t.Errorf("interrupted: error %v, stored %q", err, got.Error)
		}

		return
	}

	if err != nil {
		t.Fatalf("a replay that ran: %v", err)
	}

	if errWant != "" {
		if !strings.Contains(got.Error, errWant) || len(got.NewlyAllowed)+len(got.NewlyRefused) != 0 {
			t.Errorf("error %q, lists %+v %+v", got.Error, got.NewlyAllowed, got.NewlyRefused)
		}

		return
	}

	want := ""
	if slices.Contains(changed, gateSettingsPath) {
		want = filepath.Join(wt, gateSettingsPath)
	}

	if got.Error != "" || !slices.Equal(commands(got.NewlyAllowed), []string{replayDrop}) ||
		!slices.Equal(commands(got.NewlyRefused), []string{replayStatus}) || !slices.Equal(settings, []string{want}) {
		t.Errorf("replay %+v, settings %q", got, settings)
	}
}

func commands(ds []tracker.GateDrift) []string {
	out := make([]string, 0, len(ds))
	for _, d := range ds {
		out = append(out, d.Command)
	}

	return out
}

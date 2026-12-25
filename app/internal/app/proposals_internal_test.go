package app

import (
	"cmp"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"patrol/internal/bus"
	"patrol/internal/config"
	"patrol/internal/paths"
	"patrol/internal/proposal"
	"patrol/internal/repocfg"
	"patrol/internal/store/storetest"
	"patrol/internal/tracker"
)

func TestCheckLocalRepositories(t *testing.T) {
	t.Parallel()

	a := &App{}
	repos := &proposal.Proposal{Target: proposal.Local, Path: repocfg.EntriesFile, SHA: "x"}

	err := a.checkLocal(t.Context(), repos, []byte("grp/a:\n  worktree:\n    copy: [.env]\n"))
	if !errors.Is(err, repocfg.ErrConfig) {
		t.Errorf("unknown key: err = %v, want ErrConfig", err)
	}

	if err = a.checkLocal(t.Context(), repos, []byte("grp/a:\n  kind: work\n")); err != nil {
		t.Errorf("valid file: %v", err)
	}

	js := &proposal.Proposal{Target: proposal.Local, Path: "claude/x.json", SHA: "x"}
	if err = a.checkLocal(t.Context(), js, []byte("{")); err == nil {
		t.Error("broken JSON passed")
	}
}

func TestAppliedRecommendationSubscribes(t *testing.T) {
	t.Parallel()

	// filed is the file at the filing, applied the one Apply replaces, was the value in effect in it.
	for _, c := range []struct {
		name, key, filed, applied, was, asks string
	}{
		{"changed since the filing", "issues.parallel", "issues:\n  parallel: 2\n", "issues:\n  parallel: 5\n", "5", "recommend 5 again"},
		{"a default batch", "issues.steps.land.batch", "issues:\n  steps:\n    land: {parallel: 1}\n", "", "4", "recommend 4 again"},
		{"0 slots", "issues.parallel", "issues:\n  parallel: 0\n", "", "4", "recommend 4 again"},
		{"no limit", "issues.steps.code.parallel", "issues:\n  parallel: 2\n", "", "unset", "file an issue"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			got, note := appliedMessages(t, c.key, c.filed, cmp.Or(c.applied, c.filed))
			if len(got) != 1 || !strings.Contains(got[0], c.key+" "+c.was+" →") ||
				!strings.Contains(got[0], c.asks) || !strings.Contains(got[0], `"shorter wait"`) {
				t.Errorf("messages %q", got)
			}

			if !strings.Contains(note, c.key+": "+c.was+" → 3") {
				t.Errorf("note %q", note)
			}
		})
	}
}

func TestApplyRefusesAnotherSetting(t *testing.T) {
	t.Parallel()

	f := fileAdvice(t, "issues.steps.land.batch", "issues:\n  steps:\n    land: {parallel: 1}\n")

	const without = "issues:\n  parallel: 2\n"

	err := f.apply(without)
	if !errors.Is(err, proposal.ErrOtherSetting) || !strings.Contains(err.Error(), "issues.steps.land.parallel") {
		t.Errorf("err = %v", err)
	}

	data, _, err := proposal.Current(f.root, proposal.ConfigFile)
	if err != nil || string(data) != without {
		t.Errorf("file %q, %v", data, err)
	}

	if pr, gerr := f.store.Get(t.Context(), f.pr.ID); gerr != nil || pr.State != proposal.Open {
		t.Errorf("proposal %+v, %v", pr, gerr)
	}
}

type filedAdvice struct {
	t     *testing.T
	root  string
	db    *sql.DB
	items *tracker.Store
	store *proposal.Store
	pr    *proposal.Proposal
}

// fileAdvice files key = 3 over the config.yml filed, which patrol has started with.
func fileAdvice(t *testing.T, key, filed string) *filedAdvice {
	t.Helper()

	f := &filedAdvice{t: t, root: t.TempDir()}

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(f.root, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	f.db, f.items, f.store = db, tracker.New(db), proposal.New(db)
	f.write(filed)
	f.started()

	data, err := config.SetValue([]byte(filed), key, "3")
	if err != nil {
		t.Fatal(err)
	}

	f.pr, err = f.store.Add(t.Context(), &proposal.Draft{Author: "keeper", Target: proposal.Plain, Root: f.root,
		Path: proposal.ConfigFile, Why: "why", Data: data, Direct: true, Setting: key,
		Recommendation: &proposal.Recommendation{Agent: "keeper", Value: "3", Expect: "shorter wait", ReadAfter: "24h"}})
	if err != nil {
		t.Fatal(err)
	}

	return f
}

func (f *filedAdvice) write(text string) {
	f.t.Helper()

	if err := os.WriteFile(filepath.Join(f.root, proposal.ConfigFile), []byte(text), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *filedAdvice) started() {
	f.t.Helper()

	data, _, err := proposal.Current(f.root, proposal.ConfigFile)
	if err != nil {
		f.t.Fatal(err)
	}

	y, err := config.Bytes(data)
	if err != nil {
		f.t.Fatal(err)
	}

	v, err := ConfigViewOf(y)
	if err == nil {
		err = f.items.ConfigStarted(f.t.Context(), settingsOf(f.t, string(y.Data)))
	}

	if err != nil || v == nil {
		f.t.Fatal(err)
	}
}

// apply writes the config.yml over and applies the proposal to it.
func (f *filedAdvice) apply(over string) error {
	f.t.Helper()
	f.write(over)

	_, seen, err := proposal.Current(f.root, proposal.ConfigFile)
	if err != nil {
		f.t.Fatal(err)
	}

	hooks := (&App{}).ProposalHooks(f.pr)
	hooks.Check = nil

	_, err = f.store.Apply(f.t.Context(), f.pr.ID, seen, hooks)

	return err
}

// appliedMessages files key = 3 over filed, applies it over applied and returns what the agent gets after read_after,
// with the applied proposal's note.
func appliedMessages(t *testing.T, key, filed, applied string) (messages []string, note string) {
	t.Helper()

	ctx, f := t.Context(), fileAdvice(t, key, filed)
	db := f.db

	if err := f.apply(applied); err != nil {
		t.Fatal(err)
	}

	pr, err := f.store.Get(ctx, f.pr.ID)
	if err != nil {
		t.Fatal(err)
	}

	f.started()

	bodies := func(after time.Duration) []string {
		subs := &bus.Subs{DB: db, Now: func() time.Time { return time.Now().Add(after) }}
		if derr := subs.Deliver(ctx); derr != nil {
			t.Fatal(derr)
		}

		rows, derr := bus.MessagesTo(ctx, db, "keeper", 10, false, time.Now().Add(after).Unix())
		if derr != nil {
			t.Fatal(derr)
		}

		out := make([]string, 0, len(rows))
		for i := range rows {
			out = append(out, rows[i].Body)
		}

		return out
	}

	if got := bodies(time.Hour); len(got) != 0 {
		t.Fatalf("before read_after: %q", got)
	}

	return bodies(25 * time.Hour), pr.Note
}

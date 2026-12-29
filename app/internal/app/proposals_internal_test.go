package app

import (
	"bytes"
	"cmp"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/bus"
	"patrol/internal/config"
	"patrol/internal/features"
	"patrol/internal/paths"
	"patrol/internal/proposal"
	"patrol/internal/repocfg"
	"patrol/internal/repotest"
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
		{"no limit", "issues.steps.code.parallel", "issues:\n  parallel: 2\n", "", "0", "file an issue"},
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

// TestEverySettingAppliesAlone: each allowed key takes its value and moves no other, on a commented and a filled config;
// on the commented one each goes back to its default.
func TestEverySettingAppliesAlone(t *testing.T) {
	t.Parallel()

	man, err := NewManifest()
	if err != nil {
		t.Fatal(err)
	}

	example, err := os.ReadFile(repotest.Path(config.ExampleName))
	if err != nil {
		t.Fatal(err)
	}

	keys := man.Settings()

	for name, c := range map[string]struct {
		data []byte
		take func(config.AllowedKey) bool
	}{
		"commented": {config.Commented(example), func(config.AllowedKey) bool { return true }},
		"filled": {example, func(k config.AllowedKey) bool {
			return slices.Contains([]string{"issues.steps.checks.memory", "issues.steps.groom.slot", "issues.steps.land.batch",
				"tasks.steps.code.parallel", "reviews.steps.review.parallel", "issues.budget", "issues.parallel"}, k.Key)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			before, err := effectiveSettings(c.data)
			if err != nil {
				t.Fatal(err)
			}

			for _, k := range keys {
				if c.take(k) {
					t.Run(k.Key, func(t *testing.T) {
						t.Parallel()
						checkAppliesAlone(t, man, c.data, before, k, name == "commented")
					})
				}
			}
		})
	}
}

func checkAppliesAlone(t *testing.T, man *features.Manifest, data []byte, before map[string]string, k config.AllowedKey, back bool) {
	t.Helper()

	var builtin map[string]string

	sec := man.Section(k.Feature)
	path := strings.TrimPrefix(k.Key, k.Feature+".")

	if e, ok := sec.(interface{ SettingEntries() []string }); ok && slices.Contains(e.SettingEntries(), path) {
		builtin = config.EntryDefaults(sec, path[:strings.LastIndexByte(path, '.')])
	}

	value := otherValue(k, before[k.Key])

	var (
		read  []byte
		after map[string]string
	)

	// Each document is read once; the commented one, which goes back, sets no key, as an empty one.
	hooks := proposal.Hooks{Effective: func(d []byte) (map[string]string, error) {
		if bytes.Equal(d, data) || back && len(d) == 0 {
			return before, nil
		}

		if after != nil && bytes.Equal(d, read) {
			return after, nil
		}

		out, err := effectiveSettings(d)
		read, after = d, out

		return out, err
	}}

	set, _, err := hooks.Set(data, k.Key, value, builtin)
	if err != nil {
		t.Fatalf("%s: %v", value, err)
	}

	if after[k.Key] != value {
		t.Errorf("in effect %q, want %q", after[k.Key], value)
	}

	if !back {
		return
	}

	// Equal bytes have equal settings in effect.
	if got, err := hooks.Unset(set, k.Key, builtin); err != nil || !bytes.Equal(got, data) {
		t.Errorf("back to default: %v, the file differs from the first: %v", err, !bytes.Equal(got, data))
	}
}

// otherValue is a value of the key's kind that is not now and that the config takes.
func otherValue(k config.AllowedKey, now string) string {
	// The keys bound to each other, whose value must lie within another's.
	bound := map[string]string{"kind.devkube.ports.last": "65000", "issues.limits.rounds_user": "9",
		"store.disk_free_warn": "40", "issues.steps.land.parallel": "0"}
	if v, ok := bound[k.Key]; ok {
		return v
	}

	values := map[config.Kind][]string{config.KindInt: {"3", "1"}, config.KindFloat: {"0.5", "0.25"},
		config.KindDuration: {"7m", "9m"}, config.KindBool: {"false", "true"}}[k.Kind]

	if now != values[0] {
		return values[0]
	}

	return values[1]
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

	hooks := (&App{Base: &Base{Paths: &paths.Paths{}}}).ProposalHooks(f.pr)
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

	return afterADay(t, db), pr.Note
}

// afterADay is what the keeper gets 25 hours from now; it fails when a message comes within the first hour.
func afterADay(t *testing.T, db *sql.DB) []string {
	t.Helper()

	ctx := t.Context()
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

	return bodies(25 * time.Hour)
}

func TestSwitchAdviceReturns(t *testing.T) {
	t.Parallel()

	ctx, root := t.Context(), t.TempDir()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(root, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	store := proposal.New(db)

	if _, err = store.Add(ctx, &proposal.Draft{Author: "keeper", Target: proposal.Plain, Root: root, Path: "docker-power",
		Why: "docker-power: off → on", Direct: true, Setting: "docker-power", Recommendation: &proposal.Recommendation{Agent: "keeper",
			Value: "on", Was: "off", Command: "power on docker", Reading: "11 cold starts", Expect: "shorter wait", ReadAfter: "24h"}}); err != nil {
		t.Fatal(err)
	}

	hooks := (&App{Base: &Base{Paths: &paths.Paths{}}}).ProposalHooks

	if pr, serr := store.SettleSwitch(ctx, "power on kind", hooks); serr != nil || pr != nil {
		t.Errorf("another command settled %+v, %v", pr, serr)
	}

	pr, err := store.SettleSwitch(ctx, "power on docker", hooks)
	if err != nil || pr == nil || pr.State != proposal.Applied {
		t.Fatalf("settled %+v, %v", pr, err)
	}

	got := afterADay(t, db)
	if len(got) != 1 || !strings.Contains(got[0], pr.Setting+" off → on") || !strings.Contains(got[0], `"11 cold starts"`) ||
		!strings.Contains(got[0], `"shorter wait"`) || !strings.Contains(got[0], "recommend off again") {
		t.Errorf("messages %q", got)
	}
}

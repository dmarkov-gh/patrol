package patrol

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"patrol/internal/card"
	"patrol/internal/dashboard"
	"patrol/internal/diskuse"
	"patrol/internal/dispatch"
	"patrol/internal/features"
	"patrol/internal/journal"
	"patrol/internal/proc"
	"patrol/internal/roles/rolestest"
	"patrol/internal/rollouts"
	"patrol/internal/session"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

func TestPruneTexts(t *testing.T) {
	t.Parallel()

	cases := map[string][2]string{
		"none":   {sweepText(nil), ""},
		"sweep":  {sweepText([]string{"DEMO-7"}), "swept empty card dir DEMO-7"},
		"sweeps": {sweepText([]string{"DEMO-7", "DEMO-8"}), "swept empty card dirs DEMO-7, DEMO-8"},
	}

	for name, c := range cases {
		if c[0] != c[1] {
			t.Errorf("%s: %q, want %q", name, c[0], c[1])
		}
	}
}

func TestStepLogKeepRequired(t *testing.T) {
	t.Parallel()

	c := NewConfig(testManifest())
	if c.StepLogKeep != 7*24*time.Hour {
		t.Fatalf("step_log_keep %v, want 168h", c.StepLogKeep)
	}

	c.StepLogKeep = 0
	if err := c.validateRequired(); !errors.Is(err, ErrConfig) {
		t.Fatalf("step_log_keep 0: %v", err)
	}
}

func TestTuningKeepsDefault(t *testing.T) {
	t.Parallel()

	c := NewConfig(testManifest())
	if c.JournalKeep != 720*time.Hour || c.ChatterKeep != 24*time.Hour || c.CallKeep != 720*time.Hour {
		t.Fatalf("journal_keep %v, chatter_keep %v, call_keep %v; want 720h, 24h, 720h", c.JournalKeep, c.ChatterKeep, c.CallKeep)
	}
}

func TestDeliveryKeepDefaults(t *testing.T) {
	t.Parallel()

	c := NewConfig(testManifest())
	if c.DeliveryKeep != 168*time.Hour || c.DeliveryFailedKeep != 168*time.Hour {
		t.Fatalf("delivery_keep %v, delivery_failed_keep %v; want 168h, 168h", c.DeliveryKeep, c.DeliveryFailedKeep)
	}
}

func TestKeepsRequired(t *testing.T) {
	t.Parallel()

	for name, zero := range map[string]func(*Config){
		"journal_keep":         func(c *Config) { c.JournalKeep = 0 },
		"chatter_keep":         func(c *Config) { c.ChatterKeep = 0 },
		"call_keep":            func(c *Config) { c.CallKeep = 0 },
		"delivery_keep":        func(c *Config) { c.DeliveryKeep = 0 },
		"delivery_failed_keep": func(c *Config) { c.DeliveryFailedKeep = 0 },
		"action_ttl":           func(c *Config) { c.ActionTTL = 0 },
	} {
		c := NewConfig(testManifest())
		zero(c)

		if err := c.validateRequired(); !errors.Is(err, ErrConfig) || !strings.Contains(err.Error(), name) {
			t.Errorf("%s 0: %v, want a config error naming it", name, err)
		}
	}
}

// pruneAll runs every prune job once.
func pruneAll(t *testing.T, p *Patrol) {
	t.Helper()

	for _, id := range dashboard.PruneJobs(testManifest()) {
		j, _ := p.modules().Job(id)
		if j.Run == nil {
			t.Fatalf("prune job %s has no run", id)
		}

		noErrT(t, j.Run(t.Context()))
	}
}

// wantPruned expects, for each feature, one pruned event of patrol's whose text holds the string given for it.
func wantPruned(t *testing.T, p *Patrol, whats map[string]string) {
	t.Helper()

	for feature, what := range whats {
		events, err := journal.List(t.Context(), p.db, &journal.Query{Kinds: []string{dashboard.PrunedKind(feature)}})
		noErrT(t, err)

		n := 0

		for i := range events {
			if strings.Contains(events[i].Text, what) && events[i].Actor == patrolName {
				n++
			}
		}

		if n != 1 {
			t.Errorf("%s events %+v, want one about %s", dashboard.PrunedKind(feature), events, what)
		}
	}
}

func touch(t *testing.T, path string, age time.Duration) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	at := time.Now().Add(-age)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)

	return err == nil
}

func TestPruneSweepsFilesAndMarks(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	ctx, work, run := t.Context(), p.paths.Work, p.paths.Run
	p.tracker, p.sessions = tracker.New(p.db), session.New(p.paths, p.db).WithRoles(rolestest.Must())
	p.runner = p.newRunner()

	_, err := proc.Git(ctx, p.paths.Root, "init", "-q")
	noErrT(t, err)

	part, err := p.tracker.EnsurePart(ctx, "K-1", "g/svc", "K-1-api")
	if err != nil {
		t.Fatal(err)
	}

	owned := "https://h/g/my_svc/-/merge_requests/1"
	orphan := "https://h/g/myXsvc/-/merge_requests/1"

	if _, err = p.db.ExecContext(ctx, `UPDATE item SET mr = ? WHERE id = ?`, owned, part.ID); err != nil {
		t.Fatal(err)
	}

	itemDir := func(id int64) string { return tracker.ItemDir(work, id) }
	noDir, rollLog := int64(9999), func(id int64) string { return rollouts.LogPath(run, id, "0m") }
	areas, asks := filepath.Join(run, "areas"), filepath.Join(run, "asks")
	launch := filepath.Join(run, "launch", "old.zsh")
	files := map[string]bool{ // path: kept
		filepath.Join(itemDir(part.ID), "x"):                true,
		filepath.Join(itemDir(noDir), "x"):                  false,
		rollLog(7):                                          false,
		filepath.Join(areas, "old.jsonl"):                   false,
		filepath.Join(areas, "new.jsonl"):                   true,
		filepath.Join(asks, "old.jsonl"):                    false,
		filepath.Join(asks, "new.jsonl"):                    true,
		filepath.Join(work, "shared", "make", "stale", "x"): false,
		filepath.Join(work, "shared", "make", "fresh", "x"): true,
	}
	oldAgents := filepath.Join(run, "launch", "old.agents.json")
	files[launch], files[oldAgents] = false, false
	files[filepath.Join(run, "launch", "new.agents.json")] = true

	for f := range files {
		touch(t, f, 0)
	}

	for f, class := range map[string]string{"areas/old": diskuse.ClassAreaLogs, "asks/old": diskuse.ClassAskLogs} {
		old := time.Now().Add(-p.cfg.Retention(class) - time.Hour)
		noErrT(t, os.Chtimes(filepath.Join(run, f+".jsonl"), old, old))
	}

	stale := time.Now().Add(-2 * p.cfg.Retention(diskuse.ClassMake))
	noErrT(t, os.Chtimes(filepath.Join(work, "shared", "make", "stale"), stale, stale))

	oldLaunch := time.Now().Add(-2 * p.cfg.Retention(diskuse.ClassLaunch))
	noErrT(t, os.Chtimes(launch, oldLaunch, oldLaunch))
	noErrT(t, os.Chtimes(oldAgents, oldLaunch, oldLaunch))

	seq, err := journal.Record(ctx, p.db, &journal.Event{At: time.Now().Add(-2 * 365 * 24 * time.Hour).Unix(), Kind: "old.line", Actor: "patrol"})
	noErrT(t, err)

	_, err = p.db.ExecContext(ctx, `UPDATE subscription SET seq = ?`, seq+1) // every open cursor has passed the old line
	noErrT(t, err)

	day := 24 * time.Hour
	marks := map[string]struct {
		age  time.Duration
		kept bool
	}{
		"released:" + owned:             {2 * day, true},
		"main:" + owned:                 {2 * day, true},
		"deploy:" + owned + ":stage:5":  {2 * day, true},
		"released:" + orphan:            {2 * day, false},
		"main:" + orphan:                {2 * day, false},
		"deploy:" + orphan + ":stage:5": {2 * day, false},
		"auto-rebase:" + owned:          {2 * day, true},
		"auto-rebase:" + orphan:         {2 * day, false},
		"released:" + orphan + "/new":   {time.Hour, true},
		"retried:1":                     {31 * day, false},
		"refused:K-1":                   {31 * day, false},
		"ci-told:1":                     {31 * day, false},
		"ci-told:2":                     {day, true},
		"retried:2":                     {day, true},
	}

	for name, m := range marks {
		_, err = p.db.ExecContext(ctx, `INSERT INTO mark (name, value, at) VALUES (?, 'x', ?)`, name, time.Now().Add(-m.age).Unix())
		noErrT(t, err)
	}

	pruneAll(t, p)

	for f, kept := range files {
		if exists(f) != kept {
			t.Errorf("%s kept %t, want %t", f, !kept, kept)
		}
	}

	wantPruned(t, p, map[string]string{"issues": "orphan item dirs", "tasks": "orphan rollout logs",
		"team": "old area logs", "store": "old make copies",
		"sessions": "old launch scripts", "events": "old journal lines"})
	wantPruned(t, p, map[string]string{"team": "old ask logs"})

	for name, m := range marks {
		var n int

		noErrT(t, p.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM mark WHERE name = ?`, name).Scan(&n))

		if (n == 1) != m.kept {
			t.Errorf("mark %s kept %t, want %t", name, n == 1, m.kept)
		}
	}
}

func TestPruneUsesClassRetention(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	_, err := proc.Git(t.Context(), p.paths.Root, "init", "-q")
	noErrT(t, err)

	work, run := p.paths.Work, p.paths.Run
	p.tracker, p.sessions = tracker.New(p.db), session.New(p.paths, p.db).WithRoles(rolestest.Must())
	p.runner = p.newRunner()

	files := map[string]string{ // class: the file it holds
		diskuse.ClassLaunch:   filepath.Join(run, "launch", "s.zsh"),
		diskuse.ClassAreaLogs: filepath.Join(run, "areas", "a.jsonl"),
		diskuse.ClassAskLogs:  filepath.Join(run, "asks", "q.jsonl"),
		diskuse.ClassMake:     filepath.Join(work, "shared", "make", "copy", "x"),

		diskuse.ClassAreaShots: filepath.Join(work, "team", "designer", "runs", "area-7", "home.png"),
	}

	for _, keep := range []struct {
		retention time.Duration
		kept      bool
	}{{time.Hour, false}, {6 * time.Hour, true}} {
		for i := range p.cfg.DiskClasses {
			if _, ok := files[p.cfg.DiskClasses[i].Name]; ok {
				p.cfg.DiskClasses[i].Retention = keep.retention
			}
		}

		for _, f := range files {
			touch(t, f, 3*time.Hour)
		}

		for _, dir := range []string{filepath.Join(work, "shared", "make", "copy"), filepath.Join(work, "team", "designer", "runs", "area-7")} {
			noErrT(t, os.Chtimes(dir, time.Now().Add(-3*time.Hour), time.Now().Add(-3*time.Hour)))
		}

		useMoved(p)
		p.modOnce, p.mods = sync.Once{}, nil

		pruneAll(t, p)

		for class, f := range files {
			if exists(f) != keep.kept {
				t.Errorf("%s: %s kept %t at retention %s, want %t", class, f, !keep.kept, keep.retention, keep.kept)
			}
		}
	}
}

// heldOf is the Held of the bound class named class.
func heldOf(t *testing.T, p *Patrol, class string) int {
	t.Helper()

	mods := p.modules().Modules()

	for i := range mods {
		for _, c := range mods[i].Reclaim {
			if c.Class == class {
				h, err := c.Held(t.Context(), time.Now(), c.Keep)
				noErrT(t, err)

				return h.Count
			}
		}
	}

	t.Fatalf("no class %s", class)

	return 0
}

// onRequestClass says no prune job drops the class: finished tasks and the profiler's captures.
func onRequestClass(feature, class string) bool {
	return feature == "tasks" && class == tasksClass || feature == "page" && class == "profiles"
}

func TestClassesCoverPruneJobs(t *testing.T) {
	t.Parallel()

	mods := pauseTestPatrol(t).modules().Modules()

	for i := range mods {
		for _, c := range mods[i].Reclaim {
			if c.What == "" || strings.Contains(c.What, "lane") {
				t.Errorf("class %s of %s says %q, want a text without 'lane'", c.Class, mods[i].Name, c.What)
			}

			if c.OnRequest != onRequestClass(mods[i].Name, c.Class) {
				t.Errorf("class %s of %s on request %t", c.Class, mods[i].Name, c.OnRequest)
			}
		}
	}

	for _, id := range dashboard.PruneJobs(testManifest()) {
		feature := testManifest().OwnerOfJob(id)

		if !slices.ContainsFunc(mods, func(m features.Module) bool {
			return m.Name == feature && slices.ContainsFunc(m.Reclaim, func(c features.Reclaim) bool { return !c.OnRequest })
		}) {
			t.Errorf("prune job %s of %s has no class its run drops", id, feature)
		}
	}
}

func TestDropFeatureMatchesCount(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	ctx, work, run := t.Context(), p.paths.Work, p.paths.Run
	p.tracker, p.sessions = tracker.New(p.db), session.New(p.paths, p.db).WithRoles(rolestest.Must())
	p.runner = p.newRunner()

	_, err := proc.Git(ctx, p.paths.Root, "init", "-q")
	noErrT(t, err)

	launch := filepath.Join(run, "launch", "old.zsh")
	lane := filepath.Join(work, "issues", "lanes", "i9999", "x")
	itemDir := filepath.Join(tracker.ItemDir(work, 9998), "x")

	for _, f := range []string{launch, lane, itemDir} {
		touch(t, f, 0)
	}

	old := time.Now().Add(-2 * p.cfg.Retention(diskuse.ClassLaunch))
	noErrT(t, os.Chtimes(launch, old, old))

	_, err = p.db.ExecContext(ctx, `DELETE FROM subscription`) // no open cursor waits on the event
	noErrT(t, err)

	_, err = p.db.ExecContext(ctx, `INSERT INTO event (at, kind, actor, item) VALUES (1, 'item.state', 'patrol', 9997)`)
	noErrT(t, err)

	noErrT(t, p.cards.Create(ctx, &card.Card{Key: "NOTASK-x", Title: "t"}, "## Next\n"))

	classes := []string{"launch-scripts", "issue-worktrees", "item-dirs", "issues", "tasks"}
	for _, name := range classes {
		if n := heldOf(t, p, name); n != 1 {
			t.Errorf("class %s holds %d, want 1 (for issues: the orphan event)", name, n)
		}
	}

	noErrT(t, p.dropFeature(ctx, "sessions"))
	noErrT(t, p.dropFeature(ctx, "issues"))
	noErrT(t, p.dropFeature(ctx, "tasks"))

	for _, name := range classes[:4] {
		if n := heldOf(t, p, name); n != 0 {
			t.Errorf("class %s holds %d after its feature's prune, want 0", name, n)
		}
	}

	if n := heldOf(t, p, "tasks"); n != 1 || !exists(filepath.Join(work, "tasks", "NOTASK-x", "task.md")) {
		t.Errorf("the tasks class holds %d and its card dir stays %t after the tasks prune, want 1 and true", n,
			exists(filepath.Join(work, "tasks", "NOTASK-x", "task.md")))
	}

	wantPruned(t, p, map[string]string{"issues": "orphan item dirs", "sessions": "old launch scripts"})
	wantPruned(t, p, map[string]string{"issues": "orphan lane dirs"})

	var events int

	noErrT(t, p.db.QueryRowContext(ctx, `SELECT count(*) FROM event WHERE item = 9997`).Scan(&events))

	if events != 0 {
		t.Errorf("%d events of the gone item stayed", events)
	}
}

func noErrT(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

func TestActsWithoutTaskReachPatrolFeed(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	ctx := t.Context()
	url := "https://gitlab.example/x/charts/-/merge_requests/7"

	p.notePrune(ctx, "tasks", sweepText([]string{"DEMO-7"}))
	p.notePrune(ctx, "tasks", "")
	p.release.JournalMR(ctx, url, "merged !7 charts")
	p.journalRollout(ctx, dispatch.CmdRolloutStop, &rollouts.Rollout{Service: "pictures", Env: "prod", Ref: "v1.2.3"})

	feed, err := p.tasks.Feed(ctx, dashboard.FeedKinds(testManifest()), feedScan)
	if err != nil {
		t.Fatal(err)
	}

	var d web.Dashboard

	dashboard.SplitChanges(&d, dashboard.Changes(feed, nil, len(feed)))

	want := []web.ChangeRow{
		{Text: "stopped rollout pictures prod v1.2.3", Tone: toneIdle, Who: userName},
		{Text: "merged !7 charts", Tone: toneDone, Who: userName},
		{Text: "swept empty card dir DEMO-7", Tone: toneIdle, Who: patrolName},
	}

	if len(d.Changes) != len(want) {
		t.Fatalf("changes %+v", d.Changes)
	}

	for i, w := range want {
		if got := d.Changes[i]; got.Text != w.Text || got.Tone != w.Tone || got.Who != w.Who || got.Task != "" {
			t.Errorf("change %d: %+v, want %+v", i, got, w)
		}
	}

	pruned, err := journal.List(ctx, p.db, &journal.Query{Kinds: []string{"prune"}})
	if err != nil || len(pruned) != 0 {
		t.Errorf("prune events %+v, %v, want none", pruned, err)
	}
}

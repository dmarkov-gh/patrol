package rollouts

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"patrol/internal/paths"
	"patrol/internal/store/storetest"
)

func newRepo(t *testing.T) *Repository {
	t.Helper()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	return NewRepository(db)
}

func noErr(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

// pick has the deploy id wait for the user, who picks offsets.
func pick(ctx context.Context, repo *Repository, id int64, now time.Time, offsets []Offset) error {
	if err := repo.Wait(ctx, id); err != nil {
		return err
	}

	return repo.Run(ctx, id, now, offsets)
}

// openRun opens a deploy of d and runs it with offsets.
func openRun(t *testing.T, repo *Repository, d *Deploy, now time.Time, offsets []Offset) int64 {
	t.Helper()

	ctx := t.Context()

	id, err := repo.Open(ctx, d, nil, now)
	if err == nil {
		err = pick(ctx, repo, id, now, offsets)
	}

	noErr(t, err)

	return id
}

var deploy = Deploy{Repo: "gitlab/acme/x", Service: "x", Env: "prod", Ref: "v1.0.1", SHA: "abc"}

func TestOpenLinksMRsToOneDeploy(t *testing.T) {
	t.Parallel()
	ctx, repo, now := t.Context(), newRepo(t), time.Unix(1000, 0)

	a, err := repo.Open(ctx, &deploy, []MR{{Key: "K-1", URL: "u1", Signals: "prod x — logs"}}, now)
	if err != nil {
		t.Fatal(err)
	}

	b, err := repo.Open(ctx, &deploy, []MR{{Key: "K-2", URL: "u2"}, {Key: "K-1", URL: "u1"}}, now)
	if err != nil {
		t.Fatal(err)
	}

	o, err := repo.Get(ctx, a)
	if err != nil {
		t.Fatal(err)
	}

	if a != b || len(o.MRs) != 2 || o.MRs[0].Signals != "prod x — logs" || o.Status != Deploying {
		t.Fatalf("%d %d %+v", a, b, o)
	}
}

func TestConverseKeepsProfile(t *testing.T) {
	t.Parallel()
	ctx, repo, now := t.Context(), newRepo(t), time.Unix(1000, 0)

	id, err := repo.Open(ctx, &deploy, nil, now)
	noErr(t, err)

	noErr(t, repo.Converse(ctx, id, "conv-1", "work"))
	noErr(t, repo.Converse(ctx, id, "conv-2", "patrol"))

	o, err := repo.Get(ctx, id)
	noErr(t, err)

	if o.ClaudeID != "conv-1" || o.Profile != "work" {
		t.Fatalf("the kept pair is overwritten: %q on %q", o.ClaudeID, o.Profile)
	}
}

func TestRecordNeedsAStartedCheck(t *testing.T) {
	t.Parallel()
	ctx, repo, now := t.Context(), newRepo(t), time.Unix(1000, 0)

	id, err := repo.Open(ctx, &deploy, nil, now)
	if err != nil {
		t.Fatal(err)
	}

	noErr(t, pick(ctx, repo, id, now, []Offset{{"15m", 15 * time.Minute}}))

	if err = repo.Record(ctx, id, "15m", OK, "fine", now); !errors.Is(err, ErrNotReady) {
		t.Fatalf("recorded before start: %v", err)
	}

	noErr(t, repo.Start(ctx, id, "15m", now))
	noErr(t, repo.Record(ctx, id, "15m", OK, "fine", now))

	if err = repo.Record(ctx, id, "15m", Off, "again", now); !errors.Is(err, ErrNotReady) {
		t.Fatalf("recorded twice: %v", err)
	}

	o, err := repo.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}

	unrouted, err := repo.Unrouted(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if o.Status != Done || len(unrouted) != 1 {
		t.Fatalf("rollout %+v unrouted %d", o, len(unrouted))
	}
}

func TestSupersedeSkipsEarlierDeploy(t *testing.T) {
	t.Parallel()
	ctx, repo, now := t.Context(), newRepo(t), time.Unix(1000, 0)

	old, err := repo.Open(ctx, &deploy, nil, now)
	if err != nil {
		t.Fatal(err)
	}

	if err = pick(ctx, repo, old, now, []Offset{{"1h", time.Hour}}); err != nil {
		t.Fatal(err)
	}

	next := deploy
	next.Ref, next.SHA = "v1.0.2", "def"

	id, err := repo.Open(ctx, &next, nil, now)
	if err != nil {
		t.Fatal(err)
	}

	if err = repo.Supersede(ctx, "prod", "x", id, now); err != nil {
		t.Fatal(err)
	}

	o, err := repo.Get(ctx, old)
	if err != nil {
		t.Fatal(err)
	}

	if c := o.Checks[0]; o.Status != Done || c.Verdict != Skipped || c.Routed || c.Text != fmt.Sprintf("superseded by #%d", id) {
		t.Fatalf("old %+v", o)
	}
}

func TestOvertakenSkipsPendingChecks(t *testing.T) {
	t.Parallel()
	ctx, repo, now := t.Context(), newRepo(t), time.Unix(1000, 0)

	id, err := repo.Open(ctx, &deploy, nil, now)
	if err == nil {
		err = pick(ctx, repo, id, now, []Offset{{"15m", 15 * time.Minute}, {"1h", time.Hour}, {"3h", 3 * time.Hour}})
	}

	if err == nil {
		err = repo.Start(ctx, id, "15m", now)
	}

	if err == nil {
		err = repo.Record(ctx, id, "15m", OK, "fine", now)
	}

	if err == nil {
		err = repo.Overtaken(ctx, id, "superseded by v2, which contains v1", now)
	}

	if err != nil {
		t.Fatal(err)
	}

	o, err := repo.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}

	const text = "superseded by v2, which contains v1"

	got := make([]string, 0, len(o.Checks))
	for _, c := range o.Checks {
		got = append(got, fmt.Sprintf("%s %s %q %t", c.Name, c.Verdict, c.Text, c.Routed))
	}

	want := []string{
		"15m ok \"fine\" false",
		"1h skipped \"" + text + "\" false",
		"3h skipped \"" + text + "\" true",
	}

	if o.Status != Done || !slices.Equal(got, want) {
		t.Fatalf("rollout %s got %q, want %q", o.Status, got, want)
	}
}

func TestRecordKeepsOneLine(t *testing.T) {
	t.Parallel()
	ctx, repo, now := t.Context(), newRepo(t), time.Unix(1000, 0)

	id, err := repo.Open(ctx, &deploy, nil, now)
	if err == nil {
		err = pick(ctx, repo, id, now, []Offset{{"15m", 15 * time.Minute}})
	}

	if err == nil {
		err = repo.Start(ctx, id, "15m", now)
	}

	if err == nil {
		err = repo.Record(ctx, id, "15m", Off, "errors up\nprod https://x v1\x1b[0m", now, "pods: 2, ready\nx\x1b", " ", "p95 up")
	}

	if err != nil {
		t.Fatal(err)
	}

	o, err := repo.Get(ctx, id)
	if err != nil || o.Checks[0].Text != "errors up prod https://x v1 [0m" || o.Checks[0].Report != "- pods: 2, ready x\n- p95 up" {
		t.Fatalf("%q %q %v", o.Checks[0].Text, o.Checks[0].Report, err)
	}
}

func get(t *testing.T, repo *Repository, id int64) *Rollout {
	t.Helper()

	o, err := repo.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}

	return o
}

func running(t *testing.T, repo *Repository, now time.Time) int64 {
	t.Helper()

	ctx := t.Context()

	id, err := repo.Open(ctx, &deploy, nil, now)
	if err == nil {
		err = pick(ctx, repo, id, now, []Offset{{"0m", 0}, {"30m", 30 * time.Minute}, {"6h", 6 * time.Hour}})
	}

	if err != nil {
		t.Fatal(err)
	}

	return id
}

func pass(t *testing.T, repo *Repository, id int64, name string, now time.Time) {
	t.Helper()

	ctx := t.Context()
	if err := repo.Start(ctx, id, name, now); err != nil {
		t.Fatal(err)
	}

	if err := repo.Record(ctx, id, name, OK, "fine", now); err != nil {
		t.Fatal(err)
	}
}

// Only the first check is scheduled; each passed one schedules the next, from run_at or now when overdue.
func TestPassedCheckSchedulesTheNext(t *testing.T) {
	t.Parallel()
	ctx, repo, now := t.Context(), newRepo(t), time.Unix(1000, 0)
	id := running(t, repo, now)

	due, err := repo.Due(ctx, now)
	if err != nil || len(due) != 1 || due[0].Name != "0m" {
		t.Fatalf("due %+v, %v", due, err)
	}

	pass(t, repo, id, "0m", now)

	if c := get(t, repo, id).Checks; c[1].DueAt != now.Add(30*time.Minute).Unix() || c[2].DueAt != 0 {
		t.Fatalf("checks %+v", c)
	}

	late := now.Add(2 * time.Hour)
	pass(t, repo, id, "30m", late)

	if c := get(t, repo, id).Checks; c[2].DueAt != now.Add(6*time.Hour).Unix() {
		t.Fatalf("checks %+v", c)
	}

	pass(t, repo, id, "6h", now.Add(7*time.Hour))

	if o := get(t, repo, id); o.Status != Done || o.DoneAt != now.Add(7*time.Hour).Unix() {
		t.Fatalf("rollout %+v", o)
	}
}

func TestOffStopsTheSchedule(t *testing.T) {
	t.Parallel()
	ctx, repo, now := t.Context(), newRepo(t), time.Unix(1000, 0)
	id := running(t, repo, now)

	if err := repo.Start(ctx, id, "0m", now); err != nil {
		t.Fatal(err)
	}

	if err := repo.Record(ctx, id, "0m", Off, "errors up", now); err != nil {
		t.Fatal(err)
	}

	if o := get(t, repo, id); o.Status != Stopped || o.Checks[1].DueAt != 0 {
		t.Fatalf("rollout %+v", o)
	}

	if due, _ := repo.Due(ctx, now.Add(time.Hour)); len(due) != 0 {
		t.Fatalf("due %+v", due)
	}

	if err := repo.RunNow(ctx, id, now); err != nil {
		t.Fatal(err)
	}

	if o := get(t, repo, id); o.Status != Running || o.Checks[0].Verdict != "" || o.Checks[0].DueAt != now.Unix() {
		t.Fatalf("rerun %+v", o)
	}
}

// A check whose session failed runs once more a minute later; the second failure stops the deploy.
func TestRetryStopsAfterTheSecondAttempt(t *testing.T) {
	t.Parallel()
	ctx, repo, now := t.Context(), newRepo(t), time.Unix(1000, 0)
	id := running(t, repo, now)

	noErr(t, repo.Start(ctx, id, "0m", now))
	noErr(t, repo.Retry(ctx, id, "0m", "timed out", now))

	o := get(t, repo, id)
	if o.Status != Running || o.Checks[0].StartedAt != 0 || o.Checks[0].DueAt != now.Add(time.Minute).Unix() {
		t.Fatalf("first failure %+v", o)
	}

	noErr(t, repo.Start(ctx, id, "0m", now))
	noErr(t, repo.Retry(ctx, id, "0m", "timed out", now))

	unrouted, err := repo.Unrouted(ctx)
	if o = get(t, repo, id); o.Status != Stopped || o.Checks[0].Verdict != Error || err != nil || len(unrouted) != 1 {
		t.Fatalf("second failure %+v, unrouted %d", o, len(unrouted))
	}
}

func TestRequeueKeepsTheAttempt(t *testing.T) {
	t.Parallel()
	ctx, repo, now := t.Context(), newRepo(t), time.Unix(1000, 0)
	id := running(t, repo, now)

	for range attempts + 1 {
		noErr(t, repo.Start(ctx, id, "0m", now.Add(time.Hour)))
		noErr(t, repo.Requeue(ctx, id, "0m", "paused while away"))
	}

	if err := repo.Record(ctx, id, "0m", OK, "late", now); !errors.Is(err, ErrNotReady) {
		t.Fatalf("recorded after requeue: %v", err)
	}

	if due := get(t, repo, id).Checks[0].DueAt; due != now.Unix() {
		t.Fatalf("due at %d after requeue, want %d", due, now.Unix())
	}

	if err := repo.Start(ctx, id, "0m", now); err != nil {
		t.Fatal(err)
	}

	if err := repo.Retry(ctx, id, "0m", "timed out", now); err != nil {
		t.Fatal(err)
	}

	if o := get(t, repo, id); o.Status != Running || o.Checks[0].Verdict != "" || o.Checks[0].StartedAt != 0 {
		t.Fatalf("requeued %+v", o)
	}
}

func TestStopEndsOnlyTheRunningCheck(t *testing.T) {
	t.Parallel()
	ctx, repo, now := t.Context(), newRepo(t), time.Unix(1000, 0)
	id := running(t, repo, now)

	if err := repo.Stop(ctx, id, now); !errors.Is(err, ErrState) {
		t.Fatalf("stopped an idle rollout: %v", err)
	}

	if err := repo.Start(ctx, id, "0m", now); err != nil {
		t.Fatal(err)
	}

	if err := repo.Stop(ctx, id, now); err != nil {
		t.Fatal(err)
	}

	unrouted, _ := repo.Unrouted(ctx)
	if o := get(t, repo, id); o.Status != Stopped || o.Checks[0].Verdict != "stopped" || len(unrouted) != 0 {
		t.Fatalf("rollout %+v", o)
	}
}

func TestCancelSkipsUnfinishedChecks(t *testing.T) {
	t.Parallel()
	ctx, repo, now := t.Context(), newRepo(t), time.Unix(1000, 0)
	id := running(t, repo, now)

	if err := repo.Cancel(ctx, id, now); err != nil {
		t.Fatal(err)
	}

	o := get(t, repo, id)
	if o.Status != Done || len(o.Checks) != 3 || o.Checks[2].Verdict != Skipped {
		t.Fatalf("rollout %+v", o)
	}

	if err := repo.Cancel(ctx, id, now); !errors.Is(err, ErrState) {
		t.Fatalf("cancelled twice: %v", err)
	}
}

func TestRolloutFailed(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		verdicts []string
		want     bool
	}{
		{"off", []string{OK, Off}, true},
		{"error", []string{Error}, true},
		{"stopped", []string{Stopped}, true},
		{"ok", []string{OK, OK}, false},
		{"skipped", []string{OK, Skipped}, false},
		{"pending", []string{"", ""}, false},
	} {
		o := &Rollout{}
		for _, v := range tc.verdicts {
			o.Checks = append(o.Checks, Check{Verdict: v})
		}

		if got := o.Failed(); got != tc.want {
			t.Errorf("%s: Failed() = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestRolloutFailedAfterCancel(t *testing.T) {
	t.Parallel()
	ctx, repo, now := t.Context(), newRepo(t), time.Unix(1000, 0)
	id := running(t, repo, now)

	noErr(t, repo.Start(ctx, id, "0m", now))
	noErr(t, repo.Record(ctx, id, "0m", Error, "broken", now))
	noErr(t, repo.Cancel(ctx, id, now))

	if !get(t, repo, id).Failed() {
		t.Error("a cancelled rollout with an error check is not failed")
	}

	other := openRun(t, repo, &Deploy{Repo: "gitlab/acme/y", Service: "y", Env: "prod", Ref: "v2", SHA: "def"}, now,
		[]Offset{{"0m", 0}, {"30m", 30 * time.Minute}})

	noErr(t, repo.Cancel(ctx, other, now))

	if get(t, repo, other).Failed() {
		t.Error("a cancelled rollout with only pending checks is failed")
	}
}

// A deploy whose pods never served goes back to waiting for them on a rerun or a redeploy.
func TestStalledDeployStartsOver(t *testing.T) {
	t.Parallel()
	ctx, repo, now := t.Context(), newRepo(t), time.Unix(1000, 0)

	id, err := repo.Open(ctx, &deploy, nil, now)
	if err == nil {
		err = repo.Stall(ctx, id, Off, "not serving", now, false)
	}

	if err != nil {
		t.Fatal(err)
	}

	if o := get(t, repo, id); o.Status != Stopped || len(o.Checks) != 1 {
		t.Fatalf("stalled %+v", o)
	}

	later := now.Add(time.Hour)
	if _, err = repo.Open(ctx, &deploy, nil, later); err != nil {
		t.Fatal(err)
	}

	if o := get(t, repo, id); o.Status != Deploying || len(o.Checks) != 0 || o.DeployAt != later.Unix() {
		t.Fatalf("redeployed %+v", o)
	}
}

func TestDisplacedDeployStartsOver(t *testing.T) {
	t.Parallel()
	ctx, repo, now := t.Context(), newRepo(t), time.Unix(1000, 0)
	d := deploy
	d.Base = "v1"

	id := openRun(t, repo, &d, now, []Offset{{"0m", 0}, {"30m", 30 * time.Minute}})
	noErr(t, repo.Displace(ctx, id, "replaced", now.Add(time.Minute)))

	o := get(t, repo, id)
	checkDisplaced(t, o)

	d.Base = "v2"
	_, err := repo.Open(ctx, &d, nil, now.Add(time.Hour))
	noErr(t, err)

	if o = get(t, repo, id); o.Status != Deploying || len(o.Checks) != 0 || o.Base != "v2" {
		t.Fatalf("redeployed %+v", o)
	}

	err = repo.Displace(ctx, id, "replaced again", now.Add(2*time.Hour))
	if err == nil {
		err = repo.RunNow(ctx, id, now.Add(3*time.Hour))
	}

	if err != nil {
		t.Fatal(err)
	}

	if o = get(t, repo, id); o.Status != Deploying || o.Base != "" {
		t.Fatalf("rerun %+v", o)
	}
}

func checkDisplaced(t *testing.T, o *Rollout) {
	t.Helper()

	if o.Status != Stopped || o.RunAt != 0 || o.Base != "v1" || len(o.Checks) != 3 {
		t.Fatalf("displaced %+v", o)
	}

	for i := range o.Checks {
		checkDisplacedCheck(t, &o.Checks[i])
	}
}

func checkDisplacedCheck(t *testing.T, c *Check) {
	t.Helper()

	switch c.Name {
	case "deploy":
		if c.Verdict != Off || c.Routed || c.Text != "replaced" {
			t.Errorf("deploy check %+v", c)
		}
	default:
		if c.Verdict != Skipped || !c.Routed {
			t.Errorf("check %+v", c)
		}
	}
}

func TestPruneKeepsUnfinished(t *testing.T) {
	t.Parallel()
	ctx, repo, now := t.Context(), newRepo(t), time.Unix(1000, 0)
	id := running(t, repo, now)

	if n, err := repo.Prune(ctx, now.Add(time.Hour)); err != nil || n != 0 {
		t.Fatalf("pruned %d: %v", n, err)
	}

	if err := repo.Cancel(ctx, id, now); err != nil {
		t.Fatal(err)
	}

	if n, err := repo.Prune(ctx, now.Add(time.Hour)); err != nil || n != 1 {
		t.Fatalf("pruned %d: %v", n, err)
	}

	if _, err := repo.Get(ctx, id); !errors.Is(err, ErrNoRollout) {
		t.Fatalf("kept: %v", err)
	}
}

func TestSweepLogsAfterPruneAndDelete(t *testing.T) {
	t.Parallel()

	ctx, repo, now, work := t.Context(), newRepo(t), time.Unix(1000, 0), t.TempDir()
	pruned, deleted, live := runWithLogs(t, repo, work, "a"), runWithLogs(t, repo, work, "b"), runWithLogs(t, repo, work, "c")

	noErr(t, repo.Cancel(ctx, pruned, now))

	if n, err := repo.Prune(ctx, now.Add(time.Hour)); err != nil || n != 1 {
		t.Fatalf("pruned %d: %v", n, err)
	}

	noErr(t, repo.Delete(ctx, deleted))

	stray := filepath.Join(work, "rollout", "notes-x.jsonl")
	noErr(t, os.WriteFile(stray, nil, 0o600))

	if n, err := repo.SweepLogs(ctx, work); err != nil || n != 4 {
		t.Fatalf("swept %d: %v, want the logs of the pruned and the deleted", n, err)
	}

	for _, id := range []int64{pruned, deleted, live} {
		for _, name := range []string{"0m", "30m"} {
			_, err := os.Stat(LogPath(work, id, name))
			if (err == nil) != (id == live) {
				t.Fatalf("log %d-%s kept %t", id, name, err == nil)
			}
		}
	}

	if _, err := os.Stat(stray); err != nil {
		t.Fatalf("stray file: %v", err)
	}
}

func TestFinishedAndOrphanLogs(t *testing.T) {
	t.Parallel()

	ctx, repo, now, work := t.Context(), newRepo(t), time.Unix(1000, 0), t.TempDir()
	done, deleted, live := runWithLogs(t, repo, work, "a"), runWithLogs(t, repo, work, "b"), runWithLogs(t, repo, work, "c")

	noErr(t, repo.Cancel(ctx, done, now))
	noErr(t, repo.Delete(ctx, deleted))

	if n, err := repo.Finished(ctx, now.Add(time.Hour)); err != nil || n != 1 {
		t.Fatalf("finished %d: %v, want the cancelled one", n, err)
	}

	if n, err := repo.Finished(ctx, now.Add(-time.Hour)); err != nil || n != 0 {
		t.Fatalf("finished %d: %v before its time", n, err)
	}

	logs, err := repo.OrphanLogs(ctx, work)
	noErr(t, err)

	if want := []string{LogPath(work, deleted, "0m"), LogPath(work, deleted, "30m")}; !slices.Equal(logs, want) {
		t.Fatalf("orphan logs %v, want those of the deleted rollout %v, not of #%d", logs, want, live)
	}
}

// runWithLogs runs a deploy of service svc and writes a log for each of its checks.
func runWithLogs(t *testing.T, repo *Repository, work, svc string) int64 {
	t.Helper()

	d := deploy
	d.Service = svc
	id := openRun(t, repo, &d, time.Unix(1000, 0), []Offset{{"0m", 0}, {"30m", 30 * time.Minute}})

	for _, name := range []string{"0m", "30m"} {
		log := LogPath(work, id, name)
		noErr(t, os.MkdirAll(filepath.Dir(log), 0o750))
		noErr(t, os.WriteFile(log, []byte("{}\n"), 0o600))
	}

	return id
}

var later = []Offset{{"6h", 6 * time.Hour}, {"24h", 24 * time.Hour}}

func servedTag(t *testing.T, repo *Repository, now time.Time) int64 {
	t.Helper()

	ctx := t.Context()

	id, err := repo.Open(ctx, &deploy, nil, now)
	if err == nil {
		err = pick(ctx, repo, id, now, []Offset{{"0m", 0}, {"30m", 30 * time.Minute}})
	}

	if err != nil {
		t.Fatal(err)
	}

	return id
}

func TestExtendReopensDone(t *testing.T) {
	t.Parallel()
	ctx, repo, now := t.Context(), newRepo(t), time.Unix(1000, 0)
	id := servedTag(t, repo, now)
	pass(t, repo, id, "0m", now)
	pass(t, repo, id, "30m", now.Add(time.Hour))

	if o := get(t, repo, id); o.Status != Done {
		t.Fatalf("rollout %+v", o)
	}

	if err := repo.Extend(ctx, id, later, now.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}

	o := get(t, repo, id)
	if o.Status != Running || o.DoneAt != 0 || len(o.Checks) != 4 || o.Checks[2].Name != "6h" || o.Checks[2].DueAt != now.Add(6*time.Hour).Unix() || o.Checks[3].DueAt != 0 {
		t.Fatalf("rollout %+v", o)
	}
}

func TestExtendWhilePending(t *testing.T) {
	t.Parallel()
	ctx, repo, now := t.Context(), newRepo(t), time.Unix(1000, 0)
	id := servedTag(t, repo, now)
	pass(t, repo, id, "0m", now)

	if err := repo.Extend(ctx, id, later, now); err != nil {
		t.Fatal(err)
	}

	if c := get(t, repo, id).Checks; len(c) != 4 || c[2].DueAt != 0 {
		t.Fatalf("checks %+v", c)
	}

	pass(t, repo, id, "30m", now.Add(time.Hour))

	if c := get(t, repo, id).Checks; c[2].DueAt != now.Add(6*time.Hour).Unix() {
		t.Fatalf("checks %+v", c)
	}
}

func TestExtendRefused(t *testing.T) {
	t.Parallel()
	ctx, repo, now := t.Context(), newRepo(t), time.Unix(1000, 0)

	failed := servedTag(t, repo, now)
	noErr(t, repo.Start(ctx, failed, "0m", now))
	noErr(t, repo.Record(ctx, failed, "0m", Off, "bad", now))

	if err := repo.Extend(ctx, failed, later, now); !errors.Is(err, ErrState) {
		t.Errorf("non-ok check: %v", err)
	}

	other := deploy
	other.Ref, other.SHA = "v1.0.2", "def"

	id := openRun(t, repo, &other, now, []Offset{{"0m", 0}, {"30m", 30 * time.Minute}})
	noErr(t, repo.Cancel(ctx, id, now))

	if err := repo.Extend(ctx, id, later, now); !errors.Is(err, ErrState) {
		t.Errorf("cancelled: %v", err)
	}

	third := deploy
	third.Ref, third.SHA = "v1.0.3", "ghi"

	id = openRun(t, repo, &third, now, []Offset{{"0m", 0}})
	pass(t, repo, id, "0m", now)

	fourth := deploy
	fourth.Ref, fourth.SHA = "v1.0.4", "jkl"

	newer := openRun(t, repo, &fourth, now, []Offset{{"0m", 0}})

	if err := repo.Extend(ctx, id, later, now); !errors.Is(err, ErrState) {
		t.Errorf("replaced: %v", err)
	}

	id = newer
	pass(t, repo, id, "0m", now)

	noErr(t, repo.Extend(ctx, id, later, now))

	if err := repo.Extend(ctx, id, later, now); !errors.Is(err, ErrState) {
		t.Errorf("already extended: %v", err)
	}
}

func TestIDsAreNeverReused(t *testing.T) {
	t.Parallel()
	ctx, repo, now := t.Context(), newRepo(t), time.Unix(1000, 0)

	var last int64

	open := func(sha string) int64 {
		t.Helper()

		d := deploy
		d.SHA = sha

		id, err := repo.Open(ctx, &d, nil, now)
		if err != nil {
			t.Fatal(err)
		}

		if id <= last {
			t.Fatalf("id %d after %d", id, last)
		}

		last = id

		return id
	}

	open("a")
	open("b")
	newest := open("c")

	if err := repo.Delete(ctx, newest); err != nil {
		t.Fatal(err)
	}

	newest = open("d")

	if err := repo.Cancel(ctx, newest, now); err != nil {
		t.Fatal(err)
	}

	if _, err := repo.Prune(ctx, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}

	open("e")
}

func TestRecordRejectsUnknownVerdict(t *testing.T) {
	t.Parallel()
	ctx, repo, now := t.Context(), newRepo(t), time.Unix(1000, 0)
	id := running(t, repo, now)

	noErr(t, repo.Start(ctx, id, "0m", now))

	if err := repo.Record(ctx, id, "0m", "maybe", "x", now); !errors.Is(err, ErrVerdict) {
		t.Fatalf("unknown verdict: %v", err)
	}

	if c := get(t, repo, id).Checks[0]; c.Verdict != "" {
		t.Fatalf("verdict stored: %+v", c)
	}
}

// openFor opens a deploy of ref linked to K-1.
func openFor(t *testing.T, repo *Repository, ref string, now time.Time) int64 {
	t.Helper()

	d := deploy
	d.Ref, d.SHA = ref, ref

	id, err := repo.Open(t.Context(), &d, []MR{{Key: "K-1", URL: "u-" + ref}}, now)
	noErr(t, err)

	return id
}

func wantState(t *testing.T, what string, err error) {
	t.Helper()

	if !errors.Is(err, ErrState) {
		t.Errorf("%s: %v, want ErrState", what, err)
	}
}

// Wait moves a deploying rollout to choosing with no check; a second Wait, Run and Skip are refused out of turn.
func TestWaitMovesToChoosing(t *testing.T) {
	t.Parallel()
	ctx, repo, now := t.Context(), newRepo(t), time.Unix(1000, 0)
	id := openFor(t, repo, "v1.0.1", now)

	wantState(t, "run before the pick", repo.Run(ctx, id, now, []Offset{{"0m", 0}}))
	wantState(t, "skip before the deploy served", repo.Skip(ctx, id, now))
	noErr(t, repo.Wait(ctx, id))
	wantState(t, "second wait", repo.Wait(ctx, id))

	if o := get(t, repo, id); o.Status != Choosing || len(o.Checks) != 0 || o.RunAt != 0 {
		t.Errorf("waiting %+v", o)
	}

	list, err := repo.Unfinished(ctx, "K-1")
	if want := fmt.Sprintf("#%d prod x choosing", id); err != nil || len(list) != 1 || list[0] != want {
		t.Errorf("unfinished %v %v", list, err)
	}
}

// Run from choosing schedules exactly the picked checks, the first due at its offset from the pick.
func TestRunSchedulesThePick(t *testing.T) {
	t.Parallel()
	ctx, repo, now := t.Context(), newRepo(t), time.Unix(1000, 0)
	id := openFor(t, repo, "v1.0.1", now)

	noErr(t, repo.Wait(ctx, id))
	noErr(t, repo.Run(ctx, id, now, []Offset{{"0m", 0}, {"4h", 4 * time.Hour}}))

	o := get(t, repo, id)
	if o.Status != Running || o.RunAt != now.Unix() || len(o.Checks) != 2 || o.Checks[0].DueAt != now.Unix() || o.Checks[1].DueAt != 0 {
		t.Errorf("running %+v", o)
	}

	wantState(t, "second run", repo.Run(ctx, id, now, []Offset{{"1h", time.Hour}}))
	wantState(t, "skip of a running rollout", repo.Skip(ctx, id, now))

	due, err := repo.Due(ctx, now.Add(48*time.Hour))
	if err != nil || len(due) != 1 || due[0].RolloutID != id {
		t.Errorf("due %+v %v, want the picked first check only", due, err)
	}
}

// Skip ends a choosing rollout as done with an unrouted choice check skipped by the user.
func TestSkipEndsTheRollout(t *testing.T) {
	t.Parallel()
	ctx, repo, now := t.Context(), newRepo(t), time.Unix(1000, 0)
	id := openFor(t, repo, "v1.0.2", now)

	noErr(t, repo.Wait(ctx, id))
	noErr(t, repo.Skip(ctx, id, now.Add(time.Minute)))

	o := get(t, repo, id)
	if o.Status != Done || o.DoneAt != now.Add(time.Minute).Unix() || !o.SkippedByUser() || len(o.Checks) != 1 {
		t.Fatalf("skipped %+v", o)
	}

	if c := o.Checks[0]; c.Name != Choice || c.Verdict != Skipped || c.Routed || c.Text != "skipped by the user" {
		t.Errorf("choice check %+v", c)
	}

	wantState(t, "skip of a done rollout", repo.Skip(ctx, id, now))
}

func TestSetStatusRejectsUnknownStatus(t *testing.T) {
	t.Parallel()
	repo, now := newRepo(t), time.Unix(1000, 0)
	id := running(t, repo, now)

	if err := repo.setStatus(t.Context(), id, "paused"); !errors.Is(err, ErrStatus) {
		t.Fatalf("unknown status: %v", err)
	}

	if o := get(t, repo, id); o.Status != Running {
		t.Fatalf("status %q", o.Status)
	}
}

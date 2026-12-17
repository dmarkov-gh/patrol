package patrol

import (
	"strings"
	"testing"
	"time"

	"patrol/internal/area"
	"patrol/internal/dashboard"
)

const waitsYAML = `
app: {build_timeout: 1m, runtime_reply_wait: 2s, start_gap: 100ms, start_limit: 2, shutdown_wait: 11s, loops_wait: 4s,
  schema_retry_base: 5s, schema_retry_max: 6m, dump_timeout: 7s, dump_retry_timeout: 8s, warm_timeout: 9m,
  run_row_timeout: 3s, late_row_timeout: 12s, local_every: 13m, inbox_every: 1s, max_patch: 1000}
sessions: {ended_span: 2h}
issues: {land_files_wait: 3m, head_ttl: 15s}
tasks: {call_timeout: 14s, mark_keep: 48h, guide_after: 36h, mark_grace: 2h, stall_after: 90s}
team: {leader_daily: 12h, batch_quiet: 3m, batch_max: 20m, needs_quiet: 1m, needs_max: 5m, max_refusals: 5,
  first_recheck: 24h, quality_window: 48h, dump_keep: 2h}
rollouts: {rollout_repeat: 6h}
claude: {usage_threshold: 80}
errors: {seen_for: 24h}
bus: {settled_window: 6h, live_result: 10s, closed_window: 3h}
page: {now_kept: 2m, talk_span: 90s, window: 3, heartbeat: 20s, paint_timeout: 4s, action_kept: 1m, failed_kept: 5m, problem_kept: 6m, publish_throttle: 100ms, key_life: 30s,
  preview_key_life: 2h, header_timeout: 3s, shutdown_timeout: 2s, stream_ping: 9s, stamp_every: 1s, user_act_keep: 5m,
  dump_records: 7, dump_job_runs: 8, dump_captures: 3}
`

func TestWaitsComeFromTheirSections(t *testing.T) {
	t.Parallel()

	c, err := read(t, waitsYAML)
	if err != nil {
		t.Fatal(err)
	}

	for name, got := range map[string][2]time.Duration{
		"build_timeout": {c.BuildTimeout, time.Minute}, "runtime_reply_wait": {c.RuntimeReplyWait, 2 * time.Second},
		"start_gap": {c.StartGap, 100 * time.Millisecond}, "shutdown_wait": {c.ShutdownWait, 11 * time.Second},
		"loops_wait": {c.LoopsWait, 4 * time.Second}, "schema_retry_base": {c.SchemaRetryBase, 5 * time.Second},
		"schema_retry_max": {c.SchemaRetryMax, 6 * time.Minute}, "dump_timeout": {c.DumpTimeout, 7 * time.Second},
		"dump_retry_timeout": {c.DumpRetryTimeout, 8 * time.Second}, "warm_timeout": {c.WarmTimeout, 9 * time.Minute},
		"run_row_timeout": {c.RunRowTimeout, 3 * time.Second}, "late_row_timeout": {c.LateRowTimeout, 12 * time.Second},
		"local_every": {c.LocalEvery, 13 * time.Minute}, "inbox_every": {c.InboxEvery, time.Second},
		"ended_span": {c.EndedSpan, 2 * time.Hour}, "land_files_wait": {c.LandFilesWait, 3 * time.Minute},
		"head_ttl": {c.HeadTTL, 15 * time.Second}, "call_timeout": {c.CallTimeout, 14 * time.Second},
		"mark_keep": {c.MarkKeep, 48 * time.Hour}, "mark_grace": {c.MarkGrace, 2 * time.Hour}, "guide_after": {c.GuideAfter, 36 * time.Hour},
		"stall_after": {c.StallAfter, 90 * time.Second}, "leader_daily": {c.LeaderDaily, 12 * time.Hour},
		"batch_quiet": {c.BatchQuiet, 3 * time.Minute}, "batch_max": {c.BatchMax, 20 * time.Minute},
		"needs_quiet": {c.NeedsQuiet, time.Minute}, "needs_max": {c.NeedsMax, 5 * time.Minute},
		"first_recheck": {c.FirstRecheck, 24 * time.Hour}, "quality_window": {c.QualityWindow, 48 * time.Hour},
		"dump_keep": {c.DumpKeep, 2 * time.Hour}, "rollout_repeat": {c.RolloutRepeat, 6 * time.Hour},
		"seen_for": {c.SeenFor, 24 * time.Hour}, "settled_window": {c.SettledWindow, 6 * time.Hour},
		"live_result": {c.LiveResult, 10 * time.Second}, "closed_window": {c.ClosedWindow, 3 * time.Hour},
		"paint_timeout": {c.UI.PaintTimeout, 4 * time.Second}, "key_life": {c.UI.KeyLife, 30 * time.Second},
		"preview_key_life": {c.UI.PreviewKeyLife, 2 * time.Hour}, "stream_ping": {c.UI.StreamPing, 9 * time.Second},
	} {
		if got[0] != got[1] {
			t.Errorf("%s = %v, want %v", name, got[0], got[1])
		}
	}

	checkWaitCounts(t, c)
}

func TestBoardLimitsFollowTheConfig(t *testing.T) {
	t.Parallel()

	c, err := read(t, waitsYAML)
	if err != nil {
		t.Fatal(err)
	}

	want := dashboard.Limits{ActionKept: time.Minute, FailedKept: 5 * time.Minute, ProblemKept: 6 * time.Minute,
		PublishThrottle: 100 * time.Millisecond, Heartbeat: 20 * time.Second, NowKept: 2 * time.Minute, TalkSpan: 90 * time.Second, StallAfter: 90 * time.Second, SeenFor: 24 * time.Hour,
		SettledWindow: 6 * time.Hour, LiveResult: 10 * time.Second, ClosedWindow: 3 * time.Hour}

	if got := (&Patrol{manifest: testManifest(), cfg: c}).boardLimits(); got != want {
		t.Errorf("board limits %+v, want %+v", got, want)
	}
}

// The board's own defaults are the ones tuning.yml and the page section give.
func TestBoardDefaultsMatchTheConfigDefaults(t *testing.T) {
	t.Parallel()

	if got, want := (&Patrol{manifest: testManifest(), cfg: NewConfig(testManifest())}).boardLimits(), dashboard.DefaultLimits(); got != want {
		t.Errorf("config defaults %+v, board defaults %+v", got, want)
	}
}

func TestBatchingFollowsTheConfig(t *testing.T) {
	t.Parallel()

	short := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: tuned(func(t *Tuning) { t.BatchQuiet, t.BatchMax = time.Second, time.Minute })}}
	long := &Patrol{manifest: testManifest(), cfg: NewConfig(testManifest())}
	now := time.Now()
	msgs := []area.Message{{Author: patrolName, At: now.Add(-time.Minute).Unix(), Body: "CI failed"}}

	if short.areaRunner().Batching(area.Steward, msgs, now) || !long.areaRunner().Batching(area.Steward, msgs, now) {
		t.Errorf("a minute-old note: short %v, default %v, want it to run only with the short wait", short.areaRunner().Batching(area.Steward, msgs, now),
			long.areaRunner().Batching(area.Steward, msgs, now))
	}
}

func TestWaitsMustBeAboveZero(t *testing.T) {
	t.Parallel()

	for _, key := range []string{"app: {build_timeout: 0s}", "app: {start_limit: 0}", "bus: {live_result: 0s}", "errors: {seen_for: 0s}",
		"claude: {usage_threshold: 0}", "team: {max_refusals: 0}"} {
		_, err := read(t, key+"\n")
		if err == nil || !strings.Contains(err.Error(), "must be above 0") {
			t.Errorf("%s: %v, want a refusal", key, err)
		}
	}

	if _, err := read(t, "page: {key_life: -1s}\n"); err == nil {
		t.Error("a negative page limit was accepted")
	}
}

// The SQL stamps of the talk, mail and ended keys cut at the span their rows are read over.
func TestTalkStampsUseTheTalkSpan(t *testing.T) {
	t.Parallel()

	c, err := read(t, waitsYAML)
	if err != nil {
		t.Fatal(err)
	}

	if got, want := (&Patrol{manifest: testManifest(), cfg: c}).talkWindow("at"), "at > unixepoch() - 90"; got != want {
		t.Errorf("talk window %q, want %q", got, want)
	}
}

func checkWaitCounts(t *testing.T, c *Config) {
	t.Helper()

	if c.StartLimit != 2 || c.MaxPatch != 1000 || c.MaxRefusals != 5 || c.UsageThreshold != 80 || c.UI.DumpRecords != 7 || c.UI.Window != 3 || (&Patrol{manifest: testManifest(), cfg: c}).window() != 3 {
		t.Errorf("counts %d %d %d %d %d", c.StartLimit, c.MaxPatch, c.MaxRefusals, c.UsageThreshold, c.UI.DumpRecords)
	}
}

package release

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"patrol/internal/card"
	"patrol/internal/kube/kubetest"
	"patrol/internal/paths"
	"patrol/internal/rollouts"
	"patrol/internal/store/storetest"
	"patrol/internal/tasks"
)

// testHost keeps marks in db as patrol does and records what the releases ask of the loop.
type testHost struct {
	db *sql.DB

	mu     sync.Mutex
	said   []string
	polled bool
	waits  []RolloutWait
	events []rolloutEventCall
	skips  []rolloutEventCall

	// rebases are the MRs whose refused rebase reached the host; partHolds and partErr are what it answers.
	rebases   []string
	partHolds bool
	partErr   error
}

type rolloutEventCall struct {
	url, detail string
	passed      bool
}

func (h *testHost) Sayf(format string, args ...any) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.said = append(h.said, fmt.Sprintf(format, args...))
}

func (h *testHost) Failf(_ context.Context, _, format string, args ...any) { h.Sayf(format, args...) }

func (h *testHost) Note(context.Context, string, string) {}

func (h *testHost) Journal(context.Context, string, string) {}

func (h *testHost) Mark(ctx context.Context, name string) (string, error) {
	var v string

	err := h.db.QueryRowContext(ctx, `SELECT value FROM mark WHERE name = ?`, name).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}

	return v, err
}

func (h *testHost) SetMark(ctx context.Context, name, value string) error {
	_, err := h.db.ExecContext(ctx, `INSERT OR REPLACE INTO mark (name, value, at) VALUES (?, ?, ?)`, name, value, time.Now().Unix())

	return err
}

func (h *testHost) MarkTime(ctx context.Context, name string) (time.Time, bool, error) {
	var at int64

	err := h.db.QueryRowContext(ctx, `SELECT at FROM mark WHERE name = ?`, name).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}

	return time.Unix(at, 0), err == nil, err
}

func (h *testHost) Planner(context.Context, string) string { return "" }

func (h *testHost) Go(_ context.Context, _ string, fn func()) { fn() }

func (h *testHost) PollMRs() {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.polled = true
}

func (h *testHost) PollRollouts() {}

func (h *testHost) RolloutEvent(_ context.Context, url string, passed bool, detail string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.events = append(h.events, rolloutEventCall{url: url, passed: passed, detail: detail})

	return slices.ContainsFunc(h.waits, func(w RolloutWait) bool { return w.URL == url })
}

func (h *testHost) RolloutSkipped(_ context.Context, url, detail string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.skips = append(h.skips, rolloutEventCall{url: url, detail: detail})

	return slices.ContainsFunc(h.waits, func(w RolloutWait) bool { return w.URL == url })
}

func (h *testHost) OpenRollouts(context.Context) ([]RolloutWait, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	return h.waits, nil
}

func (h *testHost) RebaseFailed(_ context.Context, url, _ string) (bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.rebases = append(h.rebases, url)

	return h.partHolds, h.partErr
}

func (h *testHost) Workspace() string { return "" }

func (h *testHost) count(text string) int {
	h.mu.Lock()
	defer h.mu.Unlock()

	n := 0

	for _, s := range h.said {
		n += strings.Count(s, text)
	}

	return n
}

// testConfig is patrol's default config as the releases see it.
func testConfig() *Config {
	checks := map[string][]string{"tag": {"0m", "30m"}, "branch": {"0m", "30m"}, "later": {"6h", "24h"},
		"choices": {"0m", "30m", "1h", "4h", "12h", "24h"}}

	return &Config{
		Labels:          DeployLabels{Version: "app.kubernetes.io/version"},
		DeployJobs:      DeployJobs{Stage: "ship-stage", Prod: "ship-prod"},
		Release:         Tagging{TagPrefix: "v", TitleKey: `^\[([A-Z][A-Z0-9]+-\d+)\]`},
		RolloutChecks:   checks,
		RolloutParallel: 2, RolloutTimeout: 10 * time.Minute, RolloutStuck: 10 * time.Minute,
		MRsQuiet: 15 * time.Minute, RolloutPace: Pace{Every: time.Minute, Quiet: 15 * time.Minute},
	}
}

// testReleaser has a fresh db, cards and tasks, and no clusters.
func testReleaser(t *testing.T) *Releaser {
	t.Helper()

	dir := t.TempDir()
	pp := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	cards := card.New(&card.Config{}, pp, db)

	return &Releaser{cfg: testConfig(), host: &testHost{db: db}, paths: pp, kube: kubetest.Default(nil), cards: cards,
		tasks: tasks.New(pp, db, nil, nil, cards), rollouts: rollouts.NewRepository(db),
		flows: map[int]flow{}, stages: map[int64]bool{}}
}

func (p *Releaser) testHost() *testHost { return p.host.(*testHost) } //nolint:forcetypeassert // set by testReleaser

func (p *Releaser) db() *sql.DB { return p.testHost().db }

// pick has the deploy id serve its ref and the user pick offsets.
func (p *Releaser) pick(t *testing.T, id int64, at time.Time, offsets []rollouts.Offset) {
	t.Helper()

	noErr(t, p.rollouts.Wait(t.Context(), id))
	noErr(t, p.rollouts.Run(t.Context(), id, at, offsets))
}

func noErr(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

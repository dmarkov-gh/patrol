package devkube

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"patrol/internal/proc"
)

const (
	longBuildFile   = "build.json"
	longBuildPrefix = "long-"
	// longBuildStart is how long a build without a PID yet counts as starting.
	longBuildStart = time.Minute
)

// LongBuild is one detached tasks.make.long build or `checks profile`, `checks vitest` or `checks lint` run, kept as
// build.json in its own dir under the make dir.
type LongBuild struct {
	Key      string               `json:"key"`
	Worktree string               `json:"worktree"`
	Target   string               `json:"target"`
	Vars     []string             `json:"vars,omitempty"`
	Tests    []string             `json:"tests,omitempty"` // make args patrol filled itself
	StepDir  string               `json:"step_dir"`
	Log      string               `json:"log,omitempty"`
	Item     int64                `json:"item"`
	PID      int                  `json:"pid,omitempty"`
	PIDStart int64                `json:"pid_start,omitempty"`
	Limit    time.Duration        `json:"limit"`
	Started  time.Time            `json:"started"`
	Deadline time.Time            `json:"deadline"`
	Ended    time.Time            `json:"ended,omitzero"`
	Joined   map[string]time.Time `json:"joined"`
	Read     []string             `json:"read,omitempty"`
	Exit     int                  `json:"exit"`
	Summary  string               `json:"summary,omitempty"`
	Err      string               `json:"err,omitempty"`
	Profile  json.RawMessage      `json:"profile,omitempty"` // the options of a `checks profile` run
	Vitest   json.RawMessage      `json:"vitest,omitempty"`  // the options of a `checks vitest` run
	Lint     json.RawMessage      `json:"lint,omitempty"`    // the packages of a `checks lint` run
	// Waited is each session's wait on the runs of this key that this one replaced.
	Waited map[string]time.Duration `json:"waited,omitempty"`
}

// Name is the command the run is known by.
func (b *LongBuild) Name() string {
	switch {
	case len(b.Profile) > 0:
		return "checks profile " + b.Target
	case len(b.Vitest) > 0:
		return "checks vitest"
	case len(b.Lint) > 0:
		return "checks lint"
	}

	return "make " + b.Target
}

// Measure reports a `checks profile`, `checks vitest` or `checks lint` run, not a make build.
func (b *LongBuild) Measure() bool {
	return len(b.Profile) > 0 || len(b.Vitest) > 0 || len(b.Lint) > 0
}

// LongBuildDir is the state dir of the build with key under makeDir.
func LongBuildDir(makeDir, key string) string {
	return filepath.Join(makeDir, longBuildPrefix+key)
}

// ReadLongBuild is the build kept in dir; nil without an error when there is none.
func ReadLongBuild(dir string) (*LongBuild, error) {
	data, err := os.ReadFile(filepath.Join(dir, longBuildFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil //nolint:nilnil // no build is no error
	}

	if err != nil {
		return nil, fmt.Errorf("long build: %w", err)
	}

	var b LongBuild
	if err = json.Unmarshal(data, &b); err != nil {
		return nil, fmt.Errorf("long build %s: %w", dir, err)
	}

	return &b, nil
}

// WriteLongBuild replaces dir's build.json at once, so a reader without the lock never sees half of it.
func WriteLongBuild(dir string, b *LongBuild) error {
	data, err := json.Marshal(b)
	if err != nil {
		return fmt.Errorf("long build: %w", err)
	}

	if err = os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("long build: %w", err)
	}

	f, err := os.CreateTemp(dir, longBuildFile+".*")
	if err != nil {
		return fmt.Errorf("long build: %w", err)
	}

	_, werr := f.Write(data)

	err = errors.Join(werr, f.Close())
	if err == nil {
		err = os.Rename(f.Name(), filepath.Join(dir, longBuildFile))
	}

	if err != nil {
		_ = os.Remove(f.Name())

		return fmt.Errorf("long build: %w", err)
	}

	return nil
}

// LockLongBuild holds dir's lock until unlock; it waits for another holder.
func LockLongBuild(dir string) (unlock func(), err error) {
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("long build lock: %w", err)
	}

	f, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("long build lock: %w", err)
	}

	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()

		return nil, fmt.Errorf("long build lock: %w", err)
	}

	return func() { proc.UnlockClose(f) }, nil
}

// Running reports a build not ended whose process lives, or one still starting.
func (b *LongBuild) Running(now time.Time) bool {
	if !b.Ended.IsZero() {
		return false
	}

	if b.PID == 0 {
		return now.Sub(b.Started) < longBuildStart
	}

	if err := syscall.Kill(b.PID, 0); err != nil && !errors.Is(err, syscall.EPERM) {
		return false
	}

	start, err := proc.StartTime(b.PID)

	return err == nil && start == b.PIDStart
}

// Heartbeat is the last time the build in dir touched it.
func Heartbeat(dir string) time.Time {
	info, err := os.Stat(dir)
	if err != nil {
		return time.Time{}
	}

	return info.ModTime()
}

// LongBuildWait sums, over the builds session joined, the time from its join to the build's end (now while running,
// the last heartbeat for a dead one), and reports whether one still runs.
func LongBuildWait(makeDir, session string, now time.Time) (wait time.Duration, running bool) {
	entries, err := os.ReadDir(makeDir)
	if err != nil || session == "" {
		return 0, false
	}

	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), longBuildPrefix) {
			continue
		}

		w, r := joinedWait(filepath.Join(makeDir, e.Name()), session, now)
		wait, running = wait+w, running || r
	}

	return wait, running
}

// joinedWait is how long session has waited on the build in dir, and whether it still runs.
func joinedWait(dir, session string, now time.Time) (time.Duration, bool) {
	b, err := ReadLongBuild(dir)
	if err != nil || b == nil {
		return 0, false
	}

	joined, ok := b.Joined[session]
	if !ok {
		return b.Waited[session], false
	}

	wait, running := b.waitSince(dir, joined, now)

	return b.Waited[session] + wait, running
}

// CarriedWait is the Waited of the run that replaces b, the ended run kept in dir.
func CarriedWait(dir string, b *LongBuild, now time.Time) map[string]time.Duration {
	out := map[string]time.Duration{}
	maps.Copy(out, b.Waited)

	for session, joined := range b.Joined {
		wait, _ := b.waitSince(dir, joined, now)
		out[session] += wait
	}

	return out
}

// waitSince is the time from joined to b's end, and whether b still runs.
func (b *LongBuild) waitSince(dir string, joined, now time.Time) (time.Duration, bool) {
	end, running := b.Ended, false

	switch {
	case !end.IsZero():
	case b.Running(now):
		end, running = now, true
	default:
		end = Heartbeat(dir)
	}

	return max(end.Sub(joined), 0), running
}

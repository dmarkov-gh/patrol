package tracker

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestStepLog(t *testing.T) {
	t.Parallel()

	work := t.TempDir()
	dir := filepath.Join(work, "shared", "items", "7", "steps")
	newLog, oldLog := filepath.Join(dir, "1-test-1.jsonl"), filepath.Join(dir, "1-dev-env-1.jsonl")

	if got := StepLog(work, 7, 1, StepCode, 1); got != filepath.Join(dir, "1-code-1.jsonl") {
		t.Errorf("code step %s", got)
	}

	if got := StepLog(work, 7, 1, StepTest, 1); got != newLog {
		t.Errorf("no file: %s, want %s", got, newLog)
	}

	noErr(t, os.MkdirAll(dir, 0o700))
	noErr(t, os.WriteFile(oldLog, nil, 0o600))

	if got := StepLog(work, 7, 1, StepTest, 1); got != oldLog {
		t.Errorf("old file only: %s, want %s", got, oldLog)
	}

	if got := StepLog(work, 7, 1, StepCode, 1); got != filepath.Join(dir, "1-code-1.jsonl") {
		t.Errorf("code step beside an old test file: %s", got)
	}

	noErr(t, os.WriteFile(newLog, nil, 0o600))

	if got := StepLog(work, 7, 1, StepTest, 1); got != newLog {
		t.Errorf("both files: %s, want %s", got, newLog)
	}
}

func TestNeedsYouStale(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	item := file(t, s, "x")

	stale := func(at int64) bool {
		got, err := s.NeedsYouStale(ctx, item, at)
		noErr(t, err)

		return got
	}

	add := func(round int, ended int64, result string) {
		_, err := s.db.ExecContext(ctx, `INSERT INTO item_step (item, attempt, step, round, role, session, started, ended, result)
			SELECT id, attempt, ?, ?, 'r', 's', 1, ?, ? FROM item WHERE id = ?`, StepCode, round, ended, result, item)
		noErr(t, err)
	}

	if stale(5) {
		t.Error("no step is stale")
	}

	add(1, 10, ResBlocked)

	if stale(5) {
		t.Error("a blocked newest step supersedes nothing")
	}

	add(2, 20, ResDone)

	if !stale(15) || stale(20) || stale(25) {
		t.Error("a done step ended after at supersedes the message, one at or before it does not")
	}
}

func TestNeedsYouStaleOpenAsk(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	item := file(t, s, "x")

	_, err := s.db.ExecContext(ctx, `INSERT INTO item_step (item, attempt, step, round, role, session, started, ended, result)
		SELECT id, attempt, ?, 1, 'r', 's', 1, 10, ? FROM item WHERE id = ?`, StepCode, ResBlocked, item)
	noErr(t, err)

	stale := func() bool {
		got, serr := s.NeedsYouStale(ctx, item, 5)
		noErr(t, serr)

		return got
	}

	if stale() {
		t.Error("a blocked step with no ask is not stale")
	}

	_, err = s.AskUser(ctx, &Ask{Item: item, Question: "pick?", Options: []Option{{Key: "Post", Label: "post", Action: ActPost}}})
	noErr(t, err)

	if !stale() {
		t.Error("an open ask makes the message stale")
	}

	noErr(t, s.CloseAsks(ctx, item))

	if stale() {
		t.Error("a closed ask does not make the message stale")
	}
}

func TestRecentSteps(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	item := file(t, s, "x")

	for _, st := range []struct {
		step           string
		started, ended int64
		result         string
	}{{StepGroom, 10, 20, ResGroomed}, {StepPlan, 30, 60, ResPlan}, {StepCode, 70, 0, ""}} {
		_, err := s.db.ExecContext(ctx, `INSERT INTO item_step (item, attempt, step, round, role, session, started, ended, result)
			VALUES (?, 1, ?, 1, 'r', 's', ?, ?, ?)`, item, st.step, st.started, st.ended, st.result)
		noErr(t, err)
	}

	steps := func(since int64) []string {
		list, err := RecentSteps(ctx, s.db, since)
		noErr(t, err)

		out := make([]string, 0, len(list))
		for i := range list {
			out = append(out, list[i].Step)
		}

		return out
	}

	for since, want := range map[int64][]string{0: {StepCode}, 60: {StepPlan, StepCode}, 21: {StepPlan, StepCode},
		20: {StepGroom, StepPlan, StepCode}} {
		if got := steps(since); !reflect.DeepEqual(got, want) {
			t.Errorf("since %d: %v, want %v", since, got, want)
		}
	}

	list, err := RecentSteps(ctx, s.db, 0)
	noErr(t, err)

	want := Step{ID: list[0].ID, Item: item, Attempt: 1, Step: StepCode, Round: 1, Role: "r", Session: "s", Started: 70}
	if !reflect.DeepEqual(list[0], want) {
		t.Errorf("step %+v, want %+v", list[0], want)
	}
}

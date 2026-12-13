package area

import (
	"testing"
	"time"

	"patrol/internal/bus"
)

func TestMessageCause(t *testing.T) {
	t.Parallel()

	for _, c := range []struct{ sender, body, want string }{
		{"user", "hi", "user"},
		{bus.SubAuthor, "x", "subscription"},
		{bus.JobAuthorPrefix + "7", "x", "job"},
		{"patrol", "#5 needs you: user comment", "needs-you"},
		{"patrol", "sage answered #5", "sage"},
		{"patrol", "#5 unblocks #6", "unblock"},
		{"patrol", "#5: CI failed while review waits", "ci"},
		{"patrol", "#5: merged", "patrol"},
		{"keeper", "x", "other"},
	} {
		if got := messageCause(c.sender, c.body); got != c.want {
			t.Errorf("%s %q: got %q, want %q", c.sender, c.body, got, c.want)
		}
	}
}

func TestCausesSkipsOldRunsAndKeepsSilentOnes(t *testing.T) {
	t.Parallel()

	r, now := clocked(t)
	ctx := t.Context()

	note, err := r.Say(ctx, "steward", "patrol", "#5: merged")
	if err != nil {
		t.Fatal(err)
	}

	if _, err = r.Start(ctx, "steward", KindMessage, "h", []int64{note}); err != nil {
		t.Fatal(err)
	}

	*now += 100

	if _, err = r.Start(ctx, "keeper", KindMessage, "h", nil); err != nil {
		t.Fatal(err)
	}

	list, err := r.Causes(ctx, *now, nil)
	if err != nil {
		t.Fatal(err)
	}

	if len(list) != 1 || list[0].Area != "keeper" || list[0].Cause != "-" || list[0].Runs != 1 || list[0].Messages != 0 {
		t.Errorf("got %+v, want one silent keeper run", list)
	}
}

func startedOnNote(t *testing.T, r *Runs) (run Run, note int64) {
	t.Helper()

	note, err := r.Say(t.Context(), "steward", "patrol", "#6 needs you: x")
	checkOK(t, err)

	run, err = r.Start(t.Context(), "steward", KindMessage, "h", []int64{note})
	checkOK(t, err)

	return run, note
}

func wantNeedsYouRun(t *testing.T, r *Runs, when string) {
	t.Helper()

	list, err := r.Causes(t.Context(), 0, nil)
	checkOK(t, err)

	if len(list) != 1 || list[0].Cause != "needs-you" || list[0].Messages != 1 {
		t.Errorf("%s: got %+v, want one needs-you run with 1 message", when, list)
	}
}

func TestCausesKeepCauseAfterRequeue(t *testing.T) {
	t.Parallel()

	r, _ := clocked(t)
	ctx := t.Context()
	run, note := startedOnNote(t, r)

	failed, err := r.Settle(ctx, &run)
	checkOK(t, err)

	if len(failed) != 0 {
		t.Fatalf("failed %+v, want the message queued again", failed)
	}

	wantNeedsYouRun(t, r, "requeued")

	_, err = r.DB.ExecContext(ctx, `DELETE FROM delivery WHERE id = ?`, note)
	checkOK(t, err)

	wantNeedsYouRun(t, r, "deleted")
}

func TestCausesFallsBackForUnstoredRuns(t *testing.T) {
	t.Parallel()

	r, _ := clocked(t)
	run, _ := startedOnNote(t, r)

	_, err := r.DB.ExecContext(t.Context(), `UPDATE area_run SET cause = '', messages = 0 WHERE id = ?`, run.ID)
	checkOK(t, err)

	wantNeedsYouRun(t, r, "unstored")
}

func TestCausesGroupsRunsByMessageClass(t *testing.T) {
	t.Parallel()

	r, _ := clocked(t)
	ctx := t.Context()

	notes := make([]int64, 0, 2)

	for _, body := range []string{"#5: merged", "#6 needs you: x"} {
		id, err := r.Say(ctx, "steward", "patrol", body)
		if err != nil {
			t.Fatal(err)
		}

		notes = append(notes, id)
	}

	if _, err := r.Start(ctx, "steward", KindMessage, "h", notes); err != nil {
		t.Fatal(err)
	}

	list, err := r.Causes(ctx, 0, nil)
	if err != nil {
		t.Fatal(err)
	}

	if len(list) != 1 || list[0].Cause != "needs-you" || list[0].Runs != 1 || list[0].Messages != 2 {
		t.Errorf("got %+v, want one needs-you run with 2 messages", list)
	}
}

func TestCausesCountsNoopRuns(t *testing.T) {
	t.Parallel()

	r, _ := clocked(t)
	ctx := t.Context()

	outputs := map[string]string{
		"read":     `{"replies":{"1":{"verdict":"read"},"2":{"verdict":"closed"}}}`,
		"answered": `{"replies":{"1":{"verdict":"answered"}}}`,
		"action":   `{"actions":[{"do":"ask-user"}]}`,
	}

	for name, out := range outputs {
		run, err := r.Start(ctx, name, KindMessage, "h", nil)
		checkOK(t, err)

		_, err = r.DB.ExecContext(ctx, `UPDATE area_run SET output = ?, tokens = 7000 WHERE id = ?`, out, run.ID)
		checkOK(t, err)
	}

	list, err := r.Causes(ctx, 0, nil)
	checkOK(t, err)

	got := map[string][2]int{}
	for _, c := range list {
		got[c.Area] = [2]int{c.Noop, c.NoopTokens}
	}

	want := map[string][2]int{"read": {1, 7000}, "answered": {0, 0}, "action": {0, 0}}
	for name, w := range want {
		if got[name] != w {
			t.Errorf("%s: got %v, want %v", name, got[name], w)
		}
	}
}

func TestCausesSplitByDay(t *testing.T) {
	t.Parallel()

	r, now := clocked(t)
	ctx := t.Context()

	for _, at := range []int64{1_700_000_000, 1_700_000_000 + 2*24*3600, 1_700_000_000 + 2*24*3600} {
		*now = at

		run, err := r.Start(ctx, "keeper", KindMessage, "h", nil)
		if err != nil {
			t.Fatal(err)
		}

		run.Result = ResAnswer
		checkOK(t, r.End(ctx, &run))
	}

	list, err := r.Causes(ctx, 0, time.UTC)
	if err != nil {
		t.Fatal(err)
	}

	if len(list) != 2 || list[0].Day != "2023-11-14" || list[1].Day != "2023-11-16" || list[0].Runs != 1 || list[1].Runs != 2 {
		t.Errorf("by day: %+v", list)
	}

	checkCausesFlat(t, r)
}

// checkCausesFlat wants the causes without a location to be one with all three runs and no day.
func checkCausesFlat(t *testing.T, r *Runs) {
	t.Helper()

	flat, err := r.Causes(t.Context(), 0, nil)
	if err != nil {
		t.Fatal(err)
	}

	if len(flat) != 1 || flat[0].Runs != 3 || flat[0].Day != "" {
		t.Errorf("no location: %+v", flat)
	}
}

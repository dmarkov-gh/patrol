package patrol

import (
	"slices"
	"testing"
	"time"

	"patrol/internal/mrwatch"
	"patrol/internal/rollouts"
	"patrol/internal/taskitem"
)

func TestInfoEvents(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		events, pending, want []string
	}{
		"info only":   {[]string{"rebased", "approved"}, nil, []string{"rebased", "approved"}},
		"mixed":       {[]string{"failed", "approved"}, []string{"failed"}, []string{"approved"}},
		"action only": {[]string{"failed"}, []string{"failed", "older"}, nil},
		"no events":   {nil, []string{"older"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got := infoEvents(&mrwatch.TaskOut{Events: c.events, Pending: c.pending})
			if !slices.Equal(got, c.want) {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestHQMessages(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	p.cfg.RolloutPing = time.Nanosecond
	ctx := t.Context()

	infoOnly := &mrwatch.TaskOut{Key: "DEMO-1", Events: []string{"!1 x approved by a"}}

	if msgs, err := p.taskMessages(ctx, infoOnly); err != nil || len(msgs) != 0 {
		t.Fatalf("info-only run sends %q, %v", msgs, err)
	}

	mixed := &mrwatch.TaskOut{Key: "DEMO-1", Events: []string{"!1 x pipeline failed", "!1 x approved by a"}, Pending: []string{"!1 x pipeline failed"}}

	if msgs, err := p.taskMessages(ctx, mixed); err != nil || !slices.Equal(msgs, []string{"!1 x pipeline failed"}) {
		t.Fatalf("mixed run sends %q, %v", msgs, err)
	}

	reminder := &mrwatch.TaskOut{Key: "DEMO-1", Rollout: 1}

	if msgs, err := p.taskMessages(ctx, reminder); err != nil || !slices.Equal(msgs, []string{"rollout items wait for a check"}) {
		t.Fatalf("reminder alone sends %q, %v", msgs, err)
	}
}

func TestRolloutReminderRepeat(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	p.cfg.RolloutPing = time.Nanosecond
	ctx := t.Context()
	w := &mrwatch.TaskOut{Key: "DEMO-1", Rollout: 1}

	send := func(step string, want bool) {
		t.Helper()

		msgs, err := p.taskMessages(ctx, w)
		noErr(t, err)

		if got := slices.Equal(msgs, []string{"rollout items wait for a check"}); got != want || !want && len(msgs) != 0 {
			t.Fatalf("%s: sends %q, want reminder %t", step, msgs, want)
		}
	}
	once := func(step string) {
		t.Helper()
		send(step, true)
		send(step+", unchanged", false)
	}
	age := func(d time.Duration) {
		t.Helper()

		_, err := p.db.ExecContext(ctx, `UPDATE mark SET at = ? WHERE name = 'rollout:DEMO-1'`, time.Now().Add(-d).Unix())
		noErr(t, err)
	}

	send("first sight", false)
	once("after first sight")

	age(DefaultTuning().RolloutRepeat - time.Minute)
	send("unchanged within a day", false)

	age(DefaultTuning().RolloutRepeat)
	once("a day later")

	_, err := p.tasks.AddItem(ctx, "DEMO-1", &taskitem.Item{Kind: taskitem.KindRollout, Env: "prod", Service: "pictures", Text: "logs"})
	noErr(t, err)
	once("new rollout item")

	now := time.Now()
	id, err := p.rollouts.Open(ctx, &rollouts.Deploy{Repo: "grp/svc", Service: "svc", Env: "stage", Ref: "v1", SHA: "abc"},
		[]rollouts.MR{{Key: "DEMO-1", URL: "u"}}, now)
	noErr(t, err)
	once("new rollout")

	noErr(t, p.rollouts.Wait(ctx, id))
	once("rollout status")

	noErr(t, p.rollouts.Run(ctx, id, now, []rollouts.Offset{{Name: "0m"}, {Name: "30m", After: 30 * time.Minute}}))
	once("rollout runs")

	noErr(t, p.rollouts.Start(ctx, id, "0m", now))
	send("check started", false)

	noErr(t, p.rollouts.Record(ctx, id, "0m", rollouts.OK, "fine", now))
	once("check verdict")

	_, err = p.db.ExecContext(ctx, `UPDATE rollout_check SET due_at = ? WHERE rollout_id = ? AND name = '30m'`, now.Unix()-1, id)
	noErr(t, err)
	once("check due")

	noErr(t, p.rollouts.Start(ctx, id, "30m", now))
	noErr(t, p.rollouts.Record(ctx, id, "30m", rollouts.Error, "failed", now))
	once("rollout failed")
}

package patrol

import (
	"fmt"
	"slices"
	"strconv"
	"testing"
	"time"

	"patrol/internal/area"
	"patrol/internal/arearun"
	"patrol/internal/bus"
	"patrol/internal/checks"
)

func waitPatrol(t *testing.T) *Patrol {
	t.Helper()

	p := areaPatrol(t)
	p.cfg.Areas = append(p.cfg.Areas,
		area.Area{Agent: "guard", Title: "Gate", Scope: area.ScopePatrol, Deep: time.Hour},
		area.Area{Agent: agentMechanic, Title: "Errors", Scope: area.ScopePatrol},
		area.Area{Agent: area.Steward, Title: "Issues", Scope: area.ScopePatrol, Deep: time.Hour})

	return p
}

func TestAgentWaitReasons(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, agent string
		setup       func(t *testing.T, p *Patrol) (reason, next string)
	}{
		{"busy", "keeper", func(t *testing.T, p *Patrol) (string, string) {
			t.Helper()

			_, err := p.areaRuns().Say(t.Context(), "keeper", "user", "hi")
			noErr(t, err)

			run, err := p.areaRuns().Start(t.Context(), "keeper", area.KindChat, "h", nil)
			noErr(t, err)

			return fmt.Sprintf("busy with run %d", run.ID), ""
		}},
		{"deep slots full", "keeper", func(t *testing.T, p *Patrol) (string, string) {
			t.Helper()

			_, err := p.areaRuns().Start(t.Context(), "guard", area.KindDeep, "h", nil)
			noErr(t, err)

			_, _, err = p.areaRuns().QueueDeep(t.Context(), "keeper", bus.SubscriberUser, "delta", "", 0, "")
			noErr(t, err)

			return "deep slots full (1 of 1)", ""
		}},
		{"usage held", "keeper", func(t *testing.T, p *Patrol) (string, string) {
			t.Helper()

			cfg := checks.Config{"usage-x": {Type: checks.TypeUsage, Profile: p.agentProfile("keeper")}}
			noErr(t, cfg.Validate())

			p.reg = checks.NewRegistry(&cfg, t.TempDir())
			if !p.reg.Feed("usage-x", false, "over", time.Now()) {
				t.Fatal("no usage check to feed")
			}

			_, err := p.areaRuns().Say(t.Context(), "keeper", "user", "hi")
			noErr(t, err)

			return "usage held", ""
		}},
		{"feature off", "keeper", func(t *testing.T, p *Patrol) (string, string) {
			t.Helper()

			owner := testManifest().OwnerOfAgent("keeper")
			p.feat = map[string]featureState{owner: {OffBy: owner}}

			_, _, err := p.areaRuns().QueueDeep(t.Context(), "keeper", patrolName, "delta", "", 0, "")
			noErr(t, err)

			return "feature off", ""
		}},
		{"intake off", area.Steward, func(t *testing.T, p *Patrol) (string, string) {
			t.Helper()

			_, _, err := p.areaRuns().QueueDeep(t.Context(), area.Steward, patrolName, "delta", "", 0, "")
			noErr(t, err)

			return "held · intake off", ""
		}},
		{"batching", agentMechanic, func(t *testing.T, p *Patrol) (string, string) {
			t.Helper()

			_, err := p.areaRuns().Say(t.Context(), agentMechanic, bus.SubAuthor, "x")
			noErr(t, err)

			msgs, err := p.areaRuns().Messages(t.Context(), agentMechanic, 1, true)
			noErr(t, err)

			return "batching until " + time.Unix(msgs[0].At, 0).Add(p.cfg.BatchQuiet).Format("15:04"), ""
		}},
		{"nothing skips", "keeper", func(t *testing.T, p *Patrol) (string, string) {
			t.Helper()

			_, err := p.areaRuns().Say(t.Context(), "keeper", "user", "hi")
			noErr(t, err)

			return "", area.KindMessage
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			p, ctx := waitPatrol(t), t.Context()
			reason, next := tc.setup(t, p)

			runs := p.areaRuns()
			open, err := runs.Open(ctx)
			noErr(t, err)

			a, _ := p.cfg.Areas.Get(tc.agent)

			w, err := p.areaRunner().AgentWait(ctx, runs, &a, open)
			noErr(t, err)

			if w == nil || w.Reason != reason || w.Next != next {
				t.Fatalf("wait %+v, want reason %q next %q", w, reason, next)
			}

			if reason == "" {
				return
			}

			busy := map[string]string{}
			for i := range open {
				busy[open[i].Area] = open[i].Kind
			}

			started := func() (n int) {
				noErr(t, p.db.QueryRowContext(ctx, `SELECT count(*) FROM area_run`).Scan(&n))

				return n
			}

			before := started()

			noErr(t, p.areaRunner().StartRuns(ctx, busy))

			if got := started(); got != before {
				t.Errorf("the dispatcher started %d runs for a queue the reason %q holds", got-before, reason)
			}
		})
	}
}

func TestAgentWaitQueueOrder(t *testing.T) {
	t.Parallel()

	p, ctx := waitPatrol(t), t.Context()
	runs, keeper := p.areaRuns(), &p.cfg.Areas[0]

	w, err := p.areaRunner().AgentWait(ctx, runs, keeper, nil)
	if err != nil || w != nil {
		t.Fatalf("empty queue: %+v, %v", w, err)
	}

	failJob(t, p, "check-app", "FAIL x")
	failJob(t, p, "disk", "FAIL y")

	said, err := runs.Say(ctx, "keeper", "user", "why?\nmore")
	noErr(t, err)

	_, _, err = runs.QueueDeep(ctx, "keeper", bus.SubscriberUser, "delta", "", 0, "")
	noErr(t, err)

	w, err = p.areaRunner().AgentWait(ctx, runs, keeper, nil)
	noErr(t, err)

	kinds := []string{area.KindMessage, arearun.KindFinding, arearun.KindFinding, area.KindDeep}
	if w == nil || len(w.Queue) != len(kinds) {
		t.Fatalf("queue %+v, want kinds %v", w, kinds)
	}

	got := make([]string, len(w.Queue))
	want := make([]string, len(w.Queue))

	for i, row := range w.Queue {
		got[i] = row.Kind + " " + row.Anchor

		want[i] = kinds[i] + " message-" + strconv.FormatInt(row.ID, 10)
		if row.Kind == area.KindDeep {
			want[i] = kinds[i] + " " + arearun.AnchorDeepJob
		}
	}

	if !slices.Equal(got, want) {
		t.Errorf("rows %q, want %q", got, want)
	}

	first := w.Queue[0]
	if fmt.Sprint(first.ID, first.Text, first.Author) != fmt.Sprint(said, "why?", "user") {
		t.Errorf("first row %+v, want message %d from user with its first line", first, said)
	}
}

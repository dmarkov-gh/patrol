package patrol

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"patrol/internal/area"
	"patrol/internal/areaplan"
	"patrol/internal/arearun"
	"patrol/internal/bus"
	"patrol/internal/checks"
	"patrol/internal/tracker"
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
		{"hunt with the feature off", agentMechanic, func(t *testing.T, p *Patrol) (string, string) {
			t.Helper()

			owner := testManifest().OwnerOfAgent(agentMechanic)
			p.feat = map[string]featureState{owner: {OffBy: owner}}

			queueHunt(t, p, agentMechanic, 1)

			return "feature off", ""
		}},
		{"hunt behind a batch", agentMechanic, func(t *testing.T, p *Patrol) (string, string) {
			t.Helper()

			queueHunt(t, p, agentMechanic, 1)

			_, err := p.areaRuns().Say(t.Context(), agentMechanic, bus.SubAuthor, "x")
			noErr(t, err)

			msgs, err := p.areaRuns().Messages(t.Context(), agentMechanic, queuedCountMax, true)
			noErr(t, err)

			return "batching until " + time.Unix(msgs[len(msgs)-1].At, 0).Add(p.cfg.BatchQuiet).Format("15:04"), ""
		}},
		{"hunt alone", agentMechanic, func(t *testing.T, p *Patrol) (string, string) {
			t.Helper()

			queueHunt(t, p, agentMechanic, 1)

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

	hunt := queueHunt(t, p, "keeper", 1)

	failJob(t, p, "check-app", "FAIL x")
	failJob(t, p, "disk", "FAIL y")

	said, err := runs.Say(ctx, "keeper", "user", "why?\nmore")
	noErr(t, err)

	_, _, err = runs.QueueDeep(ctx, "keeper", bus.SubscriberUser, "delta", "", 0, "")
	noErr(t, err)

	w, err = p.areaRunner().AgentWait(ctx, runs, keeper, nil)
	noErr(t, err)

	kinds := []string{area.KindMessage, arearun.KindFinding, arearun.KindFinding, area.KindDeep, area.KindMessage}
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

	if last := w.Queue[len(w.Queue)-1]; last.ID != hunt {
		t.Errorf("last row %+v, want hunt message %d", last, hunt)
	}
}

func queueHunt(t *testing.T, p *Patrol, agent string, id int64) int64 {
	t.Helper()

	msg, err := bus.QueueHunt(t.Context(), p.db, agent, id, "read a", time.Now())
	noErr(t, err)

	return msg
}

func TestLandedPlanRunModel(t *testing.T) {
	t.Parallel()

	p := waitPatrol(t)
	ctx := argvClaude(t, p)
	runs := p.areaRuns()
	it := tracker.PlanItem{Ref: "cleanup 1", Origin: tracker.OriginArea + agentRenovator, ID: 7, Title: "tidy"}
	landed := areaplan.Settled(&it, tracker.StateLanded, 0)

	say := func(author, body string) int64 {
		t.Helper()

		id, err := runs.Say(ctx, agentRenovator, author, body)
		noErr(t, err)

		return id
	}
	tier := func(kind string, ids ...int64) string {
		t.Helper()

		run, err := runs.Start(ctx, agentRenovator, kind, "h", ids)
		noErr(t, err)
		noErr(t, p.areaRunner().Launch(ctx, &run, "x"))

		argv := strings.Split(string(areaOutput(t, p, &run)), "\n")
		run.Result = area.EndLost
		noErr(t, runs.End(ctx, &run))

		return argv[slices.Index(argv, "--model")+1] + " " + argv[slices.Index(argv, "--effort")+1]
	}

	const cheap, own = "sonnet medium", "opus high"

	for _, c := range []struct {
		name, want string
		msgs       [][2]string
	}{
		{"landed only", cheap, [][2]string{{patrolName, landed}, {patrolName, landed}}},
		{"a failed check beside", own, [][2]string{{patrolName, landed},
			{patrolName, areaplan.CheckFailed(&it, 1, 0, "the job: landed.")}}},
		{"a user message beside", own, [][2]string{{patrolName, landed}, {userName, "why?"}}},
		{"another author", own, [][2]string{{userName, landed}}},
		{"dropped", own, [][2]string{{patrolName, areaplan.Settled(&it, tracker.StateWontfix, 0)}}},
	} {
		ids := make([]int64, 0, len(c.msgs))
		for _, m := range c.msgs {
			ids = append(ids, say(m[0], m[1]))
		}

		if got := tier(area.KindMessage, ids...); got != c.want {
			t.Errorf("%s: run on %q, want %q", c.name, got, c.want)
		}
	}

	if got := tier(area.KindDeep); got != own {
		t.Errorf("a deep run on %q, want %q", got, own)
	}
}

func TestHuntRunsAlone(t *testing.T) {
	t.Parallel()

	p := waitPatrol(t)
	ctx := argvClaude(t, p)
	runs := p.areaRuns()
	first := queueHunt(t, p, agentMechanic, 1)
	queueHunt(t, p, agentMechanic, 2)

	mechanic, _ := p.cfg.Areas.Get(agentMechanic)
	next := func(step, kind string, ids ...int64) []area.Message {
		t.Helper()

		got, msgs, err := p.areaRunner().NextRun(ctx, &mechanic)
		noErr(t, err)

		have := make([]int64, 0, len(msgs))
		for i := range msgs {
			have = append(have, msgs[i].ID)
		}

		if got != kind || !slices.Equal(have, ids) {
			t.Fatalf("%s: next run %q of %v, want %q of %v", step, got, have, kind, ids)
		}

		return msgs
	}
	model := func(id int64) string {
		t.Helper()

		run, err := runs.Start(ctx, agentMechanic, area.KindMessage, "h", []int64{id})
		noErr(t, err)
		noErr(t, p.areaRunner().Launch(ctx, &run, "x"))

		argv := strings.Split(string(areaOutput(t, p, &run)), "\n")
		run.Result = area.EndLost
		noErr(t, runs.End(ctx, &run))

		return argv[slices.Index(argv, "--model")+1]
	}

	said, err := runs.Say(ctx, agentMechanic, userName, "why?")
	noErr(t, err)
	next("a message waits", area.KindMessage, said)

	if got, own := model(said), p.sessions.Models().AgentProfile(agentMechanic).Model.Model; got != own || own == p.cfg.HuntModel {
		t.Errorf("a message's run has model %q, want the agent's %q and not the hunt's %q", got, own, p.cfg.HuntModel)
	}

	_, _, err = runs.QueueDeep(ctx, agentMechanic, bus.SubscriberUser, "delta", "", 0, "")
	noErr(t, err)
	next("a deep pass waits", area.KindDeep)

	if _, err = p.db.ExecContext(ctx, `DELETE FROM delivery WHERE kind = 'deep'`); err != nil {
		t.Fatal(err)
	}

	next("only hunts wait", area.KindMessage, first)

	if got := model(first); got != p.cfg.HuntModel {
		t.Errorf("a hunt's run has model %q, want %q", got, p.cfg.HuntModel)
	}
}

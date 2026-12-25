package patrol

import (
	"cmp"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/area"
	"patrol/internal/arearun"
	"patrol/internal/bus"
	"patrol/internal/contract"
	"patrol/internal/dashboard"
	"patrol/internal/leader"
	"patrol/internal/proc"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

// reviewFinding leaves a review whose review step just stored a finding.
func reviewFinding(t *testing.T, p *Patrol) {
	t.Helper()

	id := fileMR(t, p, "1", "a1", "success", tracker.StateWorking)

	st, err := p.tracker.StartStep(t.Context(), id, tracker.StepReview, tracker.RoleReviewer, tracker.Tier{})
	noErr(t, err)

	_, err = p.tracker.EndReview(t.Context(), &st, &tracker.End{Result: tracker.ResFindings, Output: tracker.Output{
		Findings: []contract.Finding{{Severity: contract.SeverityShould, Text: "rename the flag"}},
	}})
	noErr(t, err)
}

// deepRoot is agentRoot with the steward, a leader with a deep pass, and the root's HEAD.
func deepRoot(t *testing.T) (p *Patrol, head string) {
	t.Helper()

	p = agentRoot(t)
	p.cfg.Areas = append(p.cfg.Areas, area.Area{Agent: area.Steward, Title: "Issues", Scope: area.ScopePatrol, Deep: time.Hour, DeepFeature: "issues"})

	out, err := proc.Git(t.Context(), p.paths.Root, "rev-parse", "HEAD")
	noErr(t, err)

	return p, strings.TrimSpace(out)
}

// pastDeep leaves an ended deep run of the agent that read head and started age ago.
func pastDeep(t *testing.T, p *Patrol, agent, head string, age time.Duration) {
	t.Helper()

	run, err := p.areaRuns().Start(t.Context(), agent, area.KindDeep, head, nil)
	noErr(t, err)

	run.Result = area.ResClean
	noErr(t, p.areaRuns().End(t.Context(), &run))

	_, err = p.db.ExecContext(t.Context(), `UPDATE area_run SET started = started - ? WHERE id = ?`, int64(age/time.Second), run.ID)
	noErr(t, err)
}

// deepCase is a run of an agent's deep job: output is its job run's, "" for none; sender is the one queued deep
// request's, "" for none; held the job row's.
type deepCase struct {
	name, agent          string
	paths                []string
	setup                func(t *testing.T, p *Patrol, head string)
	user                 bool
	output, sender, held string
	faulty               bool
}

func TestDeepJob(t *testing.T) {
	t.Parallel()

	past := func(head string, age time.Duration) func(*testing.T, *Patrol, string) {
		return func(t *testing.T, p *Patrol, current string) {
			t.Helper()
			pastDeep(t, p, "keeper", cmp.Or(head, current), age)
		}
	}

	inspector := func(finding bool) func(*testing.T, *Patrol, string) {
		return func(t *testing.T, p *Patrol, head string) {
			t.Helper()
			noErr(t, p.intake().Set(t.Context(), leader.Inspector, true, userName))
			pastDeep(t, p, leader.Inspector, head, 2*time.Hour)

			if finding {
				reviewFinding(t, p)
			}
		}
	}

	for _, tc := range []deepCase{
		{name: "interval elapsed", agent: "keeper", output: arearun.DeepQueued, sender: patrolName},
		{name: "interval not elapsed", agent: "keeper", setup: past("h", 0)},
		{name: "leader intake off", agent: area.Steward, held: arearun.HeldIntakeOff},
		{name: "▶ on a held leader", agent: area.Steward, user: true, output: arearun.DeepQueued, sender: bus.SubscriberUser, held: arearun.HeldIntakeOff},
		{name: "▶ over patrol's request on a held leader", agent: area.Steward, user: true, output: arearun.DeepQueued,
			sender: bus.SubscriberUser, held: arearun.HeldIntakeOff, setup: func(t *testing.T, p *Patrol, _ string) {
				t.Helper()

				_, _, err := p.areaRuns().QueueDeep(t.Context(), area.Steward, patrolName, "stale delta", "", 0, "")
				noErr(t, err)
			}},
		{name: "empty diff", agent: "keeper", paths: []string{"x"}, output: arearun.DeepNoChange, setup: past("", 2*time.Hour)},
		{name: "▶ on an empty diff", agent: "keeper", paths: []string{"x"}, user: true, output: arearun.DeepQueued, sender: bus.SubscriberUser,
			setup: past("", 2*time.Hour)},
		{name: "empty delta without paths", agent: "keeper", output: arearun.DeepNoChange, setup: past("", 2*time.Hour)},
		{name: "settled issue without paths", agent: "keeper", output: arearun.DeepQueued, sender: patrolName,
			setup: func(t *testing.T, p *Patrol, head string) {
				t.Helper()

				pastDeep(t, p, "keeper", head, 2*time.Hour)
				wontfixedBy(t, p, "keeper", time.Now().Unix())
			}},
		{name: "nothing new for the inspector", agent: leader.Inspector, output: arearun.DeepNoChange, setup: inspector(false)},
		{name: "new review finding", agent: leader.Inspector, output: arearun.DeepQueued, sender: patrolName, setup: inspector(true)},
		{name: "▶ on an empty delta without paths", agent: "keeper", user: true, output: arearun.DeepQueued, sender: bus.SubscriberUser,
			setup: past("", 2*time.Hour)},
		{name: "one already queued", agent: "keeper", sender: bus.SubscriberUser, setup: func(t *testing.T, p *Patrol, _ string) {
			t.Helper()

			_, _, err := p.areaRuns().QueueDeep(t.Context(), "keeper", bus.SubscriberUser, "delta", "", 0, "")
			noErr(t, err)
		}},
		{name: "delta fails", agent: "keeper", paths: []string{"x"}, faulty: true, setup: past("nope", 2*time.Hour)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tc.check(t)
		})
	}
}

func (tc *deepCase) check(t *testing.T) {
	t.Helper()

	p, head := deepRoot(t)
	ctx := t.Context()

	if tc.agent == leader.Inspector {
		p.tracker = tracker.New(p.db)
		p.cfg.Areas = append(p.cfg.Areas,
			area.Area{Agent: leader.Inspector, Title: "Reviews", Scope: area.ScopePatrol, Deep: time.Hour, DeepFeature: "reviews"})
	}

	a, _ := p.areaRunner().DeepJobOwner(deepFeatures[tc.agent] + "/" + area.DeepJob)
	a.Paths = tc.paths

	if tc.setup != nil {
		tc.setup(t, p, head)
	}

	run := func() error { return p.areaRunner().RunDeepJob(ctx, a, false) }
	if tc.user {
		run = func() error { return p.areaDeep(ctx, tc.agent) }
	}

	if err := run(); (err != nil) != tc.faulty {
		t.Fatalf("run: %v", err)
	}

	jobRun := tc.checkRuns(t, p, a)
	tc.checkQueued(t, p, a, jobRun, head)
	tc.checkRow(t, p, a)
}

// checkRuns expects the deep job's runs the case says and returns the one's id, 0 for none.
func (tc *deepCase) checkRuns(t *testing.T, p *Patrol, a *area.Area) int64 {
	t.Helper()

	page, err := p.scripts().History(t.Context(), a.DeepJobID(), 0, 10)
	noErr(t, err)

	if tc.output == "" && !tc.faulty {
		if page.Total != 0 {
			t.Errorf("job runs %+v, want none", page.Runs)
		}

		return 0
	}

	if page.Total != 1 || page.Runs[0].Output != tc.output || page.Runs[0].Faulty() != tc.faulty {
		t.Fatalf("job runs %+v, want one with output %q, faulty %v", page.Runs, tc.output, tc.faulty)
	}

	return page.Runs[0].ID
}

// checkQueued expects the queued deep request the case says; one the job queued carries its delta.
func (tc *deepCase) checkQueued(t *testing.T, p *Patrol, a *area.Area, jobRun int64, head string) {
	t.Helper()

	queued, err := p.areaRuns().QueuedDeep(t.Context(), tc.agent)
	noErr(t, err)

	if tc.sender == "" && len(queued) != 0 || tc.sender != "" && (len(queued) != 1 || queued[0].Sender != tc.sender) {
		t.Fatalf("queued deep %+v, want one from %q", queued, tc.sender)
	}

	if tc.output == arearun.DeepQueued {
		wantDeepDelivery(t, p, a, &queued[0], jobRun, head)
	}
}

// checkRow expects the deep job's row held as the case says and the Garage to list it only when faulty.
func (tc *deepCase) checkRow(t *testing.T, p *Patrol, a *area.Area) {
	t.Helper()

	row, err := p.areaRunner().DeepJobRow(t.Context(), p.scripts(), p.areaRuns(), a)
	if err != nil || row.Paused != (tc.held != "") || row.Held != tc.held {
		t.Errorf("row %+v %v, want held %q", row, err, tc.held)
	}

	var faults []dashboard.JobFault

	p.board.View(func(b *dashboard.Board) { faults = b.JobFaults })

	if listed := slices.ContainsFunc(faults, func(f dashboard.JobFault) bool { return f.Job == a.DeepJobID() }); listed != tc.faulty {
		t.Errorf("faults %+v, want the deep job listed %v", faults, tc.faulty)
	}
}

// wantDeepDelivery expects the queued deep request to name the job run and the HEAD, and to carry the zone delta.
func wantDeepDelivery(t *testing.T, p *Patrol, a *area.Area, got *bus.DeepRow, jobRun int64, head string) {
	t.Helper()

	var body string

	noErr(t, p.db.QueryRowContext(t.Context(), `SELECT body FROM delivery WHERE id = ?`, got.ID).Scan(&body))

	d, err := p.areaRunner().Delta(t.Context(), a, time.Now())
	noErr(t, err)

	if got.JobRun != jobRun || got.Head != head || body != strings.TrimSpace(d.Text()) {
		t.Errorf("deep request %+v with body %q, want job run %d, head %s and body %q", got, body, jobRun, head, d.Text())
	}
}

func TestAskedDeep(t *testing.T) {
	t.Parallel()

	const asker, why = "renovator", "the brief changed"

	p, head := deepRoot(t)
	ctx := t.Context()

	for _, agent := range []string{asker, "designer", "idle"} {
		p.cfg.Areas = append(p.cfg.Areas, area.Area{Agent: agent, Title: agent, Scope: area.ScopePatrol, Deep: time.Hour})
	}

	p.cfg.Areas[len(p.cfg.Areas)-1].Deep = 0
	keeper, _ := p.areaRunner().DeepJobOwner("store/" + area.DeepJob)
	keeper.Paths = []string{"x"}

	pastDeep(t, p, "keeper", head, 0)
	p.stopping.Store(true)

	_, _, err := p.areaRuns().QueueDeep(ctx, "designer", bus.SubscriberUser, "delta", "", 0, "")
	noErr(t, err)

	senders := map[string]string{"keeper": asker, asker: asker, area.Steward: asker, "nobody": "", "idle": "",
		"designer": bus.SubscriberUser}
	asked := make([]area.DeepRequest, 0, len(senders))

	for agent := range senders {
		asked = append(asked, area.DeepRequest{Agent: agent, Reason: why})
	}

	o := p.carryOut(ctx, &area.Run{ID: 1, Area: asker, Kind: area.KindDeep, Output: area.Output{Result: area.ResClean, Deep: asked}})

	wantRefused(t, &o, "deep nobody:", "deep idle:", "deep designer: a request from "+bus.SubscriberUser)
	wantSenders(t, p, senders)
	wantAskedKeeper(t, p, keeper, asker, why)

	steward, _ := p.areaRunner().DeepJobOwner("issues/" + area.DeepJob)
	if kind, _, kerr := p.areaRunner().NextRun(ctx, steward); kerr != nil || kind != "" {
		t.Errorf("held leader starts %q %v", kind, kerr)
	}
}

// wantRefused expects one error of the outcome for each refusal, and an action for each of the three queued passes.
func wantRefused(t *testing.T, o *area.Outcome, refusals ...string) {
	t.Helper()

	errs := strings.Join(o.Errors, "\n")
	for _, want := range refusals {
		if !strings.Contains(errs, want) {
			t.Errorf("errors %q miss %q", errs, want)
		}
	}

	if len(o.Errors) != len(refusals) || len(o.Actions) != 3 {
		t.Errorf("errors %q, actions %q", o.Errors, o.Actions)
	}
}

// wantSenders expects each agent's one queued deep request from its sender, none for "".
func wantSenders(t *testing.T, p *Patrol, senders map[string]string) {
	t.Helper()

	for agent, sender := range senders {
		queued, err := p.areaRuns().QueuedDeep(t.Context(), agent)
		noErr(t, err)

		if sender == "" && len(queued) != 0 || sender != "" && (len(queued) != 1 || queued[0].Sender != sender) {
			t.Fatalf("queued deep of %s %+v, want one from %q", agent, queued, sender)
		}
	}
}

// wantAskedKeeper expects the asker's reason in the delivery with the empty delta, on the job row and in its history.
func wantAskedKeeper(t *testing.T, p *Patrol, keeper *area.Area, asker, why string) {
	t.Helper()

	ctx := t.Context()
	queued, err := p.areaRuns().QueuedDeep(ctx, keeper.Agent)
	noErr(t, err)

	var body string

	noErr(t, p.db.QueryRowContext(ctx, `SELECT body FROM delivery WHERE id = ?`, queued[0].ID).Scan(&body))

	d, err := p.areaRunner().Delta(ctx, keeper, time.Now())
	noErr(t, err)

	if !d.Empty() || queued[0].Reason != why || !strings.Contains(body, asker+": "+why) || !strings.Contains(body, strings.TrimSpace(d.Text())) {
		t.Errorf("deep request %+v with body %q, want the reason and the empty delta %q", queued[0], body, d.Text())
	}

	row, err := p.areaRunner().DeepJobRow(ctx, p.scripts(), p.areaRuns(), keeper)
	noErr(t, err)

	page, err := p.scripts().History(ctx, keeper.DeepJobID(), 0, 10)
	noErr(t, err)

	if row.QueuedBy != asker || row.QueuedWhy != why || page.Total != 1 || !strings.Contains(page.Runs[0].Output, asker+": "+why) {
		t.Errorf("row %+v, job runs %+v", row, page.Runs)
	}
}

func TestNextAreaRunHoldsLeaderDeepWhileIntakeOff(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		sender string
		on     bool
		want   string
	}{{patrolName, false, ""}, {bus.SubscriberUser, false, area.KindDeep}, {patrolName, true, area.KindDeep}} {
		p, _ := deepRoot(t)
		ctx := t.Context()
		a, _ := p.areaRunner().DeepJobOwner("issues/" + area.DeepJob)

		noErr(t, p.intake().Set(ctx, area.Steward, tc.on, userName))

		_, _, err := p.areaRuns().QueueDeep(ctx, area.Steward, tc.sender, "delta", "", 0, "")
		noErr(t, err)

		if kind, _, err := p.areaRunner().NextRun(ctx, a); err != nil || kind != tc.want {
			t.Errorf("queued by %s, intake on %v: next %q %v, want %q", tc.sender, tc.on, kind, err, tc.want)
		}
	}
}

func TestDeepJobRowResult(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		log, open bool
		want      web.Cans
	}{
		"kept conversation": {log: true, want: web.Cans{web.CanContinue: true, web.CanFresh: true}},
		"no transcript":     {want: web.Cans{web.CanFresh: true}},
		"open run":          {log: true, open: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			p, ctx := resultPatrol(t), t.Context()
			a, _ := p.areaRunner().DeepJobOwner("store/" + area.DeepJob)
			noErr(t, p.areaRunner().RunDeepJob(ctx, a, false))

			run := launchedDeep(t, p, "the event table grows")

			_, err := p.db.ExecContext(ctx, `UPDATE delivery SET taken_by_run = ? WHERE kind = ?`, run.ID, bus.KindDeep)
			noErr(t, err)

			if tc.log {
				writeTranscript(t, p, "conv-d")
			}

			if tc.open {
				_, err = p.db.ExecContext(ctx, `UPDATE area_run SET ended = 0, result = '' WHERE id = ?`, run.ID)
				noErr(t, err)
			}

			row, err := p.areaRunner().DeepJobRow(ctx, p.scripts(), p.areaRuns(), a)
			noErr(t, err)

			if row.AreaRun != run.ID || row.Can[web.CanContinue] != tc.want[web.CanContinue] || row.Can[web.CanFresh] != tc.want[web.CanFresh] {
				t.Errorf("row of run %d can %v, want run %d and %v", row.AreaRun, row.Can, run.ID, tc.want)
			}
		})
	}
}

// deepFeatures are the features holding the deep pass of the agents the cases use.
var deepFeatures = map[string]string{"keeper": "store", "steward": "issues", leader.Inspector: "reviews"}

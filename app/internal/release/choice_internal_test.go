package release

import (
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/card"
	"patrol/internal/rollouts"
	"patrol/internal/taskitem"
)

const payURL = "https://gitlab.example/backend/pictures/-/merge_requests/5"

// openDeploy opens a deploy of the pictures service in env for ref, linked to DEMO-1's MR.
func openDeploy(t *testing.T, p *Releaser, env, ref string, now time.Time) int64 {
	t.Helper()

	id, err := p.rollouts.Open(t.Context(), &rollouts.Deploy{Repo: "backend/pictures", Service: "pictures", Env: env, Ref: ref, SHA: ref, Base: "v1"},
		[]rollouts.MR{{Key: "DEMO-1", URL: payURL}}, now)
	noErr(t, err)

	return id
}

func getRollout(t *testing.T, p *Releaser, id int64) *rollouts.Rollout {
	t.Helper()

	o, err := p.rollouts.Get(t.Context(), id)
	noErr(t, err)

	return o
}

// A deploy that serves its ref waits for the user's pick with no check scheduled, and ends the older deploys of the service.
func TestFollowDeployWaitsForChoice(t *testing.T) {
	t.Parallel()

	ctx, now := t.Context(), time.Unix(100000, 0)
	p := testReleaser(t)

	older, newer := openDeploy(t, p, "stage", "v1.0.0", now), openDeploy(t, p, "stage", "v1.0.1", now)
	p.pick(t, older, now, []rollouts.Offset{{Name: "0m"}, {Name: "30m", After: 30 * time.Minute}})
	noErr(t, p.awaitChoice(ctx, getRollout(t, p, newer), now))

	got := getRollout(t, p, newer)
	if got.Status != rollouts.Choosing || len(got.Checks) != 0 || got.RunAt != 0 || !isActive(got) {
		t.Errorf("waiting rollout %+v", got)
	}

	due, err := p.rollouts.Due(ctx, now.Add(48*time.Hour))
	if err != nil || len(due) != 0 {
		t.Errorf("due %+v %v, want none", due, err)
	}

	old := getRollout(t, p, older)
	if old.Status != rollouts.Done || !slices.ContainsFunc(old.Checks, func(c rollouts.Check) bool { return strings.Contains(c.Text, "superseded by") }) {
		t.Errorf("older rollout %+v", old)
	}
}

func TestChoosingReplacedBy(t *testing.T) {
	t.Parallel()

	c := testConfig()
	branch := &rollouts.Rollout{ID: 5, Env: "stage", Service: "x", Ref: "DEMO-1-x", Status: rollouts.Choosing, Base: "v1"}
	tag := &rollouts.Rollout{ID: 5, Env: "stage", Service: "x", Ref: "v1.0.1", Status: rollouts.Choosing}

	newer := func(s string) []*rollouts.Rollout {
		return []*rollouts.Rollout{{ID: 6, Env: "stage", Service: "x", Status: s}}
	}

	for _, tt := range []struct{ name, got, want string }{
		{"a new tag displaces the branch", c.displacedBy(branch, []string{"v2"}, nil), "v2"},
		{"a branch that still serves", c.displacedBy(branch, []string{"demo-1-x-abc"}, nil), ""},
		{"a newer recorded deploy takes the branch", c.displacedBy(branch, []string{"v2"}, newer(rollouts.Choosing)), ""},
		{"a newer tag replaces the tag", c.replacedTag(tag, []string{"v1.0.2"}, nil), "v1.0.2"},
		{"a tag that still serves", c.replacedTag(tag, []string{"v1.0.1"}, nil), ""},
		{"a newer recorded deploy takes the tag", c.replacedTag(tag, []string{"v1.0.2"}, newer(rollouts.Deploying)), ""},
	} {
		if tt.got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, tt.got, tt.want)
		}
	}
}

// waitingPatrol is a releaser whose repo has v1 and v2; the DEMO-1 merge is in both tags, or in v2 only.
func waitingPatrol(t *testing.T, mergedInV1 bool) *Releaser {
	t.Helper()

	p := testReleaser(t)
	a, b := displacedRepo(t, p, "backend/pictures")

	sha := b
	if mergedInV1 {
		sha = a
	}

	noErr(t, p.cards.Create(t.Context(), &card.Card{Key: "DEMO-1", Title: "T", Worktrees: []card.Row{
		{Repo: "backend/pictures", Branch: "DEMO-1", URL: payURL, State: card.Merged, MergeSHA: sha},
	}}, "Goal.\n"))

	return p
}

func waiting(t *testing.T, p *Releaser, ref string) *rollouts.Rollout {
	t.Helper()

	id := openDeploy(t, p, "stage", ref, time.Now())
	noErr(t, p.rollouts.Wait(t.Context(), id))

	return getRollout(t, p, id)
}

// A waiting deploy replaced by a tag holding its merge ends done without a question.
func TestChoosingDisplacedOrOvertaken(t *testing.T) {
	t.Parallel()

	ctx, p := t.Context(), waitingPatrol(t, true)

	branch := waiting(t, p, "DEMO-1")
	noErr(t, p.displaced(ctx, branch, "v2", "redeploy the branch", time.Now()))

	if got := getRollout(t, p, branch.ID); got.Status != rollouts.Done {
		t.Errorf("displaced branch %+v", got)
	}

	tag := waiting(t, p, "v1")
	noErr(t, p.overtaken(ctx, tag, "v2", time.Now()))

	if got := getRollout(t, p, tag.ID); got.Status != rollouts.Done || got.SkippedByUser() {
		t.Errorf("overtaken tag %+v", got)
	}
}

// A tag deploy replaced by a tag lacking its ref ends done when its MR is held, else stops off.
func TestOvertakenByTagLackingRef(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name                    string
		mergedInTag             bool
		rolledOut, failed, held bool
	}{
		{"the tag holds the merge", true, false, false, true},
		{"another rollout took the MR", false, true, false, true},
		{"another rollout of the MR failed", false, true, true, false},
		{"neither", false, false, false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx, p := t.Context(), waitingPatrol(t, tt.mergedInTag)

			if tt.rolledOut {
				old := waiting(t, p, "v0").ID
				if tt.failed {
					noErr(t, p.rollouts.Stall(ctx, old, rollouts.Off, "errors", time.Now(), true))
				} else {
					noErr(t, p.rollouts.Overtaken(ctx, old, "closed without checks", time.Now()))
				}
			}

			o := waiting(t, p, "v2")
			// Done, keeping its off check.
			noErr(t, p.rollouts.Supersede(ctx, o.Env, o.Service, o.ID, time.Now()))
			noErr(t, p.overtaken(ctx, o, "v1", time.Now()))

			got := getRollout(t, p, o.ID)
			off := slices.ContainsFunc(got.Checks, func(c rollouts.Check) bool { return c.Verdict == rollouts.Off })

			want := rollouts.Stopped
			if tt.held {
				want = rollouts.Done
			}

			if got.Status != want || off == tt.held {
				t.Errorf("rollout %+v, want %s", got, want)
			}
		})
	}
}

// A waiting branch deploy replaced by a tag lacking its merge stops off.
func TestChoosingDisplacedByTagLackingMerge(t *testing.T) {
	t.Parallel()

	ctx, p := t.Context(), waitingPatrol(t, false)

	branch := waiting(t, p, "DEMO-1")
	noErr(t, p.displaced(ctx, branch, "v1", "redeploy the branch", time.Now()))

	if got := getRollout(t, p, branch.ID); got.Status != rollouts.Stopped || got.RunAt != 0 {
		t.Errorf("displaced by a tag lacking the merge %+v", got)
	}
}

// A waiting stage tag pick ends once prod runs that version or a newer one, and its stage Next item is dropped.
func TestChoosingReleasedOnProd(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name, env, ref string
		runs           Runs
		ends           bool
	}{
		{"the same tag", "stage", "v1.2.0", Runs{Tag: "v1.2.0"}, true},
		{"a newer tag", "stage", "v1.2.0", Runs{Version: "v1.10.0"}, true},
		{"an older tag", "stage", "v1.2.0", Runs{Tag: "v1.1.9"}, false},
		{"a rolling workload", "stage", "v1.2.0", Runs{Tag: "v1.2.0", Rolling: true}, false},
		{"a branch ref", "stage", "DEMO-1", Runs{Tag: "v1.2.0"}, false},
		{"a prod pick", "prod", "v1.2.0", Runs{Tag: "v1.2.0"}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx, p := t.Context(), skipPatrol(t)

			item, err := p.tasks.AddItem(ctx, "DEMO-1", &taskitem.Item{Kind: taskitem.KindRollout, Env: tt.env, Service: "pictures", Text: "logs"})
			noErr(t, err)

			id := openDeploy(t, p, tt.env, tt.ref, time.Now())
			noErr(t, p.rollouts.Wait(ctx, id))
			noErr(t, p.endReleasedPicks(ctx, time.Now(), map[string]map[string][]Runs{"pictures": {p.kube.Envs.Prod: {tt.runs}}}))

			want := rollouts.Choosing
			if tt.ends {
				want = rollouts.Done

				wantDropped(t, p, item)
			}

			if got := getRollout(t, p, id); got.Status != want {
				t.Errorf("rollout %+v, want %s", got, want)
			}

			items, err := p.tasks.Items(ctx, "DEMO-1")
			noErr(t, err)

			if len(items) != 1 || (items[0].State == taskitem.StateDropped) != tt.ends {
				t.Errorf("items %+v, dropped want %t", items, tt.ends)
			}
		})
	}
}

// skipped opens a deploy for env and ref, has it wait and skips it, and returns it with its choice check.
func skipped(t *testing.T, p *Releaser, env, ref string) (*rollouts.Rollout, *rollouts.Check) {
	t.Helper()

	now := time.Unix(100000, 0)
	id := openDeploy(t, p, env, ref, now)
	noErr(t, p.rollouts.Wait(t.Context(), id))
	noErr(t, p.rollouts.Skip(t.Context(), id, now))

	o := getRollout(t, p, id)

	return o, &o.Checks[0]
}

func skipPatrol(t *testing.T) *Releaser {
	t.Helper()

	p := testReleaser(t)
	p.testHost().waits = []RolloutWait{{Task: "DEMO-1", URL: payURL, Repo: "backend/pictures", SHA: "abc"}}

	noErr(t, p.cards.Create(t.Context(), &card.Card{Key: "DEMO-1", Title: "T", Worktrees: []card.Row{
		{Repo: "backend/pictures", Branch: "DEMO-1", URL: payURL, State: card.Merged, MergeSHA: "abc"},
	}}, "Goal.\n"))

	return p
}

// A stage skip settles no part, but drops the stage Next item.
func TestSkippedStageSettlesNoPart(t *testing.T) {
	t.Parallel()

	ctx, p := t.Context(), skipPatrol(t)
	h := p.testHost()

	stage, err := p.tasks.AddItem(ctx, "DEMO-1", &taskitem.Item{Kind: taskitem.KindRollout, Env: "stage", Service: "pictures", Text: "logs"})
	noErr(t, err)

	o, c := skipped(t, p, "stage", "v1.0.0")
	_, err = p.route(ctx, o, c)
	noErr(t, err)

	if len(h.skips) != 0 || len(h.events) != 0 {
		t.Errorf("a stage skip settled a part: skips %+v events %+v", h.skips, h.events)
	}

	wantDropped(t, p, stage)
}

// A prod skip ends the part's rollout step as skipped, whether the route or the settle of a later pass sees it, and
// drops the prod Next item.
func TestSkippedProdSettlesPart(t *testing.T) {
	t.Parallel()

	ctx, p := t.Context(), skipPatrol(t)
	h := p.testHost()

	prod, err := p.tasks.AddItem(ctx, "DEMO-1", &taskitem.Item{Kind: taskitem.KindRollout, Env: p.kube.Envs.Prod, Service: "pictures", Text: "logs"})
	noErr(t, err)

	o, c := skipped(t, p, p.kube.Envs.Prod, "v1.0.1")
	_, err = p.route(ctx, o, c)
	noErr(t, err)

	if len(h.skips) != 1 || h.skips[0].url != payURL || !strings.Contains(h.skips[0].detail, "skipped by the user") || len(h.events) != 0 {
		t.Fatalf("skips %+v events %+v", h.skips, h.events)
	}

	g := &gitCalls{}
	noErr(t, p.settleWaiting(ctx, g.src(true, "v1.0.0", "v1.0.1"), nil))

	if len(h.skips) != 2 || len(h.events) != 0 {
		t.Errorf("settle: skips %+v events %+v", h.skips, h.events)
	}

	wantDropped(t, p, prod)
}

func wantDropped(t *testing.T, p *Releaser, id int64) {
	t.Helper()

	items, err := p.tasks.Items(t.Context(), "DEMO-1")
	noErr(t, err)

	for i := range items {
		if it := &items[i]; it.ID == id && (it.State != taskitem.StateDropped || it.ClosedBy != taskitem.ByPatrol) {
			t.Errorf("item %+v, want dropped by patrol", *it)
		}
	}
}

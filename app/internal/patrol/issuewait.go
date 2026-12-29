package patrol

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"patrol/internal/flow"
	"patrol/internal/issueflow"
	"patrol/internal/launch"
	"patrol/internal/proc"
	"patrol/internal/tracker"
)

type headCache struct {
	mu  sync.Mutex
	at  time.Time
	sha string
}

// mainSHA is main's commit, read at most once per head TTL; "" when git fails.
func (p *Patrol) mainSHA(ctx context.Context) string {
	c := &p.mainHead

	c.mu.Lock()
	defer c.mu.Unlock()

	if time.Since(c.at) < p.cfg.HeadTTL {
		return c.sha
	}

	sha, err := proc.Git(ctx, p.paths.Root, "rev-parse", "main")
	if err != nil {
		sha = ""
	}

	c.sha, c.at = sha, time.Now()

	return sha
}

// issueSlots is the steward's slots as the last tick saw them.
type issueSlots struct {
	limit, busy int
	paused      bool
	leaderHold  bool
	mainRed     bool
	unbuilt     []int64 // done items whose landed commit this build does not run
}

// annotateIssues fills each open issue's wait, queue place, round cap, lane, main moves and live tokens.
func (p *Patrol) annotateIssues(ctx context.Context, issues []tracker.ItemView, s *issueSlots) {
	items := make([]tracker.Item, len(issues))
	for k := range issues {
		items[k] = issues[k].Item
	}

	queue := p.runner.QueueOrder(ctx, p.boardStore(), items)
	main := p.mainSHA(ctx)
	launches := launch.New(p.readDB())

	for k := range issues {
		c := &issues[k]
		if !c.Open() {
			continue
		}

		c.Queue = slices.Index(queue, c.ID) + 1
		c.Wait = waitOf(c, s)
		c.Lane = issueflow.Lane(c.ID)
		c.RoundCap = roundCap(c, p.cfg.Flow.For(tracker.KindIssue))
		c.Rebases, c.Behind = mainMoves(c, main)
		c.LiveTokens = p.liveTokens(ctx, launches, c)

		stall, err := p.boardStore().Stalled(ctx, &c.Item, c.Steps, time.Now())
		if err != nil {
			p.board.Errorf(ctx, "issue-stall", "stall of #%d: %v", c.ID, err)
		}

		c.Stalled = stall
	}
}

// waitOf is the one line of why an open issue does not move now, "" when it moves or the user's move says it. A taken
// issue's line is its stored decision's reason.
func waitOf(c *tracker.ItemView, s *issueSlots) string {
	switch {
	case slices.ContainsFunc(c.Approvals, func(a tracker.Approval) bool { return a.Open && a.Handed }):
		return ""
	case c.Preparing != "":
		return "builds the preview before the " + c.Preparing + " step"
	case taken(c):
		return decidedWait(c)
	case len(c.HeldFor) > 0:
		return "held until breakage " + issueRefs(c.HeldFor) + " lands"
	case c.State == tracker.StateWaiting:
		return waitingWait(c, s)
	case c.State != tracker.StateGroomed:
		return ""
	}

	if k := slices.IndexFunc(c.Approvals, func(a tracker.Approval) bool { return a.Open && a.By != tracker.ApproveUser }); k >= 0 {
		return c.Approvals[k].Wait()
	}

	return queuedWait(c, s)
}

// taken says the tick decides the issue's moves: it works or waits for a slot. An asking issue's line is the user's move.
func taken(c *tracker.ItemView) bool {
	return c.State == tracker.StateWorking || c.State == tracker.StateWaiting && c.Waiting.Reason == tracker.WaitSlot
}

// decidedWait is the stored decision's reason of an issue no step runs on.
func decidedWait(c *tracker.ItemView) string {
	if c.Decided == nil || slices.ContainsFunc(c.Steps, func(st tracker.Step) bool { return st.Ended == 0 }) {
		return ""
	}

	return c.Decided.Reason
}

// issueRefs is ids as `#104, #105`.
func issueRefs(ids []int64) string {
	refs := make([]string, len(ids))
	for k, id := range ids {
		refs[k] = "#" + strconv.FormatInt(id, 10)
	}

	return strings.Join(refs, ", ")
}

// waitingWait is why a waiting issue the tick does not decide waits, "" for the user's own wait.
func waitingWait(c *tracker.ItemView, s *issueSlots) string {
	switch c.Waiting.Reason {
	case tracker.WaitUserAction:
		return ""
	case tracker.WaitDep:
		return "waits for " + depRefs(c, s.unbuilt)
	}

	return "waits: " + c.Waiting.Reason + " " + c.Waiting.Ref
}

// depRefs groups the wait's deps by what they wait for, ids ascending in each group:
// `#a to be done, #b to land, a reload that runs #c`.
func depRefs(c *tracker.ItemView, unbuilt []int64) string {
	type dep struct {
		n    int64
		text string
	}

	var done, land, reload []dep

	for w := range strings.FieldsSeq(c.Waiting.Ref) {
		n, err := strconv.ParseInt(strings.TrimPrefix(w, "#"), 10, 64)

		switch {
		case err != nil || !slices.Contains(c.Verified, n):
			land = append(land, dep{n, w})
		case slices.Contains(unbuilt, n):
			reload = append(reload, dep{n, w})
		default:
			done = append(done, dep{n, w})
		}
	}

	list := func(ds []dep) string {
		slices.SortStableFunc(ds, func(a, b dep) int { return cmp.Compare(a.n, b.n) })

		texts := make([]string, len(ds))
		for k, d := range ds {
			texts[k] = d.text
		}

		return strings.Join(texts, ", ")
	}

	group := func(ds []dep, format string) string {
		if len(ds) == 0 {
			return ""
		}

		return fmt.Sprintf(format, list(ds))
	}

	var parts []string

	for _, g := range []string{
		group(done, "%s to be done"), group(land, "%s to land"), group(reload, "a reload that runs %s"),
	} {
		if g != "" {
			parts = append(parts, g)
		}
	}

	return strings.Join(parts, ", ")
}

// queuedWait is why a groomed issue is not taken now.
func queuedWait(c *tracker.ItemView, s *issueSlots) string {
	place := ""
	if c.Queue > 0 {
		place = fmt.Sprintf(" · %d in the queue", c.Queue)
	}

	switch {
	case s.mainRed && c.Queue == 0:
		return "main fails its checks: only the issue that fixes main is taken"
	case c.Run == tracker.RunStart && c.Queue > 0:
		return "started by you: next free slot"
	case s.paused:
		return "the steward's intake is off" + place
	case s.leaderHold:
		return "the steward takes a resumed issue first" + place
	case s.busy >= s.limit:
		return fmt.Sprintf("every slot is busy: %d of %d", s.busy, s.limit) + place
	}

	return "next for a free slot" + place
}

// roundCap is the rounds the newest review or design check runs before the steward gets the issue.
func roundCap(c *tracker.ItemView, l flow.Limits) int {
	for k := range slices.Backward(c.Steps) {
		switch st := &c.Steps[k]; {
		case st.Attempt != c.Attempt:
		case st.Step == tracker.StepReview:
			return c.Shape.Rounds
		case st.Step == tracker.StepDesign:
			return l.DesignRounds
		}
	}

	return 0
}

// mainMoves counts the main commits the current attempt's steps moved onto and says main moved past the newest.
func mainMoves(c *tracker.ItemView, main string) (rebases int, behind bool) {
	last := ""

	for k := range c.Steps {
		st := &c.Steps[k]
		if st.Attempt != c.Attempt || st.Base == "" {
			continue
		}

		if last != "" && st.Base != last {
			rebases++
		}

		last = st.Base
	}

	return rebases, last != "" && main != "" && last != main
}

// liveTokens is what the running agent step took so far, by its launch row.
func (p *Patrol) liveTokens(ctx context.Context, l *launch.Store, c *tracker.ItemView) int {
	k := slices.IndexFunc(c.Steps, func(st tracker.Step) bool { return st.Ended == 0 && st.Role != tracker.RolePatrol })
	if k < 0 {
		return 0
	}

	row, ok, err := l.Latest(ctx, issueflow.SessionName(&c.Steps[k]))
	if err != nil || !ok {
		return 0
	}

	return row.Tokens
}

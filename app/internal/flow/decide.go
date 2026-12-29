package flow

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/tracker"
)

// What holds an item from a new step: the user's Stop, or its leader's off intake or a waiting reload land.
const (
	HeldStop   = "stop"
	HeldIntake = "intake"
)

// What a launch waits for: a slot, its step's own limit, the Mac's load or heat.
const (
	SlotWaits  = "slot"
	LimitWaits = "limit"
	MacWaits   = "mac"
)

// The land ticket's outcome for a land or queued checks.
const (
	TicketTake    = "take"
	TicketQueued  = "queued"  // another issue or a batch holds it
	TicketBarred  = "barred"  // another issue's claim bars this land
	TicketDelayed = "delayed" // a failed land's delay runs or its dirty local/ edit remains
	TicketAhead   = "ahead"   // an issue ahead in the queue may take it first
)

// The fixed parts of the reasons KnownWait reads; the writers of a reason word it with them.
const (
	HeldByStop   = "the user's Stop"
	HeldByIntake = "an off intake or a waiting reload land"
	SlotWait     = "waits for a slot: "
	StartedNext  = "started by you: takes the next free slot ahead of the queue; "
	NotReady     = "s are not ready: " // after the item's kind

	// ReasonOutsideTick is the decision of an item whose worktree patrol works on outside the tick.
	ReasonOutsideTick = tracker.ReasonOutsideTick
	// ReasonCacheClean is why no tick advances an item while a cache clean runs.
	ReasonCacheClean = "a cache clean runs"
	// ReasonStepEnding is why no tick advances an item whose step's end is read outside it.
	ReasonStepEnding = "its step's end is read outside the tick"

	limitWaits = "waits for its own limit: "
	macWaits   = "waits for the Mac: "
	updateHold = "an update holds patrol's own "
	ticketWait = "the land waits for the land ticket of "
	landDelay  = "the land waits for its next attempt"
	landAhead  = "the land waits for an issue ahead of it in the queue"
)

// KnownWait says the stored reason is a wait that ends by itself: a slot, a step's own limit, the Mac, an update, an off
// intake or a reload, a feature not ready, the land ticket or patrol's own work on the item.
func KnownWait(reason string) bool {
	switch reason {
	case ReasonOutsideTick, ReasonCacheClean, ReasonStepEnding, landDelay, landAhead:
		return true
	}

	starts := []string{HeldByIntake, SlotWait, StartedNext + SlotWait, updateHold, ticketWait}
	for _, k := range tracker.Kinds() {
		starts = append(starts, string(k)+NotReady)
	}

	// "the STEP step waits for …"
	const parts = 4
	if w := strings.SplitN(reason, " ", parts); len(w) == parts && w[0] == "the" && w[2] == "step" {
		reason, starts = w[3], []string{SlotWait, limitWaits, macWaits}
	}

	return slices.ContainsFunc(starts, func(s string) bool { return strings.HasPrefix(reason, s) })
}

// Gates are the runner's facts about the move Next returns, read before Decide.
type Gates struct {
	ChatOpen  bool    // a review's chat is open
	Breakage  []int64 // the open breakage issues
	Exempt    bool    // no open breakage bars the issue
	BreakLand bool    // an open breakage holds every land
	BreakHeld bool    // the issue is held for the breakage already
	Held      string  // HeldStop or HeldIntake: the item starts no new step
	Retried   bool    // the user just asked to rerun the step the move launches
	Stopped   string  // the step the user stopped last
	Feature   string  // the feature the move's step needs and finds not ready
	Problem   string  // the item's flagged problem, "" for none
	Slot      SlotGate
	Land      LandGate
}

// SlotGate is what decides whether a launch starts now.
type SlotGate struct {
	Free         bool   // a slot of the pool or the kind is free for it
	Slotless     bool   // the step books no slot
	LimitFull    bool   // the step's own limit is all taken
	UpdateHolds  bool   // an update holds patrol's own step
	Mac          string // the check that holds the step for the Mac, "" for none
	Busy         int    // the pool's busy slots
	Limit        int    // the pool's slots
	LimitBusy    int    // the step's own limit's holders
	StepLimit    int    // the step's own limit
	Holders      []int64
	Kept         []int64 // the issues the pool's free slots are kept for
	LimitHolders string  // who holds the step's own limit
}

// LandGate is what decides whether a land or queued checks take the land ticket.
type LandGate struct {
	ClaimBars string // why another issue's claim bars the land, "" for none
	Queued    string // who holds the ticket, "" when no other does
	Delayed   bool   // a failed land's delay runs
	Dirty     string // the uncommitted live local/ files the last land refused
	Ahead     bool   // an issue ahead in the queue may take the ticket first
}

// Final is the item's decision once every hold and wait has been met: Next the move before them, Move the one carried
// out (Kind "" where a hold leaves none), Step the step it leads to and Reason why it starts no work.
type Final struct {
	Next, Move   Decision
	Step, Reason string
	Effects      Effects
}

// Effects is what carrying out the decision does beside the move.
type Effects struct {
	Release   bool   // the item's problem flag clears
	MainHeld  bool   // the issue waits for main to turn green
	BreakHeld bool   // the issue is held for the breakage from now on
	Slotless  bool   // the launch books no slot
	LimitMark bool   // the issue waits for its step's own limit
	Freeze    string // the step held from starting this tick
	Rerun     string // the user-stopped step that runs again
	AskWait   string // the user's open ask the hold waits on
	Arm       string // the bind the hold is on, whose held asks are shown and checks queued
	Wait      *tracker.Waiting
	Approval  *ApprovalAsk
	Slot      string // SlotWaits, LimitWaits, MacWaits; "" for a launch that starts
	Ticket    string // the land ticket's outcome, "" for a move that needs none
}

// ApprovalAsk is the approval to ask at Bind for the work of the step Cover, a before:land one on the change hash Tree.
type ApprovalAsk struct {
	Bind  string
	Cover int64
	Tree  string
}

// DecideMove is the item's final decision for the move d, Next's: the holds and gates of in.Gates over it.
func DecideMove(in *Input, d *Decision) Final {
	f := Final{Next: *d, Move: *d, Step: cmp.Or(d.Step, d.Kind)}

	if !heldBack(in, &f) && !waits(in, &f) && !approvalHolds(in, &f) {
		gated(in, &f)
	}

	moveEffects(&f)

	if f.Reason == "" && !StartsWork(&f.Move) {
		f.Reason = moveReason(in, &f.Move)
	}

	if problemShows(in, &f) {
		f.Reason = tracker.ReasonProblem + in.Gates.Problem
	}

	return f
}

// problemShows says the item's flagged problem is why it waits: a land-ticket wait, an update hold, no move at all or
// a hand-over on a user comment. Holds, other waits and work keep their own reason.
func problemShows(in *Input, f *Final) bool {
	m := &f.Move
	if in.Gates.Problem == "" || f.Effects.Release {
		return false
	}

	switch {
	case f.Effects.Ticket != "" && f.Effects.Ticket != TicketTake:
		return true
	case m.Kind == Launch:
		return in.Gates.Slot.UpdateHolds && f.Effects.Slot == ""
	case m.Kind == Leader:
		return f.Next.Reason == reasonComment
	}

	return m.Kind == "" && f.Next.Kind == ""
}

// moveEffects are the effects the carried-out move has on its own.
func moveEffects(f *Final) {
	m, e := &f.Move, &f.Effects
	hold := m.Kind == Hold
	e.Release = hold || m.Kind == AskUser || m.Kind == Await
	e.MainHeld = hold && m.Reason == ReasonMainRed

	if hold && m.UserAsk {
		e.AskWait = m.Reason
	}

	if hold {
		e.Arm = m.Bind
	}
}

// StartsWork says the move d starts a step or a flight of patrol's.
func StartsWork(d *Decision) bool {
	switch d.Kind {
	case Launch, Make, Land, Ship, Post, Approve:
		return true
	}

	return false
}

// heldBack applies the holds that leave no move: an open review chat, a breakage, the user's Stop or an off intake.
func heldBack(in *Input, f *Final) bool {
	if !chatHold(in, f) && !breakageHold(in, f) && !stopHold(in, f) {
		return false
	}

	f.Move = Decision{}

	return true
}

func chatHold(in *Input, f *Final) bool {
	if in.Item.Kind != tracker.KindReview || !in.Gates.ChatOpen || !StartsWork(&f.Next) {
		return false
	}

	f.Reason = "the review's chat is open"

	return true
}

// breakageHold bars an issue's work under an open breakage: one held for it already, or a land or queued checks while
// the breakage holds lands, which holds the issue from then on.
func breakageHold(in *Input, f *Final) bool {
	d, g := &f.Next, &in.Gates
	landing := g.BreakLand && (d.Kind == Land || d.Queued)

	if in.Item.Kind != tracker.KindIssue || g.Exempt || !g.BreakHeld && !landing || !StartsWork(d) {
		return false
	}

	f.Effects.Freeze, f.Effects.BreakHeld = cmp.Or(d.Step, d.Kind), landing
	f.Reason = "held for the breakage " + IDList(g.Breakage)

	return true
}

// stopHold freezes a held item's work or the step the user stopped, else reruns that step.
func stopHold(in *Input, f *Final) bool {
	d, g := &f.Next, &in.Gates
	stopped := d.Kind == Leader && g.Stopped != ""

	switch {
	case stopped && g.Held != "":
		f.Effects.Freeze = g.Stopped
	case stopped:
		f.Effects.Rerun = g.Stopped
		f.Reason = "reruns the " + g.Stopped + " step the user stopped"

		return true
	case g.Held != "" && !g.Retried && StartsWork(d):
		f.Effects.Freeze = cmp.Or(d.Step, d.Kind)
	default:
		return false
	}

	f.Reason = heldBy(g.Held) + " holds the " + f.Effects.Freeze + " step"

	return true
}

func heldBy(held string) string {
	if held == HeldStop {
		return HeldByStop
	}

	return HeldByIntake
}

// waits applies a feature that is not ready and a wait for the user's action.
func waits(in *Input, f *Final) bool {
	switch {
	case in.Gates.Feature != "":
		f.Move = Decision{Kind: Hold}
		f.Effects.Wait = &tracker.Waiting{Reason: tracker.WaitFeature, Ref: in.Gates.Feature}
		f.Reason = fmt.Sprintf("the %s step waits for %s to be ready", f.Next.Step, in.Gates.Feature)
	case f.Next.Kind == Wait:
		f.Move = Decision{Kind: Hold, Reason: f.Next.Reason}
		f.Effects.Wait = &tracker.Waiting{Reason: tracker.WaitUserAction, Ref: f.Next.Reason}
		f.Reason = "waits for the user's action: " + f.Next.Reason
	default:
		return false
	}

	return true
}

// approvalHolds holds an issue's launch, land or land ask at an approval the work so far lacks, asking it when it is not
// open yet.
func approvalHolds(in *Input, f *Final) bool {
	for _, bind := range approvalBinds(in, &f.Move) {
		a, cover := lacking(in, bind)
		if a == nil {
			continue
		}

		if !a.Open {
			f.Effects.Approval = &ApprovalAsk{Bind: bind, Cover: cover}
			if bind == tracker.BindBeforeLand {
				f.Effects.Approval.Tree = in.Tree
			}
		}

		reason, user := a.Wait(), a.By == tracker.ApproveUser
		if user {
			reason = fmt.Sprintf("waits for %s's approval %s", a.By, bind)
		}

		f.Move = Decision{Kind: Hold, Reason: reason, UserAsk: user, Bind: bind}

		return true
	}

	return false
}

// approvalBinds are the binds whose approvals the move d waits for. A rerun of the intake is no work step to approve.
func approvalBinds(in *Input, d *Decision) []string {
	switch {
	case in.Item.Kind != tracker.KindIssue || len(in.Item.Approvals) == 0:
		return nil
	case d.Kind == Land || d.Kind == AskUser && d.Ask != nil && d.Ask.Kind == AskFinal:
		return []string{tracker.BindBeforeLand}
	case d.Kind != Launch || d.Step == tracker.StepTriage || d.Step == tracker.StepGroom:
		return nil
	case d.Quick:
		return []string{tracker.BindAfterGroom}
	}

	return []string{tracker.BindAfterGroom, tracker.BindBefore + d.Step}
}

// lacking is the issue's approval at bind the work so far lacks, with the id of the step it covers; nil for none. The
// user's after:groom one is the flow's groom ask.
func lacking(in *Input, bind string) (a *tracker.Approval, cover int64) {
	a, step := in.Item.Approving(bind), ApprovalCover(in, bind)
	if a == nil || step == nil || settled(in, a, step) || a.Bind == tracker.BindAfterGroom && a.By == tracker.ApproveUser {
		return nil, 0
	}

	if a.Bind == tracker.BindBefore+tracker.StepCode && a.By == tracker.ApproveUser && !a.Open && mockupApproves(in, step) {
		return nil, 0
	}

	return a, step.ID
}

// mockupApproves says the user's mockup Approve covers the work of cover: of the plans newer than the mockup, the first.
func mockupApproves(in *Input, cover *tracker.Step) bool {
	if mockupDue(in) {
		return false
	}

	m := LastEnded(in.Steps, tracker.StepMockup)

	earlier := func(s tracker.Step) bool {
		return s.Step == tracker.StepPlan && s.Result == tracker.ResPlan && s.ID > m.ID && s.ID < cover.ID
	}

	return askOf(in, m).By != tracker.AuthorDeputy && (cover.Step != tracker.StepPlan || !slices.ContainsFunc(in.Steps, earlier))
}

// settled says the approval was answered on the work of step and, before the land, given on the tree as it stands.
func settled(in *Input, a *tracker.Approval, step *tracker.Step) bool {
	return !a.Open && a.Asked >= step.ID &&
		(a.Bind != tracker.BindBeforeLand || a.Answer == tracker.ApprovalGiven && a.Tree == in.Tree)
}

// landUnapproved says the issue still lacks its before:land approval.
func landUnapproved(in *Input) bool {
	a, _ := lacking(in, tracker.BindBeforeLand)

	return a != nil
}

// ApprovalCover is the step whose work the approval at bind covers: for a check of the change or its land its newest
// done code, else the newest plan before the bound step, else the groom.
func ApprovalCover(in *Input, bind string) *tracker.Step {
	change := slices.Contains([]string{tracker.BindBefore + tracker.StepChecks, tracker.BindBefore + tracker.StepReview,
		tracker.BindBefore + tracker.StepDesign, tracker.BindBeforeLand}, bind)
	plan := bind != tracker.BindAfterGroom && bind != tracker.BindBefore+tracker.StepPlan

	for k := len(in.Steps) - 1; k >= 0; k-- {
		switch s := &in.Steps[k]; {
		case change && s.Step == tracker.StepCode && s.Result == tracker.ResDone:
			return s
		case plan && s.Step == tracker.StepPlan && s.Result == tracker.ResPlan:
			return s
		}
	}

	return in.Groom
}

// gated applies the land ticket to a land or queued checks, then the slot to a launch.
func gated(in *Input, f *Final) {
	d := &f.Move
	if d.Kind == Land || d.Kind == Launch && d.Queued {
		ticket(in, f)

		if f.Effects.Ticket != TicketTake {
			return
		}
	}

	switch {
	case d.Kind == Launch:
		slot(in, f)
	case d.Kind == Make && in.Gates.Slot.LimitFull:
		limitWait(in, f)
	}
}

func limitWait(in *Input, f *Final) {
	s := &in.Gates.Slot
	f.Effects.Slot = LimitWaits
	f.Reason = fmt.Sprintf("the %s step "+limitWaits+"%d of %d busy, held by %s", f.Move.Step, s.LimitBusy,
		s.StepLimit, s.LimitHolders)
}

func ticket(in *Input, f *Final) {
	l := &in.Gates.Land

	switch {
	case l.ClaimBars != "":
		f.Effects.Ticket, f.Reason = TicketBarred, l.ClaimBars
	case l.Queued != "":
		f.Effects.Ticket, f.Reason = TicketQueued, ticketWait+l.Queued
	case l.Delayed:
		f.Effects.Ticket, f.Reason = TicketDelayed, landDelay
	case l.Dirty != "":
		f.Effects.Ticket, f.Reason = TicketDelayed, "the land waits for the uncommitted live local/ edit of "+l.Dirty
	case l.Ahead:
		f.Effects.Ticket, f.Reason = TicketAhead, landAhead
	default:
		f.Effects.Ticket = TicketTake
	}
}

func slot(in *Input, f *Final) {
	s, step := &in.Gates.Slot, f.Move.Step
	noSlot := !s.Free && !s.Slotless
	limited := !noSlot && s.LimitFull
	f.Effects.LimitMark = in.Item.Kind == tracker.KindIssue && limited

	switch {
	case s.Mac != "":
		f.Effects.Slot = MacWaits
		f.Reason = fmt.Sprintf("the %s step "+macWaits+"%s", step, macOver(s.Mac))
	case limited:
		limitWait(in, f)
	case noSlot:
		f.Effects.Slot = SlotWaits
		f.Reason = fmt.Sprintf("the %s step "+SlotWait+"%s", step, slotsOf(in.Item.Kind, s))
	case s.UpdateHolds:
		f.Reason = updateHold + step + " step"
	}

	f.Effects.Slotless = f.Effects.Slot == "" && s.Slotless
}

// macOver says what of the Mac is over its limit, by the machine check that is down.
func macOver(check string) string {
	switch check {
	case "cpu":
		return "the CPU is over its limit"
	case "memory":
		return "memory is over its limit"
	case "thermal":
		return "the Mac is too hot"
	default:
		return check + " is down"
	}
}

// slotsOf names the busy slots of the kind, an issue's with their holders.
func slotsOf(kind tracker.Kind, s *SlotGate) string {
	if kind == tracker.KindIssue {
		return SlotsText(s.Busy, s.Limit, s.Holders, s.Kept)
	}

	return fmt.Sprintf("%d of %d busy", s.Busy, s.Limit)
}

// moveReason is why a move that starts no work leaves the item where it is.
func moveReason(in *Input, d *Decision) string {
	switch d.Kind {
	case Hold:
		return cmp.Or(spoken(d.Reason), "held")
	case Leader:
		return "handed to the " + tracker.LeaderOf(in.Item.Kind) + ": " + spoken(d.Reason)
	case AskUser:
		return userAskReason(d)
	case Await:
		return "awaits the MR or rollout event that ends the " + d.Step + " step"
	case Accept:
		return "takes the issue as it stands"
	case Done:
		return "settles done"
	case Drop:
		return "closes as wontfix: " + d.Reason
	case WaitAuthor:
		return "waits for the author's push or reply"
	case "":
		return "no move"
	}

	return cmp.Or(d.Reason, d.Kind)
}

// spoken words Next's internal reasons for a person; any other reason is already worded so.
func spoken(reason string) string {
	switch reason {
	case reasonWaiting:
		return "waits for the user's answer"
	case reasonComment:
		return "a new comment from the user"
	}

	return reason
}

func userAskReason(d *Decision) string {
	kind := "a question"
	if d.Ask != nil {
		kind = cmp.Or(d.Ask.Kind, kind)
	}

	return cmp.Or(d.Reason, "asks the user: "+kind)
}

// SlotsText names the busy slots of limit, their holders and whom the free ones are kept for.
func SlotsText(busy, limit int, holders, kept []int64) string {
	text := fmt.Sprintf("%d of %d busy, held by %s", busy, limit, IDList(holders))
	if free := limit - busy; free > 0 && len(kept) > 0 {
		text += fmt.Sprintf("; %d free kept for %s", free, IDList(kept))
	}

	return text
}

// IDList names the issues ids.
func IDList(ids []int64) string {
	out := make([]string, len(ids))

	for k, id := range ids {
		out[k] = "#" + strconv.FormatInt(id, 10)
	}

	return cmp.Or(strings.Join(out, ", "), "none")
}

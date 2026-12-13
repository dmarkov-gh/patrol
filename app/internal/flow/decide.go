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

// What a launch waits for: a slot, its step's own limit, the Mac to cool down.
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
	Arm       string // the bind of the agent's check to queue
	Wait      *tracker.Waiting
	Approval  *ApprovalAsk
	Slot      string // SlotWaits, LimitWaits, MacWaits; "" for a launch that starts
	Ticket    string // the land ticket's outcome, "" for a move that needs none
}

// ApprovalAsk is the approval to ask at Bind for the work of the step Cover.
type ApprovalAsk struct {
	Bind  string
	Cover int64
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
		f.Reason = "problem: " + in.Gates.Problem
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

	switch {
	case hold && m.UserAsk:
		e.AskWait = m.Reason
	case hold && m.Bind != "":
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
		return "the user's Stop"
	}

	return "an off intake or a waiting reload land"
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

// approvalHolds holds an issue's launch at an approval the work so far lacks, asking it when it is not open yet. A rerun
// of the intake is no work step to approve.
func approvalHolds(in *Input, f *Final) bool {
	if !approvable(in, &f.Move) {
		return false
	}

	binds := []string{tracker.BindAfterGroom}
	if !f.Move.Quick {
		binds = append(binds, tracker.BindBefore+f.Move.Step)
	}

	for _, bind := range binds {
		a, cover := lacking(in, bind)
		if a == nil {
			continue
		}

		if !a.Open {
			f.Effects.Approval = &ApprovalAsk{Bind: bind, Cover: cover}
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

// approvable says d launches a work step of an issue with approvals.
func approvable(in *Input, d *Decision) bool {
	return in.Item.Kind == tracker.KindIssue && d.Kind == Launch && len(in.Item.Approvals) > 0 &&
		d.Step != tracker.StepTriage && d.Step != tracker.StepGroom
}

// lacking is the issue's approval at bind the work so far lacks, with the id of the step it covers; nil for none. The
// user's after:groom one is the flow's groom ask.
func lacking(in *Input, bind string) (a *tracker.Approval, cover int64) {
	a, step := in.Item.Approving(bind), ApprovalCover(in, bind)
	if a == nil || step == nil || !a.Open && a.Asked >= step.ID || a.Bind == tracker.BindAfterGroom && a.By == tracker.ApproveUser {
		return nil, 0
	}

	return a, step.ID
}

// ApprovalCover is the step whose work the approval at bind covers: for a check of the change its newest done code,
// else the newest plan before the bound step, else the groom.
func ApprovalCover(in *Input, bind string) *tracker.Step {
	change := slices.Contains([]string{tracker.BindBefore + tracker.StepChecks, tracker.BindBefore + tracker.StepReview,
		tracker.BindBefore + tracker.StepDesign}, bind)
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

	if d.Kind == Launch {
		slot(in, f)
	}
}

func ticket(in *Input, f *Final) {
	l := &in.Gates.Land

	switch {
	case l.ClaimBars != "":
		f.Effects.Ticket, f.Reason = TicketBarred, l.ClaimBars
	case l.Queued != "":
		f.Effects.Ticket, f.Reason = TicketQueued, "the land waits for the land ticket of "+l.Queued
	case l.Delayed:
		f.Effects.Ticket, f.Reason = TicketDelayed, "the land waits for its next attempt"
	case l.Dirty != "":
		f.Effects.Ticket, f.Reason = TicketDelayed, "the land waits for the uncommitted live local/ edit of "+l.Dirty
	case l.Ahead:
		f.Effects.Ticket, f.Reason = TicketAhead, "the land waits for an issue ahead of it in the queue"
	default:
		f.Effects.Ticket = TicketTake
	}
}

func slot(in *Input, f *Final) {
	s, step := &in.Gates.Slot, f.Move.Step
	noSlot := !s.Free && !s.Slotless
	f.Effects.LimitMark = in.Item.Kind == tracker.KindIssue && !noSlot && s.LimitFull

	switch {
	case s.Mac != "":
		f.Effects.Slot = MacWaits
		f.Reason = fmt.Sprintf("the %s step waits for the Mac to cool down: %s is down", step, s.Mac)
	case f.Effects.LimitMark:
		f.Effects.Slot = LimitWaits
		f.Reason = fmt.Sprintf("the %s step waits for its own limit: %d of %d busy, held by %s", step, s.LimitBusy, s.StepLimit,
			s.LimitHolders)
	case noSlot:
		f.Effects.Slot = SlotWaits
		f.Reason = fmt.Sprintf("the %s step waits for a slot: %s", step, slotsOf(in.Item.Kind, s))
	case s.UpdateHolds:
		f.Reason = "an update holds patrol's own " + step + " step"
	}

	f.Effects.Slotless = f.Effects.Slot == "" && s.Slotless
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
		if d.UserAsk {
			return "waits for the user's ask: " + spoken(d.Reason)
		}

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

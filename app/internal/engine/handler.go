package engine

import (
	"context"

	"patrol/internal/contract"
	"patrol/internal/devkube"
	"patrol/internal/flow"
	"patrol/internal/tracker"
)

// Issues is the issue flow's hooks into the engine's phases.
type Issues interface {
	// Close drops what the issue holds outside its checkout as it closes in state.
	Close(ctx context.Context, i *tracker.Item, state tracker.State) error
	// Apply stores what the issue's step produced.
	Apply(ctx context.Context, st *tracker.Step, end *tracker.End) error
	// StepRead reads an issue step's end in its flight, the lane's index held.
	StepRead(ctx context.Context, st *tracker.Step, i *tracker.Item, stop bool) EndFound
	// StepStart launches a cut issue step again with its rerun's prompt addition.
	StepStart(ctx context.Context, st *tracker.Step) error
	// StepEnd checks and applies an issue step's answered end and refreshes f's tree and base when the apply moved them.
	StepEnd(ctx context.Context, st *tracker.Step, end *tracker.End, f *EndFound) (refused, err error)
	// StepStop ends what an ended design or mockup step left running.
	StepStop(ctx context.Context, st *tracker.Step)
	// ClearBuilt clears the build wait of each landed issue whose commit patrol runs, before deps are released.
	ClearBuilt(ctx context.Context)
	// TickStart readies the issues for the tick; skip leave it, used and holders are the issue slots held.
	TickStart(ctx context.Context, all []tracker.Item) (skip []int64, used int, holders []int64)
	// AdvanceStart orders list for the advance and seats the tick's issue pool.
	AdvanceStart(ctx context.Context, list []tracker.Item, hold map[tracker.Kind]int, held []int64,
	) (ordered []tracker.Item, resumed map[int64]bool)
	// Advance moves the issue i of list, snapshot being list as the tick read it; skipped: it was passed over.
	Advance(ctx context.Context, i *tracker.Item, list, snapshot []tracker.Item, leaderHold bool) (kind string, skipped bool)
	// AdvanceEnd closes the advance; used and holders are the issue slots held, waiting the issues waiting for one.
	AdvanceEnd(ctx context.Context, list []tracker.Item, leaderHold bool) (used int, holders, waiting []int64)
	// Intake starts the triage and groom of the new issues of list and asks the approvals a groomed one lacks.
	Intake(ctx context.Context, list []tracker.Item)
	// Take takes the next issue into a free slot.
	Take(ctx context.Context, list []tracker.Item, leaderHold bool)
	// Warm starts main's due warm run and its full lint.
	Warm(ctx context.Context)
	// Idle logs why the issues of all stood with no step; nil: the open ones.
	Idle(ctx context.Context, all []tracker.Item)
}

// Handler is a kind's flow under the core: its checkout, the readiness and moves of its items and its step texts.
type Handler interface {
	Checkout
	// Held readies the item before a move; true holds it this tick.
	Held(ctx context.Context, i *tracker.Item) (bool, error)
	Move(ctx context.Context, in *flow.Input, d *flow.Decision) error
	StepText(ctx context.Context, st *tracker.Step, i *tracker.Item) (string, error)
	// Settle settles what the kind's flights and waits left, as a tick starts.
	Settle(ctx context.Context)
}

// PartHandler is the handler of the items that ship to an MR and wait on its events.
type PartHandler interface {
	Handler
	// Shape sets the part's shape before a take; held: it waits.
	Shape(ctx context.Context, i *tracker.Item) (held bool, err error)
	// ClaimWaits says the devkube claim needs a read outside the tick, not done yet.
	ClaimWaits(ctx context.Context, i *tracker.Item) bool
	ClaimDevkube(ctx context.Context, i *tracker.Item) (held bool, err error)
	// Question is the ask text and findings of a ship or threads ask; false for another ask.
	Question(ctx context.Context, in *flow.Input, d *flow.Decision) (string, []contract.Finding, bool)
	CaptureTest(ctx context.Context, st *tracker.Step, i *tracker.Item) error
	RevertTest(ctx context.Context, i *tracker.Item, st *tracker.Step, end *tracker.End)
	// Base is the worktree's base on origin's default branch.
	Base(ctx context.Context, wt string) (string, error)
	ApplyDraft(ctx context.Context, st *tracker.Step, end *tracker.End) error
	// DraftWaits says the next draft needs the MR threads, not read yet.
	DraftWaits(ctx context.Context, i *tracker.Item) (bool, error)
	// ReadDraft reads what ApplyDraft needs of the forge for the ended draft st; it runs outside the tick.
	ReadDraft(ctx context.Context, st *tracker.Step, i *tracker.Item)
	Describe(ctx context.Context, i *tracker.Item)
	ReadyLinked(ctx context.Context, i *tracker.Item)
	// ReadInput adds the part's proposals, threads, spec and reviewer pick to in; ReadProposals the proposals alone.
	ReadInput(ctx context.Context, in *flow.Input) error
	ReadProposals(ctx context.Context, in *flow.Input) error
	// Release frees what settled parts hold, while parts are taken.
	Release(ctx context.Context)
	Await(ctx context.Context, i *tracker.Item, step string) error
	EndAwait(ctx context.Context, i *tracker.Item, st *tracker.Step, end *tracker.End) error
	// Awaits says step waits on an MR or rollout event rather than an agent.
	Awaits(step string) bool
	Sync(ctx context.Context, i *tracker.Item) (head string, err error)
	// SyncSettled says a sync's err leaves nothing to report.
	SyncSettled(err error) bool
	RebaseStopped(ctx context.Context, wt string) bool
	DropDown(l *devkube.Lease)
	// RunsDocker says the part's make or test step runs docker.
	RunsDocker(i *tracker.Item, step string) bool
	// ChecksPlan is what the part's checks step runs.
	ChecksPlan(ctx context.Context, i *tracker.Item) (flow.PartChecks, error)
}

// ReviewHandler is the handler of the reviews of other people's MRs.
type ReviewHandler interface {
	Handler
	ChatOpen(ctx context.Context, id int64) bool
	// TakeNew takes the new reviews the rules match.
	TakeNew(ctx context.Context, list []tracker.Item)
	// Ready says the step's MR checkout is made, or the step needs none.
	Ready(ctx context.Context, i *tracker.Item, step string) bool
	// Warm makes the step's MR checkout, which the step's text then takes; it runs outside the tick.
	Warm(ctx context.Context, i *tracker.Item, step string) error
	Apply(ctx context.Context, st *tracker.Step, end *tracker.End) error
}

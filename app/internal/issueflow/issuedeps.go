package issueflow

import (
	"context"
	"errors"
	"time"

	"patrol/internal/engine"
	"patrol/internal/issueflow/checks"
	"patrol/internal/tracker"
)

// The engine's names patrol and the CLI build the runner with.
type (
	Board    = engine.Board
	Gates    = engine.Gates
	Asks     = engine.Asks
	Steps    = engine.Steps
	Sessions = engine.Sessions
	Tunables = engine.Tunables
	NoBoard  = engine.NoBoard
	NoGates  = engine.NoGates
	NoAsks   = engine.NoAsks
	NoSteps  = engine.NoSteps
)

// DefaultTunables are the values the site's config starts from.
func DefaultTunables() Tunables {
	return Tunables{ShipTimeout: engine.FlightTimeout, PreviewBuildTimeout: previewBuildTimeout, IdleAfter: idleAfter,
		LandRetryFirst: landRetryFirst, LandRetryMax: landRetryMax, LocalGitTimeout: localGitTimeout, LimitGrace: limitGrace,
		FullOutputBytes: checks.FullOutputBytes, LocalPatchCap: localPatchCap}
}

// Previews serve the pages a designer looks at.
type Previews interface {
	// Serves false: a design or mockup step's prompt names no page.
	Serves() bool
	// Preview serves main's page, and the lane's unless mainOnly; it returns the lines naming them.
	Preview(ctx context.Context, lane string, mainOnly bool) (string, error)
	// RunningPage is the address of the lane's running preview, "" when none runs.
	RunningPage(lane string) string
	// StartLive starts the lane's live page, returning once it serves, and StopLive ends it; one in the state asked for
	// already is no error.
	StartLive(ctx context.Context, lane string) (string, error)
	StopLive(ctx context.Context, lane string) error
	// LivePage is the URL of the lane's live page while it is up; LiveAddress its fixed URL, "": the lanes have none.
	LivePage(lane string) string
	LiveAddress(lane string) (string, error)
	// LanePage is the fixed address of the lane's own preview, running or not; "": the lanes have none.
	LanePage(lane string) (string, error)
	// Ahead says Build and Dump run outside the tick before a design or mockup step.
	Ahead() bool
	Build(ctx context.Context, lane string) error
	// End stops the lane's preview; last is true when no other design or mockup step runs, so main's goes too.
	End(ctx context.Context, lane string, last bool)
	// Dump dumps the live board; nil: no dump page.
	Dump(ctx context.Context) DumpStart
	// Sweep runs preview diff and preview shift between main's page and the lane's and shoots the views that differ and
	// those of lines; a zero Sweep: none ran.
	Sweep(ctx context.Context, lane string, lines []PairLine) (Sweep, error)
	// SweepKey changes with what Sweep runs besides the pages.
	SweepKey() string
}

// ErrSweepUnread is a sweep that read too few routes to be a check.
var ErrSweepUnread = errors.New("routes not read")

// Sweep is what preview diff and preview shift printed before a design step.
type Sweep struct {
	Report string // both runs' output
	File   string // the absolute path of preview-diff.txt
	Empty  bool   // every route the same, none shifted, failed or unmeasured
	Unread string // how many and which routes the runs did not read, "" when all were read

	Pages, Diff, Shift time.Duration // how long serving the pages and each run took
}

// Lands are what an issue's land does outside its git.
type Lands interface {
	// LocalRepo false: a land with a local/ change fails before it starts.
	LocalRepo() bool
	// CommitLocal commits rels in the live local/ repo as one commit.
	CommitLocal(ctx context.Context, rels []string, subject string) error
	// CheckLocal is why the running build refuses data as local/rel, which the land then leaves unwritten; nil writes it.
	CheckLocal(rel string, data []byte) error
	// Checkrefuses a land whose config.yml proposal the worktree's build would not start with.
	Check(ctx context.Context, issue int64, worktree string) error
	// Names checks the commit about to land (mode "commit") or a text (mode "text") for unpublishable names.
	Names(ctx context.Context, mode, arg string) error
	// Landed writes what the land carries outside git: the issue's config.yml proposal.
	Landed(ctx context.Context, issue int64)
	// MainChanged hears every recorded land, its paths and reload toggle, after a try to close or hold the issue, failed too.
	MainChanged(ctx context.Context, issue int64, changed []string, reload bool)
	// ReloadPending says a reload that is still expected to run is pending.
	ReloadPending() bool
	// Hot says the Mac is near or over its temperature limit.
	Hot(ctx context.Context) bool
	// Built says the running patrol holds the landed issue's commit.
	Built(ctx context.Context, i *tracker.Item) bool
	// GateReplay judges recent audited calls with the worktree's build and the running one; changed is its diff. An
	// error means the replay was interrupted and has nothing to store.
	GateReplay(ctx context.Context, issue int64, worktree string, changed []string) (tracker.GateReplay, error)
	// AcceptsConfig says the worktree's build accepts config.yml as it is now, whose hash is file. An error means the
	// check was interrupted; any other failure is not accepted.
	AcceptsConfig(ctx context.Context, issue int64, worktree string) (file string, accepted bool, err error)
}

// LaneHost is what a lane's worktree needs of the page's modules and previews.
type LaneHost interface {
	// ModulesStale says the page's node modules under ui need NPMCI.
	ModulesStale(ui string) bool
	// DropPreview ends the lane's preview and live page and removes their ports and files.
	DropPreview(ctx context.Context, lane string) error
	// EndPreview ends the lane's preview; its live page, port and files stay.
	EndPreview(ctx context.Context, lane string) error
}

// NoLaneHost finds no modules stale and drops no preview.
type NoLaneHost struct{}

func (NoLaneHost) ModulesStale(string) bool                  { return false }
func (NoLaneHost) DropPreview(context.Context, string) error { return nil }
func (NoLaneHost) EndPreview(context.Context, string) error  { return nil }

// NoPreviews serve and build no page.
type NoPreviews struct{}

func (NoPreviews) Serves() bool                                          { return false }
func (NoPreviews) Preview(context.Context, string, bool) (string, error) { return "", nil }
func (NoPreviews) RunningPage(string) string                             { return "" }
func (NoPreviews) StartLive(context.Context, string) (string, error)     { return "", nil }
func (NoPreviews) StopLive(context.Context, string) error                { return nil }
func (NoPreviews) LivePage(string) string                                { return "" }
func (NoPreviews) LiveAddress(string) (string, error)                    { return "", nil }
func (NoPreviews) LanePage(string) (string, error)                       { return "", nil }
func (NoPreviews) Ahead() bool                                           { return false }
func (NoPreviews) Build(context.Context, string) error                   { return nil }
func (NoPreviews) End(context.Context, string, bool)                     {}
func (NoPreviews) Dump(context.Context) DumpStart                        { return nil }
func (NoPreviews) SweepKey() string                                      { return "" }

func (NoPreviews) Sweep(context.Context, string, []PairLine) (Sweep, error) { return Sweep{}, nil }

// NoLands have no local repo, check nothing and count every landed issue as built.
type NoLands struct{}

func (NoLands) LocalRepo() bool                                     { return false }
func (NoLands) CommitLocal(context.Context, []string, string) error { return ErrNoLocalRepo }
func (NoLands) CheckLocal(string, []byte) error                     { return nil }
func (NoLands) Check(context.Context, int64, string) error          { return nil }
func (NoLands) Names(context.Context, string, string) error         { return nil }
func (NoLands) Landed(context.Context, int64)                       {}
func (NoLands) MainChanged(context.Context, int64, []string, bool)  {}
func (NoLands) ReloadPending() bool                                 { return false }
func (NoLands) Hot(context.Context) bool                            { return false }
func (NoLands) Built(context.Context, *tracker.Item) bool           { return true }

func (NoLands) AcceptsConfig(context.Context, int64, string) (file string, accepted bool, err error) {
	return "", false, nil
}

func (NoLands) GateReplay(context.Context, int64, string, []string) (tracker.GateReplay, error) {
	return tracker.GateReplay{Error: "this runner has no gate replay"}, nil
}

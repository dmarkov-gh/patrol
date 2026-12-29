// Package partflow is a task part's flow in its repo: the part's worktree and step texts, its devkube test step, the
// ship and post on its MR and the MR, CI and rollout events that settle its waits.
package partflow

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"sync"
	"time"

	"patrol/internal/bus"
	"patrol/internal/contract"
	"patrol/internal/devkube"
	"patrol/internal/flow"
	forgepkg "patrol/internal/forge"
	"patrol/internal/paths"
	"patrol/internal/proposal"
	"patrol/internal/tracker"
	"patrol/internal/workerset"
)

// Forge is what the part flow needs to ship a part and answer on its MR.
type Forge interface {
	// Squash makes the branch's commits one signed commit, continuing a rebase whose conflicts are staged.
	Squash(ctx context.Context, key, repo, branch, subject string) (string, error)
	Push(ctx context.Context, key, repo, branch, expect string) error
	// OnGitLab says the repo's origin is GitLab; a push elsewhere opens no MR and ends no CI step.
	OnGitLab(ctx context.Context, repo string) bool
	// RunsCI says the branch gets a CI pipeline; without one there is no result to wait for.
	RunsCI(ctx context.Context, repo, branch string) bool
	// Ready takes the MR out of draft with its reviewers, GitLab usernames; none assigns none.
	Ready(ctx context.Context, mr string, reviewers []string) error
	Describe(ctx context.Context, mr, text string) error
	// Retitle titles the branch's MR with the pushed head's subject.
	Retitle(ctx context.Context, key, repo, branch string) error
	// KeptTitle is the MR's title when patrol did not set it, so a push leaves it; else "".
	KeptTitle(ctx context.Context, repo, branch, mr string) (string, error)
	Reply(ctx context.Context, mr, discussion, body string) error
	Resolve(ctx context.Context, mr, discussion string) error
	CurrentUser(ctx context.Context) (string, error)
	Discussions(ctx context.Context, mr string) ([]forgepkg.Discussion, error)
	// RetryFailedJobs reruns the failed jobs of the MR's pipeline.
	RetryFailedJobs(ctx context.Context, mr string) error
}

// Worktrees is what the part flow needs of the task worktrees under REPOS.
type Worktrees interface {
	CreateWorktree(ctx context.Context, repo, branch string) (dir, base string, behind int, err error)
	SyncWorktree(ctx context.Context, repo, branch string) (base, head string, moved bool, err error)
	Worktree(repo, branch string) string
}

// Kube is the devkube cluster a part's test step runs on.
type Kube interface {
	// Context is the cluster's kube context.
	Context() (string, error)
	Namespace(ctx context.Context, kctx, ns string) (devkube.NamespaceState, error)
	// LeaseStale is the judge of a stale lease and the task stages it read.
	LeaseStale(ctx context.Context) (judge func(devkube.Lease) string, stages map[string]string, err error)
}

// Worker renders the worker settings of a part's steps.
type Worker interface {
	// Worker is the worker settings path of a part's step of role.
	Worker(role string) (string, error)
}

// Repos is what patrol knows of the repos under REPOS.
type Repos interface {
	// Deploys says whether the repo's service runs on prod; known is false before patrol has looked.
	Deploys(ctx context.Context, repo string) (deploys, known bool)
	// Targets are the repo's own targets, run as `patrol make T` in it beside Deps.MakeTargets.
	Targets(repo string) []string
	// Checks are the targets a part's checks step runs.
	Checks(repo string) ([]string, error)
	// Reviewers are the names the user picks the MR's reviewer from at Ship; none: the MR stays a draft.
	Reviewers() []string
	// NoReview says whether the repo's MRs go without reviewer and approval.
	NoReview(repo string) bool
}

// Deps are what the part flow reads of patrol besides its host.
type Deps struct {
	Forge     Forge // squashes, pushes and talks to the parts' MRs
	Worktrees Worktrees
	Kube      Kube
	Worker    Worker
	Repos     Repos
	// Leases are the devkube namespace leases a part's test step takes; nil: the step is skipped.
	Leases  *devkube.Leases
	Devkube *devkube.Config // nil: its defaults
	// MakeTargets run as `patrol make T`; MakeAfterReview run the branch's code on the host after the review.
	MakeTargets, MakeAfterReview []string
	MakeOutputs                  map[string][]string // paths a target's run copies back, by target
	MakeFixes                    []string            // targets whose edits to tracked files also come back
	EnvWait                      time.Duration       // how long a merged part waits for patrol to read where its service runs; zero: an hour
	// RemoveWatch is the argv that removes a UI host's watch container; nil: no container runtime.
	RemoveWatch func(h *devkube.Host) ([]string, error)
	// Lost reports that the part's MR merged without its latest changes; an error keeps the merge event; nil: no-op.
	Lost func(ctx context.Context, i *tracker.Item, text string) error
}

// Host is what the part flow calls back in the runner that drives it; the runner holds its lock around each call.
type Host interface {
	Store() *tracker.Store
	Paths() *paths.Paths
	// Locked runs fn under the runner's lock, for work a Fly runs outside it.
	Locked(fn func())
	// Aside runs work outside the runner's lock, then done under it; false while flights are held: nothing ran.
	Aside(ctx context.Context, name string, work func(context.Context) error, done func(context.Context, error)) bool
	// Texts are the team texts, English where no language is set.
	Texts() flow.Texts
	// Started is when the runner started.
	Started() time.Time
	// Fly runs work as step outside the tick; a hold that keeps the step from opening is no error.
	Fly(ctx context.Context, i *tracker.Item, step string, work func(context.Context, int64) tracker.End,
		after func(context.Context, *tracker.End)) error
	// Problem records a problem of the item once; true when it is a new one.
	Problem(ctx context.Context, id int64, text string) bool
	// Note posts a patrol comment on the item.
	Note(ctx context.Context, id int64, text string)
	Errorf(ctx context.Context, key string, err error, format string, args ...any)
	Sayf(format string, args ...any)
	Wake()
	// Tell sends text to the item's leader; TellStep names the step that sent it; TellLeader names no item.
	Tell(ctx context.Context, i *tracker.Item, text string)
	TellStep(ctx context.Context, i *tracker.Item, st *tracker.Step, text string)
	TellLeader(ctx context.Context, leader, text string, about bus.Topic)
	Close(ctx context.Context, i *tracker.Item, state tracker.State, reason string) error
	// DescribeFailure remembers the describe failure last reported of the part, "" for none; true when text is new.
	DescribeFailure(ctx context.Context, id int64, text string) bool
	// ReadyFailure is DescribeFailure for taking the part's MR out of draft.
	ReadyFailure(ctx context.Context, id int64, text string) bool
	// Unmerged are the worktree's unmerged files.
	Unmerged(ctx context.Context, wt string) []string
	// TreeDiff is the worktree's changed files against base and its diff, of the index alone when cached.
	TreeDiff(ctx context.Context, wt, base string, cached bool) (changed []string, diff string, err error)
	// AnchorsText is the review prompt's block on the lines the plan anchors.
	AnchorsText(ctx context.Context, i *tracker.Item, wt string) string
	ItemDir(id int64) string
	// TreeAndBase are the item's checkout tree, base and changed files as a step ends.
	TreeAndBase(ctx context.Context, i *tracker.Item) (tree, base string, changed []string)
	TakeOrAway(ctx context.Context, i *tracker.Item, fail func(context.Context, error))
	TakeFailedf(ctx context.Context, i *tracker.Item, err error, format string, args ...any)
	// Stoppable runs run under a ctx a stop of the checks cancels.
	Stoppable(ctx context.Context, run func(ctx context.Context) error) error
	// Down runs work outside the tick, then done under the runner's lock; cut says a stop of the checks cut it.
	Down(ctx context.Context, name string, work func(context.Context) error, done func(ctx context.Context, cut bool, err error))
	// ChecksStopped says a stop of the checks holds; CutDown keeps the lease of a cut down for the resume.
	ChecksStopped() bool
	CutDown(l *devkube.Lease)
	// Again takes the item's next move at once.
	Again(ctx context.Context, id int64)
	StopStep(ctx context.Context, st *tracker.Step, end *tracker.End) error
	// Proposals lists the proposals f matches; with no proposal store, none.
	Proposals(ctx context.Context, f proposal.Filter) ([]*proposal.Proposal, error)
}

// Flow drives the parts; its maps are under the runner's lock.
type Flow struct {
	h           Host
	forge       Forge
	worktrees   Worktrees
	kube        Kube
	worker      Worker
	repos       Repos
	leases      *devkube.Leases
	devCfg      *devkube.Config
	targets     []string // MakeTargets
	after       []string // MakeAfterReview
	outputs     map[string][]string
	fixes       []string
	envWait     time.Duration
	removeWatch func(h *devkube.Host) ([]string, error)
	lost        func(ctx context.Context, i *tracker.Item, text string) error

	DevDowns   map[int64]bool  // parts whose devkube is being taken down
	chatDowns  map[string]bool // tasks whose research chat's devkube is being taken down
	describing map[int64]bool  // parts whose MR text is being written
	readying   map[int64]bool  // parts whose MR is being taken out of draft
	claims     map[int64]*claimRead
	prompts    map[int64]*claimRead // by part, a taken lease's read until its step's prompt

	threadsMu sync.Mutex
	threads   map[int64]*threadsRead // by part

	// DevDown runs the down target in a worktree; ExecDown runs a down's argv. Tests swap them.
	DevDown  func(ctx context.Context, wt, repo string, flags []string, log io.Writer) error
	ExecDown func(ctx context.Context, argv []string, log io.Writer) error
}

// New is the part flow on h; a nil dependency takes its no-op.
func New(h Host, d *Deps) *Flow {
	f := &Flow{h: h, forge: d.Forge, worktrees: d.Worktrees, kube: d.Kube, worker: d.Worker, repos: d.Repos, leases: d.Leases,
		devCfg: d.Devkube, targets: d.MakeTargets, after: d.MakeAfterReview, envWait: d.EnvWait,
		outputs: d.MakeOutputs, fixes: d.MakeFixes,
		removeWatch: d.RemoveWatch, lost: d.Lost, DevDowns: map[int64]bool{}, chatDowns: map[string]bool{},
		describing: map[int64]bool{}, readying: map[int64]bool{}, claims: map[int64]*claimRead{}, prompts: map[int64]*claimRead{},
		threads:  map[int64]*threadsRead{},
		ExecDown: runArgv}
	f.DevDown = f.makeDown

	if f.forge == nil {
		f.forge = NoForge{}
	}

	if f.worktrees == nil {
		f.worktrees = NoWorktrees{}
	}

	if f.kube == nil {
		f.kube = NoKube{}
	}

	if f.worker == nil {
		f.worker = NoWorker{}
	}

	if f.repos == nil {
		f.repos = NoRepos{}
	}

	if f.devCfg == nil {
		f.devCfg = devkube.DefaultConfig()
	}

	if f.envWait == 0 {
		f.envWait = envWait
	}

	return f
}

// envWait bounds how long a merged part waits for patrol to read where its service runs.
const envWait = time.Hour

var (
	errNoForge     = errors.New("patrol has no forge to ship with")
	errNoWorktrees = errors.New("the runner has no task worktrees")
	errNoKube      = errors.New("patrol has no devkube cluster")
)

// NoForge ships nothing: every call refuses, and a branch counts as one with CI.
type NoForge struct{}

func (NoForge) Squash(context.Context, string, string, string, string) (string, error) {
	return "", errNoForge
}
func (NoForge) Push(context.Context, string, string, string, string) error { return errNoForge }
func (NoForge) OnGitLab(context.Context, string) bool                      { return false }
func (NoForge) RunsCI(context.Context, string, string) bool                { return true }
func (NoForge) Ready(context.Context, string, []string) error              { return errNoForge }
func (NoForge) Describe(context.Context, string, string) error             { return nil }
func (NoForge) Retitle(context.Context, string, string, string) error      { return errNoForge }
func (NoForge) KeptTitle(context.Context, string, string, string) (string, error) {
	return "", nil
}
func (NoForge) Reply(context.Context, string, string, string) error { return errNoForge }
func (NoForge) Resolve(context.Context, string, string) error       { return errNoForge }
func (NoForge) CurrentUser(context.Context) (string, error)         { return "", errNoForge }
func (NoForge) Discussions(context.Context, string) ([]forgepkg.Discussion, error) {
	return nil, errNoForge
}
func (NoForge) RetryFailedJobs(context.Context, string) error { return errNoForge }

// NoWorktrees has no worktree: a part's checkout cannot be made or synced.
type NoWorktrees struct{}

func (NoWorktrees) CreateWorktree(context.Context, string, string) (dir, base string, behind int, err error) {
	return "", "", 0, errNoWorktrees
}

func (NoWorktrees) SyncWorktree(context.Context, string, string) (base, head string, moved bool, err error) {
	return "", "", false, errNoWorktrees
}

func (NoWorktrees) Worktree(string, string) string { return "" }

// NoKube has no cluster, so a test step is skipped.
type NoKube struct{}

func (NoKube) Context() (string, error) { return "", errNoKube }
func (NoKube) Namespace(context.Context, string, string) (devkube.NamespaceState, error) {
	return devkube.NamespaceState{}, nil
}
func (NoKube) LeaseStale(context.Context) (judge func(devkube.Lease) string, stages map[string]string, err error) {
	return nil, nil, nil
}

// NoWorker renders no worker settings.
type NoWorker struct{}

func (NoWorker) Worker(role string) (string, error) {
	return "", fmt.Errorf("%w: no worker settings for %s", workerset.ErrRender, role)
}

// NoRepos knows nothing of the repos: none deploys to prod, none lists targets, checks or reviewers.
type NoRepos struct{}

func (NoRepos) Deploys(context.Context, string) (deploys, known bool) { return false, true }
func (NoRepos) Targets(string) []string                               { return nil }
func (NoRepos) Checks(string) ([]string, error)                       { return nil, nil }
func (NoRepos) Reviewers() []string                                   { return nil }
func (NoRepos) NoReview(string) bool                                  { return false }

// Held shapes the part as a move needs.
func (f *Flow) Held(ctx context.Context, i *tracker.Item) (bool, error) { return f.Shape(ctx, i) }

// Settle settles the devkube downs, the early events and the merges a restart lost.
func (f *Flow) Settle(ctx context.Context) {
	f.SettleDevkube(ctx)
	f.DrainEarly(ctx)
	f.SettleLostMerges(ctx)
}

// Release frees the devkube leases of settled parts.
func (f *Flow) Release(ctx context.Context) { f.ReleaseDevkube(ctx) }

// Question is the ask text and findings of a ship or threads ask; false for another ask.
func (f *Flow) Question(ctx context.Context, in *flow.Input, d *flow.Decision) (string, []contract.Finding, bool) {
	var testLine string
	if flow.TestDue(in) {
		testLine = "\n\n" + flow.Template("The test step runs after your answer; the push follows once it passes.")
	}

	switch d.Ask.Kind {
	case flow.AskShip:
		return ShipQuestion(in, d) + f.keptTitleLine(ctx, in) + testLine, d.Notes, true
	case flow.AskThreads:
		return f.ThreadsQuestion(ctx, in, d) + testLine, nil, true
	}

	return "", nil, false
}

// Base is the worktree's merge base with origin's default branch.
func (*Flow) Base(ctx context.Context, wt string) (string, error) { return OriginBase(ctx, wt) }

// ReadInput adds the part's proposals, threads, whether it has a spec and, with an MR draft and no reviewer, the
// reviewer pick.
func (f *Flow) ReadInput(ctx context.Context, in *flow.Input) error {
	err := f.ReadProposals(ctx, in)
	if err != nil {
		return err
	}

	if in.Threads, in.ThreadsAt, err = f.ThreadsDoc(ctx, in.Item.ID); err != nil {
		return err
	}

	if tr, p := flow.ThreadRound(in.Steps), flow.LastEnded(in.Steps, tracker.StepPost); tr != nil && p != nil &&
		p.ID > tr.ID && in.Steps[len(in.Steps)-1].ID == p.ID && in.Threads != nil && in.Threads.Questions() &&
		in.Item.MR != "" {
		settled, read, rerr := f.resolvedThreads(ctx, &in.Item, p.ID)
		if rerr != nil {
			return rerr
		}

		in.ThreadsUnread = !read

		for _, t := range in.Threads.Threads {
			if settled[t.ID] {
				in.ResolvedThreads = append(in.ResolvedThreads, t.ID)
			}
		}
	}

	_, spec, err := f.db().Spec(ctx, in.Item.ID)
	in.Bare = !spec

	if err != nil {
		return err
	}

	if in.Item.Extra.Reviewer == "" && MRDraft(in.Steps) != nil {
		in.Pick = f.ReviewerPick()
	}

	return nil
}

// ReadProposals reads how many of the part's worktree proposals are open and when one was last rejected and applied.
func (f *Flow) ReadProposals(ctx context.Context, in *flow.Input) error {
	i := &in.Item
	if i.Kind != tracker.KindPart || i.Task == "" {
		return nil
	}

	states := []proposal.State{proposal.Open, proposal.Applied, proposal.Rejected}

	list, err := f.h.Proposals(ctx, proposal.Filter{Task: i.Task, States: states})
	if err != nil {
		return err
	}

	in.Proposals, in.RejectedAt = CountProposals(list, i)

	for _, p := range list {
		if p.State == proposal.Applied && p.Target == proposal.Repo && p.Repo == i.Repo && p.Branch == i.Branch {
			in.AppliedAt = max(in.AppliedAt, p.DecidedAt)
		}
	}

	// an apply during a stopped rebase only stages the file, so the coder still has to continue it
	if in.AppliedAt != 0 && RebaseStopped(ctx, f.Dir(i)) {
		in.AppliedAt = 0
	}

	return nil
}

// CountProposals counts the open proposals on the part's worktree and gives when one was last rejected.
func CountProposals(list []*proposal.Proposal, i *tracker.Item) (open int, rejectedAt int64) {
	for _, p := range list {
		switch {
		case p.Target != proposal.Repo || p.Repo != i.Repo || p.Branch != i.Branch:
		case p.State == proposal.Open:
			open++
		case p.State == proposal.Rejected:
			rejectedAt = max(rejectedAt, p.DecidedAt)
		}
	}

	return open, rejectedAt
}

// Awaits says step waits on an MR or rollout event.
func (*Flow) Awaits(step string) bool { return flow.Awaited(step) }

// SyncSettled says a sync's err leaves nothing to report.
func (*Flow) SyncSettled(err error) bool { return SyncSettled(err) }

// RebaseStopped says a rebase stopped in wt.
func (*Flow) RebaseStopped(ctx context.Context, wt string) bool { return RebaseStopped(ctx, wt) }

// RunsDocker says the part's make step has a target to run or its test step has every devkube target.
func (f *Flow) RunsDocker(i *tracker.Item, step string) bool {
	wt := f.Dir(i)

	switch step {
	case tracker.StepMake:
		return len(flow.MakefileTargets(wt, f.after)) > 0
	case tracker.StepTest:
		want := f.devCfg.Makefile.Targets()

		return len(flow.MakefileTargets(wt, want)) == len(want)
	}

	return false
}

func (f *Flow) db() *tracker.Store { return f.h.Store() }

// keptTitleLine names the MR title a ship leaves as it is, "" when patrol set it or it is unknown.
func (f *Flow) keptTitleLine(ctx context.Context, in *flow.Input) string {
	i := &in.Item
	if i.MR == "" {
		return ""
	}

	title, err := f.forge.KeptTitle(ctx, i.Repo, i.Branch, i.MR)
	if err != nil {
		f.h.Problem(ctx, i.ID, "MR title: "+err.Error())

		return ""
	}

	if title == "" || title == shipSubject(in) {
		return ""
	}

	const note = "Patrol did not set the MR title, so it stays unless you edit the MR title field. Current title:"

	return "\n\n" + flow.Template(note) + " " + title
}

// patrolBin is the patrol binary the step prompts name.
func (f *Flow) patrolBin() string { return filepath.Join(f.h.Paths().Root, "bin", "patrol") }

// threadsFresh is how long a read of a part's MR threads stands.
const threadsFresh = time.Minute

// threadsRead is the last read of the MR threads of a part; its fields are under threadsMu.
type threadsRead struct {
	step    int64     // what it is for: a post, a thread round or an ended draft
	at      time.Time // of the last answer; zero: none
	settled map[string]bool
	err     error
	flying  bool
}

// resolvedThreads are the discussions settled on the MR as last read aside of the tick; read is false before the first
// answer for step.
func (f *Flow) resolvedThreads(ctx context.Context, i *tracker.Item, step int64) (ids map[string]bool, read bool, err error) {
	f.threadsMu.Lock()
	defer f.threadsMu.Unlock()

	e := f.threadsEntry(i.ID)
	if e.step != step {
		*e = threadsRead{step: step, flying: e.flying}
	}

	if !e.flying && time.Since(e.at) >= threadsFresh {
		id, mr := i.ID, i.MR

		var settled map[string]bool

		e.flying = f.h.Aside(ctx, fmt.Sprintf("threads #%d", id), func(wctx context.Context) (werr error) {
			settled, werr = f.settledThreads(wctx, mr)

			return werr
		}, func(_ context.Context, werr error) {
			f.threadsDone(id, step, settled, werr)
		})
	}

	return e.settled, !e.at.IsZero(), e.err
}

// threadsEntry is the part's entry, under threadsMu.
func (f *Flow) threadsEntry(id int64) *threadsRead {
	e := f.threads[id]
	if e == nil {
		e = &threadsRead{}
		f.threads[id] = e
	}

	return e
}

// takeThreads consumes the answer stored for step; ok is false without one.
func (f *Flow) takeThreads(id, step int64) (settled map[string]bool, ok bool, err error) {
	f.threadsMu.Lock()
	defer f.threadsMu.Unlock()

	e := f.threads[id]
	if e == nil || e.step != step || e.at.IsZero() {
		return nil, false, nil
	}

	settled, err = e.settled, e.err
	*e = threadsRead{flying: e.flying}

	return settled, true, err
}

// threadsDone stores a read's answer and wakes the runner on a new or changed one; an answer for an older step is dropped.
func (f *Flow) threadsDone(id, step int64, settled map[string]bool, err error) {
	f.threadsMu.Lock()
	defer f.threadsMu.Unlock()

	e := f.threads[id]
	e.flying = false

	if e.step != step {
		f.h.Wake()

		return
	}

	changed := err == nil && (e.at.IsZero() || e.err != nil || !maps.Equal(e.settled, settled))
	e.at, e.settled, e.err = time.Now(), settled, err

	if changed {
		f.h.Wake()
	}
}

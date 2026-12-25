package release

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"patrol/internal/card"
	"patrol/internal/cmux"
	"patrol/internal/forge"
	"patrol/internal/kube"
	"patrol/internal/mrwatch"
	"patrol/internal/paths"
	"patrol/internal/rollouts"
	"patrol/internal/session"
	"patrol/internal/taskitem"
	"patrol/internal/tasks"
	"patrol/internal/tasktracker"
)

// Host is what releases and rollouts take from patrol's loop.
type Host interface {
	Sayf(format string, args ...any)
	Failf(ctx context.Context, key, format string, args ...any)
	// Note records the user's act in the deploy feed; Journal what patrol did.
	Note(ctx context.Context, key, text string)
	Journal(ctx context.Context, key, text string)
	Mark(ctx context.Context, name string) (string, error)
	SetMark(ctx context.Context, name, value string) error
	MarkTime(ctx context.Context, name string) (time.Time, bool, error)
	Planner(ctx context.Context, key string) string
	// Go runs fn in the background, a panic recovered.
	Go(ctx context.Context, name string, fn func())
	// PollMRs runs the mrs job now.
	PollMRs()
	PollRollouts()
	Workspace() string
	// RolloutEvent ends the rollout step of the part on MR url; false when no part has it.
	RolloutEvent(ctx context.Context, url string, passed bool, detail string) bool
	// RolloutSkipped ends the rollout step of the part on MR url as skipped by the user; false when no part has it.
	RolloutSkipped(ctx context.Context, url, detail string) bool
	// OpenRollouts lists the parts whose rollout step is open.
	OpenRollouts(ctx context.Context) ([]RolloutWait, error)
	// RebaseFailed hands GitLab's refused rebase of the MR at url to the part holding it; false when no part has it,
	// an error when the part did not take it.
	RebaseFailed(ctx context.Context, url, failed string) (bool, error)
}

// RolloutWait is a part waiting in its rollout step: its task, MR, repo and merge commit.
type RolloutWait struct {
	Task, URL, Repo, SHA string
}

// Releaser follows merged MRs to prod and the deploys patrol checks.
type Releaser struct {
	cfg      *Config
	host     Host
	kube     *kube.Config
	paths    *paths.Paths
	cards    *card.Cards
	tasks    *tasks.Tasks
	sessions *session.Sessions
	gitlab   forge.Forge
	watcher  *mrwatch.Watcher
	rollouts *rollouts.Repository
	// noReview says whether a repo's MRs need no approval to merge; nil: none does.
	noReview func(repo string) bool
	// create opens a workspace; tests replace cmux's.
	create func(ctx context.Context, w *cmux.NewWorkspace) (string, error)

	flowsMu sync.Mutex
	flows   map[int]flow
	// nexts caches each tagging project's next patch and minor tags for nextTagsTTL.
	nexts map[int]nextTag
	// stages tells which open MR pipelines hold a stage deploy job.
	stages map[int64]bool
	// tagIn caches whether a release tag contains a commit, by repo, commit and tag.
	tagIn map[[3]string]bool
	// held maps a due check to the running count that held it back; heldMu guards it.
	heldMu sync.Mutex
	held   map[string]int
	// rebasePoll and rebasePolls bound how long a rebase or a mergeability check waits for GitLab; tests shorten them.
	rebasePoll  time.Duration
	rebasePolls int
}

func New(cfg *Config, h Host, k *kube.Config, p *paths.Paths, c *card.Cards, t *tasks.Tasks, s *session.Sessions,
	gl forge.Forge, w *mrwatch.Watcher, ro *rollouts.Repository,
) *Releaser {
	return &Releaser{
		cfg: cfg, host: h, kube: k, paths: p, cards: c, tasks: t, sessions: s, gitlab: gl, watcher: w, rollouts: ro,
		flows: map[int]flow{}, stages: map[int64]bool{}, rebasePoll: rebaseEvery, rebasePolls: rebaseTries,
	}
}

// SetNoReview sets the check of a repo whose MRs merge without approval.
func (p *Releaser) SetNoReview(fn func(repo string) bool) { p.noReview = fn }

const (
	deployDone    = "done"
	deployStarted = "started"
	deployFailed  = "failed"
	classPassed   = "passed"
	mrMerged      = "merged"
	mrOpened      = "opened"
	ProdManual    = "manual"

	sender   = "patrol"
	shortSHA = 10
)

// Release is where a task's merged MR stands on its way to prod; the sidebar lists it under the task until prod runs it.
//
//nolint:tagliatelle // cmux sidebar wire format
type Release struct {
	URL   string `json:"url"`
	Name  string `json:"name"`
	Title string `json:"title"`
	Key   string `json:"key"`
	// Tag is the oldest release tag holding the merge, the one cut for it; Next is the tag a tap creates while there is none.
	Tag  string `json:"tag"`
	Next string `json:"next"`
	// Newer is the newest tag past Tag; Others are the issue keys its extra commits carry.
	Newer  string   `json:"newer,omitempty"`
	Others []string `json:"others,omitempty"`
	// Pipeline is the status of Tag's pipeline, or of the merge commit's main pipeline while there is no tag;
	// Stage and Prod are the statuses of Tag's deploy jobs.
	Pipeline    string `json:"pipeline"`
	PipelineURL string `json:"pipelineUrl"`
	Stage       string `json:"stage"`
	Prod        string `json:"prod"`

	// main is the merge commit's pipeline in a repo without version tags.
	main      *forge.Pipeline
	projectID int
	// stageJobs and prodJobs are the deploy jobs whose statuses Stage and Prod hold.
	stageJobs, prodJobs []forge.Job
}

const (
	// releaseTags is how many of the newest tags holding a merge are checked for a prod deploy.
	releaseTags = 3
	mergeWait   = 20 * time.Second
	mergePoll   = 2 * time.Second
	// versionParts is major, minor and patch.
	versionParts = 3
	flowTTL      = time.Hour
	pipelineWait = 30 * time.Minute
)

// flow is what a project's release takes: no pipelines at all (CI), no tags (Tags), tags without pipelines (TagCI).
type flow struct {
	CI, Tags, TagCI bool
	at              time.Time
}

var errRelease = errors.New("release")

// ErrRebaseTaken marks a refused rebase that the part holding the MR took.
var ErrRebaseTaken = errors.New("the part went back to code")

// ErrRebaseRefused marks a rebase GitLab could not do.
var ErrRebaseRefused = errors.New("GitLab could not rebase")

// ErrRebaseForeman marks a refused rebase patrol started nothing for.
var ErrRebaseForeman = errors.New("the foreman decides")

// CheckReleases lists every merged MR of a card that prod (per running) does not run yet; a released one is never rechecked.
func (p *Releaser) CheckReleases(
	ctx context.Context, running map[string]map[string][]Runs,
) (rels []Release, holds map[string][]string, noted bool, err error) {
	cards, err := p.cards.Load(ctx)
	if err != nil {
		return nil, nil, false, err
	}

	sc := releaseScan{out: []Release{}}

	for i := range cards {
		c := &cards[i]

		for _, r := range c.Done {
			err = p.scanRelease(ctx, &sc, c.Key, &r, running)
			if err != nil {
				return nil, nil, false, err
			}
		}
	}

	holds, herr := p.releaseHolds(ctx)

	return sc.out, holds, sc.noted > 0, errors.Join(append(sc.errs, herr)...)
}

// MRFlows fills which release buttons each open MR gets.
func (p *Releaser) MRFlows(ctx context.Context, mrs []mrwatch.MROut) error {
	var (
		g       errgroup.Group
		errs    = make([]error, len(mrs), len(mrs)+1)
		stage   = make([]bool, len(mrs))
		has     = make([]bool, len(mrs))
		deploys = make([][]forge.Job, len(mrs))
		stages  = map[int64]bool{}
	)

	g.SetLimit(p.gitlab.Parallel())

	for i := range mrs {
		g.Go(func() error {
			m := &mrs[i]

			f, err := p.flow(ctx, m.ProjectID, p.cfg.Release.For(m.URL))
			if err == nil {
				m.Tags = f.Tags

				if m.PipelineID != 0 {
					deploys[i], stage[i], has[i], err = p.stageJobs(ctx, m)
				}
			}

			if err != nil {
				errs[i] = fmt.Errorf("%s: %w", m.URL, err)

				return nil
			}

			m.Stage, m.StageWait = stageOffer(m, stage[i])

			return nil
		})
	}

	_ = g.Wait()

	errs = append(errs, p.nextTags(ctx, mrs))

	for i := range mrs {
		if has[i] {
			stages[mrs[i].PipelineID] = stage[i]
		}

		if mrs[i].Key != "" {
			errs[i] = errors.Join(errs[i], p.stageDeploys(ctx, &mrs[i], deploys[i]))
		}
	}

	p.stages = stages

	return errors.Join(errs...)
}

// nextTag is a project's next patch and minor tags read at a time.
type nextTag struct {
	tags [2]string
	at   time.Time
}

// nextTagsTTL is how long a project's next tags stay read: a board refresh reuses them.
const nextTagsTTL = 20 * time.Second

// MergeAndTag merges the MR at the head the sidebar showed and creates tag on the commit it put on the target
// branch. Before the merge it refuses a tag that is not a release version higher than the project's highest; with no
// tag it only merges a project without version tags.
func (p *Releaser) MergeAndTag(ctx context.Context, url, sha, tag string) error {
	err := p.mergeable(ctx, url, sha)
	if err != nil {
		return err
	}

	open, err := p.gitlab.MR(ctx, url)
	if err != nil {
		return err
	}

	err = p.checkTag(ctx, open.ProjectID, p.cfg.Release.For(url), tag)
	if err != nil {
		return err
	}

	mr, err := p.gitlab.Merge(ctx, url, sha)
	if err != nil || tag == "" {
		return err
	}

	if mr, err = p.waitMergeCommit(ctx, url, mr); err != nil {
		return err
	}

	return p.tag(ctx, url, mr, tag)
}

// Rebase has GitLab rebase an open MR that is behind its target and waits; a rebase GitLab rejects tells the task's planner.
func (p *Releaser) Rebase(ctx context.Context, url string) error {
	mr, err := p.gitlab.MR(ctx, url)
	if err != nil {
		return err
	}

	if why := mr.RebaseWhy(); why != "" {
		return fmt.Errorf("%w: not rebasing %s: %s", errRelease, url, why)
	}

	err = p.gitlab.Rebase(ctx, url)
	if err != nil {
		return err
	}

	failed, err := p.gitlab.RebaseWait(ctx, url, mr.SHA, mr.MergeError, p.rebasePoll, p.rebasePolls)
	if err != nil {
		return err
	}

	if failed == "" {
		after, merr := p.gitlab.MR(ctx, url)
		if merr != nil {
			return merr
		}

		p.watcher.Own(url, after.SHA)

		return nil
	}

	return p.rebaseFailed(ctx, url, failed)
}

// TagMerged tags a merged MR that no release holds yet with the shown tag, else the next patch or minor.
func (p *Releaser) TagMerged(ctx context.Context, url, tag string, minor bool) error {
	mr, err := p.gitlab.MR(ctx, url)
	if err != nil {
		return err
	}

	t := p.cfg.Release.For(url)

	if sha := mergeSHA(mr); sha != "" {
		tags, terr := p.gitlab.TagsContaining(ctx, mr.ProjectID, sha)
		if terr != nil {
			return terr
		}

		if tags = t.Versions(tags); len(tags) > 0 {
			return fmt.Errorf("%w: already in %s", errRelease, tags[len(tags)-1])
		}
	}

	if tag == "" {
		tag, err = p.nextTag(ctx, mr.ProjectID, t, minor)
		if err != nil {
			return err
		}

		if tag == "" {
			return fmt.Errorf("%w: no %sX.Y.Z tag to bump", errRelease, t.TagPrefix)
		}
	}

	return p.tag(ctx, url, mr, tag)
}

// DeployStage plays the MR pipeline's stage deploy, or reruns it once it ran; the MRs run tells the task.
func (p *Releaser) DeployStage(ctx context.Context, url string) error {
	if p.cfg.DeployJobs.Stage == "" {
		return fmt.Errorf("%w: rollouts.release.deploy_jobs.stage is empty", errRelease)
	}

	mr, err := p.gitlab.MR(ctx, url)
	if err != nil {
		return err
	}

	if mr.DivergedCommitsCount > 0 {
		return fmt.Errorf("%w: %s is %d commits behind %s, rebase first", errRelease, mr.SourceBranch, mr.DivergedCommitsCount, mr.TargetBranch)
	}

	if mr.HeadPipeline == nil {
		return fmt.Errorf("%w: no pipeline", errRelease)
	}

	if mr.HeadPipeline.SHA != mr.SHA {
		return fmt.Errorf("%w: pipeline is not on the head yet", errRelease)
	}

	jobs, err := p.gitlab.Jobs(ctx, mr.ProjectID, mr.HeadPipeline.ID)
	if err != nil {
		return err
	}

	for _, j := range jobs {
		if !deploys(j.Name, p.cfg.DeployJobs.Stage) {
			continue
		}

		return p.runStageJob(ctx, mr, &j)
	}

	return fmt.Errorf("%w: no %s job", errRelease, p.cfg.DeployJobs.Stage)
}

// DeployProd plays the prod deploy of tag, which must hold the MR's merge.
func (p *Releaser) DeployProd(ctx context.Context, url, tag string) error {
	if p.cfg.DeployJobs.Prod == "" {
		return fmt.Errorf("%w: rollouts.release.deploy_jobs.prod is empty", errRelease)
	}

	mr, err := p.gitlab.MR(ctx, url)
	if err != nil {
		return err
	}

	sha := mergeSHA(mr)
	if sha == "" {
		return fmt.Errorf("%w: %s is %s", errRelease, url, mr.State)
	}

	tags, err := p.gitlab.TagsContaining(ctx, mr.ProjectID, sha)
	if err != nil {
		return err
	}

	if !slices.Contains(tags, tag) {
		return fmt.Errorf("%w: %s does not hold the merge", errRelease, tag)
	}

	_, jobs, err := p.tagJobs(ctx, mr.ProjectID, tag)
	if err != nil {
		return err
	}

	played := 0

	for _, j := range jobs[p.cfg.DeployJobs.Prod] {
		if j.Status != forge.StatusManual {
			continue
		}

		err = p.gitlab.PlayJob(ctx, mr.ProjectID, j.ID)
		if err != nil {
			return err
		}

		played++
	}

	if played == 0 {
		return fmt.Errorf("%w: no manual %s job in %s: %s", errRelease, p.cfg.DeployJobs.Prod, tag, status(jobs[p.cfg.DeployJobs.Prod]))
	}

	return nil
}

// JournalMR notes the user's act on the MR in the journal of the task it belongs to, else patrol-wide.
func (p *Releaser) JournalMR(ctx context.Context, url, text string) {
	key, _, _ := p.cardOf(ctx, url)
	p.host.Note(ctx, key, text)
}

// DropProdRollout drops, by patrol, the prod rollout item of the MR's card row; no open item is not an error.
func (p *Releaser) DropProdRollout(ctx context.Context, url, why string) error {
	cards, err := p.cards.Load(ctx)
	if err != nil {
		return err
	}

	for i := range cards {
		c, row, ok := cardRow(cards, cards[i].Key, url)
		if !ok {
			continue
		}

		item, ok := rolloutItem(c, &row, p.kube.Envs.Prod)
		if !ok {
			return nil
		}

		err = p.tasks.CloseItem(ctx, c.Key, item.ID, taskitem.StateDropped, taskitem.ByPatrol, why)
		if errors.Is(err, taskitem.ErrNotOpen) {
			return nil
		}

		return err
	}

	return nil
}

// cardOf is the key of the task card and the repo of the row holding the MR url; "" for an unknown MR.
func (p *Releaser) cardOf(ctx context.Context, url string) (key, repo string, err error) {
	cards, err := p.cards.Load(ctx)
	if err != nil {
		return "", "", err
	}

	for i := range cards {
		j := slices.IndexFunc(slices.Concat(cards[i].Worktrees, cards[i].Done), func(r card.Row) bool { return r.URL == url })
		if j >= 0 {
			return cards[i].Key, slices.Concat(cards[i].Worktrees, cards[i].Done)[j].Repo, nil
		}
	}

	return "", "", nil
}

// waitMergeCommit rereads the MR until it has its merge commit, as GitLab may answer before it exists.
func (p *Releaser) waitMergeCommit(ctx context.Context, url string, mr *forge.MergeRequest) (*forge.MergeRequest, error) {
	for deadline := time.Now().Add(cmp.Or(p.cfg.MergeWait, mergeWait)); mergeSHA(mr) == "" && time.Now().Before(deadline); {
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("wait for merge commit: %w", ctx.Err())
		case <-time.After(mergePoll):
		}

		var err error
		if mr, err = p.gitlab.MR(ctx, url); err != nil {
			return nil, err
		}
	}

	return mr, nil
}

// nextTags sets the next patch and minor tags of every MR whose project has version tags, reading each project's tags
// once.
func (p *Releaser) nextTags(ctx context.Context, mrs []mrwatch.MROut) error {
	var (
		g    errgroup.Group
		mu   sync.Mutex
		next = map[int][2]string{}
	)

	g.SetLimit(p.gitlab.Parallel())

	for i := range mrs {
		id := mrs[i].ProjectID
		if !mrs[i].Tags {
			continue
		}

		mu.Lock()
		_, seen := next[id]
		next[id] = [2]string{}
		mu.Unlock()

		if seen {
			continue
		}

		if tags, ok := p.cachedNext(id); ok {
			mu.Lock()
			next[id] = tags
			mu.Unlock()

			continue
		}

		g.Go(func() error {
			t := p.cfg.Release.For(mrs[i].URL)

			top, err := p.highestTag(ctx, id, t)
			if err != nil || top == "" {
				return err
			}

			tags := [2]string{t.Next(top, false), t.Next(top, true)}

			p.flowsMu.Lock()
			if p.nexts == nil {
				p.nexts = map[int]nextTag{}
			}

			p.nexts[id] = nextTag{tags, time.Now()}
			p.flowsMu.Unlock()

			mu.Lock()
			next[id] = tags
			mu.Unlock()

			return nil
		})
	}

	err := g.Wait()

	for i := range mrs {
		mrs[i].NextTag, mrs[i].NextMinor = next[mrs[i].ProjectID][0], next[mrs[i].ProjectID][1]
	}

	if err != nil {
		return fmt.Errorf("next tags: %w", err)
	}

	return nil
}

// watched tells that env has clusters to read; without them patrol records no deploy of it.
func (p *Releaser) watched(env string) bool { return len(p.kube.Watched(env)) > 0 }

// Holdable says whether holds can keep the task: due at a releasable stage or as a finished epic; closed in Jira, where
// only an open Next item keeps it.
func Holdable(t *tasks.Task, st *tasktracker.Statuses) (due, closed bool) {
	carded := !t.Epic && t.Card && !card.IsNoTask(t.Key)
	due = t.EpicFinished(st) || carded && t.Stage != nil && slices.Contains(Releasable(), *t.Stage)
	closed = (carded || t.Led) && t.Status != nil && st.IsDone(*t.Status)

	return due, closed
}

// itemOpen says the task has an open Next item.
func (p *Releaser) itemOpen(ctx context.Context, key string) (bool, error) {
	items, err := p.tasks.Items(ctx, key)

	return slices.ContainsFunc(items, func(it taskitem.Item) bool { return it.State == taskitem.StateOpen }), err
}

// releaseHolds lists why each task in a releasable stage, each finished epic and each task or led epic closed in Jira
// with an open Next item cannot be released; one nothing blocks has no entry.
func (p *Releaser) releaseHolds(ctx context.Context) (map[string][]string, error) {
	list, err := p.tasks.List(ctx)
	if err != nil {
		return nil, err
	}

	holds := map[string][]string{}

	var errs []error

	st := p.cards.Tracker().Statuses

	for i := range list {
		t := &list[i]

		held, closed := Holdable(t, &st)
		if !held && closed {
			held, err = p.itemOpen(ctx, t.Key)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", t.Key, err))

				continue
			}
		}

		if !held {
			continue
		}

		why, err := p.tasks.ReleaseBlockers(ctx, t.Key)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", t.Key, err))

			continue
		}

		if len(why) > 0 {
			holds[t.Key] = why
		}
	}

	return holds, errors.Join(errs...)
}

// releaseScan collects the releases to show, the notes left and the MRs that failed.
type releaseScan struct {
	out   []Release
	errs  []error
	noted int
}

// scanRelease checks one merged MR of a card; an error is one that stops the whole run.
func (p *Releaser) scanRelease(ctx context.Context, sc *releaseScan, key string, r *card.Row, running map[string]map[string][]Runs) error {
	if !p.trackable(r) {
		return nil
	}

	mark := "released:" + r.URL
	if _, seen, _ := p.host.MarkTime(ctx, mark); seen {
		return nil
	}

	rel, done, err := p.release(ctx, key, r, running)
	if err != nil {
		sc.errs = append(sc.errs, fmt.Errorf("%s: %w", r.URL, err))

		return nil
	}

	n, err := p.deployNotes(ctx, rel)
	if err != nil {
		return err
	}

	sc.noted += n

	if !done {
		sc.out = append(sc.out, *rel)

		return nil
	}

	n, err = p.mainNote(ctx, rel)
	if err != nil {
		return err
	}

	sc.noted += n

	return p.host.SetMark(ctx, mark, rel.Tag)
}

// trackable is a merged MR with a merge commit on this GitLab.
func (p *Releaser) trackable(r *card.Row) bool {
	return r.State == card.Merged && r.MergeSHA != "" && strings.HasPrefix(r.URL, "https://"+p.gitlab.Host()+"/")
}

// release is done once prod runs a tag holding the merge, or when there is nothing to deploy: no version tags and no
// pipeline of the merge commit left to wait on, or a tag pipeline without a prod job.
func (p *Releaser) release(ctx context.Context, key string, r *card.Row, running map[string]map[string][]Runs) (*Release, bool, error) {
	mr, err := p.gitlab.MR(ctx, r.URL)
	if err != nil {
		return nil, false, err
	}

	rel := &Release{URL: r.URL, Name: (&mrwatch.MR{URL: r.URL}).Name(), Title: mr.Title, Key: key}

	tags, err := p.gitlab.TagsContaining(ctx, mr.ProjectID, r.MergeSHA)
	if err != nil {
		return nil, false, err
	}

	t := p.cfg.Release.For(r.URL)

	tags = t.Versions(tags)
	if len(tags) == 0 {
		return p.untagged(ctx, rel, mr, r.MergeSHA)
	}

	if tag, ok := p.prodRuns(rel.Name, tags, running); ok {
		rel.Tag = tag

		return rel, true, nil
	}

	rel.Tag = tags[len(tags)-1]
	if len(tags) > 1 {
		rel.Newer = tags[0]

		titles, cerr := p.gitlab.CommitTitles(ctx, mr.ProjectID, rel.Tag, rel.Newer)
		if cerr != nil {
			return nil, false, cerr
		}

		rel.Others = p.cfg.Release.keys(titles, key)
	}

	f, err := p.flow(ctx, mr.ProjectID, t)
	if err != nil || !f.CI {
		return rel, err == nil, err
	}

	// A newer tag on prod ends the release too; the own tag sorts last.
	check := tags[:min(len(tags), releaseTags)]
	if !slices.Contains(check, rel.Tag) {
		check = append(slices.Clone(check), rel.Tag)
	}

	return p.tagRelease(ctx, rel, mr.ProjectID, check, f.TagCI)
}

// prodRuns is the tag among tags that prod runs settled, read from running.
func (p *Releaser) prodRuns(name string, tags []string, running map[string]map[string][]Runs) (string, bool) {
	if len(running) == 0 {
		return "", false
	}

	for _, r := range running[ServiceOf(name)][p.kube.Envs.Prod] {
		if tag := cmp.Or(r.Tag, r.Version); !r.Rolling && slices.Contains(tags, tag) {
			return tag, true
		}
	}

	return "", false
}

// untagged is the release of a project without version tags: done once the merge commit's pipeline settles, or when
// there is none to wait on.
func (p *Releaser) untagged(ctx context.Context, rel *Release, mr *forge.MergeRequest, sha string) (*Release, bool, error) {
	var err error

	t := p.cfg.Release.For(rel.URL)

	rel.Next, err = p.nextTag(ctx, mr.ProjectID, t, false)
	if err != nil || rel.Next != "" {
		return rel, false, err
	}

	pipelines, err := p.gitlab.PipelinesForSHA(ctx, mr.ProjectID, sha, mr.TargetBranch)
	if err != nil {
		return rel, false, err
	}

	if len(pipelines) == 0 {
		f, ferr := p.flow(ctx, mr.ProjectID, t)
		if ferr != nil {
			return rel, false, ferr
		}

		if !f.CI || time.Since(mr.MergedAt) > cmp.Or(p.cfg.PipelineWait, pipelineWait) {
			return rel, true, nil
		}

		rel.Pipeline = "main pipeline pending"

		return rel, false, nil
	}

	rel.main, rel.projectID = &pipelines[0], mr.ProjectID
	rel.Pipeline, rel.PipelineURL = pipelines[0].Status, pipelines[0].WebURL

	return rel, !slices.Contains(pipelineBusy(), rel.Pipeline), nil
}

// tagRelease reads the deploys of the release's tag and the newer ones in check; prod running any ends the release.
func (p *Releaser) tagRelease(ctx context.Context, rel *Release, projectID int, check []string, tagCI bool) (*Release, bool, error) {
	for _, tag := range check {
		pipeline, jobs, err := p.tagJobs(ctx, projectID, tag)
		if err != nil {
			return nil, false, err
		}

		prod := status(jobs[p.cfg.DeployJobs.Prod])

		if tag == rel.Tag && p.ownTag(rel, pipeline, jobs, prod, tagCI) {
			return rel, true, nil
		}

		if prod == forge.StatusSuccess {
			rel.Tag, rel.Prod, rel.prodJobs = tag, prod, jobs[p.cfg.DeployJobs.Prod]
			if pipeline != nil {
				rel.PipelineURL = pipeline.WebURL
			}

			return rel, true, nil
		}
	}

	return rel, false, nil
}

// notify queues the event for the task's planner; the queue journals it as mr.changed.
func (p *Releaser) notify(ctx context.Context, key, text string, action bool) error {
	return p.watcher.Notify(ctx, key, text, action)
}

// ownTag fills rel from its own tag's pipeline and tells that the release ends there.
func (p *Releaser) ownTag(rel *Release, pipeline *forge.Pipeline, jobs map[string][]forge.Job, prod string, tagCI bool) bool {
	if pipeline != nil {
		rel.Pipeline, rel.PipelineURL = pipeline.Status, pipeline.WebURL
	}

	rel.Stage, rel.Prod = status(jobs[p.cfg.DeployJobs.Stage]), prod
	rel.stageJobs, rel.prodJobs = jobs[p.cfg.DeployJobs.Stage], jobs[p.cfg.DeployJobs.Prod]

	// Without a prod job the release ends once stage settles.
	unsettled := []string{forge.StatusCreated, forge.StatusPending, forge.StatusRunning, forge.StatusFailed}
	if pipeline != nil && prod == "" && !slices.Contains(unsettled, rel.Stage) {
		return true
	}

	return pipeline == nil && !tagCI
}

// deployNotes tells the task once per tag and env that a deploy started, or ended when first seen so, and once more
// when it fails; one settled long ago only gets its mark. It returns how many notes it left.
func (p *Releaser) deployNotes(ctx context.Context, rel *Release) (int, error) {
	noted := 0

	for _, d := range []struct {
		env, status string
		jobs        []forge.Job
	}{{p.kube.Envs.Stage, rel.Stage, rel.stageJobs}, {p.kube.Envs.Prod, rel.Prod, rel.prodJobs}} {
		sent, err := p.deployNote(ctx, rel, d.env, d.status, d.jobs)
		if err != nil {
			return noted, err
		}

		if sent {
			noted++
		}
	}

	return noted, nil
}

// deployNote is deployNotes for one env; it tells whether it left a note.
func (p *Releaser) deployNote(ctx context.Context, rel *Release, env, status string, jobs []forge.Job) (bool, error) {
	class := deployClass(status)
	if class == "" {
		return false, nil
	}

	mark := "deploy:" + rel.URL + ":" + env + ":" + rel.Tag

	prev, err := p.host.Mark(ctx, mark)
	if err != nil || alreadyNoted(prev, class) {
		return false, err
	}

	if prev == "" && p.allSettledLongAgo(jobs) {
		return false, p.host.SetMark(ctx, mark, class)
	}

	if class == forge.StatusFailed {
		p.failRollout(ctx, env, rel.Tag)
	} else {
		p.openRollout(ctx, rel.Key, rel.URL, env, rel.Tag, "", rel.PipelineURL)
	}

	text := fmt.Sprintf("deploy: %s %s of %s %s: %s", env, rel.Tag, rel.Name, class, rel.PipelineURL)

	err = p.notify(ctx, rel.Key, text, class == forge.StatusFailed)
	if err == nil {
		err = p.host.SetMark(ctx, mark, class)
	}

	if err != nil {
		return false, err
	}

	p.host.Sayf("  %s %s", rel.Key, text)

	return true, nil
}

// mainNote tells the task once how the merge commit's pipeline ended; a pass with no failed job is info only.
func (p *Releaser) mainNote(ctx context.Context, rel *Release) (int, error) {
	if rel.main == nil || slices.Contains(pipelineBusy(), rel.main.Status) {
		return 0, nil
	}

	mark := "main:" + rel.URL

	prev, err := p.host.Mark(ctx, mark)
	if err != nil || prev != "" {
		return 0, err
	}

	class := rel.main.Status
	if class == forge.StatusSuccess {
		class = classPassed
	}

	jobs, known := p.failedJobsNote(ctx, rel, class)
	text := fmt.Sprintf("%s main pipeline %s", rel.Name, class) + jobs + ": " + rel.PipelineURL

	err = p.watcher.Notify(ctx, rel.Key, text, class != classPassed || !known || jobs != "")
	if err == nil {
		err = p.host.SetMark(ctx, mark, class)
	}

	if err != nil {
		return 0, err
	}

	p.host.Sayf("  %s %s", rel.Key, text)

	return 1, nil
}

// failedJobsNote names the main pipeline's failed jobs, or is empty; known is false when they could not be read.
func (p *Releaser) failedJobsNote(ctx context.Context, rel *Release, class string) (note string, known bool) {
	jobs, err := p.gitlab.FailedJobs(ctx, rel.projectID, rel.main.ID)
	if err != nil || len(jobs) == 0 {
		return "", err == nil
	}

	names := make([]string, 0, len(jobs))
	for _, j := range jobs {
		names = append(names, j.Name)
	}

	if class == classPassed {
		return " (allowed to fail: " + strings.Join(names, ", ") + ")", true
	}

	return " (" + strings.Join(names, ", ") + ")", true
}

// keys lists the issue keys of commit titles other than own, in first-seen order.
func (r *Tagging) keys(titles []string, own string) []string {
	var keys []string

	for _, t := range titles {
		if k := r.Key(t); k != "" && k != own && !slices.Contains(keys, k) {
			keys = append(keys, k)
		}
	}

	return keys
}

// deployClass folds a deploy job's status: started once it runs (a created job may still turn manual), done or failed after.
func deployClass(status string) string {
	switch status {
	case forge.StatusPending, forge.StatusRunning:
		return deployStarted
	case forge.StatusSuccess:
		return deployDone
	case forge.StatusFailed:
		return deployFailed
	}

	return ""
}

// flow is cached for flowTTL: a project rarely gains or loses CI or tags.
func (p *Releaser) flow(ctx context.Context, projectID int, t *Tagging) (flow, error) {
	p.flowsMu.Lock()
	f, ok := p.flows[projectID]
	p.flowsMu.Unlock()

	if ok && time.Since(f.at) < flowTTL {
		return f, nil
	}

	pipeline, err := p.gitlab.LatestPipeline(ctx, projectID, "")
	if err != nil {
		return f, err
	}

	tags, err := p.gitlab.VersionTags(ctx, projectID, t.TagPrefix)
	if err != nil {
		return f, err
	}

	tags = t.Versions(tags)
	f = flow{CI: pipeline != nil, Tags: len(tags) > 0, TagCI: true, at: time.Now()}

	// The newest tag may be a fresh one whose pipeline has not started; the one before it tells.
	if len(tags) > 1 {
		prev, err := p.gitlab.LatestPipeline(ctx, projectID, tags[1])
		if err != nil {
			return f, err
		}

		f.TagCI = prev != nil
	}

	p.flowsMu.Lock()
	p.flows[projectID] = f
	p.flowsMu.Unlock()

	return f, nil
}

// pipelineBusy are the pipeline states in which the stage job cannot be played yet.
func pipelineBusy() []string {
	return []string{forge.StatusCreated, "waiting_for_resource", "preparing", forge.StatusPending, forge.StatusRunning, "scheduled"}
}

// stageJobs lists the head pipeline's stage deploy jobs, unless the pipeline is cached as having none.
func (p *Releaser) stageJobs(ctx context.Context, m *mrwatch.MROut) (found []forge.Job, stage, has bool, err error) {
	stage, has = p.stages[m.PipelineID]
	if has && !stage {
		return nil, false, true, nil
	}

	jobs, err := p.gitlab.Jobs(ctx, m.ProjectID, m.PipelineID)
	if err != nil {
		return nil, false, false, err
	}

	found = slices.DeleteFunc(jobs, func(j forge.Job) bool { return !deploys(j.Name, p.cfg.DeployJobs.Stage) })

	return found, len(found) > 0, true, nil
}

// deploys says job is a deploy job by prefix; an empty prefix matches none.
func deploys(job, prefix string) bool { return prefix != "" && strings.HasPrefix(job, prefix) }

// stageOffer says whether Stage is offered, or held back until the head pipeline is done and on the head.
func stageOffer(m *mrwatch.MROut, hasJob bool) (offer, wait bool) {
	if !hasJob || m.Pipeline == nil {
		return false, false
	}

	ready := !slices.Contains(pipelineBusy(), *m.Pipeline) && m.PipelineSHA == m.SHA

	return ready, !ready
}

// stageDeploys tells the MR's task once per stage deploy job that it started, or ended when first seen so, and once
// more when it fails; a job finished over two quiet intervals ago only gets its mark.
func (p *Releaser) stageDeploys(ctx context.Context, m *mrwatch.MROut, jobs []forge.Job) error {
	for i := range jobs {
		if err := p.stageDeploy(ctx, m, &jobs[i]); err != nil {
			return err
		}
	}

	return nil
}

// alreadyNoted: a deploy is noted once, and once more when it fails.
func alreadyNoted(prev, class string) bool {
	return prev == class || prev != "" && class != forge.StatusFailed
}

// settledLongAgo is a job that finished over two MRs quiet intervals ago: news from before patrol looked.
func (p *Releaser) settledLongAgo(j *forge.Job) bool {
	return j.Status != forge.StatusRunning && j.Status != forge.StatusPending && j.FinishedAt != nil &&
		time.Since(*j.FinishedAt) > 2*p.cfg.MRsQuiet
}

// allSettledLongAgo: there are jobs and each settled long ago.
func (p *Releaser) allSettledLongAgo(jobs []forge.Job) bool {
	for i := range jobs {
		if !p.settledLongAgo(&jobs[i]) {
			return false
		}
	}

	return len(jobs) > 0
}

func (p *Releaser) stageDeploy(ctx context.Context, m *mrwatch.MROut, j *forge.Job) error {
	class := deployClass(j.Status)
	if class == "" {
		return nil
	}

	env := p.kube.Envs.Stage
	mark := "deploy:" + m.URL + ":" + env + ":" + strconv.FormatInt(j.ID, 10)

	prev, err := p.host.Mark(ctx, mark)
	if err != nil || alreadyNoted(prev, class) {
		return err
	}

	if prev == "" && p.settledLongAgo(j) {
		return p.host.SetMark(ctx, mark, class)
	}

	if class == forge.StatusFailed {
		p.failRollout(ctx, env, m.Branch)
	} else {
		p.openRollout(ctx, m.Key, m.URL, env, m.Branch, m.PipelineSHA, j.WebURL)
	}

	text := fmt.Sprintf("deploy: stage %s of %s %s: %s", m.Branch, m.Name, class, j.WebURL)

	err = p.notify(ctx, m.Key, text, class == forge.StatusFailed)
	if err == nil {
		err = p.host.SetMark(ctx, mark, class)
	}

	if err != nil {
		return err
	}

	p.host.Sayf("  %s %s", m.Key, text)

	return nil
}

// tagJobs is the tag's latest pipeline with its deploy jobs by name; each matrix env adds a job named `<name>: [env]`.
func (p *Releaser) tagJobs(ctx context.Context, projectID int, ref string) (
	pipeline *forge.Pipeline, jobs map[string][]forge.Job, err error,
) {
	jobs = map[string][]forge.Job{}

	pipeline, err = p.gitlab.LatestPipeline(ctx, projectID, ref)
	if err != nil || pipeline == nil {
		return pipeline, jobs, err
	}

	all, err := p.gitlab.Jobs(ctx, projectID, pipeline.ID)
	if err != nil {
		return nil, nil, err
	}

	for _, j := range all {
		for _, n := range []string{p.cfg.DeployJobs.Stage, p.cfg.DeployJobs.Prod} {
			if deploys(j.Name, n) {
				jobs[n] = append(jobs[n], j)
			}
		}
	}

	return pipeline, jobs, nil
}

// status is the jobs' status that matters most: manual waits for a tap, then failures, then whatever still runs.
func status(jobs []forge.Job) string {
	for _, want := range []string{
		forge.StatusManual, forge.StatusFailed, forge.StatusCanceled, forge.StatusRunning, forge.StatusPending, forge.StatusCreated,
	} {
		for _, j := range jobs {
			if j.Status == want {
				return want
			}
		}
	}

	if len(jobs) == 0 {
		return ""
	}

	return jobs[0].Status
}

// highestTag is the project's highest version tag read now, "" when it has none.
func (p *Releaser) highestTag(ctx context.Context, projectID int, t *Tagging) (string, error) {
	tags, err := p.gitlab.VersionTags(ctx, projectID, t.TagPrefix)
	if err != nil {
		return "", err
	}

	tags = t.Versions(tags)
	if len(tags) == 0 {
		return "", nil
	}

	return tags[0], nil
}

// nextTag bumps the patch, or the minor, of the highest version tag; "" when the project has none.
func (p *Releaser) nextTag(ctx context.Context, projectID int, t *Tagging, minor bool) (string, error) {
	top, err := p.highestTag(ctx, projectID, t)
	if err != nil || top == "" {
		return "", err
	}

	return t.Next(top, minor), nil
}

// checkTag refuses a tag that is not a release version above the project's highest; an empty tag passes in a project
// without version tags.
func (p *Releaser) checkTag(ctx context.Context, projectID int, t *Tagging, tag string) error {
	top, err := p.highestTag(ctx, projectID, t)
	if err != nil {
		return err
	}

	if tag == "" && top == "" {
		return nil
	}

	v := t.Version(tag)
	if v == nil {
		return fmt.Errorf("%w: %q is not a release version", errRelease, tag)
	}

	if top != "" && slices.Compare(v, t.Version(top)) <= 0 {
		return fmt.Errorf("%w: %s is not above the highest tag %s", errRelease, tag, top)
	}

	return nil
}

// mergeable refuses a draft, an unapproved MR (unless its repo is no_review), a missing (in a project with pipelines),
// red or stale pipeline, or a head other than sha: GitLab alone would take them.
func (p *Releaser) mergeable(ctx context.Context, url, sha string) error {
	mr, err := p.checkedMR(ctx, url)
	if err != nil {
		return err
	}

	approvals, err := p.gitlab.Approvals(ctx, url)
	if err != nil {
		return err
	}

	noCI := false

	if mr.HeadPipeline == nil {
		// Not p.flow: its cache is too stale to gate a merge.
		latest, err := p.gitlab.LatestPipeline(ctx, mr.ProjectID, "")
		if err != nil {
			return err
		}

		noCI = latest == nil
	}

	noReview := false

	if p.noReview != nil {
		if _, repo, err := p.cardOf(ctx, url); err == nil {
			noReview = repo != "" && p.noReview(repo)
		}
	}

	if why := mergeBlockers(mr, approvals, sha, noCI, noReview); len(why) > 0 {
		return fmt.Errorf("%w: not merging %s: %s", errRelease, url, strings.Join(why, ", "))
	}

	return nil
}

// checkedMR rereads an open MR while GitLab has yet to check its mergeability; on an expired wait it is the last read.
func (p *Releaser) checkedMR(ctx context.Context, url string) (*forge.MergeRequest, error) {
	for polls := 0; ; polls++ {
		mr, err := p.gitlab.MR(ctx, url)
		if err != nil {
			return nil, err
		}

		checking := mr.DetailedMergeStatus == "unchecked" || mr.DetailedMergeStatus == "checking"
		if mr.State != mrOpened || !checking || polls >= p.rebasePolls {
			return mr, nil
		}

		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("%w: waiting for GitLab to check %s: %w", errRelease, url, ctx.Err())
		case <-time.After(p.rebasePoll):
		}
	}
}

func mergeBlockers(mr *forge.MergeRequest, approvals *forge.Approvals, sha string, noCI, noReview bool) []string {
	var why []string

	switch {
	case mr.State != mrOpened:
		why = append(why, "it is "+mr.State)
	case mr.SHA != sha:
		why = append(why, "its head moved to "+mr.SHA[:min(len(mr.SHA), shortSHA)])
	}

	if mr.Draft {
		why = append(why, "it is a draft")
	}

	if mr.DetailedMergeStatus != "mergeable" {
		why = append(why, "GitLab says "+mr.DetailedMergeStatus)
	}

	if len(approvals.ApprovedBy) == 0 && !noReview {
		why = append(why, "nobody approved it")
	}

	switch {
	case mr.HeadPipeline == nil:
		if !noCI {
			why = append(why, "it has no pipeline")
		}
	case mr.HeadPipeline.Status != forge.StatusSuccess:
		why = append(why, "its pipeline is "+mr.HeadPipeline.Status)
	case mr.HeadPipeline.SHA != sha:
		why = append(why, "its pipeline ran on another commit")
	}

	return why
}

// A rebase and a merge's mergeability check each wait for GitLab rebaseTries times rebaseEvery; the command already
// runs in its own goroutine.
const (
	rebaseEvery = 3 * time.Second
	rebaseTries = 40
)

// rebaseFailed leaves a refused rebase to the part holding the MR, else tells the planner of the MR's task.
func (p *Releaser) rebaseFailed(ctx context.Context, url, failed string) error {
	err := fmt.Errorf("%w: %w %s: %s", errRelease, ErrRebaseRefused, url, failed)

	held, herr := p.host.RebaseFailed(ctx, url, failed)
	if held {
		if herr == nil {
			herr = ErrRebaseTaken
		}

		return fmt.Errorf("%w; %w", err, herr)
	}

	const byHand = "rebase it locally yourself"

	cards, cerr := p.cards.Load(ctx)
	if cerr != nil {
		return errors.Join(fmt.Errorf("%w; %s", err, byHand), cerr)
	}

	for i := range cards {
		c := &cards[i]

		for _, r := range c.Worktrees {
			if r.URL != url {
				continue
			}

			text := fmt.Sprintf("patrol: GitLab could not rebase %s: %s", url, failed)
			if _, serr := p.sessions.Say(ctx, c.Key, sender, text); serr != nil {
				return errors.Join(fmt.Errorf("%w; %s", err, byHand), serr)
			}

			p.host.Journal(ctx, c.Key, "told the planner GitLab could not rebase "+shortTarget(url)+": "+firstLine(failed))

			return fmt.Errorf("%w; the planner of the task was told", err)
		}
	}

	return fmt.Errorf("%w; %s", err, byHand)
}

// tag creates exactly tag on the merge commit; a tag that is no longer above the highest is refused.
func (p *Releaser) tag(ctx context.Context, url string, mr *forge.MergeRequest, tag string) error {
	sha := mergeSHA(mr)
	if mr.State != mrMerged || sha == "" {
		return fmt.Errorf("%w: %s is %s without a merge commit yet", errRelease, url, mr.State)
	}

	err := p.checkTag(ctx, mr.ProjectID, p.cfg.Release.For(url), tag)
	if err != nil {
		return fmt.Errorf("%s is merged but not tagged: %w", url, err)
	}

	err = p.gitlab.CreateTag(ctx, mr.ProjectID, tag, sha)
	if err == nil {
		p.host.Sayf("tagged %s %s at %s", url, tag, sha[:min(len(sha), shortSHA)])
		p.JournalMR(ctx, url, "tagged "+MRProject(url)+" "+tag)
	}

	return err
}

// runStageJob plays a manual stage deploy or retries a finished one.
func (p *Releaser) runStageJob(ctx context.Context, mr *forge.MergeRequest, j *forge.Job) error {
	var err error

	switch j.Status {
	case forge.StatusManual:
		err = p.gitlab.PlayJob(ctx, mr.ProjectID, j.ID)
	case forge.StatusSuccess, forge.StatusFailed, forge.StatusCanceled:
		err = p.gitlab.RetryJob(ctx, mr.ProjectID, j.ID)
	default:
		return fmt.Errorf("%w: %s is %s", errRelease, j.Name, j.Status)
	}

	if err == nil {
		p.host.PollMRs()
	}

	return err
}

func MRProject(url string) string {
	project, _, _ := strings.Cut(shortTarget(url), "!")

	return project
}

func mergeSHA(mr *forge.MergeRequest) string {
	if mr.MergeCommitSHA != "" {
		return mr.MergeCommitSHA
	}

	return mr.SquashCommitSHA
}

// Releasable are the task stages a release follows.
func Releasable() []string { return []string{tasks.StageRelease, tasks.StageDone} }

// shortTarget is an MR URL as its project's last segment and number; anything else is itself.
func shortTarget(key string) string {
	project, n, ok := strings.Cut(key, "/-/merge_requests/")
	if !ok {
		return key
	}

	return project[strings.LastIndex(project, "/")+1:] + "!" + n
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")

	return line
}

// cachedNext is the project's next tags when read within the next-tags TTL.
func (p *Releaser) cachedNext(id int) ([2]string, bool) {
	p.flowsMu.Lock()
	defer p.flowsMu.Unlock()

	n, ok := p.nexts[id]

	return n.tags, ok && time.Since(n.at) < cmp.Or(p.cfg.NextTagsTTL, nextTagsTTL)
}

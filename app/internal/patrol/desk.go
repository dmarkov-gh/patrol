package patrol

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/area"
	"patrol/internal/bus"
	"patrol/internal/card"
	"patrol/internal/dashboard"
	"patrol/internal/issueflow"
	"patrol/internal/proc"
	"patrol/internal/proposal"
	"patrol/internal/session"
	"patrol/internal/store"
	"patrol/internal/taskitem"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

const (
	scopeBranch = string(web.ScopeBranch)
	scopeRound  = string(web.ScopeRound)
	cardName    = "task.md"
	laneBase    = "main" // steward lanes fork from the local main
)

const (
	maxFile       = 1 << 20
	maxDiff       = 3 << 20
	journalEvents = 300
	// shortSHA is the abbreviated commit length shown to people.
	shortSHA = 10
	// porcelainPrefix is the width of a `git status --porcelain` status column and its space.
	porcelainPrefix = 3
	logFields       = 4
	// numstatFields: added, deleted, path.
	numstatFields = 3
)

var (
	cardFile = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

	researchSlug = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	researchFile = regexp.MustCompile(`^(report|notes-[a-z0-9-]+)\.md$`)

	errNoFile = errors.New("no such card file")
	errNoTree = errors.New("no such worktree")
)

// desk is what the page reads beyond the board: a task's card, files, journal, worktree diffs and the
// conversations of its sessions; and the messages the user sends them.
type desk struct{ p *Patrol }

func (d desk) Task(ctx context.Context, key string) (*web.TaskDetail, error) {
	if !taskKey.MatchString(key) {
		return nil, fmt.Errorf("bad key %q", key)
	}

	out := &web.TaskDetail{Key: key}
	dir := filepath.Join(d.p.paths.Cards(), key)

	if b, err := os.ReadFile(filepath.Join(dir, cardName)); err == nil {
		out.Card = string(b)
	} else if b, err = os.ReadFile(epicCardFile(d.p, key)); err == nil {
		out.Card = string(b)
	}

	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() || !cardFile.MatchString(e.Name()) {
			continue
		}

		out.Files = append(out.Files, web.CardFile{Name: e.Name(), Size: info.Size(), At: info.ModTime().Unix()})
	}

	slices.SortFunc(out.Files, cardFirst)

	out.Trees = taskTrees(ctx, d.p, key)
	out.Shared = sharedFiles(d.p, key)

	proposals, err := d.p.proposalRows(ctx, proposal.Filter{Task: key})
	if err != nil {
		return nil, err
	}

	out.Proposals = proposals

	out.Journal, err = taskJournal(ctx, d.p, key)
	if err != nil {
		return nil, err
	}

	out.News, err = mrNews(ctx, d.p, key)

	return out, errors.Join(err, taskAsks(ctx, d.p, out), taskCall(ctx, d.p, out), d.taskParts(ctx, out), taskItems(ctx, d.p, out))
}

// taskJournal is the task's journal as the page lists it, each note or answer with the files of its delivery.
func taskJournal(ctx context.Context, p *Patrol, key string) ([]web.JournalEvent, error) {
	events, err := p.tasks.Journal(ctx, key, journalEvents)
	if err != nil {
		return nil, err
	}

	out := make([]web.JournalEvent, 0, len(events))

	for _, e := range events {
		je := web.JournalEvent{At: e.At, Kind: e.Kind, Text: e.Text, Who: e.Who, Message: e.Message}

		if e.Message != 0 {
			files, ferr := bus.Files(ctx, p.db, e.Message)
			if ferr != nil {
				return nil, ferr
			}

			for _, f := range files {
				je.Files = append(je.Files, web.DeliveryFile{Kind: f.Kind, Name: f.Name})
			}
		}

		out = append(out, je)
	}

	return out, nil
}

// taskItems fills the task's Next items and whether the page may change them.
func taskItems(ctx context.Context, p *Patrol, out *web.TaskDetail) error {
	items, err := p.tasks.Items(ctx, out.Key)
	if err != nil {
		return err
	}

	for i := range items {
		it := &items[i]

		ti := web.TaskItem{ID: it.ID, Kind: it.Kind, Env: it.Env, Service: it.Service, Part: it.Part,
			Text: it.Text, State: it.State, ClosedBy: it.ClosedBy, ClosedAt: it.ClosedAt}

		if it.State == taskitem.StateOpen {
			parts, deps, err := p.tasks.Waits(ctx, out.Key, it)
			if err != nil {
				return err
			}

			for k := range parts {
				ti.WaitsParts = append(ti.WaitsParts, parts[k].ID)
			}

			ti.WaitsItems = deps
		}

		out.Items = append(out.Items, ti)
	}

	out.CanEditItems = p.tasks.ItemsHeld(ctx, out.Key) == nil

	return nil
}

// taskAsks fills the planner's questions of the task.
func taskAsks(ctx context.Context, p *Patrol, out *web.TaskDetail) error {
	asks, err := p.tasks.Asks(ctx, out.Key)
	for i := range asks {
		out.Asks = append(out.Asks, *dashboard.PlannerAsk(&asks[i]))
	}

	return err
}

// taskCall fills the notes waiting for the task's planner and whether the next note starts it.
func taskCall(ctx context.Context, p *Patrol, out *web.TaskDetail) error {
	waiting, err := p.sessions.Pending(ctx, out.Key)
	if err != nil {
		return err
	}

	out.Waiting = len(slices.DeleteFunc(waiting, func(e session.Event) bool { return e.Sender != userName }))

	out.Call, err = p.tasks.CallState(ctx, out.Key)
	if out.Call == tasks.CallReady && (p.stopping.Load() || !p.ready(p.manifest.OfItem(tracker.KindPart))) {
		out.Call = ""
	}

	return err
}

// cardFirst orders the card before the other files, which go newest first.
func cardFirst(a, b web.CardFile) int {
	switch {
	case a.Name == cardName && b.Name != cardName:
		return -1
	case b.Name == cardName && a.Name != cardName:
		return 1
	}

	return int(b.At - a.At)
}

// mrNews is the task's MR news of the last 30 days, seen ones too.
func mrNews(ctx context.Context, p *Patrol, key string) ([]web.JournalEvent, error) {
	if p.watcher == nil {
		return nil, nil
	}

	news, err := p.watcher.History(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("mr news %s: %w", key, err)
	}

	out := make([]web.JournalEvent, 0, len(news))
	for _, e := range news {
		out = append(out, web.JournalEvent{At: e.At, Kind: "MR", Text: e.Text, Who: patrolName})
	}

	return out, nil
}

// taskTrees counts each worktree on disk of the card's rows, settled ones too; a tree git cannot read is left out.
func taskTrees(ctx context.Context, p *Patrol, key string) []web.Tree {
	c, err := p.cards.Read(ctx, key)
	if err != nil {
		return nil
	}

	var out []web.Tree

	for _, r := range slices.Concat(c.Worktrees, c.Done) {
		wt := p.tasks.Worktree(r.Repo, r.Branch)
		if _, serr := os.Stat(wt); serr != nil {
			continue
		}

		adds, dels, cerr := treeCounts(ctx, wt)
		if cerr != nil {
			continue
		}

		out = append(out, web.Tree{Dir: r.Repo, Branch: r.Branch, Adds: adds, Dels: dels})
	}

	return out
}

// treeCounts are the lines the worktree adds and deletes against its fork from origin's default branch.
func treeCounts(ctx context.Context, wt string) (adds, dels int, err error) {
	base, err := diffBase(ctx, wt, scopeBranch, "")
	if err != nil {
		return 0, 0, err
	}

	stat, err := proc.Git(ctx, wt, "diff", "--numstat", "--no-ext-diff", "-M", base)
	if err != nil {
		return 0, 0, err
	}

	for l := range strings.SplitSeq(stat, "\n") {
		f := strings.Fields(l)
		if len(f) < numstatFields {
			continue
		}

		a, aerr := strconv.Atoi(f[0])
		d, derr := strconv.Atoi(f[1])

		if aerr != nil || derr != nil {
			continue
		}

		adds, dels = adds+a, dels+d
	}

	return adds, dels, nil
}

func (d desk) File(_ context.Context, key, name string) (string, error) {
	if !taskKey.MatchString(key) || !cardFile.MatchString(name) {
		return "", errNoFile
	}

	f, err := os.Open(filepath.Join(d.p.paths.Cards(), key, name))
	if err != nil {
		return "", errNoFile
	}
	defer func() { _ = f.Close() }()

	b, err := io.ReadAll(io.LimitReader(f, maxFile))

	return string(b), err
}

// ResearchFile is report.md or a notes-*.md file of a research report.
func (d desk) ResearchFile(slug, name string) (string, error) {
	if !researchSlug.MatchString(slug) || !researchFile.MatchString(name) {
		return "", errNoFile
	}

	f, err := os.Open(filepath.Join(d.p.paths.Work, "tasks", "research", slug, name))
	if err != nil {
		return "", errNoFile
	}
	defer func() { _ = f.Close() }()

	b, err := io.ReadAll(io.LimitReader(f, maxFile))

	return string(b), err
}

// Diff is the worktree, edits included, against its fork from origin's default branch or, as a round, its pushed tip.
func (d desk) Diff(ctx context.Context, key, repo, branch, scope string) (*web.Diff, error) {
	W, err := taskTree(ctx, d.p, key, repo, branch)
	if err != nil {
		return nil, err
	}

	out := &web.Diff{Repo: repo, Branch: branch}

	pushed := pushedTip(ctx, W, branch)
	out.Pushed = pushed[:min(len(pushed), shortSHA)]

	err = treeStatus(ctx, W, out)
	if err != nil {
		return nil, err
	}

	head, err := proc.Git(ctx, W, "rev-parse", "HEAD")
	if err != nil {
		return nil, err
	}

	beyond := out.Dirty || len(out.Untracked) > 0 || strings.TrimSpace(head) != pushed
	out.Scope = web.Scope(diffScope(scope, pushed != "", beyond))

	base, err := diffBase(ctx, W, string(out.Scope), pushed)
	if err != nil {
		return nil, err
	}

	out.Base = base[:min(len(base), shortSHA)]

	err = commitsSince(ctx, W, base, out)
	if err != nil {
		return nil, err
	}

	patch, err := proc.Git(ctx, W, "diff", "--no-color", "--no-ext-diff", "-M", base)
	if err != nil {
		return nil, err
	}

	return withPatch(out, patch), nil
}

func (d desk) IssueView(ctx context.Context, id int64) (tracker.ItemView, error) {
	return d.p.boardStore().Issue(ctx, id)
}

func (d desk) IssueBanter(ctx context.Context, id int64, before string) (*web.BanterPage, error) {
	feed, err := d.IssueFeed(ctx, id)
	if err != nil {
		return nil, err
	}

	return feed.Page(before)
}

func (d desk) IssueFeed(ctx context.Context, id int64) (*web.BanterFeed, error) {
	reads := d.p.boardStore()

	v, err := reads.IssueFeed(ctx, id)
	if err != nil {
		return nil, err
	}

	groom, err := reads.DocHistory(ctx, id, tracker.DocGroom)
	if err != nil {
		return nil, err
	}

	result, err := reads.DocHistory(ctx, id, tracker.DocResult)
	if err != nil {
		return nil, err
	}

	return &web.BanterFeed{View: v, Groom: groom, Result: result, Asleep: d.p.asleepFeatures(), Window: d.p.window()}, nil
}

// asleepFeatures are the names of the features asleep now, sorted.
func (p *Patrol) asleepFeatures() []string {
	p.pauseMu.Lock()
	defer p.pauseMu.Unlock()

	var out []string

	for name, s := range p.feat {
		if s.Asleep {
			out = append(out, name)
		}
	}

	slices.Sort(out)

	return out
}

func (d desk) AreaBanter(ctx context.Context, agent, before string) (*web.BanterPage, error) {
	return d.p.areaBoard().Banter(ctx, agent, before)
}

func (d desk) ItemDocs(ctx context.Context, id int64, kind string) ([]tracker.DocVersion, error) {
	reads := d.p.boardStore()

	if _, err := reads.Get(ctx, id); err != nil {
		return nil, err
	}

	return reads.DocHistory(ctx, id, kind)
}

// IssueDiff is an issue's lane, edits included, its files against main's tip, then its proposed local/ files against the live
// local repo; a landed issue's is its commit on main and the local/ commits its land made.
func (d desk) IssueDiff(ctx context.Context, id int64) (*web.Diff, error) {
	wt := d.p.runner.Worktree(id)
	out := &web.Diff{Repo: filepath.Base(d.p.paths.Root), Branch: issueflow.Branch(id), Scope: web.ScopeBranch}

	if _, err := os.Stat(filepath.Join(wt, ".git")); err != nil {
		return landedDiff(ctx, d.p, id, out)
	}

	if err := treeStatus(ctx, wt, out); err != nil {
		return nil, err
	}

	base, err := proc.Git(ctx, wt, "merge-base", laneBase, "HEAD")
	if err != nil {
		return nil, err
	}

	base = strings.TrimSpace(base)
	out.Base = base[:min(len(base), shortSHA)]

	if cerr := commitsSince(ctx, wt, base, out); cerr != nil {
		return nil, cerr
	}

	patch, err := laneOnMain(ctx, wt, base)
	if err != nil {
		return nil, err
	}

	local, err := d.p.runner.LocalPatch(ctx, id)
	if err != nil {
		return nil, err
	}

	rows, plain, err := d.p.issueProposals(ctx, id)
	if err != nil {
		return nil, err
	}

	out.Proposed = rows

	return withPatch(out, joinPatches(joinPatches(patch, local), plain)), nil
}

// laneOnMain is the lane's files since its fork at base, diffed against main's tip, as the land writes them.
func laneOnMain(ctx context.Context, wt, base string) (string, error) {
	names, err := proc.Git(ctx, wt, gitDiff, "--name-only", "--no-renames", "-z", base)
	if err != nil || names == "" {
		return "", err
	}

	args := append([]string{"--literal-pathspecs", gitDiff, "--no-color", "--no-ext-diff", "-M", laneBase, gitPaths},
		strings.Split(strings.TrimSuffix(names, "\x00"), "\x00")...)

	return proc.Git(ctx, wt, args...)
}

// joinPatches is the lane's patch followed by the local/ patch.
func joinPatches(lane, local string) string {
	if lane == "" || local == "" {
		return lane + local
	}

	return lane + "\n" + local
}

func landedDiff(ctx context.Context, p *Patrol, id int64, out *web.Diff) (*web.Diff, error) {
	i, err := p.tracker.Get(ctx, id)
	if err != nil {
		return nil, err
	}

	if i.SHA == "" {
		return nil, fmt.Errorf("%w: #%d has no worktree and did not land", tracker.ErrNoItem, id)
	}

	sha := i.SHA

	local, err := p.runner.LandedLocalPatch(ctx, id)
	if err != nil {
		return nil, err
	}

	rows, plain, err := p.issueProposals(ctx, id)
	if err != nil {
		return nil, err
	}

	out.Proposed = rows

	if short, only := strings.CutPrefix(sha, issueflow.LocalSHAPrefix); only {
		out.Branch, out.Base = laneBase, short[:min(len(short), shortSHA)]

		return withPatch(out, joinPatches(local, plain)), nil
	}

	out.Branch, out.Base = laneBase, sha[:min(len(sha), shortSHA)]

	patch, err := proc.Git(ctx, p.paths.Root, "show", "--no-color", "--no-ext-diff", "-M", "--format=", sha)
	if err != nil {
		return nil, err
	}

	return withPatch(out, joinPatches(joinPatches(patch, local), plain)), nil
}

func withPatch(out *web.Diff, patch string) *web.Diff {
	if len(patch) > maxDiff {
		patch, out.Truncated = patch[:maxDiff], true
	}

	out.Patch = patch

	return out
}

// Question is the question block of ask id; tracker.ErrNoAsk when there is none.
func (d desk) Question(ctx context.Context, id int64) (bus.QuestionBlock, error) {
	q, err := bus.QuestionOf(ctx, d.p.db, id)
	if errors.Is(err, store.ErrNotFound) {
		return q, fmt.Errorf("%w %d", tracker.ErrNoAsk, id)
	}

	return q, err
}

// Answer records the user's option on an ask and has the runner act on it now.
// Answer stores the uploads before waking the runner, so the next step's brief lists them.
func (d desk) Answer(ctx context.Context, ask int64, key, text string, images, docs []tracker.Blob) error {
	if err := tracker.CheckUploads(images, docs); err != nil {
		return err
	}

	if err := d.mayAnswer(ctx, ask, key); err != nil {
		return err
	}

	_, err := d.p.tracker.Answer(ctx, ask, key, text)
	if err == nil && len(images)+len(docs) > 0 {
		err = d.attachAnswer(ctx, ask, uploads(images, docs))
	}

	d.answered()

	return err
}

// DeliveryFile is the stored path and kind of file n (from 1) of delivery id; empty when there is none.
func (d desk) DeliveryFile(id int64, n int) (path, kind string) {
	path, kind, err := bus.FileAt(context.Background(), d.p.db, d.p.paths.Work, id, n)
	if err != nil {
		return "", ""
	}

	return path, kind
}

func (d desk) AddInstruction(ctx context.Context, text, detail, target string, repos []string, askOff bool) (int64, error) {
	id, err := d.p.instructions.Add(ctx, text, detail, target, repos, userName, askOff)
	d.p.web.Push()

	return id, err
}

func (d desk) EditInstruction(ctx context.Context, id int64, text, detail, target string, repos []string, askOff bool) error {
	err := d.p.instructions.Edit(ctx, id, text, detail, target, repos, askOff)
	d.p.web.Push()

	return err
}

func (d desk) NoteInstruction(ctx context.Context, id int64, repo, note string) error {
	err := d.p.instructions.SetNote(ctx, id, repo, note)
	d.p.web.Push()

	return err
}

func (d desk) ApproveInstruction(ctx context.Context, id int64) error {
	err := d.p.instructions.Approve(ctx, id)
	d.p.web.Push()

	return err
}

// RejectInstruction turns the user's no and its reason down to the asker; an agent or a leader gets it as a message.
func (d desk) RejectInstruction(ctx context.Context, id int64, reason string) error {
	asker, err := d.p.instructions.Reject(ctx, id, reason)
	if err == nil && asker != "" {
		if _, ok := d.p.cfg.Areas.Get(asker); ok {
			text := fmt.Sprintf("The user rejected your proposal or ask on instruction #%d: %s", id, strings.TrimSpace(reason))
			if _, serr := d.p.areaRuns().Say(ctx, asker, userName, text); serr != nil {
				err = serr
			}
		}
	}

	d.p.web.Push()

	return err
}

func (d desk) DeleteInstruction(ctx context.Context, id int64) error {
	err := d.p.instructions.Delete(ctx, id)
	d.p.web.Push()

	return err
}

const titleRunes = 80

// userIssue is the user's issue of text: the whole of it the body, a cut of its first line a placeholder title.
func userIssue(kind tracker.Category, text string) *tracker.NewItem {
	body := strings.TrimSpace(text)
	title, _, _ := strings.Cut(body, "\n")

	if r := []rune(title); len(r) > titleRunes {
		title = string(r[:titleRunes])
	}

	return &tracker.NewItem{Category: kind, Origin: tracker.OriginUser, Title: title, Body: body}
}

// NewIssue files the user's issue with its uploads.
func (d desk) NewIssue(ctx context.Context, kind tracker.Category, text string, images, docs []tracker.Blob) (int64, error) {
	if err := tracker.CheckUploads(images, docs); err != nil {
		return 0, err
	}

	id, err := d.p.tracker.File(ctx, userIssue(kind, text))
	if err == nil {
		err = d.p.tracker.Attach(ctx, d.p.paths.Work, id, tracker.Owner{}, images, docs)
	}

	d.p.stepExited()
	d.p.web.Push()

	return id, err
}

// filesOnly is the body of a comment that came with files and no text.
const filesOnly = "Sent files."

// SayArea queues the user's message to an agent with its uploads, which it stores for the agent to read.
func (d desk) SayArea(ctx context.Context, agent, text string, images, docs []tracker.Blob) error {
	if _, ok := d.p.cfg.Areas.Get(agent); !ok {
		return web.ErrNoArea
	}

	if err := tracker.CheckUploads(images, docs); err != nil {
		return err
	}

	dir := area.FilesDir(d.p.paths.Work, agent)
	if len(images)+len(docs) > 0 {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("area files: %w", err)
		}
	}

	var files []area.MessageFile

	for kind, list := range map[string][]tracker.Blob{bus.UploadImage: images, bus.UploadDoc: docs} {
		for _, b := range list {
			name := tracker.StoredName(b.Name)

			if err := os.WriteFile(filepath.Join(dir, name), b.Data, 0o600); err != nil {
				return fmt.Errorf("area files: %w", err)
			}

			files = append(files, area.MessageFile{Kind: kind, Name: b.Name, File: name})
		}
	}

	if _, err := d.p.areaRuns().Say(ctx, agent, userName, text, files...); err != nil {
		return err
	}

	d.p.publishLeaderLoad(ctx)
	d.p.web.Push()

	return nil
}

// AreaFile is the stored path and kind of file n (from 1) of an agent message; empty when there is none.
func (d desk) AreaFile(id int64, n int) (path, kind string) {
	agent, files, err := d.p.areaRuns().MessageFiles(context.Background(), id)
	if err != nil || n < 1 || n > len(files) {
		return "", ""
	}

	f := files[n-1]

	return filepath.Join(area.FilesDir(d.p.paths.Work, agent), filepath.Base(f.File)), f.Kind
}

// CommentIssue answers a waiting step ask, else the oldest ask asked now, else holds the issue for the steward.
func (d desk) CommentIssue(ctx context.Context, id int64, text string, images, docs []tracker.Blob) (int64, error) {
	if err := tracker.CheckUploads(images, docs); err != nil {
		return 0, err
	}

	asks, err := d.p.tracker.Asks(ctx, id)
	if err != nil {
		return 0, err
	}

	if ask, key := replyOption(asks); ask != 0 {
		return 0, d.Answer(ctx, ask, key, text, images, docs)
	}

	if reply := strings.TrimSpace(text); reply != "" {
		ask, ok, derr := d.p.dueItemAsk(ctx, id)
		if derr != nil {
			return 0, derr
		}

		if ok {
			answer := func(ctx context.Context) error { return d.p.areaRuns().Answer(ctx, ask.ID, area.VerdictReply, reply) }
			err = d.p.runner.AnswerItemAsk(ctx, id, ask.ID, ask.Bind, area.VerdictReply, reply, answer)

			d.p.web.Push()

			return 0, err
		}
	}

	if strings.TrimSpace(text) == "" && len(images)+len(docs) > 0 {
		text = filesOnly
	}

	cid, err := d.p.tracker.AddComment(ctx, id, tracker.AuthorUser, text, 0)
	if err == nil {
		err = d.p.tracker.Attach(ctx, d.p.paths.Work, id, tracker.Owner{Comment: cid}, images, docs)
	}

	d.p.web.Push()

	return cid, err
}

// dueItemAsk is the oldest open ask of the issue to the user; a check is its agent's and no ask.
func (p *Patrol) dueItemAsk(ctx context.Context, item int64) (tracker.StepAsk, bool, error) {
	asks, err := p.openStepAsks(ctx, item)
	if err != nil {
		return tracker.StepAsk{}, false, err
	}

	k := slices.IndexFunc(asks, func(a tracker.StepAsk) bool { return a.Agent == "" })
	if k < 0 {
		return tracker.StepAsk{}, false, nil
	}

	return asks[k], true, nil
}

// replyOption is the waiting ask and the key of its reply option; 0 when no ask waits or it has none.
func replyOption(asks []tracker.Ask) (ask int64, key string) {
	for k := range slices.Backward(asks) {
		if asks[k].Answered != 0 {
			continue
		}

		for _, o := range asks[k].Options {
			if o.Action == tracker.ActReply {
				return asks[k].ID, o.Key
			}
		}

		return 0, ""
	}

	return 0, ""
}

func (d desk) IssueFile(id, aid int64) (path, kind string) {
	arts, err := d.p.tracker.Artifacts(context.Background(), id)
	if err != nil {
		return "", ""
	}

	for _, a := range arts {
		if a.ID == aid {
			return a.Path, a.Kind
		}
	}

	return "", ""
}

// attachAnswer stores the uploads on the answer's reply and links them as the ask's artifacts.
func (d desk) attachAnswer(ctx context.Context, ask int64, ups []bus.Upload) error {
	item, err := d.p.tracker.AskItem(ctx, ask)
	if err != nil {
		return err
	}

	reply, err := bus.ReplyOf(ctx, d.p.db, ask)
	if err != nil {
		return err
	}

	if reply == 0 {
		return fmt.Errorf("ask %d has no answer", ask)
	}

	files, err := bus.Attach(ctx, d.p.db, d.p.paths.Work, reply, ups)
	if err != nil {
		return err
	}

	return d.p.tracker.Link(ctx, item, tracker.Owner{Ask: ask}, bus.Dir(d.p.paths.Work, reply), files)
}

func diffScope(asked string, pushed, beyond bool) string {
	switch {
	case asked == scopeBranch, !pushed:
		return scopeBranch
	case asked == scopeRound, beyond:
		return scopeRound
	default:
		return scopeBranch
	}
}

// taskTree is the path of the task's worktree of repo and branch, or errNoTree.
func taskTree(ctx context.Context, p *Patrol, key, repo, branch string) (string, error) {
	if !taskKey.MatchString(key) {
		return "", errNoTree
	}

	c, err := p.cards.Read(ctx, key)
	if err != nil {
		return "", err
	}

	if !slices.ContainsFunc(slices.Concat(c.Worktrees, c.Done), func(r card.Row) bool { return r.Repo == repo && r.Branch == branch }) {
		return "", errNoTree
	}

	wt := p.tasks.Worktree(repo, branch)
	if _, err = os.Stat(wt); err != nil {
		return "", errNoTree
	}

	return wt, nil
}

// pushedTip is the branch's pushed tip when HEAD contains it, else empty.
func pushedTip(ctx context.Context, wt, branch string) string {
	pushed, err := proc.Git(ctx, wt, "rev-parse", "--verify", "-q", "refs/remotes/origin/"+branch)
	if err != nil {
		pushed = ""
	}

	pushed = strings.TrimSpace(pushed)
	if pushed != "" {
		if _, err = proc.Git(ctx, wt, "merge-base", "--is-ancestor", pushed, "HEAD"); err != nil {
			pushed = ""
		}
	}

	return pushed
}

func treeStatus(ctx context.Context, wt string, out *web.Diff) error {
	status, err := proc.Git(ctx, wt, "status", "--porcelain")
	if err != nil {
		return err
	}

	for l := range strings.SplitSeq(status, "\n") {
		switch {
		case strings.HasPrefix(l, "?? "):
			out.Untracked = append(out.Untracked, l[porcelainPrefix:])
		case len(l) > porcelainPrefix:
			out.Dirty = true
		}
	}

	return nil
}

func commitsSince(ctx context.Context, wt, base string, out *web.Diff) error {
	log, err := proc.Git(ctx, wt, "log", "--no-merges", "--format=%h%x09%an%x09%at%x09%s", base+"..HEAD")
	if err != nil {
		return err
	}

	for l := range strings.SplitSeq(strings.TrimSpace(log), "\n") {
		f := strings.SplitN(l, "\t", logFields)
		if len(f) == logFields {
			var at int64

			_, _ = fmt.Sscan(f[2], &at)
			out.Commits = append(out.Commits, web.Commit{SHA: f[0], Author: f[1], At: at, Subject: f[3]})
		}
	}

	return nil
}

// diffBase is the pushed tip for a round, else the fork from origin's default branch.
func diffBase(ctx context.Context, wt, scope, pushed string) (string, error) {
	if scope != scopeBranch {
		return pushed, nil
	}

	base, err := proc.Git(ctx, wt, "merge-base", "refs/remotes/origin/HEAD", "HEAD")
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(base), nil
}

// taskParts fills the stage, the parts, the planner's and the task's expert cost, and the design waiting for the user.
func (d desk) taskParts(ctx context.Context, out *web.TaskDetail) error {
	var err error

	if out.Stage, err = d.p.tasks.Stage(ctx, out.Key); err != nil {
		return err
	}

	if out.Parts, err = d.p.tracker.TaskParts(ctx, out.Key); err != nil {
		return err
	}

	planner, err := d.p.sessions.Launches().ByTask(ctx, out.Key, string(session.KindPlanner))
	if err != nil {
		return err
	}

	out.Planner.Steps = len(planner)
	for k := range planner {
		out.Planner.Tokens += planner[k].Tokens
		out.Planner.Minutes += planner[k].Minutes
	}

	if out.Experts, err = d.p.tracker.TaskExperts(ctx, out.Key); err != nil {
		return err
	}

	design, diff, err := d.p.tasks.PendingDesign(ctx, out.Key)
	if errors.Is(err, tasks.ErrNoDesign) {
		return nil
	}

	if err != nil {
		return err
	}

	view := pendingView(design, &diff)
	out.Design = &view

	return nil
}

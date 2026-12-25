package mrwatch

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"patrol/internal/card"
	"patrol/internal/forge"
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/store"
)

const (
	shaShort = 10
)

type (
	Watcher struct {
		paths  *paths.Paths
		cards  *card.Cards
		gitlab forge.Forge
		repo   *Repository
		db     *sql.DB
		pilot  Pilot
		now    func() time.Time
		// noReview says whether a repo's MRs need no approval; nil: none does.
		noReview func(repo string) bool

		// own maps an MR url to the head patrol's own rebase made.
		own map[string]string
		// resolved maps an MR url to the head of patrol's last conflict rebase.
		resolved map[string]string
		ownMu    sync.Mutex

		// keep and pilotWait are how long a seen event stays and the follow-up of one event may run; zero takes the defaults.
		keep, pilotWait time.Duration
	}

	Output struct {
		Tasks []TaskOut `json:"tasks"`
		MRs   []MROut   `json:"mrs"`
		// All is every MR checked, as fetched.
		All []MR `json:"-"`
	}

	// Pilot acts on an MR's events before they are stored and returns the ones left for the planner.
	Pilot interface {
		Handle(ctx context.Context, m *MR, events []Event) []Event
	}

	TaskOut struct {
		Key     string   `json:"key"`
		Summary string   `json:"summary"`
		Events  []string `json:"events"`
		Pending []string `json:"pending"`
		Fresh   []string `json:"fresh"`
		// PendingAt and FreshAt hold the unix time of each text above, FreshID the event id.
		PendingAt []int64 `json:"pending_at"`
		FreshAt   []int64 `json:"fresh_at"`
		FreshID   []int64 `json:"fresh_id"`
		Rollout   int     `json:"rollout"`
	}

	//nolint:tagliatelle // cmux sidebar wire format
	MROut struct {
		URL      string  `json:"url"`
		Name     string  `json:"name"`
		Title    string  `json:"title"`
		Key      string  `json:"key"`
		Repo     string  `json:"repo,omitempty"`
		Badge    string  `json:"badge"`
		Draft    bool    `json:"draft"`
		Pipeline *string `json:"pipeline"`
		// PipelineURL is the head pipeline's page on GitLab.
		PipelineURL string `json:"pipelineUrl"`
		Ready       bool   `json:"ready"`
		Rebase      bool   `json:"rebase"`
		Behind      int    `json:"behind"`
		Approvals   int    `json:"approvals"`
		Threads     int    `json:"threads"`
		// Reviewers are the MR's reviewers on GitLab, as the last poll saw them.
		Reviewers []string `json:"reviewers"`
		// ReviewerPick are the usernames the row offers as reviewers.
		ReviewerPick []string `json:"reviewer_pick"`
		// MergeStatus is GitLab's detailed merge status; Unresolved counts the threads still unresolved.
		MergeStatus string `json:"mergeStatus"`
		Unresolved  int    `json:"unresolved"`
		// SHA is the head a merge from the sidebar requires.
		SHA string `json:"sha"`
		// Tags, Stage and StageWait: a merge also tags; the pipeline can deploy to stage; Stage waits for the head pipeline.
		Tags bool `json:"tags"`
		// NextTag and NextMinor are the tags a merge would offer, the next patch and the next minor.
		NextTag    string `json:"nextTag,omitempty"`
		NextMinor  string `json:"nextMinor,omitempty"`
		Stage      bool   `json:"stage"`
		StageWait  bool   `json:"stageWait"`
		ProjectID  int    `json:"-"`
		PipelineID int64  `json:"-"`
		// Branch and PipelineSHA name the rollout a stage deploy of the head pipeline opens.
		Branch      string `json:"-"`
		PipelineSHA string `json:"-"`
		// NoReview marks an MR of a repo that needs no approval.
		NoReview bool `json:"-"`
		// Unapproved marks an MR that lost its approval and has none.
		Unapproved bool `json:"-"`
	}

	target struct {
		card.Row

		Key string
	}
)

const pilotTimeout = 2 * time.Minute

var (
	botAuthor = regexp.MustCompile(`^(project|group)_\d+_bot_`)
)

func New(p *paths.Paths, c *card.Cards, gl forge.Forge, repo *Repository, db *sql.DB) *Watcher {
	return &Watcher{paths: p, cards: c, gitlab: gl, repo: repo, db: db, now: time.Now,
		own: map[string]string{}, resolved: map[string]string{}}
}

// SetNoReview sets the check of a repo whose MRs need no approval; nil: none does.
func (w *Watcher) SetNoReview(fn func(repo string) bool) { w.noReview = fn }

// Own records sha as the head patrol's own rebase made on the MR, so its arrival raises no foreign-commits event.
func (w *Watcher) Own(url, sha string) {
	w.ownMu.Lock()
	defer w.ownMu.Unlock()

	w.own[url] = sha
}

// Owns tells whether sha is the head recorded by Own for the MR.
func (w *Watcher) Owns(url, sha string) bool {
	w.ownMu.Lock()
	defer w.ownMu.Unlock()

	return sha != "" && w.own[url] == sha
}

// Resolved records sha as the head patrol pushed after resolving the conflicts of the MR's rebase.
func (w *Watcher) Resolved(url, sha string) {
	w.ownMu.Lock()
	defer w.ownMu.Unlock()

	w.resolved[url] = sha
}

// Resolves tells whether sha is the head recorded by Resolved for the MR.
func (w *Watcher) Resolves(url, sha string) bool {
	w.ownMu.Lock()
	defer w.ownMu.Unlock()

	return sha != "" && w.resolved[url] == sha
}

// Tune sets how long a seen event stays, how long the events of a task with no row yet stay, and how long the
// follow-up of one event may run; a zero takes the default.
func (w *Watcher) Tune(keep, goneGrace, pilotWait time.Duration) *Watcher {
	w.keep, w.pilotWait = keep, pilotWait
	w.repo.WithGoneGrace(goneGrace)

	return w
}

// Notify queues an event for the task's planner that no MR raised; an info one only shows on the page.
func (w *Watcher) Notify(ctx context.Context, key, text string, action bool) error {
	_, err := w.db.ExecContext(ctx, `INSERT INTO mr_event (task_key, text, action, at) VALUES (?, ?, ?, ?)`,
		key, text, action, w.now().Unix())
	if err != nil {
		return fmt.Errorf("notify %s: %w", key, err)
	}

	return nil
}

func (w *Watcher) SetPilot(p Pilot) {
	w.pilot = p
}

func (w *Watcher) Clear(ctx context.Context, key string) error {
	return w.repo.Clear(ctx, key, w.now())
}

func (w *Watcher) Seen(ctx context.Context, key string, upTo int64) error {
	return w.repo.Seen(ctx, key, upTo, w.now())
}

// History is the task's MR news, seen or not, oldest first.
func (w *Watcher) History(ctx context.Context, key string) ([]Stamped, error) {
	return w.repo.History(ctx, key)
}

// Run checks every MR in a card's repo table and every open MR of mine, and records what changed since the last run.
func (w *Watcher) Run(ctx context.Context) (*Output, error) {
	cards, err := w.cards.Load(ctx)
	if err != nil {
		return nil, err
	}

	me, err := w.gitlab.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}

	targets, err := w.targets(ctx, cards)
	if err != nil {
		return nil, err
	}

	fetched, errs := w.fetchAll(ctx, targets, me)

	var (
		mrs  []MR
		keep []string
	)

	for i, m := range fetched {
		if m != nil {
			mrs = append(mrs, *m)
		} else {
			keep = append(keep, targets[i].URL)
		}
	}

	if len(keep) == len(targets) && len(targets) > 0 {
		return nil, errors.Join(errs...)
	}

	runEvents, err := w.record(ctx, mrs, keep)
	if err != nil {
		return nil, err
	}

	out, err := w.output(ctx, cards, mrs, runEvents)

	return out, errors.Join(errors.Join(errs...), err)
}

// Fetch reads the task's MRs without recording anything, for a planner that checks them itself.
func (w *Watcher) Fetch(ctx context.Context, key string) ([]MR, error) {
	cards, err := w.cards.Load(ctx)
	if err != nil {
		return nil, err
	}

	me, err := w.gitlab.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}

	targets, err := w.targets(ctx, cards)
	if err != nil {
		return nil, err
	}

	out := []MR{}

	for _, t := range targets {
		if t.Key != key {
			continue
		}

		m, err := w.fetch(ctx, &t, me)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", t.URL, err)
		}

		out = append(out, *m)
	}

	return out, nil
}

// fetchAll fetches the targets in parallel; one MR that fails to load keeps its last snapshot and leaves the others to
// this run.
func (w *Watcher) fetchAll(ctx context.Context, targets []target, me string) ([]*MR, []error) {
	fetched := make([]*MR, len(targets))
	errs := make([]error, len(targets))

	var g errgroup.Group

	g.SetLimit(w.gitlab.Parallel())

	for i, t := range targets {
		g.Go(func() error {
			fetched[i], errs[i] = w.fetch(ctx, &t, me)
			if errs[i] != nil {
				errs[i] = fmt.Errorf("%s: %w", t.URL, errs[i])
			}

			return nil
		})
	}

	_ = g.Wait()

	return fetched, errs
}

func (w *Watcher) targets(ctx context.Context, cards []card.Card) ([]target, error) {
	var out []target

	seen := map[string]bool{}

	for i := range cards {
		c := &cards[i]

		for _, r := range c.Rows {
			// Bitbucket PRs and other hosts' MRs are links only.
			if !strings.HasPrefix(r.URL, "https://"+w.gitlab.Host()+"/") || !strings.Contains(r.URL, "/-/merge_requests/") {
				continue
			}

			if !seen[r.URL] {
				seen[r.URL] = true
				out = append(out, target{Row: r, Key: c.Key})
			}
		}
	}

	mine, err := w.gitlab.MyOpenMRs(ctx)
	if err != nil {
		return nil, err
	}

	// An MR missing from the tables belongs to the card whose key is the longest prefix of its branch.
	for i := range mine {
		m := &mine[i]

		if !seen[m.WebURL] {
			seen[m.WebURL] = true
			out = append(out, target{URL: m.WebURL, Key: card.KeyOfBranch(cards, m.SourceBranch)})
		}
	}

	return out, nil
}

func (w *Watcher) fetch(ctx context.Context, t *target, me string) (*MR, error) {
	mr, err := w.gitlab.MR(ctx, t.URL)
	if err != nil {
		return nil, err
	}

	approvals, err := w.gitlab.Approvals(ctx, t.URL)
	if err != nil {
		return nil, err
	}

	discussions, err := w.gitlab.Discussions(ctx, t.URL)
	if err != nil {
		return nil, err
	}

	branch := t.Branch
	if branch == "" {
		branch = mr.SourceBranch
	}

	m := &MR{
		URL:         t.URL,
		Key:         t.Key,
		Repo:        t.Repo,
		NoReview:    w.noReview != nil && w.noReview(t.Repo),
		Branch:      branch,
		Local:       w.localTip(ctx, t.Repo, t.Branch),
		Title:       mr.Title,
		State:       mr.State,
		Draft:       mr.Draft,
		MergeStatus: mr.DetailedMergeStatus,
		Behind:      mr.DivergedCommitsCount,
		SHA:         mr.SHA[:min(len(mr.SHA), shaShort)],
		FullSHA:     mr.SHA,
		MergeSHA:    firstOf(mr.MergeCommitSHA, mr.SquashCommitSHA),
		ProjectID:   mr.ProjectID,
		ApprovedBy:  []string{},
		Reviewers:   make([]string, 0, len(mr.Reviewers)),
	}

	for _, u := range mr.Reviewers {
		m.Reviewers = append(m.Reviewers, u.Username)
	}

	m.Todo, m.Waiting = todo(discussions, me)
	m.Unresolved = unresolved(discussions)

	if mr.HeadPipeline != nil {
		m.Pipeline, m.PipelineID, m.PipelineSHA = &mr.HeadPipeline.Status, mr.HeadPipeline.ID, mr.HeadPipeline.SHA
		m.PipelineURL = mr.HeadPipeline.WebURL
	}

	for _, a := range approvals.ApprovedBy {
		m.ApprovedBy = append(m.ApprovedBy, a.User.Username)
	}

	return m, nil
}

// todo lists the threads that wait for me and the first note ids of those that wait for their author.
func todo(discussions []forge.Discussion, me string) (pending []Thread, waits []int64) {
	return OpenThreads(discussions, me), waiting(discussions, me)
}

// unresolved counts the discussions whose first note is resolvable and not resolved.
func unresolved(discussions []forge.Discussion) int {
	n := 0

	for k := range discussions {
		if unresolvedThread(&discussions[k]) {
			n++
		}
	}

	return n
}

// OpenThreads is the unresolved threads whose last note is not mine, and the general discussions whose last note is
// someone else's and newer than my last general one.
func OpenThreads(discussions []forge.Discussion, me string) []Thread {
	replied := lastGeneral(discussions, me)

	out := []Thread{}

	for k := range discussions {
		d := &discussions[k]

		last := lastNote(d)
		if last == nil || last.Author.Username == me {
			continue
		}

		if unresolvedThread(d) || general(d) && last.CreatedAt > replied {
			out = append(out, thread(d, last))
		}
	}

	return out
}

// waiting is the first note ids of the unresolved threads whose last note is mine.
func waiting(discussions []forge.Discussion, me string) []int64 {
	out := []int64{}

	for k := range discussions {
		d := &discussions[k]

		if last := lastNote(d); last != nil && unresolvedThread(d) && last.Author.Username == me {
			out = append(out, d.Notes[0].ID)
		}
	}

	return out
}

// lastGeneral is when I last wrote a note in a general discussion.
func lastGeneral(discussions []forge.Discussion, me string) string {
	replied := ""

	for k := range discussions {
		d := &discussions[k]
		if !general(d) {
			continue
		}

		for _, n := range d.Notes {
			if !n.System && n.Author.Username == me && n.CreatedAt > replied {
				replied = n.CreatedAt
			}
		}
	}

	return replied
}

func unresolvedThread(d *forge.Discussion) bool {
	return len(d.Notes) > 0 && d.Notes[0].Resolvable && !d.Notes[0].Resolved
}

// general says nobody can resolve the discussion: a comment on the MR as a whole.
func general(d *forge.Discussion) bool {
	return len(d.Notes) > 0 && !d.Notes[0].Resolvable && !d.Notes[0].System
}

// lastNote is the discussion's newest note, nil for none: GitLab adds system notes of a push to a diff thread, and a
// bot's note in a general discussion is no reply.
func lastNote(d *forge.Discussion) *forge.Note {
	for k := range slices.Backward(d.Notes) {
		n := &d.Notes[k]
		if !n.System && (!general(d) || !botAuthor.MatchString(n.Author.Username)) {
			return n
		}
	}

	return nil
}

// thread is the discussion with last as its last note; its body holds no system note.
func thread(d *forge.Discussion, last *forge.Note) Thread {
	first := d.Notes[0]

	t := Thread{ID: first.ID, Note: last.ID, Discussion: d.ID, Last: last.Author.Username}
	if first.Position != nil {
		t.Path, t.Line = first.Position.NewPath, first.Position.NewLine
	}

	var notes []string

	for _, n := range d.Notes {
		if !n.System {
			notes = append(notes, n.Author.Username+": "+n.Body)
		}
	}

	t.Body = strings.Join(notes, "\n---\n")

	return t
}

func (w *Watcher) localTip(ctx context.Context, repo, branch string) string {
	if repo == "" || branch == "" {
		return ""
	}

	out, err := proc.Git(ctx, filepath.Join(w.paths.Repos, repo), "rev-parse", "-q", "--verify", "--short=10", "refs/heads/"+branch)
	if err != nil {
		return ""
	}

	return out
}

// record turns what changed since the last run into events, lets the pilot act on them, and stores events and
// snapshots in one transaction; it returns the events by task.
func (w *Watcher) record(ctx context.Context, mrs []MR, keep []string) (map[string][]string, error) {
	now := w.now()

	prev, err := w.repo.Snapshots(ctx)
	if err != nil {
		return nil, err
	}

	empty, err := w.repo.Empty(ctx)
	if err != nil {
		return nil, err
	}

	events := w.events(ctx, mrs, prev, empty)

	// The pilot may have used up the job's deadline; what it did must still be recorded.
	ctx = context.WithoutCancel(ctx)

	out := map[string][]string{}

	err = store.Tx(ctx, w.db, func(ctx context.Context, tx *sql.Tx) error {
		for i := range mrs {
			m := &mrs[i]

			if aerr := w.repo.AddEvents(ctx, tx, m, events[i], now); aerr != nil {
				return aerr
			}

			for _, e := range events[i] {
				out[m.Key] = append(out[m.Key], e.Text)
			}
		}

		if rerr := w.repo.ReplaceSnapshots(ctx, tx, mrs, keep); rerr != nil {
			return rerr
		}

		return w.repo.Prune(ctx, tx, now, cmp.Or(w.keep, EventRetention))
	})
	if err != nil {
		return nil, err
	}

	return out, nil
}

// events compares each task's MR with its last snapshot and lets the pilot act on the result.
func (w *Watcher) events(ctx context.Context, mrs []MR, prev map[string]Snapshot, empty bool) [][]Event {
	events := make([][]Event, len(mrs))

	for i := range mrs {
		var p *Snapshot
		if s, ok := prev[mrs[i].URL]; ok {
			p = &s
		} else if !empty {
			// Open threads and a pipeline that finished before the first sight still report; approvals do not.
			s := mrs[i].Snapshot()
			s.Pipeline, s.Todo = nil, nil
			p = &s
		}

		if p != nil && len(mrs[i].ApprovedBy) == 0 {
			mrs[i].Unapproved = slices.Concat(p.Unapproved, p.ApprovedBy)
		}

		if mrs[i].Key == "" {
			continue
		}

		mrs[i].Own = w.Owns(mrs[i].URL, mrs[i].FullSHA)
		mrs[i].Resolved = w.Resolves(mrs[i].URL, mrs[i].FullSHA)
		events[i] = mrs[i].Events(p)

		if w.pilot != nil {
			pctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cmp.Or(w.pilotWait, pilotTimeout))
			events[i] = w.pilot.Handle(pctx, &mrs[i], events[i])

			cancel()
		}
	}

	return events
}

func (w *Watcher) output(ctx context.Context, cards []card.Card, mrs []MR, runEvents map[string][]string) (*Output, error) {
	pending, err := w.repo.Pending(ctx)
	if err != nil {
		return nil, err
	}

	fresh, err := w.repo.Fresh(ctx)
	if err != nil {
		return nil, err
	}

	rollout := rollouts(cards)

	out := &Output{Tasks: []TaskOut{}, MRs: []MROut{}, All: mrs}
	summary := map[string][]string{}

	var keys, pick []string

	if w.gitlab != nil {
		pick = w.gitlab.ShipReviewers()
	}

	for _, m := range mrs { //nolint:gocritic // copy is intended
		if m.Key != "" {
			if !slices.Contains(keys, m.Key) {
				keys = append(keys, m.Key)
			}

			if m.State == StateOpened || m.State == StateMerged {
				summary[m.Key] = append(summary[m.Key], m.Name()+" "+m.Badge())
			}
		}

		if m.State == StateOpened {
			out.MRs = append(out.MRs, MROut{
				URL: m.URL, Name: m.Name(), Title: m.Title, Key: m.Key, Repo: m.Repo, Badge: m.Badge(), Draft: m.Draft,
				Pipeline: m.Pipeline, PipelineURL: m.PipelineURL, Ready: m.Ready(),
				Rebase: m.NeedRebase(), Behind: m.Behind, Approvals: len(m.ApprovedBy),
				Threads: len(m.Todo), Reviewers: m.Reviewers, MergeStatus: m.MergeStatus, Unresolved: m.Unresolved, SHA: m.FullSHA,
				ProjectID: m.ProjectID, PipelineID: m.PipelineID,
				Branch: m.Branch, PipelineSHA: m.PipelineSHA, ReviewerPick: pick, NoReview: m.NoReview,
				Unapproved: len(m.Unapproved) > 0,
			})
		}
	}

	// Events outlive their MRs: a task whose MRs all merged still hears of its rollout.
	keys = withEventKeys(keys, pending, fresh)

	slices.Sort(keys)

	for _, k := range keys {
		pt, pa, _ := split(pending[k])
		ft, fa, fi := split(fresh[k])

		out.Tasks = append(out.Tasks, TaskOut{
			Key: k, Summary: strings.Join(summary[k], " · "), Events: nonNil(runEvents[k]),
			Pending: nonNil(pt), Fresh: nonNil(ft), PendingAt: pa, FreshAt: fa, FreshID: fi, Rollout: rollout[k],
		})
	}

	return out, nil
}

func rollouts(cards []card.Card) map[string]int {
	rollout := map[string]int{}

	for i := range cards {
		c := &cards[i]

		rollout[c.Key] = c.Rollout
	}

	return rollout
}

func withEventKeys(keys []string, all ...map[string][]Stamped) []string {
	for _, events := range all {
		for k := range events {
			if !slices.Contains(keys, k) {
				keys = append(keys, k)
			}
		}
	}

	return keys
}

// DropSeen removes the fresh events up to id, all of them when upTo is 0.
func (t *TaskOut) DropSeen(upTo int64) {
	var out TaskOut

	for i, id := range t.FreshID {
		if upTo != 0 && id > upTo {
			out.Fresh, out.FreshAt, out.FreshID = append(out.Fresh, t.Fresh[i]), append(out.FreshAt, t.FreshAt[i]), append(out.FreshID, id)
		}
	}

	t.Fresh, t.FreshAt, t.FreshID = nonNil(out.Fresh), nonNil(out.FreshAt), nonNil(out.FreshID)
}

func split(es []Stamped) (texts []string, at, ids []int64) {
	for _, e := range es {
		texts, at, ids = append(texts, e.Text), append(at, e.At), append(ids, e.ID)
	}

	return texts, at, ids
}

func firstOf(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}

	return ""
}

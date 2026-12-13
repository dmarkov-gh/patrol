package tasks

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"patrol/internal/card"
	"patrol/internal/forge"
	"patrol/internal/journal"
	"patrol/internal/mrwatch"
	"patrol/internal/paths"
	"patrol/internal/tasktracker"
)

const prose = `<two to five lines: the goal in your own words, merged from Jira and the user's description>

## Scope

In: <what the task changes>
Done when: <the observable result>

## Done
`

var (
	ErrTitle    = errors.New("a NOTASK card needs a title")
	ErrTemplate = errors.New("the card's Scope is still the template")
	ErrNoGitlab = errors.New("no GitLab client")
	ErrLink     = errors.New("cannot link the MR")
)

// Written refuses a card whose Scope was never filled in.
func (t *Tasks) Written(key string) error {
	data, err := os.ReadFile(t.cardPath(key))
	if err != nil {
		return fmt.Errorf("read card: %w", err)
	}

	if templated(string(data)) {
		return fmt.Errorf("%s: %w", key, ErrTemplate)
	}

	return nil
}

func templated(text string) bool {
	return strings.Contains(text, "In: <what the task changes>")
}

// Adopted is a worktree or MR of the key filed as a part of its card; State and URL are empty for a bare worktree.
type Adopted struct {
	Repo, Branch, URL, State string
}

// NewCard creates the task's card from Jira, or from title for a NOTASK key; title overrides the Jira summary.
// It adopts the key's worktrees and MRs and returns them; a task.md without a card row keeps its prose and holds the task.
func (t *Tasks) NewCard(ctx context.Context, key, title string) (*tasktracker.Detail, []Adopted, error) {
	if _, err := t.cards.Read(ctx, key); err == nil {
		return nil, nil, fmt.Errorf("%s exists", t.cards.File(key))
	}

	_, statErr := os.Stat(t.cards.File(key))
	adopting := statErr == nil

	if adopting && title == "" {
		title = t.cards.OldTitle(key)
	}

	c := card.Card{Key: key, Title: title, Status: t.cards.Tracker().Statuses.Start}

	var d *tasktracker.Detail

	if card.IsNoTask(key) {
		if title == "" {
			return nil, nil, ErrTitle
		}
	} else {
		var err error

		if d, err = fromJira(ctx, t.taskTracker, &c); err != nil {
			return nil, nil, err
		}
	}

	err := t.cards.Create(ctx, &c, prose)
	if err != nil {
		return nil, nil, err
	}

	logged := "created"

	if adopting {
		logged = "adopted"

		err = t.SetHold(ctx, key, "adopted from an existing task.md: lift the hold when the parts are checked", "patrol")
		if err != nil {
			return nil, nil, err
		}
	}

	found := t.adopt(ctx, key)

	t.commitWarn(ctx, key, "Add "+key+" card")
	t.takeInProgress(ctx, key)

	return d, found, t.Log(ctx, key, "card", logged)
}

// Adopt files the key's worktrees and MRs missing from its card as parts and commits the card; the hold stays as it is.
func (t *Tasks) Adopt(ctx context.Context, key string) []Adopted {
	c, err := t.cards.Read(ctx, key)
	if err != nil {
		if !errors.Is(err, card.ErrNoCard) {
			fmt.Fprintf(t.errOut(), "patrol: %s: adopt: %v\n", key, err)
		}

		return nil
	}

	repos, err := t.paths.Checkouts()
	if err != nil {
		fmt.Fprintf(t.errOut(), "patrol: %s: list checkouts: %v\n", key, err)
	}

	var mrs []forge.MergeRequest

	if t.gitlab != nil {
		if mrs, err = t.gitlab.MyMRsFor(ctx, key); err != nil {
			fmt.Fprintf(t.errOut(), "patrol: %s: look up MRs: %v\n", key, err)

			return nil
		}
	}

	rules, err := t.adoptRulesOf(ctx, key, &c, repos)
	if err != nil {
		fmt.Fprintf(t.errOut(), "patrol: %s: adopt: %v\n", key, err)

		return nil
	}

	found := t.adoptWorktrees(ctx, key, repos, rules.skip)
	found = t.adoptMRList(ctx, key, repos, mrs, found, rules.accept)

	if len(found) == 0 {
		return nil
	}

	t.commitWarn(ctx, key, "Adopt parts of "+key)

	return found
}

// LinkMR files the part of repo and branch with the MR at mrURL, which adoption missed; it stores no spec and leaves
// the hold as it is. A row already holding that MR changes nothing.
func (t *Tasks) LinkMR(ctx context.Context, key, repo, branch, mrURL string) (Adopted, error) {
	a := Adopted{Repo: repo, Branch: branch}

	m, err := t.lookupMR(ctx, repo, branch, mrURL)
	if err != nil {
		return a, err
	}

	c, err := t.cards.Read(ctx, key)
	if err != nil {
		return a, err
	}

	same, err := heldMR(&c, repo, branch, m.WebURL)
	if err != nil {
		return a, err
	}

	if same != nil {
		a.URL, a.State = same.URL, same.State

		return a, nil
	}

	row, ok := mrRow(m, repo)
	if !ok {
		return a, fmt.Errorf("%w: %s is %s", ErrLink, m.WebURL, m.State)
	}

	if serr := t.cards.SetRow(ctx, key, &row); serr != nil {
		return a, serr
	}

	a.URL, a.State = m.WebURL, row.State
	t.logAdopted(ctx, key, &a)
	t.commitWarn(ctx, key, "Link "+repo+" "+branch+" in "+key)

	return a, nil
}

// lookupMR is the MR at mrURL when its source branch is branch and repo is the checkout of its project.
func (t *Tasks) lookupMR(ctx context.Context, repo, branch, mrURL string) (*forge.MergeRequest, error) {
	if t.gitlab == nil {
		return nil, ErrNoGitlab
	}

	m, err := t.gitlab.MR(ctx, mrURL)
	if err != nil {
		return nil, fmt.Errorf("look up %s: %w", mrURL, err)
	}

	if m.SourceBranch != branch {
		return nil, fmt.Errorf("%w: %s has source branch %q, not %q", ErrLink, mrURL, m.SourceBranch, branch)
	}

	if repoOfProject(t.origins(ctx, []string{repo}), projectOf(m.WebURL)) != repo {
		return nil, fmt.Errorf("%w: no checkout for %s", ErrLink, m.WebURL)
	}

	return m, nil
}

// heldMR is the card's row of repo and branch when it already holds the MR at mrURL; an error when it holds another.
func heldMR(c *card.Card, repo, branch, mrURL string) (*card.Row, error) {
	rows := slices.Concat(c.Worktrees, c.Done)

	at := slices.IndexFunc(rows, func(r card.Row) bool { return r.Repo == repo && r.Branch == branch })
	if at < 0 || rows[at].URL == "" {
		return nil, nil //nolint:nilnil // no row, or a bare one, holds no MR
	}

	if rows[at].URL != mrURL {
		return nil, fmt.Errorf("%w: %s %s already holds %s", ErrLink, repo, branch, rows[at].URL)
	}

	return &rows[at], nil
}

// adoptRules is what an existing card knows: its rows, the rows ForgetRow removed and the worktrees on disk ("repo branch").
type adoptRules struct {
	rows           []card.Row
	forgot, onDisk map[string]bool
}

func (t *Tasks) adoptRulesOf(ctx context.Context, key string, c *card.Card, repos []string) (*adoptRules, error) {
	events, err := journal.List(ctx, t.db, &journal.Query{Task: key, Kinds: []string{"worktree"}})
	if err != nil {
		return nil, fmt.Errorf("list journal: %w", err)
	}

	r := &adoptRules{rows: slices.Concat(c.Worktrees, c.Done), forgot: map[string]bool{}, onDisk: map[string]bool{}}

	for i := range events {
		if rest, ok := strings.CutPrefix(events[i].Text, "forgot "); ok {
			r.forgot[rest] = true
		}
	}

	for _, w := range worktreesOf(repos, t.paths, key) {
		r.onDisk[w.Repo+" "+w.Branch] = true
	}

	return r, nil
}

func (r *adoptRules) skip(repo, branch string) bool {
	return slices.ContainsFunc(r.rows, func(row card.Row) bool { return row.Repo == repo && row.Branch == branch })
}

// accept: a bare open part takes only an opened MR; a removed row takes none unless its worktree is back.
func (r *adoptRules) accept(repo string, m *forge.MergeRequest) bool {
	at := slices.IndexFunc(r.rows, func(row card.Row) bool { return row.Repo == repo && row.Branch == m.SourceBranch })
	if at < 0 {
		pair := repo + " " + m.SourceBranch

		return r.onDisk[pair] || !r.forgot[pair]
	}

	return r.rows[at].URL == "" && r.rows[at].State == card.Open && m.State == mrwatch.StateOpened
}

// adopt puts the key's worktrees on disk and its MRs of any state into a new card; a failure only warns.
func (t *Tasks) adopt(ctx context.Context, key string) []Adopted {
	repos, err := t.paths.Checkouts()
	if err != nil {
		fmt.Fprintf(t.errOut(), "patrol: %s: list checkouts: %v\n", key, err)
	}

	found := t.adoptWorktrees(ctx, key, repos, nil)

	if t.gitlab == nil {
		return found
	}

	mrs, err := t.gitlab.MyMRsFor(ctx, key)
	if err != nil {
		fmt.Fprintf(t.errOut(), "patrol: %s: look up MRs: %v\n", key, err)

		return found
	}

	return t.adoptMRList(ctx, key, repos, mrs, found, nil)
}

// worktreesOf is the key's worktrees on disk in repos.
func worktreesOf(repos []string, p *paths.Paths, key string) []Adopted {
	var out []Adopted

	for _, repo := range repos {
		R, err := p.Repo(repo)
		if err != nil {
			continue
		}

		dirs, _ := os.ReadDir(filepath.Join(R, ".claude", "worktrees"))
		for _, d := range dirs {
			if d.IsDir() && ofKey(d.Name(), key) {
				out = append(out, Adopted{Repo: repo, Branch: d.Name()})
			}
		}
	}

	return out
}

// adoptWorktrees sets a bare row for each worktree of the key on disk that skip, when set, does not refuse.
func (t *Tasks) adoptWorktrees(ctx context.Context, key string, repos []string, skip func(repo, branch string) bool) []Adopted {
	var found []Adopted

	for _, w := range worktreesOf(repos, t.paths, key) {
		if skip != nil && skip(w.Repo, w.Branch) {
			continue
		}

		if err := t.cards.SetRow(ctx, key, &card.Row{Repo: w.Repo, Branch: w.Branch}); err != nil {
			fmt.Fprintf(t.errOut(), "patrol: %s: adopt %s %s: %v\n", key, w.Repo, w.Branch, err)

			continue
		}

		found = append(found, w)
		t.logAdopted(ctx, key, &found[len(found)-1])
	}

	return found
}

// adoptMRList sets a row for each MR in the checkout of its project that accept, when set, takes; the first MR of a branch wins.
func (t *Tasks) adoptMRList(ctx context.Context, key string, repos []string, mrs []forge.MergeRequest, found []Adopted,
	accept func(repo string, m *forge.MergeRequest) bool,
) []Adopted {
	origins := t.origins(ctx, repos)

	for i := range mrs {
		found = t.adoptMR(ctx, key, origins, &mrs[i], found, accept)
	}

	return found
}

func (t *Tasks) adoptMR(ctx context.Context, key string, origins []checkoutOrigin, m *forge.MergeRequest, found []Adopted,
	accept func(repo string, m *forge.MergeRequest) bool,
) []Adopted {
	repo := repoOfProject(origins, projectOf(m.WebURL))
	if repo == "" {
		fmt.Fprintf(t.errOut(), "patrol: %s: no checkout for %s\n", key, m.WebURL)

		return found
	}

	if accept != nil && !accept(repo, m) {
		return found
	}

	at := slices.IndexFunc(found, func(a Adopted) bool { return a.Repo == repo && a.Branch == m.SourceBranch })
	if at >= 0 && found[at].URL != "" {
		return found
	}

	row, ok := mrRow(m, repo)
	if !ok {
		return found
	}

	if err := t.cards.SetRow(ctx, key, &row); err != nil {
		fmt.Fprintf(t.errOut(), "patrol: %s: adopt %s: %v\n", key, m.WebURL, err)

		return found
	}

	if at < 0 {
		found = append(found, Adopted{Repo: repo, Branch: m.SourceBranch})
		at = len(found) - 1
	}

	found[at].URL, found[at].State = m.WebURL, row.State
	t.logAdopted(ctx, key, &found[at])

	return found
}

// mrRow is the card row of an MR; false for a state a card has no row for.
func mrRow(m *forge.MergeRequest, repo string) (card.Row, bool) {
	row := card.Row{Repo: repo, Branch: m.SourceBranch, URL: m.WebURL}

	switch m.State {
	case mrwatch.StateOpened:
		row.State = card.Open
	case mrwatch.StateMerged:
		row.State, row.MergeSHA = card.Merged, cmp.Or(m.MergeCommitSHA, m.SquashCommitSHA)
	case mrwatch.StateClosed:
		row.State = card.Closed
	default:
		return row, false
	}

	return row, true
}

func (t *Tasks) logAdopted(ctx context.Context, key string, a *Adopted) {
	text := strings.TrimSpace(a.Repo + " " + a.Branch + " " + a.State + " " + a.URL)
	if err := t.Log(ctx, key, "adopt", text); err != nil {
		fmt.Fprintf(t.errOut(), "patrol: %s: log adopt: %v\n", key, err)
	}
}

func ofKey(branch, key string) bool {
	return branch == key || strings.HasPrefix(branch, key+"-")
}

// checkoutOrigin is a checkout and its origin URL without the .git suffix.
type checkoutOrigin struct{ repo, remote string }

// origins reads each checkout's origin once, in repos order; a checkout without one is left out.
func (t *Tasks) origins(ctx context.Context, repos []string) []checkoutOrigin {
	var out []checkoutOrigin

	for _, repo := range repos {
		R, err := t.paths.Repo(repo)
		if err != nil {
			continue
		}

		remote, err := git(ctx, R, "remote", "get-url", "origin")
		if err != nil {
			continue
		}

		out = append(out, checkoutOrigin{repo, strings.TrimSuffix(strings.TrimSpace(remote), ".git")})
	}

	return out
}

// repoOfProject is the first checkout whose origin is the GitLab project; empty when none.
func repoOfProject(origins []checkoutOrigin, project string) string {
	for _, o := range origins {
		if strings.HasSuffix(o.remote, "/"+project) || strings.HasSuffix(o.remote, ":"+project) {
			return o.repo
		}
	}

	return ""
}

// projectOf is the project path of an MR URL.
func projectOf(mrURL string) string {
	u, err := url.Parse(mrURL)
	if err != nil {
		return ""
	}

	project, _, _ := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/-/")

	return project
}

// fromJira fills the card's status, empty title and epic from its Jira issue.
func fromJira(ctx context.Context, tt tasktracker.Tracker, c *card.Card) (*tasktracker.Detail, error) {
	d, err := tasktracker.Get(ctx, tt, c.Key)
	if err != nil {
		return nil, err
	}

	c.Status = d.Status
	if c.Title == "" {
		c.Title = d.Summary
	}

	if d.ParentEpic {
		c.Epic, c.EpicTitle = d.Parent, d.ParentSummary
	}

	return d, nil
}

package repositories

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"patrol/sdk"
	"patrol/sdk/page"
	"patrol/sdk/paths"
	"patrol/sdk/proc"
	"patrol/sdk/repos"
	"patrol/sdk/tracker"
)

const (
	repoWalkParallel = 4
	repoReadTimeout  = 30 * time.Second
	repoEntriesKey   = "repos-file"
)

// The owners a worktree can have.
const (
	ownerTask   = "task"
	ownerPart   = "part"
	ownerIssue  = "issue"
	ownerReview = "review"
)

var issueLane = regexp.MustCompile(`^i(\d+)$`)

type worktreeOwner struct{ owner, ref, task string }

func (r *Repositories) entriesPath() string {
	return filepath.Join(r.c.Paths.Local, repos.EntriesFile)
}

// repoNames lists `patrol` first, then the checkouts sorted, without `.` or a second `patrol`.
func repoNames(checkouts []string) []string {
	names := make([]string, 0, len(checkouts)+1)

	for _, c := range checkouts {
		if c != "." && c != selfRepo {
			names = append(names, c)
		}
	}

	slices.Sort(names)

	return append([]string{selfRepo}, names...)
}

// refresh reads each checkout and patrol's own into the board's RepoFacts, then files the issues for new and gone
// repos. It is the only place that runs git on the checkouts.
func (r *Repositories) refresh(ctx context.Context) error {
	if r.c.Paths == nil {
		return nil
	}

	checkouts, walkErr := r.c.Paths.Checkouts()
	checkouts = slices.DeleteFunc(repoNames(checkouts), func(c string) bool { return c == selfRepo })

	entries, entriesErr := repos.LoadEntries(r.entriesPath())
	r.reportEntries(ctx, entries, entriesErr)

	at := time.Now().Unix()
	owners, ownersErr := r.worktreeOwners(ctx)
	facts := r.readRepos(proc.Utility(ctx), append([]string{selfRepo}, checkouts...), entries, owners, r.leasedWorktrees(), at)

	if walkErr == nil {
		facts = append(facts, r.missingRepos(checkouts, entries, at)...)
	}

	r.h.Board().UpdateOf(sdk.TopicRepos, func(b *page.Board) { b.RepoFacts = facts })

	if walkErr != nil || entriesErr != nil || r.c.Tracker == nil {
		return errors.Join(walkErr, ownersErr)
	}

	return errors.Join(ownersErr, r.fileRepoIssues(ctx, checkouts, true, entries))
}

// reportEntries keeps what is wrong with the entries file as a board problem until it is fixed.
func (r *Repositories) reportEntries(ctx context.Context, entries repos.Entries, err error) {
	switch problems := entries.Problems(); {
	case err != nil:
		r.h.Failf(ctx, repoEntriesKey, "%v", err)
	case len(problems) > 0:
		r.h.Failf(ctx, repoEntriesKey, "%s: %s", repos.EntriesFile, strings.Join(problems, "; "))
	default:
		r.h.Dismiss(repoEntriesKey)
	}
}

// readRepos reads the repos in parallel, one fact each in the order of names.
func (r *Repositories) readRepos(ctx context.Context, names []string, entries repos.Entries, owners map[string]worktreeOwner,
	leases map[string]string, at int64) []page.RepoFact {
	facts := make([]page.RepoFact, len(names))

	var g errgroup.Group

	g.SetLimit(repoWalkParallel)

	for k, name := range names {
		g.Go(func() error {
			dir := r.repoDir(name)

			rctx, cancel := context.WithTimeout(ctx, cmp.Or(r.readTimeout, repoReadTimeout))
			defer cancel()

			c := paths.ReadCheckout(rctx, dir)
			facts[k] = r.repoFact(name, dir, &c, entries, owners, leases, at)

			return nil
		})
	}

	_ = g.Wait()

	return facts
}

// repoDir is the checkout of repo name.
func (r *Repositories) repoDir(name string) string {
	if name == selfRepo {
		return r.c.Paths.Root
	}

	return filepath.Join(r.c.Paths.Repos, name)
}

// refreshRepos re-reads only the named repos and replaces their facts on the board; a repo not there waits for the
// hourly job.
func (r *Repositories) refreshRepos(ctx context.Context, names ...string) error {
	if r.c.Paths == nil || len(names) == 0 {
		return nil
	}

	entries, entriesErr := repos.LoadEntries(r.entriesPath())
	owners, ownersErr := r.worktreeOwners(ctx)
	fresh := r.readRepos(proc.Utility(ctx), names, entries, owners, r.leasedWorktrees(), time.Now().Unix())

	r.h.Board().UpdateOf(sdk.TopicRepos, func(b *page.Board) {
		for k := range fresh {
			if i := slices.IndexFunc(b.RepoFacts, func(f page.RepoFact) bool { return f.Repo == fresh[k].Repo }); i >= 0 {
				b.RepoFacts[i] = fresh[k]
			}
		}
	})

	return errors.Join(entriesErr, ownersErr)
}

// repoFact joins a checkout's state with the repo's entry and its worktrees' owners and leases.
func (r *Repositories) repoFact(name, dir string, c *paths.Checkout, entries repos.Entries, owners map[string]worktreeOwner,
	leases map[string]string, at int64) page.RepoFact {
	f := entryFact(name, dir, entries, at)
	f.Default, f.Branch, f.Dirty, f.Behind, f.Error = c.Default, c.Head, c.Dirty, c.Behind, c.Err
	f.Worktrees = make([]page.WorktreeFact, 0, len(c.Worktrees))
	f.Setup = r.setupFact(name)
	f.OffDefault = c.Err == "" && c.Default != "" && c.Head != c.Default

	for _, w := range c.Worktrees {
		key := canonPath(w.Path)
		o := r.ownerOf(key, owners)
		f.Worktrees = append(f.Worktrees, page.WorktreeFact{Path: w.Path, Branch: w.Branch, Owner: o.owner, Ref: o.ref, Task: o.task,
			Devkube: leases[key]})
	}

	return f
}

// entryFact is the fact of repo name from its entry alone.
func entryFact(name, dir string, entries repos.Entries, at int64) page.RepoFact {
	entry, registered := entries.Of(name)

	return page.RepoFact{
		Repo: name, Path: dir, Registered: registered, Kind: entry.Kind, Tags: nonNil(entry.Tags),
		Description: entry.Description, Limits: nonNil(entry.Limits), Depends: nonNil(entry.Depends), Notes: entry.Notes,
		Worktrees: []page.WorktreeFact{}, At: at,
	}
}

// missingRepos is one fact for each entry without a checkout, sorted by repo.
func (r *Repositories) missingRepos(checkouts []string, entries repos.Entries, at int64) []page.RepoFact {
	var out []page.RepoFact

	for _, key := range slices.Sorted(maps.Keys(entries)) {
		repo := path.Clean(key)
		if repo == selfRepo || repo == "." || slices.ContainsFunc(checkouts, func(c string) bool { return path.Clean(c) == repo }) {
			continue
		}

		f := entryFact(repo, filepath.Join(r.c.Paths.Repos, repo), entries, at)
		f.NoCheckout, f.Setup = true, r.setupFact(repo)
		out = append(out, f)
	}

	return out
}

// setupFact is the worktree setup in effect for repo; nil for patrol itself or without tasks.
func (r *Repositories) setupFact(repo string) *page.WorktreeSetup {
	if r.c.Tasks == nil || repo == selfRepo {
		return nil
	}

	s, by := r.c.Tasks.WorktreeSetupOf(repo)
	from := func(repoSet bool) string {
		if repoSet {
			return "repo"
		}

		return "config"
	}

	return &page.WorktreeSetup{Copy: nonNil(s.Copy), CopyFrom: from(by.Copy), Setup: nonNil(s.Setup), SetupFrom: from(by.Setup),
		After: s.After, AfterFrom: from(by.After)}
}

// canonPath resolves symlinks, as git reports a worktree's path; the cleaned path when it cannot.
func canonPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}

	return filepath.Clean(p)
}

// ownerOf is the owner of the worktree at key: one of owners, else the steward lane of an issue.
func (r *Repositories) ownerOf(key string, owners map[string]worktreeOwner) worktreeOwner {
	if o, ok := owners[key]; ok {
		return o
	}

	lanes := canonPath(paths.IssuesDir(r.c.Paths.Work, "lanes"))
	if m := issueLane.FindStringSubmatch(filepath.Base(key)); m != nil && filepath.Dir(key) == lanes {
		return worktreeOwner{owner: ownerIssue, ref: m[1]}
	}

	return worktreeOwner{}
}

// worktreeOwners maps a worktree's path to its owner: the tasks' card rows, over which reviews and parts win.
func (r *Repositories) worktreeOwners(ctx context.Context) (map[string]worktreeOwner, error) {
	owners := map[string]worktreeOwner{}

	r.h.Board().View(func(b *page.Board) {
		for i := range b.Tasks {
			for _, w := range b.Tasks[i].Worktrees {
				owners[canonPath(w.Path)] = worktreeOwner{owner: ownerTask, ref: b.Tasks[i].Key, task: b.Tasks[i].Key}
			}
		}
	})

	if r.c.Tracker == nil {
		return owners, nil
	}

	items, err := r.c.Tracker.List(ctx, tracker.Filter{Kinds: []tracker.Kind{tracker.KindReview, tracker.KindPart}})
	if err != nil {
		return owners, fmt.Errorf("worktree owners: %w", err)
	}

	for k := range items {
		if dir, o := r.itemOwner(&items[k]); dir != "" {
			owners[canonPath(dir)] = o
		}
	}

	return owners, nil
}

// itemOwner is the worktree a part or review owns and the owner it makes; no dir for an item with no worktree.
func (r *Repositories) itemOwner(i *tracker.Item) (dir string, o worktreeOwner) {
	o = worktreeOwner{owner: ownerPart, ref: strconv.FormatInt(i.ID, 10), task: i.Task}

	switch {
	case i.Kind == tracker.KindPart && i.Branch != "":
		dir = filepath.Join(r.c.Paths.Repos, i.Repo, ".claude", "worktrees", i.Branch)
	case i.Kind == tracker.KindReview && r.c.Reviews != nil:
		dir, o.owner = r.c.Reviews.Dir(i), ownerReview
	}

	return dir, o
}

// leasedWorktrees maps a worktree's path to the devkube namespace its lease holds.
func (r *Repositories) leasedWorktrees() map[string]string {
	out := map[string]string{}

	r.h.Board().View(func(b *page.Board) {
		for i := range b.Devkubes {
			if d := &b.Devkubes[i]; d.Worktree != "" && d.Holder != "" {
				out[canonPath(d.Worktree)] = d.Namespace
			}
		}
	})

	return out
}

// fileRepoIssues files the steward's issues about repos: only the bootstrap issue until it is settled, then one per
// checkout without an entry and, after a walk without error, one per entry without a checkout. A ref files once.
func (r *Repositories) fileRepoIssues(ctx context.Context, checkouts []string, walked bool, entries repos.Entries) error {
	settled, err := r.bootstrapSettled(ctx, checkouts)
	if err != nil || !settled {
		return err
	}

	known, err := r.c.Tracker.PlanRefs(ctx, tracker.OriginSteward, "repos:")
	if err != nil {
		return err
	}

	errs := r.fileNewRepos(ctx, known, checkouts, entries)
	if walked {
		errs = append(errs, r.fileGoneRepos(ctx, known, checkouts, entries)...)
	}

	return errors.Join(errs...)
}

// bootstrapSettled files the bootstrap issue when there is none and says whether the one there is has settled.
func (r *Repositories) bootstrapSettled(ctx context.Context, checkouts []string) (bool, error) {
	boots, err := r.c.Tracker.PlanRefs(ctx, tracker.OriginSteward, repos.RefBootstrap)
	if err != nil {
		return false, err
	}

	if len(boots) == 0 {
		if len(checkouts) == 0 {
			return false, nil
		}

		return false, r.fileRepoIssue(ctx, repos.RefBootstrap, "Collect every repo into local/repositories.yaml", bootstrapBody(checkouts))
	}

	for _, st := range boots {
		if !slices.Contains(tracker.SettledStates(), st) {
			return false, nil
		}
	}

	return true, nil
}

// fileNewRepos files an analysis issue for each checkout that has no entry and none filed yet.
func (r *Repositories) fileNewRepos(ctx context.Context, known map[string]tracker.State, checkouts []string,
	entries repos.Entries) []error {
	var errs []error

	for _, repo := range checkouts {
		if _, ok := entries.Of(repo); ok || repo == selfRepo || repo == "." {
			continue
		}

		if ref := repos.RefNew + " " + repo; !hasRef(known, ref) {
			errs = append(errs, r.fileRepoIssue(ctx, ref, "Describe new repo "+repo+" in local/repositories.yaml", newBody(repo)))
		}
	}

	return errs
}

// fileGoneRepos files a removal issue for each entry that has no checkout and none filed yet.
func (r *Repositories) fileGoneRepos(ctx context.Context, known map[string]tracker.State, checkouts []string,
	entries repos.Entries) []error {
	var errs []error

	for _, key := range slices.Sorted(maps.Keys(entries)) {
		repo := path.Clean(key)
		if repo == selfRepo || slices.ContainsFunc(checkouts, func(c string) bool { return path.Clean(c) == repo }) {
			continue
		}

		if ref := repos.RefGone + " " + repo; !hasRef(known, ref) {
			errs = append(errs, r.fileRepoIssue(ctx, ref, "Drop gone repo "+repo+" from local/repositories.yaml", goneBody(repo)))
		}
	}

	return errs
}

func hasRef(known map[string]tracker.State, ref string) bool {
	_, ok := known[ref]

	return ok
}

func (r *Repositories) fileRepoIssue(ctx context.Context, ref, title, body string) error {
	_, err := r.c.Tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryKnowledge, Origin: tracker.OriginSteward,
		Title: title, Body: body, PlanRef: ref})

	return err
}

const proposeHow = "Deliver the result as one proposal of the whole new file: write a draft in the card dir, then run " +
	"`scripts/patrol propose local/repositories.yaml -f DRAFT -m WHY`, starting from the live `local/repositories.yaml` " +
	"(`local.example/repositories.yaml` shows the fields). Read code and config only; run no kubectl."

func bootstrapBody(checkouts []string) string {
	return "Every repo under the repos dir gets an entry in `local/repositories.yaml`, which `scripts/patrol repos list` " +
		"and the board read.\n\nFor each checkout below, recheck what the repo is from its code and config, then take what " +
		"`local/repos.md` says of it (description, kind work or personal, tags, depends on other repos, limits such as " +
		"\"prod deploys need an approval\" or \"no push rights\", notes). An entry may be empty. Also propose " +
		"`local/repos.md` cut down to the conventions shared by all repos, pointing to `local/repositories.yaml` and " +
		"`scripts/patrol repos list`.\n\n" + proposeHow + "\n\nCheckouts:\n- " + strings.Join(checkouts, "\n- ")
}

func newBody(repo string) string {
	return fmt.Sprintf("The checkout `%s` has no entry in `local/repositories.yaml`. Describe it: what it is for, work or "+
		"personal, tags, the repos it depends on, and the limits that show in its code and config.\n\n%s", repo, proposeHow)
}

func goneBody(repo string) string {
	return fmt.Sprintf("`local/repositories.yaml` has an entry for `%s`, which has no checkout under the repos dir. Check "+
		"`scripts/patrol repos list`: if the repo was renamed, move the entry to its new key; if it is gone, remove the "+
		"entry.\n\n%s", repo, proposeHow)
}

func analyzeBody(repo string) string {
	return fmt.Sprintf("Analyze `%s` again: read its code and config and compare them with its entry in "+
		"`local/repositories.yaml`. Fix the description, kind, tags, depends and limits, or add the entry.\n\n%s", repo, proposeHow)
}

// analyze files an issue to analyze the repo again; patrol has none, and the repo must be a checkout or an entry.
func (r *Repositories) analyze(ctx context.Context, repo string) error {
	repo = path.Clean(repo)
	if repo == selfRepo || repo == "." || !filepath.IsLocal(repo) {
		return fmt.Errorf("%q is no repo under the repos dir", repo)
	}

	entries, err := repos.LoadEntries(r.entriesPath())
	if err != nil {
		return err
	}

	if _, ok := entries.Of(repo); !ok {
		checkouts, werr := r.c.Paths.Checkouts()
		if werr != nil || !slices.Contains(checkouts, repo) {
			return fmt.Errorf("%q is neither a checkout nor an entry of %s", repo, repos.EntriesFile)
		}
	}

	ref := fmt.Sprintf("%s %s %d", repos.RefAnalyze, repo, time.Now().UnixNano())

	return r.fileRepoIssue(ctx, ref, "Re-analyze repo "+repo+" for local/repositories.yaml", analyzeBody(repo))
}

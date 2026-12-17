// Package reviews is patrol's hands on other people's MRs: the list to review, a checkout of a head, and the comments,
// approvals and requested changes the review flow posts.
package reviews

import (
	"cmp"
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"patrol/internal/forge"
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/tracker"
)

type Reviews struct {
	paths  *paths.Paths
	gitlab forge.Forge

	mu         sync.Mutex
	remotes    map[string]string
	remotesAt  time.Time
	remotesTTL time.Duration
	missTTL    time.Duration
	// modulesWait is how long a review's `go mod download` may run; zero takes the default.
	modulesWait time.Duration
	same        map[string]bool

	fetchGuard sync.Mutex
	fetchLocks map[string]*sync.Mutex // per repo dir
}

var port = regexp.MustCompile(`:\d+/`)

// SetModulesTimeout sets how long a review's module download may run; zero takes the default.
func (r *Reviews) SetModulesTimeout(d time.Duration) { r.modulesWait = d }

func New(p *paths.Paths, gl forge.Forge) *Reviews {
	return &Reviews{paths: p, gitlab: gl, remotesTTL: time.Hour, missTTL: time.Minute}
}

// Parallel is how many calls to the forge may run at once.
func (r *Reviews) Parallel() int { return r.gitlab.Parallel() }

// ToReview is the MRs I am a reviewer of; Repo is the MR's checkout under REPOS, else its project path.
func (r *Reviews) ToReview(ctx context.Context) ([]tracker.MRReview, error) {
	mrs, err := r.gitlab.MRsToReview(ctx)
	if err != nil {
		return nil, err
	}

	urls := make([]string, len(mrs))
	for i := range mrs {
		urls[i] = mrs[i].WebURL
	}

	repoOf, err := r.repoFor(ctx, urls...)
	if err != nil {
		return nil, err
	}

	me, err := r.gitlab.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}

	// The list carries no head pipeline, so each MR is read on its own; head and pipeline then come from one response.
	out := make([]tracker.MRReview, len(mrs))

	var g errgroup.Group

	g.SetLimit(r.gitlab.Parallel())

	for i := range mrs {
		g.Go(func() error {
			mr, merr := r.gitlab.MR(ctx, urls[i])
			if merr != nil {
				return fmt.Errorf("%s: %w", urls[i], merr)
			}

			out[i] = mrReview(mr, repoOf(urls[i]))
			out[i].MR = urls[i]

			ap, aerr := r.gitlab.Approvals(ctx, urls[i])
			if aerr != nil {
				return fmt.Errorf("%s: %w", urls[i], aerr)
			}

			out[i].Approved = approvedBy(ap, me)

			return nil
		})
	}

	if werr := g.Wait(); werr != nil {
		return nil, fmt.Errorf("read the MRs to review: %w", werr)
	}

	return out, nil
}

// One is the MR as the poll sees it; listed says it is open with me among its reviewers, else Approved stays unread.
func (r *Reviews) One(ctx context.Context, mrURL string) (m tracker.MRReview, listed bool, err error) {
	mr, err := r.gitlab.MR(ctx, mrURL)
	if err != nil {
		return m, false, err
	}

	repoOf, err := r.repoFor(ctx, mrURL)
	if err != nil {
		return m, false, err
	}

	m = mrReview(mr, repoOf(mrURL))
	m.MR = mrURL

	me, err := r.gitlab.CurrentUser(ctx)
	if err != nil {
		return m, false, err
	}

	if mr.State != "opened" || !slices.ContainsFunc(mr.Reviewers, func(u forge.User) bool { return u.Username == me }) {
		return m, false, nil
	}

	ap, err := r.gitlab.Approvals(ctx, mrURL)
	if err != nil {
		return m, false, err
	}

	m.Approved = approvedBy(ap, me)

	return m, true, nil
}

func approvedBy(a *forge.Approvals, user string) bool {
	for _, x := range a.ApprovedBy {
		if x.User.Username == user {
			return true
		}
	}

	return false
}

// mrReview is the facts of one MR read in full.
func mrReview(mr *forge.MergeRequest, repo string) tracker.MRReview {
	return tracker.MRReview{MR: mr.WebURL, Repo: repo, Branch: mr.SourceBranch, Title: mr.Title, Author: mr.Author.Username,
		Head: mr.SHA, Draft: mr.Draft, Pipeline: pipelineOf(mr)}
}

// pipelineOf is the head pipeline's status; one on another commit is still pending, none is empty.
func pipelineOf(mr *forge.MergeRequest) string {
	p := mr.HeadPipeline
	switch {
	case p == nil:
		return ""
	case p.SHA != mr.SHA:
		return forge.StatusPending
	}

	return p.Status
}

// Replies is what others wrote after since in the discussions I wrote in, resolved or not, and the general comments of
// the MR's author after my first note on it, with the newest one's time.
func (r *Reviews) Replies(ctx context.Context, mr, author, since string) (notes []string, newest string, err error) {
	me, err := r.gitlab.CurrentUser(ctx)
	if err != nil {
		return nil, "", err
	}

	discussions, err := r.gitlab.Discussions(ctx, mr)
	if err != nil {
		return nil, "", err
	}

	newest = since
	mine := ""

	for k := range discussions {
		mine = earliest(mine, firstBy(&discussions[k], me, true))
	}

	for k := range discussions {
		got, at := replies(&discussions[k], me, author, since, mine)
		notes, newest = append(notes, got...), max(newest, at)
	}

	return notes, newest, nil
}

// firstBy is the time of user's first note in d, "" for none; a system note, an approval's, counts only with system.
func firstBy(d *forge.Discussion, user string, system bool) string {
	at := ""

	for k := range d.Notes {
		if n := &d.Notes[k]; n.Author.Username == user && (system || !n.System) {
			at = earliest(at, n.CreatedAt)
		}
	}

	return at
}

// earliest is the earlier of two times; "" is none.
func earliest(a, b string) string {
	if a == "" || b == "" {
		return cmp.Or(a, b)
	}

	return min(a, b)
}

// replies is what d holds for me after since, and the newest one's time: others' notes after my first one in it; where I
// wrote none, the author's general comment after mine, the time of my first note on the MR, "" for none.
func replies(d *forge.Discussion, me, author, since, mine string) (notes []string, newest string) {
	after := firstBy(d, me, false)
	general := after == ""

	if general {
		after = mine
	}

	if after == "" {
		return nil, ""
	}

	for k := range d.Notes {
		n := &d.Notes[k]
		if n.Author.Username == me || n.System || n.CreatedAt <= max(since, after) ||
			general && (n.Author.Username != author || n.Position != nil) {
			continue
		}

		notes = append(notes, fmt.Sprintf("%s on %s: %s", n.Author.Username, d.ID, replyLine(n.Body)))
		newest = max(newest, n.CreatedAt)
	}

	return notes, newest
}

// replyLine is the first line of body that quotes nothing, else its first line.
func replyLine(body string) string {
	for line := range strings.Lines(body) {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, ">") {
			return line
		}
	}

	return firstLine(body)
}

var hunkHeader = regexp.MustCompile(`(?m)^@@ -\d+(,\d+)? \+\d+(,\d+)? @@`)

// sameDiffs compares two diffs file by file, ignoring hunk positions, which a rebase shifts.
func sameDiffs(a, b []forge.Diff) bool {
	if len(a) != len(b) {
		return false
	}

	key := func(d forge.Diff) string {
		return strings.Join([]string{d.OldPath, d.NewPath, d.AMode, d.BMode, strconv.FormatBool(d.NewFile), strconv.FormatBool(d.RenamedFile),
			strconv.FormatBool(d.DeletedFile), hunkHeader.ReplaceAllString(d.Diff, "@@")}, "\x00")
	}
	ka, kb := make([]string, len(a)), make([]string, len(b))

	for i := range a {
		ka[i], kb[i] = key(a[i]), key(b[i])
	}

	slices.Sort(ka)
	slices.Sort(kb)

	return slices.Equal(ka, kb)
}

// SamePatches says heads a and b of the MR carry the same diff, as after a rebase; the answer is kept, as GitLab's
// versions never change.
func (r *Reviews) SamePatches(ctx context.Context, mrURL, a, b string) bool {
	key := mrURL + " " + a + " " + b

	r.mu.Lock()
	same, seen := r.same[key]
	r.mu.Unlock()

	if seen {
		return same
	}

	da, err := r.gitlab.DiffAt(ctx, mrURL, a)
	if err != nil {
		return false
	}

	db, err := r.gitlab.DiffAt(ctx, mrURL, b)
	if err != nil {
		return false
	}

	same = sameDiffs(da, db)

	r.mu.Lock()
	if r.same == nil {
		r.same = map[string]bool{}
	}

	r.same[key] = same
	r.mu.Unlock()

	return same
}

// repoFor maps an MR URL to its checkout under REPOS, else its project path; a missing checkout rescans them once.
func (r *Reviews) repoFor(ctx context.Context, urls ...string) (func(url string) string, error) {
	remotes, err := r.repos(ctx, r.remotesTTL)
	if err != nil {
		return nil, err
	}

	for _, u := range urls {
		if remotes[r.remoteKey(u)] == "" {
			if remotes, err = r.repos(ctx, r.missTTL); err != nil {
				return nil, err
			}

			break
		}
	}

	return func(u string) string { return cmp.Or(remotes[r.remoteKey(u)], projectOf(u)) }, nil
}

func (r *Reviews) remoteKey(mr string) string {
	return strings.ToLower(r.gitlab.Host() + "/" + projectOf(mr))
}

// repos maps a normalized origin URL (`host/group/project`) to its checkout under the repos dir, rescanned once older
// than ttl.
func (r *Reviews) repos(ctx context.Context, ttl time.Duration) (map[string]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.remotes != nil && time.Since(r.remotesAt) < ttl {
		return r.remotes, nil
	}

	remotes := map[string]string{}

	err := filepath.WalkDir(r.paths.Repos, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // an unreadable dir is skipped, as find does
		}

		rel, _ := filepath.Rel(r.paths.Repos, path)
		depth := strings.Count(rel, string(filepath.Separator)) + 1

		switch {
		case d.Name() == ".git":
			repo := filepath.Dir(path)

			out, err := proc.Git(ctx, repo, "remote", "get-url", "origin")
			if err == nil {
				remotes[normalize(out)], _ = filepath.Rel(r.paths.Repos, repo)
			}

			return fs.SkipDir
		case d.IsDir() && (depth >= 5 || slices.Contains([]string{".claude", "vendor", "node_modules"}, d.Name())):
			return fs.SkipDir
		}

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk repos: %w", err)
	}

	r.remotes, r.remotesAt = remotes, time.Now()

	return remotes, nil
}

// lockFetch holds the repo's fetch lock and returns its unlock.
func (r *Reviews) lockFetch(repoDir string) (unlock func()) {
	r.fetchGuard.Lock()

	if r.fetchLocks == nil {
		r.fetchLocks = map[string]*sync.Mutex{}
	}

	m := r.fetchLocks[repoDir]
	if m == nil {
		m = &sync.Mutex{}
		r.fetchLocks[repoDir] = m
	}

	r.fetchGuard.Unlock()
	m.Lock()

	return m.Unlock
}

func normalize(u string) string {
	u = strings.TrimSuffix(u, ".git")
	u = strings.TrimPrefix(u, "ssh://")
	u = strings.TrimPrefix(u, "https://")

	if _, rest, ok := strings.Cut(u, "@"); ok {
		u = rest
	}

	u = port.ReplaceAllString(u, "/")
	u = strings.Replace(u, ":", "/", 1)

	return strings.ToLower(u)
}

func projectOf(mrURL string) string {
	rest := strings.TrimPrefix(mrURL, "https://")
	_, rest, _ = strings.Cut(rest, "/")
	project, _, _ := strings.Cut(rest, "/-/")

	return project
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")

	return line
}

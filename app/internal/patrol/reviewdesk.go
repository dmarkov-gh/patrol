package patrol

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/contract"
	"patrol/internal/flow"
	"patrol/internal/proc"
	"patrol/internal/reviews"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

var (
	errNoPick         = errors.New("no pick of findings waits on this review")
	errNoReviewBase   = errors.New("no base commit to compare with")
	errNoReviewCommit = errors.New("commit missing")
)

// findingOpen is the review page's word for a finding kept and not dropped.
const findingOpen = "open"

// reviewDesk is the review page's view of the review items.
type reviewDesk struct{ p *Patrol }

var _ web.Reviews = reviewDesk{}

func (d reviewDesk) Review(ctx context.Context, id string) (*web.ReviewDetail, error) {
	i, err := d.item(ctx, id)
	if errors.Is(err, tracker.ErrNoItem) {
		return nil, nil //nolint:nilnil // no such review
	}

	if err != nil {
		return nil, err
	}

	steps, err := d.p.tracker.Steps(ctx, i.ID, 0)
	if err != nil {
		return nil, err
	}

	fs, err := d.p.tracker.Findings(ctx, i.ID, 0)
	if err != nil {
		return nil, err
	}

	rec := &web.ReviewDetail{ID: id, URL: i.MR, Repo: i.Repo, Args: json.RawMessage("[]"), State: string(i.State),
		SHA: i.Extra.Head, Head: i.Extra.Head, ReviewedSHA: i.SHA, Findings: pageFindings(fs), Replies: i.Extra.Replies,
		UserVerdict: i.Extra.Verdict}

	rec.Worktree = d.p.reviewTree(&i)

	for k := range slices.Backward(steps) {
		if s := &steps[k]; s.Step == tracker.StepReview && s.Ended != 0 {
			rec.Summary, rec.Verdict = s.Output.Report, contract.Verdict(flow.Standing(steps))

			break
		}
	}

	return rec, nil
}

// pageFindings are the findings as the page shows them: open until dropped or refuted, posted once out.
func pageFindings(fs []tracker.Finding) []web.ReviewFinding {
	out := make([]web.ReviewFinding, 0, len(fs))

	for k := range fs {
		f := &fs[k]

		status := f.Status
		if status == tracker.FindingKept || status == tracker.FindingPicked || status == tracker.FindingPosted {
			status = findingOpen
		}

		out = append(out, web.ReviewFinding{N: f.N, Severity: string(f.Severity), Path: f.Path, Line: f.Line, Text: f.Text,
			Status: status, Posted: f.Status == tracker.FindingPosted, Picked: f.Status == tracker.FindingPicked,
			Confidence: f.Confidence, Verified: f.Verified})
	}

	return out
}

// Post edits the picked findings' texts, picks them and taps the review's Post.
func (d reviewDesk) Post(ctx context.Context, id string, ns []int, texts map[int]string) (string, error) {
	i, err := d.item(ctx, id)
	if err != nil {
		return "", err
	}

	if i.State != tracker.StateAsking {
		return "", errNoPick
	}

	for n, text := range texts {
		if eerr := d.p.tracker.EditFinding(ctx, i.ID, n, text); eerr != nil {
			return "", eerr
		}
	}

	if perr := d.p.tracker.Pick(ctx, i.ID, ns); perr != nil {
		return "", perr
	}

	if terr := d.p.tapAsk(ctx, i.ID, tracker.ActPost, ""); terr != nil {
		return "", terr
	}

	d.p.stepExited()

	return fmt.Sprintf("posting %d findings", len(ns)), nil
}

func (d reviewDesk) SetFinding(ctx context.Context, id string, n int, text, status *string) error {
	i, err := d.item(ctx, id)
	if err != nil {
		return err
	}

	if text != nil {
		if eerr := d.p.tracker.EditFinding(ctx, i.ID, n, *text); eerr != nil {
			return eerr
		}
	}

	if status == nil {
		return nil
	}

	switch *status {
	case findingOpen:
		return d.p.tracker.SetFindings(ctx, i.ID, []int{n}, tracker.FindingKept)
	case tracker.FindingDropped:
		return d.p.tracker.SetFindings(ctx, i.ID, []int{n}, tracker.FindingDropped)
	}

	return fmt.Errorf("a finding is open or dropped, not %q", *status)
}

// ReviewDiff is a review's MR against its target: the worktree's head while there is one, else the reviewed head from the
// repo's checkout. It reads two commits, so it neither fetches nor touches an index.
func (d desk) ReviewDiff(ctx context.Context, id int64) (*web.Diff, error) {
	i, err := reviewDesk(d).item(ctx, strconv.FormatInt(id, 10))
	if err != nil {
		return nil, err
	}

	base := i.Extra.Base
	if base == "" {
		return nil, fmt.Errorf("%w: patrol has not checked the MR out yet", errNoReviewBase)
	}

	ctx = proc.WithGitEnv(ctx, "GIT_NO_LAZY_FETCH=1", "GIT_OPTIONAL_LOCKS=0")

	dir, head, err := d.reviewHead(ctx, &i)
	if err != nil {
		return nil, err
	}

	for _, c := range [][2]string{{"base", base}, {"reviewed head", head}} {
		if _, err = proc.Git(ctx, dir, "cat-file", "-e", c[1]+"^{commit}"); err != nil {
			return nil, fmt.Errorf("%w: the %s %s is not in the checkout of %s", errNoReviewCommit, c[0],
				c[1][:min(len(c[1]), shortSHA)], i.Repo)
		}
	}

	out := &web.Diff{Repo: i.Repo, Branch: i.Branch, Base: base[:min(len(base), shortSHA)], Scope: web.ScopeBranch}

	err = commitsSince(ctx, dir, base, head, out)
	if err != nil {
		return nil, err
	}

	patch, err := proc.Git(ctx, dir, gitDiff, "--no-color", "--no-ext-diff", "--no-textconv", "-M", base, head, gitPaths)
	if err != nil {
		return nil, err
	}

	return withPatch(out, patch), nil
}

// reviewHead is the folder a review's commits are read in and the head to show there.
func (d desk) reviewHead(ctx context.Context, i *tracker.Item) (dir, head string, err error) {
	if dir = d.p.reviewTree(i); dir != "" {
		head, err = proc.Git(ctx, dir, "rev-parse", "HEAD")

		return dir, strings.TrimSpace(head), err
	}

	dir = filepath.Join(d.p.paths.Repos, i.Repo)
	if _, err = os.Stat(filepath.Join(dir, ".git")); i.Repo == "" || err != nil {
		return "", "", fmt.Errorf("%w of %s in the repos dir", reviews.ErrNoRepo, cmp.Or(i.Repo, "the MR's repo"))
	}

	if i.SHA == "" {
		return "", "", fmt.Errorf("%w: the MR's worktree is gone and no head was reviewed", errNoReviewCommit)
	}

	return dir, i.SHA, nil
}

func (d reviewDesk) item(ctx context.Context, id string) (tracker.Item, error) {
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return tracker.Item{}, fmt.Errorf("%w %s", tracker.ErrNoItem, id)
	}

	i, err := d.p.tracker.Get(ctx, n)
	if err == nil && i.Kind != tracker.KindReview {
		err = fmt.Errorf("%w: #%d is no review", tracker.ErrNoItem, n)
	}

	return i, err
}

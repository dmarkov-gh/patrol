package patrol

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"patrol/internal/contract"
	"patrol/internal/flow"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

var errNoPick = errors.New("no pick of findings waits on this review")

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

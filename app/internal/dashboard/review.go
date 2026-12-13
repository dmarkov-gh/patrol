package dashboard

import (
	"strconv"

	"patrol/internal/tracker"
)

// Review is a review item as the page lists it: Status a word of its state, Running a step at work on it, Ready the
// reviewed head still the MR's head, so a verdict applies to what was read.
type Review struct {
	ID       string         `json:"id"`
	URL      string         `json:"url"`
	Title    string         `json:"title"`
	Author   string         `json:"author"`
	Repo     string         `json:"repo,omitempty"`
	Status   string         `json:"status"`
	Level    string         `json:"level,omitempty"`
	Running  bool           `json:"running,omitempty"`
	Auto     bool           `json:"auto,omitempty"`
	Unseen   bool           `json:"unseen,omitempty"`
	Ready    bool           `json:"ready,omitempty"`
	Findings map[string]int `json:"findings,omitempty"`
	Since    int64          `json:"since"`
	Draft    bool           `json:"draft,omitempty"`
	Pipeline string         `json:"pipeline,omitempty"`
}

// Review status words as the page shows them.
const (
	ReviewNew      = reviewNew
	ReviewWorking  = reviewReviewing
	ReviewPick     = reviewToSubmit
	ReviewAuthor   = reviewWaitingForFixes
	ReviewApproved = reviewApproved
	ReviewDone     = "done"
	ReviewSkipped  = "skipped"
)

// ReviewOf is the review item as the page lists it, its findings counted by severity.
func ReviewOf(i *tracker.Item, fs []tracker.Finding, running bool) Review {
	r := Review{ID: strconv.FormatInt(i.ID, 10), URL: i.MR, Title: i.Title, Author: i.Extra.Author, Repo: i.Repo,
		Status: reviewStatus(i), Level: i.Shape.Level, Running: running, Auto: i.Extra.Auto, Unseen: i.Extra.Unseen,
		Since: i.Created,
		Ready: i.SHA != "" && i.SHA == i.Extra.Head, Draft: i.Extra.Draft, Pipeline: i.Extra.Pipeline}

	for k := range fs {
		if st := fs[k].Status; st == tracker.FindingDropped || st == tracker.FindingRefuted {
			continue
		}

		if r.Findings == nil {
			r.Findings = map[string]int{}
		}

		r.Findings[string(fs[k].Severity)]++
	}

	return r
}

func reviewStatus(i *tracker.Item) string {
	switch i.State { //nolint:exhaustive // a review has no other state
	case tracker.StateNew:
		return ReviewNew
	case tracker.StateAsking:
		return ReviewPick
	case tracker.StateWaiting:
		return ReviewAuthor
	case tracker.StateDone:
		if i.Extra.Auto {
			return ReviewApproved
		}

		return ReviewDone
	case tracker.StateWontfix:
		return ReviewSkipped
	}

	return ReviewWorking
}

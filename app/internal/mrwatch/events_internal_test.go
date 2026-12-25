package mrwatch

import (
	"reflect"
	"slices"
	"testing"
)

const url = "https://gitlab.example/acme/backend/pictures/-/merge_requests/12"

func opened() MR {
	return MR{URL: url, State: "opened", SHA: "aaa", Local: "aaa", MergeStatus: "not_approved", Pipeline: new("success"), ApprovedBy: []string{}}
}

func TestName(t *testing.T) {
	t.Parallel()

	m := opened()
	if got := m.Name(); got != "!12 pictures" {
		t.Fatalf("name %q", got)
	}
}

func TestWatcherOwn(t *testing.T) {
	t.Parallel()

	w := New(nil, nil, nil, nil, nil)
	w.Own("u", "bbb")

	if !w.Owns("u", "bbb") || w.Owns("u", "ccc") || w.Owns("v", "bbb") || w.Owns("u", "") {
		t.Fatal("Owns does not follow the recorded head")
	}
}

func TestEvents(t *testing.T) {
	t.Parallel()

	base := opened()
	prev := base.Snapshot()
	failedPrev := Snapshot{State: "opened", SHA: "aaa", Pipeline: new("failed"), MergeStatus: "not_approved", ApprovedBy: []string{}, PipelineID: 10}
	retriedPrev := failedPrev
	retriedPrev.Pipeline = new("running")
	failedLegacy := failedPrev
	failedLegacy.PipelineID = 0

	known := opened()
	known.Todo = []Thread{{ID: 7, Note: 8, Last: "bob"}}
	threadPrev := known.Snapshot()

	approvedPrev := prev
	approvedPrev.ApprovedBy = []string{"bob", "eve"}
	lost := func(cause string) []Event {
		return []Event{{Kind: KindUnapproved, Text: "!12 pictures approval by bob, eve reset" + cause}}
	}

	tests := []struct {
		name   string
		mutate func(*MR)
		prev   *Snapshot
		want   []Event
	}{
		{name: "lost approval", mutate: func(*MR) {}, prev: &approvedPrev, want: lost("")},
		{name: "lost by GitLab's rebase", mutate: func(m *MR) { m.Own = true }, prev: &approvedPrev,
			want: lost(": GitLab's rebase changed the diff")},
		{name: "lost by a conflict rebase", mutate: func(m *MR) { m.Resolved = true }, prev: &approvedPrev,
			want: lost(": patrol pushed a rebase with conflicts resolved")},
		{name: "first sight", mutate: func(*MR) {}, prev: nil, want: nil},
		{name: "merged", mutate: func(m *MR) { m.State = "merged" }, prev: &prev,
			want: []Event{{Action: true, Kind: KindState, Text: "!12 pictures merged"}}},
		{name: "push the local branch lacks", mutate: func(m *MR) { m.SHA, m.Pipeline = "bbb", new("pending") }, prev: &prev,
			want: []Event{{Action: true, Kind: KindForeign, Text: "!12 pictures has commits the local branch lacks"}}},
		{name: "own rebased head", mutate: func(m *MR) { m.SHA, m.Pipeline, m.Own = "bbb", new("pending"), true }, prev: &prev, want: nil},
		{name: "my own push", mutate: func(m *MR) { m.SHA, m.Local, m.Pipeline = "bbb", "bbb", new("running") }, prev: &prev, want: nil},
		{name: "pipeline passed on the new head", mutate: func(m *MR) { m.SHA, m.Local = "bbb", "bbb" }, prev: &prev,
			want: []Event{{Action: true, Kind: KindCIPassed, Text: "!12 pictures pipeline passed"}}},
		{name: "old head pipeline", mutate: func(m *MR) { m.SHA, m.Local, m.FullSHA, m.PipelineSHA = "bbb", "bbb", "bbb", "aaa" }, prev: &prev,
			want: nil},
		{name: "pipeline failed", mutate: func(m *MR) { m.Pipeline = new("failed") }, prev: &prev,
			want: []Event{{Action: true, Kind: KindCIFailed, Text: "!12 pictures pipeline failed"}}},
		{name: "repush failed unseen", mutate: func(m *MR) {
			m.SHA, m.Local, m.FullSHA, m.PipelineSHA = "bbb", "bbb", "bbb", "bbb"
			m.Pipeline, m.PipelineID = new("failed"), 11
		}, prev: &failedPrev,
			want: []Event{{Action: true, Kind: KindCIFailed, Text: "!12 pictures pipeline failed"}}},
		{name: "same failed pipeline", mutate: func(m *MR) { m.Pipeline, m.PipelineID = new("failed"), 10 }, prev: &failedPrev, want: nil},
		{name: "retried pipeline failed again", mutate: func(m *MR) { m.Pipeline, m.PipelineID = new("failed"), 10 }, prev: &retriedPrev,
			want: []Event{{Action: true, Kind: KindCIFailed, Text: "!12 pictures pipeline failed"}}},
		{name: "failed, prev id unknown", mutate: func(m *MR) { m.Pipeline, m.PipelineID = new("failed"), 11 }, prev: &failedLegacy, want: nil},
		{name: "failed pipeline of another head", mutate: func(m *MR) {
			m.SHA, m.Local = "bbb", "bbb"
			m.Pipeline, m.PipelineID, m.PipelineSHA, m.FullSHA = new("failed"), 11, "aaa", "bbb"
		}, prev: &failedPrev, want: nil},
		{name: "new thread", mutate: func(m *MR) { m.Todo = []Thread{{ID: 7, Note: 7, Last: "bob"}} }, prev: &prev,
			want: []Event{{Action: true, Kind: KindThread, Text: "!12 pictures new thread from bob"}}},
		{name: "new reply in a known thread", mutate: func(m *MR) { m.Todo = []Thread{{ID: 7, Note: 9, Last: "bob"}} }, prev: &threadPrev,
			want: []Event{{Action: true, Kind: KindThread, Text: "!12 pictures new reply from bob"}}},
		{name: "known last note", mutate: func(m *MR) { m.Todo = []Thread{{ID: 7, Note: 8, Last: "bob"}} }, prev: &threadPrev, want: nil},
		{name: "approved and ready", mutate: func(m *MR) { m.ApprovedBy, m.MergeStatus = []string{"bob"}, "mergeable" }, prev: &prev,
			want: []Event{{Kind: KindApproved, Text: "!12 pictures approved by bob"}, {Kind: KindReady, Text: "!12 pictures ready to merge"}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := opened()
			tt.mutate(&m)

			if got := m.Events(tt.prev); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("events %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestReadyNoReview(t *testing.T) {
	t.Parallel()

	m := opened()
	m.MergeStatus = mergeStatusMergeable

	if m.Ready() {
		t.Fatal("an MR with no approval is ready without no_review")
	}

	m.NoReview = true

	if !m.Ready() || m.Badge() != "ready" {
		t.Fatalf("ready %v, badge %q; want ready", m.Ready(), m.Badge())
	}

	m.Draft = true
	m.Pipeline = new("running")

	if got := m.Badge(); got != "draft" {
		t.Errorf("badge %q, want draft", got)
	}

	m.Draft = false

	prev := Snapshot{State: m.State, MergeStatus: mergeStatusMergeable}
	if slices.ContainsFunc(m.Events(&prev), func(e Event) bool { return e.Kind == KindReady }) {
		t.Error("an MR ready before raised ready again")
	}
}

func TestBadge(t *testing.T) {
	t.Parallel()

	tests := map[string]func(*MR){
		"merged":     func(m *MR) { m.State = "merged" },
		"CI failed":  func(m *MR) { m.Pipeline = new("failed"); m.Draft = true },
		"2 threads":  func(m *MR) { m.Todo = []Thread{{ID: 1}, {ID: 2}} },
		"approved":   func(m *MR) { m.ApprovedBy = []string{"bob"}; m.Draft = true },
		"draft":      func(m *MR) { m.Draft = true; m.Pipeline = new("running") },
		"CI running": func(m *MR) { m.Pipeline = new("created") },
		"review":     func(m *MR) { m.Pipeline = nil },
	}

	for want, mutate := range tests {
		m := opened()
		mutate(&m)

		if got := m.Badge(); got != want {
			t.Errorf("badge %q, want %q", got, want)
		}
	}
}

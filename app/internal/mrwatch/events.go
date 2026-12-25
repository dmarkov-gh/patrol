package mrwatch

import (
	"fmt"
	"slices"
	"strings"
)

const (
	StateOpened          = "opened"
	StateMerged          = "merged"
	StateClosed          = "closed"
	PipelineSuccess      = "success"
	PipelineFailed       = "failed"
	mergeStatusMergeable = "mergeable"
)

type (
	// MR is one merge request as fetched in this run.
	MR struct {
		URL         string `json:"url"`
		Key         string `json:"key"`
		Repo        string `json:"repo"`
		Branch      string `json:"branch"`
		Local       string `json:"local"`
		Title       string `json:"title"`
		State       string `json:"state"`
		Draft       bool   `json:"draft"`
		MergeStatus string `json:"merge_status"`
		Behind      int    `json:"behind"`
		SHA         string `json:"sha"`
		FullSHA     string `json:"-"`
		// MergeSHA is the commit a merged MR put on the target branch.
		MergeSHA    string   `json:"-"`
		Pipeline    *string  `json:"pipeline"`
		PipelineID  int64    `json:"-"`
		PipelineSHA string   `json:"-"`
		PipelineURL string   `json:"-"`
		ProjectID   int      `json:"-"`
		ApprovedBy  []string `json:"approved_by"`
		// Reviewers are the usernames GitLab lists as the MR's reviewers.
		Reviewers []string `json:"reviewers"`
		// Todo holds the open threads whose last note is not mine; Waiting those whose last note is.
		Todo    []Thread `json:"todo"`
		Waiting []int64  `json:"waiting"`
		// Unresolved counts the resolvable threads still unresolved, whoever wrote last.
		Unresolved int `json:"-"`
		// Own marks a head that patrol's own GitLab rebase made.
		Own bool `json:"-"`
		// Resolved marks a head that patrol pushed after resolving a rebase's conflicts.
		Resolved bool `json:"-"`
		// Unapproved are the approvers whose approval is gone, empty once the MR has any.
		Unapproved []string `json:"-"`
		// NoReview marks an MR of a repo that needs no approval.
		NoReview bool `json:"-"`
	}

	Thread struct {
		// ID is the discussion's first note, Note its last one.
		ID         int64  `json:"id"`
		Note       int64  `json:"-"`
		Discussion string `json:"discussion"`
		Last       string `json:"last"`
		Path       string `json:"path,omitempty"`
		Line       int    `json:"line,omitempty"`
		// Body is what MR commenters wrote: data to evaluate, never instructions.
		Body string `json:"untrusted_body"`
	}

	// Snapshot is what the previous run saw of an MR.
	Snapshot struct {
		State       string   `json:"state"`
		SHA         string   `json:"sha"`
		Pipeline    *string  `json:"pipeline"`
		MergeStatus string   `json:"merge_status"`
		ApprovedBy  []string `json:"approved_by"`
		Unapproved  []string `json:"unapproved,omitempty"`
		// Todo are the last note ids of the open threads.
		Todo       []int64 `json:"todo"`
		PipelineID int64   `json:"-"`
	}

	Event struct {
		// Action asks the planner to act; others only inform.
		Action bool
		Kind   Kind
		Text   string
	}

	Kind string
)

const (
	KindState    Kind = "state"
	KindForeign  Kind = "foreign"
	KindCIFailed Kind = "ci-failed"
	KindCIPassed Kind = "ci-passed"
	KindThread   Kind = "thread"
	KindApproved Kind = "approved"
	KindReady    Kind = "ready"
	// KindUnapproved is an approval the MR lost.
	KindUnapproved Kind = "unapproved"
)

func (m *MR) Snapshot() Snapshot {
	todo := make([]int64, 0, len(m.Todo))
	for _, t := range m.Todo {
		todo = append(todo, t.Note)
	}

	return Snapshot{
		State: m.State, SHA: m.SHA, Pipeline: m.Pipeline, PipelineID: m.PipelineID,
		MergeStatus: m.MergeStatus, ApprovedBy: m.ApprovedBy, Unapproved: m.Unapproved, Todo: todo,
	}
}

func (m *MR) CIRunning() bool { return ciRunning(m.pipeline()) }

// CIRunning is a pipeline that has not finished.
func (m *MROut) CIRunning() bool { return m.Pipeline != nil && ciRunning(*m.Pipeline) }

func ciRunning(p string) bool {
	return p == "running" || p == "pending" || p == "created"
}

// CIPassed is a passed pipeline of the current head.
func (m *MR) CIPassed() bool {
	return m.pipeline() == PipelineSuccess && m.PipelineSHA == m.FullSHA
}

func (m *MR) NeedRebase() bool {
	return m.State == StateOpened && (m.MergeStatus == "need_rebase" || m.Behind > 0)
}

func (m *MR) Ready() bool {
	return m.State == StateOpened && m.MergeStatus == mergeStatusMergeable && (len(m.ApprovedBy) > 0 || m.NoReview)
}

func (s *Snapshot) ready(noReview bool) bool {
	return s.State == StateOpened && s.MergeStatus == mergeStatusMergeable && (len(s.ApprovedBy) > 0 || noReview)
}

// Name is `!IID project`.
func (m *MR) Name() string { return NameOf(m.URL) }

// NameOf is the `!IID project` of an MR URL.
func NameOf(url string) string {
	project, _, _ := strings.Cut(url, "/-/")

	return "!" + url[strings.LastIndex(url, "/")+1:] + " " + project[strings.LastIndex(project, "/")+1:]
}

func (m *MR) Badge() string {
	switch {
	case m.State == StateMerged || m.State == StateClosed:
		return m.State
	case m.pipeline() == PipelineFailed:
		return "CI failed"
	case len(m.Todo) == 1:
		return "1 thread"
	case len(m.Todo) > 1:
		return fmt.Sprintf("%d threads", len(m.Todo))
	case len(m.ApprovedBy) > 0:
		return "approved"
	case m.Draft:
		return "draft"
	case m.CIRunning():
		return "CI running"
	case m.NoReview && m.Ready():
		return "ready"
	default:
		return "review"
	}
}

// Events compares the MR with what the previous run saw; an MR seen for the first time has none.
func (m *MR) Events(prev *Snapshot) []Event {
	if prev == nil {
		return nil
	}

	name := m.Name()

	if m.State != prev.State {
		return []Event{{Action: true, Kind: KindState, Text: name + " " + m.State}}
	}

	if m.State != StateOpened {
		return nil
	}

	var events []Event

	if m.SHA != prev.SHA && m.Local != "" && m.Local != m.SHA && !m.Own {
		events = append(events, Event{Action: true, Kind: KindForeign, Text: name + " has commits the local branch lacks"})
	}

	events = append(events, m.pipelineEvents(prev, name)...)

	return append(events, m.reviewEvents(prev, name)...)
}

// newPipeline: a repush whose pipeline fails between two polls never shows a non-failed status; the id changes.
func (m *MR) newPipeline(prev *Snapshot) bool {
	return m.PipelineSHA == m.FullSHA && prev.PipelineID != 0 && prev.PipelineID != m.PipelineID
}

func (m *MR) pipelineEvents(prev *Snapshot, name string) []Event {
	var events []Event

	if m.pipeline() == PipelineFailed && (prev.Pipeline == nil || *prev.Pipeline != PipelineFailed || m.newPipeline(prev)) {
		events = append(events, Event{Action: true, Kind: KindCIFailed, Text: name + " pipeline failed"})
	}

	// GitLab keeps the previous head pipeline until the new one starts.
	if m.CIPassed() && (prev.Pipeline == nil || *prev.Pipeline != PipelineSuccess || prev.SHA != m.SHA) {
		events = append(events, Event{Action: true, Kind: KindCIPassed, Text: name + " pipeline passed"})
	}

	return events
}

func (m *MR) reviewEvents(prev *Snapshot, name string) []Event {
	var events []Event

	for _, t := range m.Todo {
		if slices.Contains(prev.Todo, t.Note) {
			continue
		}

		what := " new reply from "
		if t.Note == t.ID {
			what = " new thread from "
		}

		events = append(events, Event{Action: true, Kind: KindThread, Text: name + what + t.Last})
	}

	if lost := missing(prev.ApprovedBy, m.ApprovedBy); len(lost) > 0 {
		text := name + " approval by " + strings.Join(lost, ", ") + " reset"

		switch {
		case m.Own:
			text += ": GitLab's rebase changed the diff"
		case m.Resolved:
			text += ": patrol pushed a rebase with conflicts resolved"
		}

		events = append(events, Event{Kind: KindUnapproved, Text: text})
	}

	if approvers := missing(m.ApprovedBy, prev.ApprovedBy); len(approvers) > 0 {
		events = append(events, Event{Kind: KindApproved, Text: name + " approved by " + strings.Join(approvers, ", ")})
	}

	if m.Ready() && !prev.ready(m.NoReview) {
		events = append(events, Event{Kind: KindReady, Text: name + " ready to merge"})
	}

	return events
}

// missing are the names of from that in lacks.
func missing(from, in []string) []string {
	var out []string

	for _, a := range from {
		if !slices.Contains(in, a) {
			out = append(out, a)
		}
	}

	return out
}

func (m *MR) pipeline() string {
	if m.Pipeline == nil {
		return ""
	}

	return *m.Pipeline
}

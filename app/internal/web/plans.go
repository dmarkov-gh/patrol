package web

import (
	"context"
	"net/http"
)

// PlanWaitKind is what an item of a plan waits for.
type PlanWaitKind string

const (
	PlanWaitIssue   PlanWaitKind = "issue"
	PlanWaitCheck   PlanWaitKind = "check"
	PlanWaitUser    PlanWaitKind = "user"
	PlanWaitSlot    PlanWaitKind = "slot"
	PlanWaitUnfiled PlanWaitKind = "unfiled"
	PlanWaitOther   PlanWaitKind = "other"
)

type (
	// Plan is an agent's plan file with its items' states from the database; At is its last progress.
	Plan struct {
		Agent  string      `json:"agent"`
		Slug   string      `json:"slug"`
		Goal   string      `json:"goal,omitempty"`
		State  string      `json:"state"` // open, postponed or closed
		Until  string      `json:"until,omitempty"`
		Closed int         `json:"closed"`
		Total  int         `json:"total"`
		At     int64       `json:"at"`
		Items  []PlanEntry `json:"items"`
	}

	// PlanEntry is one item of a plan; State is its issue's, empty for an item with none.
	PlanEntry struct {
		N      string    `json:"n"`
		Title  string    `json:"title"`
		Issue  int64     `json:"issue,omitempty"`
		State  string    `json:"state,omitempty"`
		Done   bool      `json:"done,omitempty"`   // counted in the plan's Closed
		Closed string    `json:"closed,omitempty"` // how an item with no issue was settled
		Wait   *PlanWait `json:"wait,omitempty"`
	}

	// PlanWait is why an open item stands still. Ask is the user's open question or action, Agent who runs the check.
	PlanWait struct {
		Kind   PlanWaitKind `json:"kind"`
		Text   string       `json:"text,omitempty"`
		Issues []int64      `json:"issues,omitempty"`
		Ask    int64        `json:"ask,omitempty"`
		Due    int64        `json:"due,omitempty"`
		Agent  string       `json:"agent,omitempty"`
	}
)

// Plans lists the plans of every agent: the open ones by their last progress, oldest first, then postponed, then closed.
type Plans interface {
	Plans(ctx context.Context) ([]Plan, error)
}

func (s *Server) OnPlans(p Plans) { s.plans = p }

func (s *Server) plansJSON(w http.ResponseWriter, r *http.Request) {
	if s.plans == nil {
		http.Error(w, errNoDesk.Error(), http.StatusServiceUnavailable)

		return
	}

	plans, err := s.plans.Plans(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	s.writeJSON(w, append([]Plan{}, plans...))
}

// dumpPlans adds the plans; a list that fails to read is left out.
func (s *Server) dumpPlans(ctx context.Context, d *Dump) {
	if s.plans == nil {
		return
	}

	if plans, err := s.plans.Plans(ctx); err == nil {
		d.Plans = plans
	}
}

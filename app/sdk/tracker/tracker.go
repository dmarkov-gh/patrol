// Package tracker is the tracker service a feature reads and files items through.
package tracker

import (
	"slices"

	"patrol/internal/tracker"
)

type (
	// Item is one tracked item.
	Item = tracker.Item
	// Store keeps the items.
	Store = tracker.Store
	// Kind is an item's kind.
	Kind = tracker.Kind
	// State is an item's state.
	State = tracker.State
	// Filter selects items.
	Filter = tracker.Filter
	// NewItem is an item to file.
	NewItem = tracker.NewItem
	// Step is one step of an item.
	Step = tracker.Step
	// LandedPull is the payload of EventPullLanded.
	LandedPull = tracker.LandedPull
	// PullItem is a pull request's newest issue.
	PullItem = tracker.PullItem
	// Option is an answer an ask offers.
	Option = tracker.Option
)

// ErrNoItem is the error of an item the tracker does not hold.
var ErrNoItem = tracker.ErrNoItem

// The kinds, states, category and origin a feature names.
const (
	EventState         = tracker.EventState
	EventAsked         = tracker.EventAsked
	EventAnswered      = tracker.EventAnswered
	EventDeputyVerdict = tracker.EventDeputyVerdict
	EventPrepared      = tracker.EventPrepared
	EventLivePage      = tracker.EventLivePage
	EventDeputyLevel   = tracker.EventDeputyLevel
	EventDeputyTold    = tracker.EventDeputyTold
	EventDeputySummary = tracker.EventDeputySummary
	EventDeputyRecheck = tracker.EventDeputyRecheck
	EventFindingClass  = tracker.EventFindingClass
	EventExpect        = tracker.EventExpect
	EventPullLanded    = tracker.EventPullLanded
	KindIssue          = tracker.KindIssue
	KindPart           = tracker.KindPart
	KindReview         = tracker.KindReview
	StateLanded        = tracker.StateLanded
	StateDone          = tracker.StateDone
	StateWontfix       = tracker.StateWontfix
	StateMerged        = tracker.StateMerged
	StateAsking        = tracker.StateAsking
	ActApprove         = tracker.ActApprove
	ActLand            = tracker.ActLand
	CategoryKnowledge  = tracker.CategoryKnowledge
	OriginSteward      = tracker.OriginSteward
	RolePatrol         = tracker.RolePatrol
)

// SettledStates are the states an item ends in.
func SettledStates() []State { return tracker.SettledStates() }

// PartSkipSteps are the steps of a part's route that may be skipped.
func PartSkipSteps() []string { return tracker.PartSkipSteps() }

// PartRouteSteps lists every step of a part's route, in order.
func PartRouteSteps() []string {
	for _, r := range tracker.Reg().Routes {
		if r.Kind == tracker.KindPart {
			return slices.Clone(r.Steps)
		}
	}

	return nil
}

// ItemDir is the folder of item id under the work dir.
func ItemDir(work string, id int64) string { return tracker.ItemDir(work, id) }

// Items is the items' store.
type Items interface {
	Tracker() *Store
}

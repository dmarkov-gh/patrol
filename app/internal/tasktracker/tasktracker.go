// Package tasktracker is the role of the task tracker the app works against; a provider package implements Tracker.
package tasktracker

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"
)

type (
	// Tracker reads the user's own tasks and moves them along their workflow.
	Tracker interface {
		// Me names the account the tracker acts as.
		Me(ctx context.Context) (string, error)
		// Get reads a task of mine; ErrNotMine when it is not.
		Get(ctx context.Context, key string) (*Detail, error)
		// Text is the task as printed by `patrol jira get`.
		Text(ctx context.Context, key string) (string, error)
		// Search is my tasks matching query.
		Search(ctx context.Context, query string, limit int) ([]Task, error)
		// Lookup is the project's issues among the keys, whoever they are assigned to.
		Lookup(ctx context.Context, keys []string) ([]Task, error)
		// Type is the task type name and whether it sits above the standard level, as an epic does.
		Type(ctx context.Context, key string) (name string, epic bool, err error)
		// Status reads the status name of a project task, whoever it is assigned to.
		Status(ctx context.Context, key string) (string, error)
		// Transition moves one of my tasks to a status or along a named transition.
		Transition(ctx context.Context, key, name string) error
		// Transitions is one line per transition available to a readable task.
		Transitions(ctx context.Context, key string) (string, error)
		// Epic reads an epic of the project with every child, whoever it is assigned to; ErrNotEpic for another type.
		Epic(ctx context.Context, key string) (*Epic, error)
	}

	// Epic is an epic's head and its children in rank order.
	Epic struct {
		Task

		Type     string
		Children []Child
	}

	// Child is a task of an epic; Blockers are the issues its inward `Blocks` links name.
	Child struct {
		Task

		Mine     bool
		Blockers []Task
	}

	Task struct {
		Key      string
		Status   string
		Summary  string
		Assignee string
		// Foreign: the user is neither assignee nor reporter; false also when unknown.
		Foreign bool
		// EpicKey and EpicSummary are the parent epic; empty without one.
		EpicKey     string
		EpicSummary string
		// Priority is the priority's name and PriorityID its numeric id; Created and Updated are unix seconds. 0: unknown.
		Priority   string
		PriorityID int
		Created    int64
		Updated    int64
	}

	// Detail is the head of a task: `KEY [Type] Status — Summary` and an optional parent.
	Detail struct {
		Task

		Type, Parent, ParentType, ParentSummary string
		// ParentEpic: the parent sits above the standard task level.
		ParentEpic bool
	}

	// Statuses name the workflow.
	Statuses struct {
		Start     string   `json:"start"     yaml:"start"     doc:"what a started task moves to"`
		Startable []string `json:"startable" yaml:"startable" doc:"what a task may be started from"`
		Released  string   `json:"released"  yaml:"released"  doc:"what a shipped task moves to"`
		Done      []string `json:"done"      yaml:"done"      doc:"statuses that end a task"`
		Order     []string `json:"order"     yaml:"order"     doc:"the task list's group order"`
	}

	// Settings is what the core reads of the tracker's configuration.
	Settings struct {
		Site string
		// OpenQuery selects the tasks the task list shows.
		OpenQuery string
		Statuses  Statuses
		Timeout   time.Duration
	}
)

var (
	ErrConfig  = errors.New("jira is not configured")
	ErrKey     = errors.New("refused: not an issue key of the project")
	ErrNotMine = errors.New("not my task")
	ErrNoMove  = errors.New("no such transition")
	ErrNotEpic = errors.New("refused: not an epic of the project")
)

// Defaults fills the unset statuses with the stock workflow names.
func (s *Statuses) Defaults() {
	const todo = "To Do"

	s.Start = cmp.Or(s.Start, "In Progress")
	s.Released = cmp.Or(s.Released, "Done")

	if s.Startable == nil {
		s.Startable = []string{todo}
	}

	if s.Done == nil {
		s.Done = []string{s.Released}
	}

	if s.Order == nil {
		s.Order = []string{s.Start, todo}
	}
}

// IsStartable tells a status a task may be started from.
func (s *Statuses) IsStartable(status string) bool { return slices.Contains(s.Startable, status) }

// IsDone tells a status that ends a task.
func (s *Statuses) IsDone(status string) bool { return slices.Contains(s.Done, status) }

// Get is t's Get; ErrConfig on a nil t, as for Search, Type, Status and Transition.
func Get(ctx context.Context, t Tracker, key string) (*Detail, error) {
	if t == nil {
		return nil, ErrConfig
	}

	return t.Get(ctx, key)
}

func Search(ctx context.Context, t Tracker, query string, limit int) ([]Task, error) {
	if t == nil {
		return nil, ErrConfig
	}

	return t.Search(ctx, query, limit)
}

func Lookup(ctx context.Context, t Tracker, keys []string) ([]Task, error) {
	if t == nil {
		return nil, ErrConfig
	}

	return t.Lookup(ctx, keys)
}

func Type(ctx context.Context, t Tracker, key string) (name string, epic bool, err error) {
	if t == nil {
		return "", false, ErrConfig
	}

	return t.Type(ctx, key)
}

func Status(ctx context.Context, t Tracker, key string) (string, error) {
	if t == nil {
		return "", ErrConfig
	}

	return t.Status(ctx, key)
}

func ReadEpic(ctx context.Context, t Tracker, key string) (*Epic, error) {
	if t == nil {
		return nil, ErrConfig
	}

	return t.Epic(ctx, key)
}

func Transition(ctx context.Context, t Tracker, key, name string) error {
	if t == nil {
		return ErrConfig
	}

	return t.Transition(ctx, key, name)
}

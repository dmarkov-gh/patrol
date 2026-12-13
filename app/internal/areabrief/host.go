// Package areabrief builds the prompts of the area agents' runs and the leaders' share of them.
package areabrief

import (
	"context"
	"time"

	"patrol/internal/area"
	"patrol/internal/features"
	"patrol/internal/instruction"
	"patrol/internal/jobrun"
	"patrol/internal/preview"
	"patrol/internal/roles"
	"patrol/internal/tracker"
)

const (
	// Designer and Mechanic are the agents whose briefs differ from the others'.
	Designer = "designer"
	Mechanic = "mechanic"

	// History is the messages and runs of an agent a message run reads back.
	History = 10
	// DebriefsAtATime and LandedAtATime bound the steward's and foreman's lists.
	DebriefsAtATime = 3
	LandedAtATime   = 10
)

// Host is what a brief reads of patrol.
type Host interface {
	Manifest() *features.Manifest
	Roles() *roles.Table
	Runs() *area.Runs
	Areas() area.Areas
	Root() string
	Work() string
	Tracker() *tracker.Store
	Scripts() *jobrun.Scripts
	InstructionStore() *instruction.Instructions
	Held() map[int64]string
	LeaderDaily() time.Duration
	PurgedDebriefs(ctx context.Context) ([]preview.Debrief, error)
	Preview(ctx context.Context) (string, error)
	TakeDump(ctx context.Context, dir string) (string, error)
	StartDumpMain(ctx context.Context, dump string) (string, error)
	NoDumpPage(err error) string
	ForemanBrief(ctx context.Context) *LeaderBrief
	InspectorBrief(ctx context.Context) *LeaderBrief
}

// Brief builds the briefs over a Host.
type Brief struct{ Host }

// New is the briefs of h.
func New(h Host) *Brief { return &Brief{h} }

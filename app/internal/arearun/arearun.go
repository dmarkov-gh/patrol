// Package arearun runs the area role's runs: the dispatcher that starts what each idle agent has waiting, the settling
// of the runs that ended, the agents' deep passes and the wait the page shows.
package arearun

import (
	"context"
	"database/sql"
	"time"

	"patrol/internal/area"
	"patrol/internal/areabrief"
	"patrol/internal/areachat"
	"patrol/internal/areamsg"
	"patrol/internal/dashboard"
	"patrol/internal/features"
	"patrol/internal/jobrun"
	"patrol/internal/paths"
	"patrol/internal/session"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
	"patrol/internal/usage"
)

const (
	patrolName   = "patrol"
	queuedMax    = 1000
	needsYouMark = "needs you"
	areaSession  = "area"
)

// Settings are the config values the runs read, taken afresh on each use.
type Settings struct {
	Areas                                      area.Areas
	AreaParallel                               int
	AreaTimeout                                time.Duration
	BatchQuiet, BatchMax, NeedsQuiet, NeedsMax time.Duration
	FirstRecheck, QualityWindow                time.Duration
	HuntModel                                  string
}

// Env is where the runs live: the config, the working tree, the sessions and the board.
type Env interface {
	Settings() Settings
	Paths() *paths.Paths
	Sessions() *session.Sessions
	Board() *dashboard.Keeper
	Stopping() bool
}

// Stores are the stores and settlers the runs write through.
type Stores interface {
	Runs() *area.Runs
	Messages() *areamsg.Messages
	Chats() *areachat.Chats
	Tracker() *tracker.Store
	Tasks() *tasks.Tasks
	Brief() *areabrief.Brief
	ErrorRepeats(ctx context.Context) error
}

// Limits are the account usage limits.
type Limits interface {
	Held(profile string) string
	Note(ctx context.Context, profile string, l usage.Limits)
	Profile(agent string) string
}

// Features are the feature switches and the leaders' intake.
type Features interface {
	Manifest() *features.Manifest
	SwitchedBy(feature string) string
	IntakeOn(ctx context.Context, agent string) bool
}

// Acts are what a run's end hands back to patrol.
type Acts interface {
	Execute(ctx context.Context, run *area.Run, out *area.Output) area.Outcome
	OpenRun(ctx context.Context, id int64) (*area.Run, error)
	LockActs() (unlock func())
	Schema(agent string) string
	LandNames(ctx context.Context, added string) error
	EndDesign(ctx context.Context, run *area.Run)
	PushLoad(ctx context.Context)
	Scripts(db *sql.DB) *jobrun.Scripts
	SyncJobFaults(ctx context.Context)
}

// Runner runs the area runs.
type Runner struct {
	env  Env
	st   Stores
	lim  Limits
	feat Features
	acts Acts
}

// New is the runner over its collaborators.
func New(env Env, st Stores, lim Limits, feat Features, acts Acts) *Runner {
	return &Runner{env: env, st: st, lim: lim, feat: feat, acts: acts}
}

func (r *Runner) cfg() Settings { return r.env.Settings() }

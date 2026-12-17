package patrol

import (
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"patrol/internal/area"
	"patrol/internal/areabrief"
	"patrol/internal/bus"
	"patrol/internal/issueflow"
	"patrol/internal/roles"
	"patrol/internal/tracker"
)

const (
	agentDesigner   = areabrief.Designer
	agentCoder      = tracker.RoleCoder
	agentSupervisor = "supervisor"
	agentRenovator  = area.Renovator
	agentMechanic   = areabrief.Mechanic
	gitDiff         = "diff"
)

var ErrNoArea = errors.New("no such area")

func (p *Patrol) areaRuns() *area.Runs { return p.areaRunsOn(p.db) }

func (p *Patrol) areaRunsOn(db *sql.DB) *area.Runs {
	subs := p.modules().Subscriptions()
	handlers := make(map[string]bus.Handler, len(subs))

	for i := range subs {
		handlers[subs[i].Name] = subs[i].Run
	}

	r := &area.Runs{DB: db, Now: time.Now, FailLimit: p.cfg.SubscriptionFailures, Handlers: handlers, CheckCommand: p.commandCheck,
		Published: p.published, Refused: p.commandRefusal}
	if p.tracker != nil {
		r.Language = p.tracker.UserLanguage
	}

	if p.paths != nil {
		r.Work = p.paths.Work
	}

	return r
}

// published is features.Published, plus the `NAME.` kinds of each enabled local feature, which only the loop's set holds.
func (p *Patrol) published(kind string) ([]string, bool) {
	if keys, ok := p.manifest.Published(kind); ok {
		return keys, true
	}

	for i := range p.cfg.LocalFeatures {
		if row := &p.cfg.LocalFeatures[i]; row.Enable && strings.HasPrefix(kind, row.Name+".") {
			return nil, true
		}
	}

	return nil, false
}

// Areas is the registry the config gives.
func (p *Patrol) Areas() area.Areas { return p.cfg.Areas }

// AreaRuns keeps the area runs and the messages to areas.
func (p *Patrol) AreaRuns() *area.Runs { return p.areaRuns() }

func (p *Patrol) areaLog(run *area.Run) string {
	return issueflow.AreaLog(p.paths.Run, run.Area, run.ID)
}

// areaSchema is the run schema of agent: its outputs as its area row own bounds them.
func areaSchema(tb *roles.Table, agent string, own *area.Area, levels, targets []string) string {
	return area.Schema(agent, boundOutputs(tb, agent, own, len(targets) > 0), targets, levels...)
}

// hasOutput reports whether the run of agent may return the output.
func (p *Patrol) hasOutput(agent, output string) bool {
	return slices.Contains(p.Roles().OutputsOf(agent), output)
}

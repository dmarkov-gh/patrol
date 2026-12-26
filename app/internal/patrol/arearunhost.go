package patrol

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"

	"patrol/internal/area"
	"patrol/internal/areabrief"
	"patrol/internal/areachat"
	"patrol/internal/areamsg"
	"patrol/internal/arearun"
	"patrol/internal/dashboard"
	"patrol/internal/features"
	"patrol/internal/jobrun"
	"patrol/internal/paths"
	"patrol/internal/session"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
	"patrol/internal/usage"
)

// runHost is what the area runs read of Patrol, one value per collaborator interface of arearun.
type runHost struct{ p *Patrol }

func (h runHost) Settings() arearun.Settings {
	c := h.p.cfg

	return arearun.Settings{Areas: c.Areas, AreaParallel: c.AreaParallel, AreaTimeout: c.AreaTimeout, BatchQuiet: c.BatchQuiet,
		BatchMax: c.BatchMax, NeedsQuiet: c.NeedsQuiet, NeedsMax: c.NeedsMax, FirstRecheck: c.FirstRecheck,
		QualityWindow: c.QualityWindow, HuntModel: c.HuntModel}
}

func (h runHost) Paths() *paths.Paths         { return h.p.paths }
func (h runHost) Sessions() *session.Sessions { return h.p.sessions }
func (h runHost) Board() *dashboard.Keeper    { return h.p.board }
func (h runHost) Stopping() bool              { return h.p.stopping.Load() }

func (h runHost) Runs() *area.Runs            { return h.p.areaRuns() }
func (h runHost) Messages() *areamsg.Messages { return h.p.areaMessages() }
func (h runHost) Chats() *areachat.Chats      { return h.p.areaChats() }
func (h runHost) Tracker() *tracker.Store     { return h.p.tracker }
func (h runHost) Tasks() *tasks.Tasks         { return h.p.tasks }
func (h runHost) Brief() *areabrief.Brief     { return h.p.areaBrief() }
func (h runHost) ErrorRepeats(ctx context.Context) error {
	return h.p.areaBoard().FileErrorRepeats(ctx)
}

func (h runHost) Held(profile string) string { return h.p.usageHeld(profile) }
func (h runHost) Note(ctx context.Context, profile string, l usage.Limits) {
	h.p.NoteLimits(ctx, profile, "", l)
}
func (h runHost) Profile(agent string) string { return h.p.agentProfile(agent) }

func (h runHost) Manifest() *features.Manifest     { return h.p.manifest }
func (h runHost) SwitchedBy(feature string) string { return h.p.switchedBy(feature) }
func (h runHost) IntakeOn(ctx context.Context, agent string) bool {
	return h.p.readIntake().On(ctx, agent)
}

func (h runHost) Execute(ctx context.Context, run *area.Run, out *area.Output) area.Outcome {
	return h.p.Execute(ctx, run, out, viaRun)
}

func (h runHost) OpenRun(ctx context.Context, id int64) (*area.Run, error) {
	return h.p.openAreaRun(ctx, id)
}
func (h runHost) Schema(agent string) string { return h.p.answerSchema(agent) }
func (h runHost) PushLoad(ctx context.Context) {
	if h.p.publishLeaderLoad(ctx) && h.p.web != nil {
		h.p.web.Push()
	}
}
func (h runHost) Scripts(db *sql.DB) *jobrun.Scripts { return h.p.scriptsOn(db) }
func (h runHost) SyncJobFaults(ctx context.Context)  { h.p.syncJobFaults(ctx) }
func (h runHost) LandNames(ctx context.Context, added string) error {
	return h.p.landNames(ctx, namesText, added)
}

func (h runHost) LockActs() (unlock func()) {
	h.p.actMu.Lock()

	return h.p.actMu.Unlock
}

func (h runHost) EndDesign(ctx context.Context, run *area.Run) {
	h.p.endAreaPreview(ctx)

	_ = os.Remove(filepath.Join(areabrief.DesignDir(h.p.paths.Root, run), dumpFile))
}

// areaRunner runs the area runs.
func (p *Patrol) areaRunner() *arearun.Runner {
	h := runHost{p}

	return arearun.New(h, h, h, h, h)
}

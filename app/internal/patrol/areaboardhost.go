package patrol

import (
	"context"
	"database/sql"
	"time"

	"patrol/internal/area"
	"patrol/internal/areaboard"
	"patrol/internal/dashboard"
	"patrol/internal/features"
	"patrol/internal/jobrun"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

// boardHost is what the area board reads of Patrol.
type boardHost struct{ p *Patrol }

func (h boardHost) Manifest() *features.Manifest { return h.p.manifest }
func (h boardHost) Areas() []area.Area           { return h.p.cfg.Areas }
func (h boardHost) Window() int                  { return h.p.window() }
func (h boardHost) SeenFor() time.Duration       { return h.p.boardLimits().SeenFor }
func (h boardHost) ErrorRepeat() int             { return h.p.cfg.ErrorRepeat }
func (h boardHost) Profile(agent string) string  { return h.p.agentProfile(agent) }
func (h boardHost) ReadDB() *sql.DB              { return h.p.readDB() }
func (h boardHost) DB() *sql.DB                  { return h.p.db }
func (h boardHost) Tracker() *tracker.Store      { return h.p.tracker }
func (h boardHost) RunsOn(db *sql.DB) *area.Runs { return h.p.areaRunsOn(db) }

func (h boardHost) DeepJobRow(ctx context.Context, scripts *jobrun.Scripts, runs *area.Runs, a *area.Area) (web.Job, error) {
	return h.p.areaRunner().DeepJobRow(ctx, scripts, runs, a)
}

func (h boardHost) AreaWaits(ctx context.Context, d *web.Dashboard, runs *area.Runs) error {
	return h.p.areaRunner().Waits(ctx, d, runs)
}

func (h boardHost) AreasStamp(ctx context.Context) (string, error) { return h.p.areasStamp(ctx) }

func (h boardHost) LoopRows(ctx context.Context, scripts *jobrun.Scripts) ([]web.Job, error) {
	started, err := scripts.LastStarts(ctx, h.p.modules().LoopIDs())
	if err != nil {
		return nil, err
	}

	return dashboard.LoopJobRows(h.p.manifest, jobSpecsOf(h.p.manifest, h.p.cfg.Outer), h.p.cfg.jobOwners(), started), nil
}

// CountRuleCites recounts the design rules' cites the board shows.
func (p *Patrol) CountRuleCites(ctx context.Context) error { return p.areaBoard().CountCites(ctx) }

// garageLink sets d's moves and the Garage rows' verdicts and groups, as the page's Garage has them.
func (p *Patrol) garageLink(ctx context.Context, d *web.Dashboard) (err error) {
	ro := p.readDB()

	d.Moves, err = moveRows(ctx, ro)
	if err != nil {
		return err
	}

	return p.areaBoard().MechanicBoard(ctx, d, p.areaRunsOn(ro), ro)
}

// areaBoard is the area part of the board, made on first use.
func (p *Patrol) areaBoard() *areaboard.Board {
	p.boardOnce.Do(func() { p.areaBd = areaboard.New(boardHost{p}) })

	return p.areaBd
}

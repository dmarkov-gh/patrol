package patrol

import (
	"context"
	"time"

	"patrol/internal/area"
	"patrol/internal/areabrief"
	"patrol/internal/features"
	"patrol/internal/instruction"
	"patrol/internal/jobrun"
	"patrol/internal/preview"
	"patrol/internal/roles"
	"patrol/internal/tracker"
)

// briefHost is what the area briefs read of Patrol.
type briefHost struct{ p *Patrol }

func (h briefHost) Manifest() *features.Manifest                { return h.p.manifest }
func (h briefHost) Roles() *roles.Table                         { return h.p.Roles() }
func (h briefHost) Runs() *area.Runs                            { return h.p.areaRuns() }
func (h briefHost) Areas() area.Areas                           { return h.p.cfg.Areas }
func (h briefHost) Root() string                                { return h.p.paths.Root }
func (h briefHost) Work() string                                { return h.p.paths.Work }
func (h briefHost) Tracker() *tracker.Store                     { return h.p.tracker }
func (h briefHost) Scripts() *jobrun.Scripts                    { return h.p.scripts() }
func (h briefHost) InstructionStore() *instruction.Instructions { return h.p.instructions }
func (h briefHost) Held() map[int64]string                      { return h.p.held() }
func (h briefHost) LeaderDaily() time.Duration                  { return h.p.cfg.LeaderDaily }
func (h briefHost) NoDumpPage(err error) string                 { return noDumpPage(err) }

func (h briefHost) PurgedDebriefs(ctx context.Context) ([]preview.Debrief, error) {
	return h.p.previews.Debriefs(ctx)
}

func (h briefHost) Preview(ctx context.Context) (string, error) { return h.p.preview(ctx, "", true) }

func (h briefHost) TakeDump(ctx context.Context, dir string) (string, error) {
	return h.p.takeDump(ctx, dir)
}

func (h briefHost) StartDumpMain(ctx context.Context, dump string) (string, error) {
	return h.p.startDumpMain(ctx, dump)
}

func (h briefHost) ForemanBrief(ctx context.Context) *areabrief.LeaderBrief {
	return h.p.foremanBrief(ctx)
}

func (h briefHost) InspectorBrief(ctx context.Context) *areabrief.LeaderBrief {
	return h.p.inspectorBrief(ctx)
}

// areaBrief builds the area prompts.
func (p *Patrol) areaBrief() *areabrief.Brief { return areabrief.New(briefHost{p}) }

package patrol

import (
	"context"
	"database/sql"
	"time"

	"patrol/internal/area"
	"patrol/internal/areaout"
	"patrol/internal/instruction"
	"patrol/internal/issueflow"
	"patrol/internal/preview"
	"patrol/internal/queue"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

// outHost is what the area filer reads of Patrol.
type outHost struct{ p *Patrol }

func (h outHost) Tracker() *tracker.Store     { return h.p.tracker }
func (h outHost) Runs() *area.Runs            { return h.p.areaRuns() }
func (h outHost) ReadDB() *sql.DB             { return h.p.readDB() }
func (h outHost) Areas() area.Areas           { return h.p.cfg.Areas }
func (h outHost) Root() string                { return h.p.paths.Root }
func (h outHost) MaxRefusals() int            { return h.p.cfg.MaxRefusals }
func (h outHost) Runner() *issueflow.Runner   { return h.p.runner }
func (h outHost) Sessions() *session.Sessions { return h.p.sessions }
func (h outHost) Previews() *preview.Host     { return h.p.previews }
func (h outHost) Levels() *queue.Config       { return h.p.levels() }

func (h outHost) ReaderOfAgent(agent, run string) *instruction.Reader {
	return h.p.areaBrief().ReaderOfAgent(agent, run)
}

func (h outHost) AskOffBy(ctx context.Context, r *instruction.Reader, id int64, reason, repo string) error {
	return h.p.askOffBy(ctx, r, id, reason, repo)
}

func (h outHost) AreaAsk(ctx context.Context, run *area.Run, a *area.Ask) (int64, error) {
	return h.p.areaAsk(ctx, run, a)
}

func (h outHost) AreaInstruction(ctx context.Context, run *area.Run, in *area.Instruction) (int64, error) {
	return h.p.areaInstruction(ctx, run, in)
}

func (h outHost) AreaSetting(ctx context.Context, run *area.Run, s *area.SettingAdvice) (int64, error) {
	return h.p.recommend(ctx, run, s)
}

func (h outHost) OfferTask(ctx context.Context, run *area.Run, t *area.TaskOffer) (int64, error) {
	return h.p.instructions.Offer(ctx, run.Area, t.Title, t.Why, t.Requests)
}

func (h outHost) AttachShot(ctx context.Context, id int64, run *area.Run, shot string) error {
	return h.p.attachShot(ctx, id, run, shot)
}

func (h outHost) QualityRange(run *area.Run) (from, until int64) {
	return run.Started - int64(h.p.cfg.QualityWindow/time.Second), run.Started
}

// areaFiler files what area runs answered, made on first use.
func (p *Patrol) areaFiler() *areaout.Filer {
	p.filerOnce.Do(func() { p.filer = areaout.New(outHost{p}) })

	return p.filer
}

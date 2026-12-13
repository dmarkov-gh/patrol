package patrol

import (
	"time"

	"patrol/internal/area"
	"patrol/internal/areamsg"
	"patrol/internal/areaout"
	"patrol/internal/dashboard"
	"patrol/internal/issueflow"
	"patrol/internal/tracker"
)

// msgHost is what the message settling reads of Patrol.
type msgHost struct{ p *Patrol }

func (h msgHost) Runs() *area.Runs             { return h.p.areaRuns() }
func (h msgHost) Runner() *issueflow.Runner    { return h.p.runner }
func (h msgHost) Tracker() *tracker.Store      { return h.p.tracker }
func (h msgHost) Board() *dashboard.Keeper     { return h.p.board }
func (h msgHost) LimitGrace() time.Duration    { return h.p.cfg.LimitGrace }
func (h msgHost) AreaLog(run *area.Run) string { return h.p.areaLog(run) }
func (h msgHost) Filer() *areaout.Filer        { return h.p.areaFiler() }

// areaMessages settles run messages, made on first use.
func (p *Patrol) areaMessages() *areamsg.Messages {
	p.msgsOnce.Do(func() { p.msgs = areamsg.New(msgHost{p}) })

	return p.msgs
}

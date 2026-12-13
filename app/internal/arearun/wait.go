package arearun

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"patrol/internal/area"
	"patrol/internal/bus"
	"patrol/internal/web"
)

const (
	queueTextMax = 120

	// AnchorDeepJob is the agent page's Jobs tab, where a queued deep request's job sits.
	AnchorDeepJob = "panel-jobs"

	KindFinding = "finding"
	deepRequest = "deep request"
)

// Waits sets Wait of each card of d.
func (r *Runner) Waits(ctx context.Context, d *web.Dashboard, runs *area.Runs) error {
	open, err := runs.Open(ctx)
	if err != nil {
		return err
	}

	for i := range d.Areas {
		if d.Areas[i].Wait, err = r.AgentWait(ctx, runs, &d.Areas[i].Area, open); err != nil {
			return err
		}
	}

	return nil
}

// AgentWait is the agent's queue in the dispatcher's order and why startAreaRuns has not started it; nil for an empty
// queue. It only reads: a stale `needs you` is left out, not superseded.
func (r *Runner) AgentWait(ctx context.Context, runs *area.Runs, a *area.Area, open []area.Run) (*web.AreaWait, error) {
	people, failures, err := r.Waiting(ctx, runs, a.Agent, false)
	if err != nil {
		return nil, err
	}

	deep, err := runs.QueuedDeep(ctx, a.Agent)
	if err != nil {
		return nil, err
	}

	if len(people)+len(failures)+len(deep) == 0 {
		return nil, nil //nolint:nilnil // nil is the empty queue
	}

	w := &web.AreaWait{Queue: queueRows(people, failures, deep)}
	w.Reason, w.Next = r.waitReason(ctx, a, open, people, failures, deep)

	return w, nil
}

// waitReason is why the dispatcher skips the agent, checked in its order, else the kind of run it starts next.
func (r *Runner) waitReason(ctx context.Context, a *area.Area, open []area.Run, people, failures []area.Message,
	deep []bus.DeepRow) (reason, next string) {
	if why := r.agentHeld(a.Agent, open); why != "" {
		return why, ""
	}

	var until time.Time

	if end, ok := r.batchEnd(a.Agent, people); ok && time.Now().Before(end) {
		people, until = nil, end
	}

	held := len(deep) > 0 && r.DeepHeld(ctx, a.Agent) != ""

	kind := pickRun(people, failures, deep, held)

	switch {
	case kind == "" && !until.IsZero():
		return "batching until " + until.Format("15:04"), ""
	case kind == "":
		return "held · " + HeldIntakeOff, ""
	}

	return r.startBlock(a.Agent, kind, open)
}

// startBlock is why startIdleArea does not start a run of kind, else kind.
func (r *Runner) startBlock(agent, kind string, open []area.Run) (reason, next string) {
	switch {
	case kind == area.KindDeep && deepRunning(open) >= r.cfg().AreaParallel:
		return fmt.Sprintf("deep slots full (%d of %d)", deepRunning(open), r.cfg().AreaParallel), ""
	case r.AutoRunHeld(agent, kind):
		return "feature off", ""
	}

	return "", kind
}

// agentHeld is why startAreaRuns passes the agent by before it looks at its queue, "" for neither.
func (r *Runner) agentHeld(agent string, open []area.Run) string {
	for i := range open {
		if open[i].Area == agent {
			return fmt.Sprintf("busy with run %d", open[i].ID)
		}
	}

	if r.lim.Held(r.lim.Profile(agent)) != "" {
		return "usage held"
	}

	return ""
}

func deepRunning(open []area.Run) int {
	n := 0

	for i := range open {
		if open[i].Kind == area.KindDeep {
			n++
		}
	}

	return n
}

// queueRows are the waiting deliveries in the dispatcher's order: people's messages, job findings, deep requests.
func queueRows(people, failures []area.Message, deep []bus.DeepRow) []web.QueueRow {
	rows := make([]web.QueueRow, 0, len(people)+len(failures)+len(deep))

	add := func(kind string, msgs []area.Message) {
		for i := range msgs {
			rows = append(rows, web.QueueRow{Kind: kind, ID: msgs[i].ID, Author: msgs[i].Author, Text: firstLine(msgs[i].Body),
				At: msgs[i].At, Anchor: "message-" + strconv.FormatInt(msgs[i].ID, 10)})
		}
	}

	add(area.KindMessage, people)
	add(KindFinding, failures)

	for i := range deep {
		rows = append(rows, web.QueueRow{Kind: area.KindDeep, ID: deep[i].ID, Author: deep[i].Sender, Text: deepRequest,
			Anchor: AnchorDeepJob})
	}

	return rows
}

// firstLine is the first line of s, cut to queueTextMax runes.
func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")

	if r := []rune(line); len(r) > queueTextMax {
		return string(r[:queueTextMax-1]) + "…"
	}

	return line
}

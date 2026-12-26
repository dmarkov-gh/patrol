package engine

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"patrol/internal/claude"
	"patrol/internal/supervise"
	"patrol/internal/tracker"
	"patrol/internal/usage"
)

// StepEnd is one step's end read in a flight; its done closes once Found holds what it read.
type StepEnd struct {
	done    chan struct{}
	Step    int64
	Item    int64
	Kind    tracker.Kind
	Attempt int
	Restart bool        // the settle after a patrol restart started it
	Stop    bool        // the flight stops the step's session first
	Timeout bool        // the time limit ends the step as Result; the flight only stops its session
	Result  string      // the timeout's result
	From    time.Time   // when its settle began, for the slow tick line
	late    atomic.Bool // its settle stopped waiting: the flight wakes the loop once done
	Found   EndFound
}

// EndFound is what an end flight read: the stop's error, the log, and the checkout as the step left it.
type EndFound struct {
	StopErr    error
	Log        LogResult
	Logged     bool
	Read       bool // the checkout's tree and base were read
	Changed    []string
	Tree, Base string
	ReviewBase string // a part review's origin base
	Reviewed   string // the commit of the tree a review round read, its ref not moved yet
	ReviewErr  error
	Settled    *tracker.End // what an issue's end flight settled its lane into; nil when it left the lane alone
	SettleErr  error
}

// EndReader reads a step's end in its flight, stopping its session first when stop says.
type EndReader func(ctx context.Context, st *tracker.Step, i *tracker.Item, stop bool) EndFound

// EndWaitAfter is how long a settle waits for its end flights before it leaves their ends to a later tick.
const EndWaitAfter = 250 * time.Millisecond

// EndAway stops the step's session as e asks and reads its end with read in a flight, one per item.
func (r *Engine) EndAway(ctx context.Context, st *tracker.Step, i *tracker.Item, e *StepEnd, read EndReader) {
	e.done, e.Step, e.Item, e.Kind, e.Attempt = make(chan struct{}), st.ID, i.ID, i.Kind, st.Attempt

	r.toldMu.Lock()
	if r.ends[i.ID] != nil {
		r.toldMu.Unlock()

		return
	}

	r.ends[i.ID] = e
	r.toldMu.Unlock()

	step, item := *st, *i
	bg := context.WithoutCancel(ctx)

	r.flights.Go(fmt.Sprintf("end #%d", item.ID), supervise.Drain, func() {
		fctx, cancel := r.Bounded(bg)
		defer cancel()

		if e.Timeout {
			e.Found.StopErr = r.sessions.Stop(fctx, SessionName(&step))
		} else {
			e.Found = read(fctx, &step, &item, e.Stop)
		}

		// A step that outlived a patrol reload has no exit hook.
		if e.Found.StopErr == nil {
			r.slimLog(bg, &step, r.StepLog(&step))
		}

		close(e.done)

		if e.late.Load() {
			r.Wake()
		}
	})
}

// ReadEnd stops the step's session when stop says, then reads its log and the checkout; more adds the issue's reads.
func (r *Engine) ReadEnd(ctx context.Context, st *tracker.Step, i *tracker.Item, stop bool,
	more func(ctx context.Context, f *EndFound),
) EndFound {
	var f EndFound

	if stop {
		if f.StopErr = r.sessions.Stop(ctx, SessionName(st)); f.StopErr != nil {
			return f
		}
	}

	f.Log, f.Logged = ReadLog(r.StepLog(st))

	if !TreeStep(st.Step) || st.Step == tracker.StepTest && i.Kind == tracker.KindPart {
		return f
	}

	co := r.Checkout(i.Kind)

	f.Read = true
	if changed, tree, err := co.State(ctx, i); err == nil {
		f.Changed, f.Tree = changed, tree
	}

	if st.Step == tracker.StepReview && i.Kind == tracker.KindPart {
		if b, err := r.parts.Base(ctx, co.Dir(i)); err == nil {
			f.ReviewBase = b
		}
	}

	if more != nil {
		more(ctx, &f)
	}

	return f
}

// TreeStep says the step's end records the checkout's tree and base.
func TreeStep(step string) bool {
	return step != tracker.StepTriage && step != tracker.StepGroom && step != tracker.StepPlan && step != tracker.StepMockup
}

// WaitEnds waits for the flights of ends within one EndWait, telling moved of each; one done after it wakes the loop,
// one done before it is applied by the ApplyEnds that follows.
func (r *Engine) WaitEnds(ends []*StepEnd, moved func(e *StepEnd)) {
	timer := time.NewTimer(cmp.Or(r.EndWait, EndWaitAfter))
	defer timer.Stop()

	late := false

	for _, e := range ends {
		if !late {
			select {
			case <-e.done:
			case <-timer.C:
				late = true
			}
		}

		if late {
			e.late.Store(true)
		}

		moved(e)
	}
}

// ApplyEnds applies with apply each end whose flight is done, oldest step first.
func (r *Engine) ApplyEnds(ctx context.Context, apply func(context.Context, *StepEnd)) {
	var done []*StepEnd

	r.toldMu.Lock()

	for id, e := range r.ends {
		select {
		case <-e.done:
			done = append(done, e)

			delete(r.ends, id)
		default:
		}
	}

	r.toldMu.Unlock()

	slices.SortFunc(done, func(a, b *StepEnd) int { return cmp.Compare(a.Step, b.Step) })

	for _, e := range done {
		apply(ctx, e)
	}
}

// EndPending says the item's step end is read outside the tick or waits to be applied.
func (r *Engine) EndPending(id int64) bool {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return r.EndPendingLocked(id)
}

// EndPendingLocked is EndPending under toldMu.
func (r *Engine) EndPendingLocked(id int64) bool { return r.ends[id] != nil }

// WaitEnd waits for the flight of the item's step end, the session stop included.
func (r *Engine) WaitEnd(id int64) {
	r.toldMu.Lock()
	e := r.ends[id]
	r.toldMu.Unlock()

	if e != nil {
		<-e.done
	}
}

// Answer is a step's final JSON.
type Answer struct {
	tracker.Output

	Result string `json:"result"`
}

// LogResult is what a step's log ends with, the model its init line names and the rate limits its last event reports.
type LogResult struct {
	Answer   *Answer
	IsError  bool
	Tokens   int
	Duration time.Duration
	Denied   []string
	Model    string
	Limits   usage.Limits
	APIError string // "api error STATUS: RESULT" when the log ends in an API error that is no usage limit

	BrowserError string // set when the log has browser calls and none succeeded
}

// Fenced is the JSON a step wrote in its result text, fences stripped.
func Fenced(text string) []byte {
	if i := strings.Index(text, "```"); i >= 0 {
		text = text[i+3:]
		if j := strings.LastIndex(text, "```"); j >= 0 {
			text = text[:j]
		}

		text = strings.TrimPrefix(strings.TrimSpace(text), "json")
	}

	return []byte(strings.TrimSpace(text))
}

// ReadLog is the last `result` line of a step's log; false when there is none.
func ReadLog(path string) (LogResult, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return LogResult{}, false
	}

	_, r, ok := claude.LastResult(data)
	if !ok {
		return LogResult{}, false
	}

	out := parse(&r)
	out.Model = initModel(bytes.Split(data, []byte("\n")))
	out.Limits, _ = usage.ParseLimits(data)
	out.BrowserError = claude.BrowserFailure(data)

	if out.Limits.Rejected {
		out.APIError = ""
	}

	return out, true
}

// initModel is the model the session's init line names: the one the agent ran on.
func initModel(lines [][]byte) string {
	for _, line := range lines {
		if !bytes.Contains(line, []byte(`"subtype":"init"`)) {
			continue
		}

		if r, ok := claude.ParseLine(line); ok && r.Subtype == "init" {
			return r.Model
		}
	}

	return ""
}

func parse(r *claude.Record) LogResult {
	out := LogResult{
		Tokens:   r.Usage.Spent(),
		Duration: time.Duration(r.DurationMS) * time.Millisecond,
		IsError:  r.IsError,
	}

	for _, d := range r.Denials {
		out.Denied = append(out.Denied, d.Tool)
	}

	if r.APIFailed() {
		out.APIError = strings.TrimSpace(fmt.Sprintf("api error %d: %s", r.APIErrorStatus, r.Result))
	}

	raw := []byte(r.Structured)
	if len(raw) == 0 || string(raw) == "null" {
		raw = Fenced(r.Result)
	}

	var a Answer
	if json.Unmarshal(raw, &a) == nil && a.Result != "" {
		out.Answer = &a
	}

	return out
}

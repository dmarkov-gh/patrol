package session

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"patrol/internal/claude"
)

// Detacher is what a headless call needs of patrol's sessions.
type Detacher interface {
	Detached(ctx context.Context, s *Session, args []string, prompt, log string, onExit func()) error
	Stop(ctx context.Context, name string) error
}

// Bounds limit a headless call; no Tokens, no token cap.
type Bounds struct {
	Timeout, Poll time.Duration
	Tokens        int
}

// Outcome is how a headless call ended; End is "" when claude exited on its own.
type Outcome struct {
	End, Model string
	Tokens     int
	Result     *claude.Record // nil without a result line
}

const (
	EndTimeout = "timeout"
	EndTokens  = "tokens"
	EndLaunch  = "launch"
)

// HeadlessPoll is how often a call's log is read for its tokens.
const HeadlessPoll = 2 * time.Second

const stopWait = 30 * time.Second

// RunHeadless runs args as s, its output in log, until it exits or b stops it; opened (if any) runs before the launch.
func RunHeadless(ctx context.Context, d Detacher, s *Session, args []string, prompt, log string, b Bounds,
	opened func() error,
) (Outcome, error) {
	if err := os.MkdirAll(filepath.Dir(log), 0o755); err != nil {
		return Outcome{}, fmt.Errorf("headless log dir: %w", err)
	}

	if opened != nil {
		if err := opened(); err != nil {
			return Outcome{}, err
		}
	}

	done := make(chan struct{})

	if err := d.Detached(ctx, s, args, prompt, log, func() { close(done) }); err != nil {
		return Outcome{End: EndLaunch}, fmt.Errorf("headless launch: %w", err)
	}

	end := waitHeadless(ctx, d, s.Name, log, b, done)
	out := ReadOutcome(log)
	out.End = end

	return out, nil
}

// waitHeadless is why the session was stopped, "" when it ended on its own.
func waitHeadless(ctx context.Context, d Detacher, name, log string, b Bounds, done <-chan struct{}) string {
	deadline := time.NewTimer(b.Timeout)
	defer deadline.Stop()

	tick := time.NewTicker(cmp.Or(b.Poll, HeadlessPoll))
	defer tick.Stop()

	end := ""

	for end == "" {
		select {
		case <-done:
			return ""
		case <-tick.C:
			if o := ReadOutcome(log); b.Tokens > 0 && o.Tokens > b.Tokens && o.Result == nil {
				end = EndTokens
			}
		case <-deadline.C:
			end = EndTimeout
		case <-ctx.Done():
			end = ctx.Err().Error()
		}
	}

	_ = d.Stop(context.WithoutCancel(ctx), name)

	select {
	case <-done:
	case <-time.After(stopWait):
	}

	return end
}

// ReadOutcome takes the log's model and result record; the tokens are the result's, else the messages' once per id.
func ReadOutcome(log string) Outcome {
	var o Outcome

	data, err := os.ReadFile(log)
	if err != nil {
		return o
	}

	spend := claude.Spend{}

	for line := range bytes.SplitSeq(data, []byte("\n")) {
		r, ok := claude.ParseLine(line)

		switch {
		case !ok:
		case r.Subtype == "init":
			o.Model = r.Model
		default:
			spend.Add(&r)
		}
	}

	o.Tokens = spend.Total()

	if _, res, ok := claude.LastResult(data); ok {
		o.Result, o.Tokens = &res, res.Usage.Spent()
	}

	return o
}

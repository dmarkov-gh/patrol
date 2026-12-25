package patrol

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"patrol/internal/issueflow"
	"patrol/internal/preview"
	"patrol/internal/proc"
	"patrol/internal/sock"
	"patrol/internal/supervise"
	"patrol/internal/tracker"
)

// landedReadWait bounds the read of a caller's request.
const landedReadWait = 10 * time.Second

var (
	errLandedBusy  = errors.New("another expert call holds the pages")
	errNotLanded   = errors.New("the issue has no landed commit")
	errLandedLocal = errors.New("the issue landed in local/ only, which the fixture page does not show")
	errLandedAhead = errors.New("the running build does not hold the land")
	errLandedWait  = errors.New("the pages were not up in time")
	errLandedWhy   = errors.New("patrol refused")
)

// LandedRequest asks for the pages of a landed issue; they serve until its connection closes.
type LandedRequest struct {
	Issue int64 `json:"issue"`
}

// LandedReply is the two pages and the commits they are built from, or Why there are none.
type LandedReply struct {
	After     string `json:"after,omitempty"`
	AfterRev  string `json:"after_rev,omitempty"`
	Before    string `json:"before,omitempty"`
	BeforeRev string `json:"before_rev,omitempty"`
	Why       string `json:"why,omitempty"`
}

func hasLandedSHA(i *tracker.Item) bool {
	return i.Kind == tracker.KindIssue && (i.State == tracker.StateLanded || i.State == tracker.StateDone) && i.SHA != ""
}

// ServeLandedPages serves each expert call on the landed socket the pages of its issue until ctx ends, first stopping
// those an earlier process left.
func (p *Patrol) ServeLandedPages(ctx context.Context) error {
	p.stopLanded(ctx)

	path, err := LandedSocket()
	if err != nil {
		return err
	}

	l, err := sock.Listen(ctx, path)
	if err != nil {
		return fmt.Errorf("landed socket: %w", err)
	}

	stop := context.AfterFunc(ctx, func() { _ = l.Close() })
	defer stop()

	for {
		conn, aerr := l.Accept()
		if aerr != nil {
			if ctx.Err() != nil {
				return nil
			}

			return fmt.Errorf("landed socket: %w", aerr)
		}

		p.goGuarded(ctx, &p.sup, "landed pages", supervise.Cut, func() { p.serveLanded(ctx, conn) })
	}
}

// serveLanded starts the pages conn asks for, replies, and stops them once the caller hangs up.
func (p *Patrol) serveLanded(ctx context.Context, conn net.Conn) {
	defer func() { _ = conn.Close() }()

	_ = conn.SetReadDeadline(time.Now().Add(landedReadWait))

	var req LandedRequest
	if err := json.NewDecoder(conn).Decode(&req); err != nil {
		replyLanded(conn, &LandedReply{Why: "bad request: " + err.Error()})

		return
	}

	_ = conn.SetReadDeadline(time.Time{})

	if !p.landedMu.TryLock() {
		replyLanded(conn, &LandedReply{Why: errLandedBusy.Error()})

		return
	}
	defer p.landedMu.Unlock()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	p.goGuarded(ctx, &p.sup, "landed caller", supervise.Cut, func() {
		defer cancel()

		_, _ = io.Copy(io.Discard, conn)
	})

	item, err := p.tracker.Get(ctx, req.Issue)
	if err != nil {
		replyLanded(conn, &LandedReply{Why: err.Error()})

		return
	}

	start := p.landedStart
	if start == nil {
		start = p.startLanded
	}

	reply, stop, err := start(ctx, &item)
	if err != nil {
		replyLanded(conn, &LandedReply{Why: err.Error()})

		return
	}
	defer stop()

	if replyLanded(conn, &reply) {
		<-ctx.Done()
	}
}

// replyLanded sends r and says whether the caller took it; one that hung up is no fault.
func replyLanded(conn net.Conn, r *LandedReply) bool {
	return json.NewEncoder(conn).Encode(r) == nil
}

// startLanded serves the running build's page and the page of the parent of i's commit; stop ends both.
func (p *Patrol) startLanded(ctx context.Context, i *tracker.Item) (r LandedReply, stop func(), err error) {
	r.AfterRev = p.runningRev()

	switch {
	case !hasLandedSHA(i):
		return r, nil, errNotLanded
	case strings.HasPrefix(i.SHA, issueflow.LocalSHAPrefix):
		return r, nil, errLandedLocal
	case !p.runsLanded(ctx, i):
		return r, nil, fmt.Errorf("%w: it is of %s, the land is %s", errLandedAhead, shortRev(r.AfterRev), shortRev(i.SHA))
	}

	if r.BeforeRev, err = proc.Git(ctx, p.paths.Root, "rev-parse", "--verify", i.SHA+"^"); err != nil {
		return r, nil, fmt.Errorf("the commit before the land: %w", err)
	}

	if eerr := p.previews.NewPreviewEpoch(); eerr != nil {
		return r, nil, eerr
	}

	bin, err := p.previewBinary(ctx)
	if err != nil {
		return r, nil, err
	}

	stop = func() { p.stopLanded(ctx) }

	if r.Before, err = p.landedBefore(ctx, r.BeforeRev); err == nil {
		r.After, err = p.previews.StartLandedPage(ctx, preview.LandedAfter, bin, p.cfg.Experts.Timeout)
	}

	if err != nil {
		stop()

		return r, nil, err
	}

	return r, stop, nil
}

// landedBefore serves the page of rev.
func (p *Patrol) landedBefore(ctx context.Context, rev string) (string, error) {
	p.buildMu.Lock()
	defer p.buildMu.Unlock()

	bin, err := p.landedBaseBinary(ctx, rev)
	if err != nil {
		return "", err
	}

	return p.previews.StartLandedPage(ctx, preview.LandedBefore, bin, p.cfg.Experts.Timeout)
}

// stopLanded ends the landed pages, a cancelled ctx or not.
func (p *Patrol) stopLanded(ctx context.Context) {
	ctx = context.WithoutCancel(ctx)

	if err := p.previews.StopLandedPages(ctx); err != nil {
		p.board.Errorf(ctx, "landed-pages", "  stop the pages of an expert call: %v", err)
	}
}

// landedPages has the running patrol serve the pages of the landed issue item and returns the prompt's lines on them, or
// on why there are none, and the wait; the pages serve until release. Without a landed issue there is no text.
func (p *Patrol) landedPages(ctx context.Context, item int64) (text string, waited time.Duration, release func()) {
	release = func() {}

	if item == 0 {
		return "", 0, release
	}

	start := time.Now()

	i, err := p.tracker.Get(ctx, item)
	if errors.Is(err, tracker.ErrNoItem) || err == nil && !hasLandedSHA(&i) {
		return "", 0, release
	}

	var r LandedReply
	if err == nil {
		r, release, err = p.dialLanded(ctx, item)
	}

	if err != nil {
		return fmt.Sprintf("No pages: %v; answer from docs/ui, the kit and ui/src.", err), time.Since(start), release
	}

	return fmt.Sprintf("The page with the land (the running build %s, later lands included): %s\n"+
		"The page before the land (%s, the parent of #%d's commit): %s",
		shortRev(r.AfterRev), r.After, shortRev(r.BeforeRev), item, r.Before), time.Since(start), release
}

// dialLanded asks the running patrol for item's pages, waiting at most half of the call's time; release hangs up.
func (p *Patrol) dialLanded(ctx context.Context, item int64) (r LandedReply, release func(), err error) {
	none := func() {}

	dial := p.landedDial
	if dial == nil {
		dial = dialLandedSocket
	}

	conn, err := dial(ctx)
	if err != nil {
		return r, none, fmt.Errorf("patrol is not reached: %w", err)
	}

	unhook := context.AfterFunc(ctx, func() { _ = conn.Close() })
	release = func() {
		unhook()

		_ = conn.Close()
	}

	wait := p.cfg.Experts.Timeout / 2 //nolint:mnd // half
	_ = conn.SetDeadline(time.Now().Add(wait))

	if err = json.NewEncoder(conn).Encode(LandedRequest{Issue: item}); err == nil {
		err = json.NewDecoder(conn).Decode(&r)
	}

	switch {
	case errors.Is(err, os.ErrDeadlineExceeded):
		err = fmt.Errorf("%w: %s", errLandedWait, wait)
	case err != nil:
		err = fmt.Errorf("patrol gave no pages: %w", err)
	case r.Why != "":
		err = fmt.Errorf("%w: %s", errLandedWhy, r.Why)
	default:
		return r, release, nil
	}

	release()

	return r, none, err
}

func dialLandedSocket(ctx context.Context) (net.Conn, error) {
	path, err := LandedSocket()
	if err != nil {
		return nil, err
	}

	return sock.Dial(ctx, path)
}

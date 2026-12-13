package patrol

import (
	"context"
	"errors"
	"net"
	"time"
)

// errNoAnswer marks a network job run that got no answer from the site.
var errNoAnswer = errors.New("no answer")

// noAnswer is a run that never reached the site: a timeout without an answer or a dial error.
func noAnswer(err error) bool {
	var nerr net.Error

	return errors.Is(err, errNoAnswer) || errors.As(err, &nerr)
}

// noteNetwork feeds a network job's result to the jobs checks: an answered run or one that got no answer; any other
// error says nothing about the site.
func (p *Patrol) noteNetwork(ctx context.Context, err error) {
	if err != nil && !noAnswer(err) {
		return
	}

	now := time.Now()

	if hold, tripped := p.reg.NoteJobs(now, err == nil); tripped {
		p.board.Sayf("network jobs got no answer, holding them %s", hold)
	}

	_ = p.applyChecks(ctx, now)
}

// startChecks holds the features of checks that have not answered yet.
func (p *Patrol) startChecks(ctx context.Context) {
	_ = p.applyChecks(ctx, time.Now())
}

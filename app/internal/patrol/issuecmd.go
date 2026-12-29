package patrol

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"patrol/internal/tracker"
)

// The user's taps on an issue card; `scripts/patrol issue …` runs the same runner calls.
const (
	cmdIssueStop  = "issue-stop"
	cmdIssueReset = "issue-reset"
	cmdIssueClose = "issue-close"
	cmdIssueRetry = "issue-retry"
	cmdIssueSkip  = "issue-skip"
	cmdIssueLevel = "issue-level"
	cmdIssueLive  = "issue-live"
)

// issueCommand runs `issue-stop|reset ID[ -- TEXT]`, `issue-retry ID STEP[ -- TEXT]`,
// `issue-level ID LEVEL[ -- WHY]`, `issue-live ID`, `issue-close ID -- REASON` and `issue-skip ID STEP -- REASON`.
func (p *Patrol) issueCommand(ctx context.Context, cmd, arg string) error {
	target, reason, _ := strings.Cut(arg, " -- ")
	f := strings.Fields(target)

	id, err := strconv.ParseInt(firstOf(f), 10, 64)
	if err != nil {
		return fmt.Errorf("bad argument %q", arg)
	}

	rest := strings.Join(f[1:], " ")
	reason = strings.TrimSpace(reason)

	switch cmd {
	case cmdIssueStop:
		return p.runner.StopIssue(ctx, id, reason)
	case cmdIssueReset:
		return p.runner.ResetItem(ctx, id, tracker.KindIssue, reason)
	case cmdIssueRetry:
		return p.runner.RetryIssue(ctx, id, rest, reason)
	case cmdIssueSkip:
		return p.runner.SkipIssueStep(ctx, id, rest, reason)
	case cmdIssueLevel:
		return p.runner.LevelIssue(ctx, id, tracker.AuthorUser, rest, reason)
	case cmdIssueLive:
		return p.runner.OpenLivePage(ctx, id)
	}

	return p.closeIssue(ctx, id, reason)
}

// closeIssue settles an open issue as wontfix for the user, with the reason in its conversation.
func (p *Patrol) closeIssue(ctx context.Context, id int64, reason string) error {
	i, err := p.tracker.Get(ctx, id)
	if err != nil {
		return err
	}

	switch {
	case i.Kind != tracker.KindIssue || !i.Open():
		return fmt.Errorf("%w: #%d is no open issue", tracker.ErrState, id)
	case reason == "":
		return fmt.Errorf("%w: a close needs a reason", tracker.ErrState)
	}

	return p.runner.Close(ctx, id, "The user closed it: "+reason)
}

// deleteIssue erases a closed issue and its files; an open one is refused.
func (p *Patrol) deleteIssue(ctx context.Context, arg string) error {
	id, err := strconv.ParseInt(arg, 10, 64)
	if err != nil {
		return fmt.Errorf("bad argument %q", arg)
	}

	i, err := p.tracker.Get(ctx, id)
	if err != nil {
		return err
	}

	if i.Kind != tracker.KindIssue || i.Open() {
		return fmt.Errorf("%w: #%d is %s: close it first", tracker.ErrState, id, i.State)
	}

	return p.tracker.Delete(ctx, p.paths.Work, id)
}

func firstOf(f []string) string {
	if len(f) == 0 {
		return ""
	}

	return f[0]
}

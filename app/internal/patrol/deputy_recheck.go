package patrol

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"patrol/internal/area"
	"patrol/internal/bus"
	"patrol/internal/deputy"
	"patrol/internal/features"
	"patrol/internal/proc"
	"patrol/internal/store"
	"patrol/internal/tracker"
)

// recheckAgent rechecks the deputy's answers.
const recheckAgent = "guard"

// deputyRecheck counts the issues guard has to recheck and sends their message once there are enough of them; with no guard
// among the areas they only count.
func (p *Patrol) deputyRecheck(ctx context.Context) error {
	if err := p.tracker.SettleRechecks(ctx); err != nil {
		return err
	}

	lost, err := p.tracker.GiveUpRechecks(ctx)
	if err != nil {
		return err
	}

	if len(lost) > 0 {
		p.board.Errorf(ctx, "deputy-recheck", "  deputy: %s left the recheck of %d answers unanswered after %d messages: %v",
			recheckAgent, len(lost), tracker.RecheckSends, lost)
	}

	if _, ok := p.Areas().Get(recheckAgent); !ok {
		return nil
	}

	rows, err := p.tracker.DueRechecks(ctx)
	if err != nil || len(rows) == 0 {
		return err
	}

	issues := make([]deputy.RecheckIssue, 0, len(rows))

	for k := range rows {
		i := deputy.RecheckIssue{Recheck: rows[k]}

		var rerr error
		if i.Reverts, rerr = p.revertsOf(ctx, i.SHA); rerr != nil {
			i.Unread = rerr.Error()
		}

		issues = append(issues, i)
	}

	body := deputy.RecheckMessage(issues)

	return p.tracker.SendRechecks(ctx, rows, func(q store.Querier) (int64, error) {
		return p.areaRuns().SayOnceOn(ctx, q, recheckAgent, patrolName, body, bus.Topic{}, bus.ExpectsAnswer)
	})
}

var revertedCommit = regexp.MustCompile(`This reverts commit ([0-9a-f]{7,40})`)

// revertsOf are the commits on main after sha that say they revert it, by its hash or its subject.
func (p *Patrol) revertsOf(ctx context.Context, sha string) ([]string, error) {
	if sha == "" {
		return nil, nil
	}

	subject, err := proc.Git(ctx, p.paths.Root, "log", "-1", "--format=%s", sha, "--")
	if err != nil {
		return nil, err
	}

	log, err := proc.Git(ctx, p.paths.Root, "log", "--format=%H%x00%s%x00%b%x01", sha+".."+laneBase, "--")
	if err != nil {
		return nil, err
	}

	const fields = 3

	var out []string

	for entry := range strings.SplitSeq(log, "\x01") {
		parts := strings.SplitN(strings.TrimSpace(entry), "\x00", fields)
		if len(parts) != fields {
			continue
		}

		m := revertedCommit.FindStringSubmatch(parts[2])
		if len(m) > 1 && strings.HasPrefix(sha, m[1]) || strings.HasPrefix(parts[1], "Revert") && strings.Contains(parts[1], subject) {
			out = append(out, parts[0])
		}
	}

	return out, nil
}

// fileRechecked stores guard's answers to the recheck its run took, with the issues of its findings; none of a run that
// also took another agent's message.
func (p *Patrol) fileRechecked(ctx context.Context, run *area.Run, o *area.Outcome) {
	said := run.Output.DeputyRechecked
	if len(said) == 0 {
		return
	}

	messages, ok := p.patrolAsked(ctx, run, features.OutputDeputyRechecked, o)
	if !ok {
		return
	}

	for k := range said {
		r := &said[k]

		filed, err := p.tracker.AnswerRecheck(ctx, messages, r)
		if err != nil {
			o.Errors = append(o.Errors, fmt.Sprintf("the deputy's answer on #%d: %v", r.Item, err))

			continue
		}

		o.Actions = append(o.Actions, fmt.Sprintf("rechecked the deputy's answer on #%d", r.Item))

		if filed == 0 {
			continue
		}

		o.Issues = append(o.Issues, filed)

		if serr := p.areaFiler().SubscribeSettled(ctx, run.Area, filed, strings.TrimSpace(r.Title)); serr != nil {
			o.Errors = append(o.Errors, serr.Error())
		}
	}
}

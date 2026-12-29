package patrol

import (
	"context"
	"errors"
	"fmt"
	"time"

	"patrol/internal/claude"
	"patrol/internal/deputy"
	"patrol/internal/expert"
	"patrol/internal/instruction"
	"patrol/internal/issueflow"
	"patrol/internal/journal"
	"patrol/internal/session"
	"patrol/internal/supervise"
	"patrol/internal/tracker"
	"patrol/internal/usage"
)

const (
	// jobDeputy is the issues feature's job that runs DeputyPass.
	jobDeputy = "deputy"
	// judgeOpenWait is how long an opened row waits for the session of its run before it is freed.
	judgeOpenWait = time.Minute
)

// judge starts the approver's run of row on prompt and returns; the run outlives a reload, which recoverJudgements settles.
func (p *Patrol) judge(ctx context.Context, row *tracker.DeputyVerdict, prompt string) {
	ctx, v := context.WithoutCancel(ctx), *row

	p.judging.Store(v.ID, true)
	p.goGuarded(ctx, &p.sup, fmt.Sprintf("deputy run %d", v.ID), supervise.Cut, func() {
		defer p.judging.Delete(v.ID)

		if err := p.runJudge(ctx, p.sessions, &v, prompt, session.HeadlessPoll); err != nil {
			p.judgeFailed(ctx, &v, err)
		}
	})
}

func (p *Patrol) judgeFailed(ctx context.Context, row *tracker.DeputyVerdict, err error) {
	p.board.Errorf(ctx, "deputy-run", "  deputy: %s on ask %d of #%d: %v", row.Approver, row.Ask, row.Item, err)
}

// judgeSession is the session name and the log of the row's run.
func (p *Patrol) judgeSession(row *tracker.DeputyVerdict) (name, log string) {
	return fmt.Sprintf("%s:%s:%d", expert.SessionPrefix, row.Approver, row.ID),
		p.paths.RunPath("asks", fmt.Sprintf("%s-%d.jsonl", row.Approver, row.ID))
}

// runJudge runs the row's approver through d and settles the row; a run that never started frees it.
func (p *Patrol) runJudge(ctx context.Context, d session.Detacher, row *tracker.DeputyVerdict, prompt string, poll time.Duration) error {
	name, log := p.judgeSession(row)

	out, err := p.runAsk(ctx, d, &headlessAsk{agent: row.Approver, name: name, prompt: prompt, schema: deputy.JudgeSchema(), log: log,
		caller: tracker.AuthorDeputy, profile: p.agentProfile(row.Approver), timeout: p.cfg.Experts.Timeout, poll: poll, judge: true})
	if err != nil {
		return errors.Join(err, p.tracker.FreeVerdict(ctx, row.ID))
	}

	return p.endJudge(ctx, row, &out)
}

// judgeArgs is argv with the reading tools alone and nothing kept of the conversation.
func judgeArgs(argv []string) []string {
	return claude.Only(claude.Narrow(argv, "Bash", "WebSearch", "WebFetch", "Agent", "Edit", "Write", "NotebookEdit"),
		"Read", "Grep", "Glob", "StructuredOutput")
}

// endJudge stores what the row's run ended with and wakes the deputy; a run its account's limit cut frees the row and wakes
// nothing.
func (p *Patrol) endJudge(ctx context.Context, row *tracker.DeputyVerdict, out *session.Outcome) error {
	name, log := p.judgeSession(row)

	if l, ok := usage.ReadLimits(log); ok && l.Rejected {
		return p.tracker.FreeVerdict(ctx, row.ID)
	}

	j := p.judgement(row, out)

	ended, err := p.tracker.EndVerdict(ctx, row.ID, &tracker.VerdictEnd{Result: j.Result, Pick: j.Key, Action: j.Action, Note: j.Text,
		Decides: j.Decides, Reason: j.Reason, Why: j.Why, Facts: j.Facts, Tokens: int64(out.Tokens), Model: out.Model})
	if err != nil || !ended {
		return err
	}

	if out.Result != nil {
		err = claude.SlimLog(log)
	}

	c := expert.Call{Agent: row.Approver, Caller: expert.Caller{Session: tracker.AuthorDeputy, Item: row.Item}, End: out.End,
		Tokens: out.Tokens, Model: out.Model, Minutes: max(1, int(time.Since(time.Unix(row.Started, 0)).Round(time.Minute)/time.Minute))}
	_, rerr := journal.Record(ctx, p.db, c.Event(name))

	p.RunNow(jobDeputy)

	return errors.Join(err, rerr)
}

// judgement is the run's answer; a run with no result line is unsure, for the bound that stopped it.
func (p *Patrol) judgement(row *tracker.DeputyVerdict, out *session.Outcome) deputy.Judgement {
	if r := out.Result; r != nil {
		raw := []byte(r.Structured)
		if len(raw) == 0 || string(raw) == "null" {
			raw = issueflow.Fenced(r.Result)
		}

		return deputy.ParseJudgement(string(raw), row.Offers)
	}

	why := "it ended with no answer"

	switch out.End {
	case session.EndTimeout:
		why = fmt.Sprintf("it ran over %s", p.cfg.Experts.Timeout)
	case session.EndTokens:
		why = fmt.Sprintf("it spent over %d tokens", p.cfg.Experts.Tokens)
	}

	return deputy.Judgement{Result: deputy.ResultUnsure, Why: why}
}

// recoverJudgements settles the open runs an earlier process of patrol started: a dead one from its log, one over its time
// after a stop, and frees a row whose run never had a session.
func (p *Patrol) recoverJudgements(ctx context.Context) error {
	rows, err := p.tracker.OpenRuns(ctx)
	if err != nil {
		return err
	}

	for k := range rows {
		row := &rows[k]
		if _, running := p.judging.Load(row.ID); running {
			continue
		}

		if rerr := p.recoverJudge(ctx, row); rerr != nil {
			p.judgeFailed(ctx, row, rerr)
		}
	}

	return nil
}

func (p *Patrol) recoverJudge(ctx context.Context, row *tracker.DeputyVerdict) error {
	name, log := p.judgeSession(row)

	s, err := p.sessions.Get(ctx, name)
	if err != nil {
		return err
	}

	age, end := time.Since(time.Unix(row.Started, 0)), ""

	switch {
	case s == nil && age < judgeOpenWait:
		return nil
	case s == nil:
		return p.tracker.FreeVerdict(ctx, row.ID)
	case !p.stepAlive(s) && !s.Starting():
	case age < p.cfg.Experts.Timeout:
		return nil
	default:
		if serr := p.sessions.Stop(ctx, name); serr != nil {
			return serr
		}

		end = session.EndTimeout
	}

	out := session.ReadOutcome(log)
	out.End = end

	return p.endJudge(ctx, row, &out)
}

// deputyInstructions are the texts of the live instructions the deputy reads, and the ids of the live ones past the limit.
func (p *Patrol) deputyInstructions(ctx context.Context) (texts []string, over []int64, err error) {
	if p.instructions == nil {
		return nil, nil, nil
	}

	list, over, err := p.instructions.For(ctx, &instruction.Reader{Agent: deputy.Self})
	if err != nil {
		return nil, nil, fmt.Errorf("instructions of the deputy: %w", err)
	}

	for k := range list {
		if list[k].Live() {
			texts = append(texts, list[k].Text)
		}
	}

	return texts, over, nil
}

// judgeLimited says an approver's account takes no session now.
func (p *Patrol) judgeLimited(ctx context.Context, agent string) bool {
	profile := p.agentProfile(agent)
	_, rejected := p.limitRejected(ctx, profile)

	return rejected || p.usageHeld(profile) != ""
}

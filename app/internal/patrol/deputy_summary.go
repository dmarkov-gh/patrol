package patrol

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"patrol/internal/boardhealth"
	"patrol/internal/deputy"
	"patrol/internal/expert"
	"patrol/internal/issueflow"
	"patrol/internal/journal"
	"patrol/internal/session"
	"patrol/internal/supervise"
	"patrol/internal/tracker"
	"patrol/internal/usage"
	"patrol/internal/web"
)

const (
	// summariesPerDay bounds the summaries of a local day, on a return and on the user's ask together.
	summariesPerDay = 4
	// summariesShown bounds the summaries the board carries.
	summariesShown = 10
	// summaryBack is how far the first summary looks back when no break is known.
	summaryBack = 24 * time.Hour
)

var errSummary = errors.New("no summary now")

// userHere stores a beat of the page and wakes the deputy when it ends a break.
func (p *Patrol) userHere(ctx context.Context) {
	p.goGuarded(ctx, &p.sup, "page beat", supervise.Cut, func() {
		back, err := p.tracker.Beat(ctx, time.Now())
		if err != nil {
			p.board.Errorf(ctx, "page-beat", "  page: %v", err)

			return
		}

		if back {
			p.RunNow(jobDeputy)
		}
	})
}

// summaryState is what a summary would tell now, and off why none can be asked for.
type summaryState struct {
	since  int64
	facts  []tracker.SummaryFact
	news   bool // a fact is newer than the newest summary
	runs   int  // of today, as tokens
	tokens int64
	off    string
}

// summaryNow collects the facts since the last summary the user read, from the read pool.
func (p *Patrol) summaryNow(ctx context.Context, now time.Time) (*summaryState, error) {
	t := p.boardStore()

	presence, perr := t.Presence(ctx)
	from, newest, berr := t.SummaryBounds(ctx)
	runs, tokens, rerr := t.SummaryRuns(ctx, now)
	last, lerr := t.Summaries(ctx, 1)

	if err := errors.Join(perr, berr, rerr, lerr); err != nil {
		return nil, err
	}

	st := &summaryState{runs: runs, tokens: tokens, since: from}

	switch {
	case st.since != 0:
	case presence.AwaySince != 0:
		st.since = presence.AwaySince
	default:
		st.since = now.Add(-summaryBack).Unix()
	}

	data, err := t.SummaryData(ctx, st.since, now.Unix())
	if err != nil {
		return nil, err
	}

	found, err := boardhealth.Standing(ctx, p.readDB(), tracker.RoleSteward)
	if err != nil {
		return nil, err
	}

	for k := range found {
		data.Findings = append(data.Findings, tracker.SummaryFinding{Item: found[k].Item, Text: found[k].Text, Since: found[k].Since})
	}

	st.facts = deputy.SummaryFacts(&data)
	st.news = slices.ContainsFunc(st.facts, func(f tracker.SummaryFact) bool { return !f.Quiet && f.At >= newest })

	switch {
	case len(last) > 0 && last[0].Ended == 0:
		st.off = "one is being written"
	case !st.news:
		st.off = "nothing new since the last one"
	case runs >= summariesPerDay:
		st.off = fmt.Sprintf("%d were written today, the limit of a day", runs)
	case presence.AskedAt > newest:
		st.off = "asked for, it starts soon"
	}

	return st, nil
}

// summaryDue is why a summary is due, "" when none is.
func summaryDue(presence tracker.Presence, newest int64) string {
	switch {
	case max(presence.BackAt, presence.AskedAt) <= newest:
		return ""
	case presence.AskedAt > presence.BackAt:
		return tracker.SummaryAsked
	}

	return tracker.SummaryReturn
}

// summaryPass opens the summary the user's return or ask makes due and hands it to start with its prompt. One with
// nothing new or over the day's limit is no longer due; one that must wait stays so.
func (p *Patrol) summaryPass(ctx context.Context, now time.Time, start func(context.Context, *tracker.DeputySummary, string)) error {
	presence, err := p.tracker.Presence(ctx)
	if err != nil {
		return err
	}

	_, newest, err := p.tracker.SummaryBounds(ctx)
	if err != nil {
		return err
	}

	cause := summaryDue(presence, newest)
	if cause == "" || p.reloadHolds() || p.reloading.Load() || p.judgeLimited(ctx, tracker.RoleEditor) {
		return nil
	}

	// A summary the user asked for waits for no level, also once a return names the cause.
	if presence.AskedAt <= newest {
		level, lerr := p.tracker.DeputyLevel(ctx)
		if lerr != nil || !level.Chosen {
			return lerr
		}
	}

	st, err := p.summaryNow(ctx, now)
	if err != nil {
		return err
	}

	if !st.news || st.runs >= summariesPerDay {
		return p.tracker.DropSummaryDue(ctx, presence)
	}

	n, err := p.tracker.SummaryCount(ctx)
	if err != nil {
		return err
	}

	row := &tracker.DeputySummary{Since: st.since, Until: now.Unix(), Cause: cause, Facts: st.facts}

	opened, err := p.tracker.OpenSummary(ctx, row)
	if err != nil || !opened {
		return err
	}

	start(ctx, row, deputy.SummaryPrompt(row.Facts, p.tracker.UserLanguage(), deputy.SummaryTitle(n)))

	return nil
}

// summarize starts editor's run of row on prompt and returns; the run outlives a reload, which recoverSummaries settles.
func (p *Patrol) summarize(ctx context.Context, row *tracker.DeputySummary, prompt string) {
	ctx = context.WithoutCancel(ctx)

	p.summing.Store(row.ID, true)
	p.goGuarded(ctx, &p.sup, fmt.Sprintf("deputy summary %d", row.ID), supervise.Cut, func() {
		defer p.summing.Delete(row.ID)

		if err := p.runSummary(ctx, p.sessions, row, prompt, session.HeadlessPoll); err != nil {
			p.summaryFailed(ctx, row, err)
		}
	})
}

func (p *Patrol) summaryFailed(ctx context.Context, row *tracker.DeputySummary, err error) {
	p.board.Errorf(ctx, "deputy-summary", "  deputy: summary %d: %v", row.ID, err)
}

// summarySession is the session name and the log of the row's run.
func (p *Patrol) summarySession(row *tracker.DeputySummary) (name, log string) {
	return fmt.Sprintf("%s:%s:%d", expert.SessionPrefix, tracker.RoleEditor, row.ID),
		p.paths.RunPath("asks", fmt.Sprintf("%s-%d.jsonl", tracker.RoleEditor, row.ID))
}

// runSummary runs editor once through d and settles the row; a run that never started frees it.
func (p *Patrol) runSummary(ctx context.Context, d session.Detacher, row *tracker.DeputySummary, prompt string, poll time.Duration) error {
	out, err := p.runAsk(ctx, d, p.summaryAsk(row, prompt, poll))
	if err != nil {
		return errors.Join(err, p.tracker.FreeSummary(ctx, row.ID))
	}

	return p.endSummary(ctx, row, &out)
}

func (p *Patrol) summaryAsk(row *tracker.DeputySummary, prompt string, poll time.Duration) *headlessAsk {
	name, log := p.summarySession(row)

	return &headlessAsk{agent: tracker.RoleEditor, name: name, prompt: prompt, schema: deputy.SummarySchema(), log: log,
		caller: tracker.AuthorDeputy, profile: p.agentProfile(tracker.RoleEditor), timeout: p.cfg.Experts.Timeout, poll: poll, bare: true}
}

// endSummary stores the words of the row's run, patrol's own where it gave none; a run its account's limit cut frees the
// row.
func (p *Patrol) endSummary(ctx context.Context, row *tracker.DeputySummary, out *session.Outcome) error {
	name, log := p.summarySession(row)

	if l, ok := usage.ReadLimits(log); ok && l.Rejected {
		return p.tracker.FreeSummary(ctx, row.ID)
	}

	var raw []byte

	end := &tracker.SummaryEnd{Tokens: int64(out.Tokens)}

	if r := out.Result; r != nil {
		if raw = r.Structured; !bytes.HasPrefix(raw, []byte("{")) {
			raw = issueflow.Fenced(r.Result)
		}
	}

	if len(raw) == 0 {
		end.EndWhy = "the run gave no answer"
		if out.End != "" {
			end.EndWhy = out.End
		}
	}

	end.Opening, end.Lines = deputy.SummaryAnswer(raw, row.Facts)

	ended, err := p.tracker.EndSummary(ctx, row.ID, end)
	if err != nil || !ended {
		return err
	}

	c := expert.Call{Agent: tracker.RoleEditor, Caller: expert.Caller{Session: tracker.AuthorDeputy}, End: out.End,
		Tokens: out.Tokens, Model: out.Model, Minutes: max(1, int(time.Since(time.Unix(row.Started, 0)).Round(time.Minute)/time.Minute))}
	_, err = journal.Record(ctx, p.db, c.Event(name))

	return err
}

// recoverSummaries settles the open summary an earlier process of patrol started, as recoverJudgements does a verdict.
func (p *Patrol) recoverSummaries(ctx context.Context) error {
	rows, err := p.tracker.Summaries(ctx, 1)
	if err != nil {
		return err
	}

	for k := range rows {
		row := &rows[k]
		if _, running := p.summing.Load(row.ID); running || row.Ended != 0 {
			continue
		}

		if err := p.recoverSummary(ctx, row); err != nil {
			p.summaryFailed(ctx, row, err)
		}
	}

	return nil
}

// recoverSummary ends or frees the row; it stays open while its run works in time or may still get its session.
func (p *Patrol) recoverSummary(ctx context.Context, row *tracker.DeputySummary) error {
	name, log := p.summarySession(row)

	s, err := p.sessions.Get(ctx, name)
	if err != nil {
		return err
	}

	age := time.Since(time.Unix(row.Started, 0))

	if s == nil {
		if age < judgeOpenWait {
			return nil
		}

		return p.tracker.FreeSummary(ctx, row.ID)
	}

	end := ""

	if p.stepAlive(s) || s.Starting() {
		if age < p.cfg.Experts.Timeout {
			return nil
		}

		if err := p.sessions.Stop(ctx, name); err != nil {
			return err
		}

		end = session.EndTimeout
	}

	out := session.ReadOutcome(log)
	out.End = end

	return p.endSummary(ctx, row, &out)
}

// AskDeputySummary stores the user's ask for a summary and wakes the deputy, on a command of the page alone.
func (p *Patrol) AskDeputySummary(ctx context.Context) error {
	return fromPage(ctx, func() error {
		now := time.Now()

		st, err := p.summaryNow(ctx, now)
		if err != nil {
			return err
		}

		if st.off != "" {
			return fmt.Errorf("%w: %s", errSummary, st.off)
		}

		if err := p.tracker.AskSummary(ctx, now); err != nil {
			return err
		}

		p.RunNow(jobDeputy)

		return nil
	})
}

// ReadDeputySummary marks the summary read, on a command of the page alone.
func (p *Patrol) ReadDeputySummary(ctx context.Context, id int64) error {
	return fromPage(ctx, func() error { return p.tracker.ReadSummary(ctx, id) })
}

// deputySummaries fills b's summaries, their tokens of today and why none can be asked for now.
func (p *Patrol) deputySummaries(ctx context.Context, b *web.DeputyBoard, now time.Time) error {
	st, serr := p.summaryNow(ctx, now)
	rows, rerr := p.boardStore().Summaries(ctx, summariesShown)

	if err := errors.Join(serr, rerr); err != nil {
		return err
	}

	b.SummaryTokens, b.SummaryOff = st.tokens, st.off

	for k := range rows {
		b.Summaries = append(b.Summaries, summaryRow(&rows[k]))
	}

	return nil
}

func summaryRow(d *tracker.DeputySummary) web.DeputySummary {
	out := web.DeputySummary{ID: d.ID, Since: d.Since, Until: d.Until, Cause: d.Cause, At: max(d.Started, d.Ended),
		Writing: d.Ended == 0, Read: d.ReadAt != 0, Tokens: d.Tokens, Opening: d.Opening}

	for k := range d.Lines {
		l := &d.Lines[k]
		out.Lines = append(out.Lines, web.DeputySummaryLine{Section: l.Section, Text: l.Text, Items: l.Items, Ask: l.Ask, At: l.At,
			Grounds: l.Grounds, Reload: l.Reload, Plain: l.Plain})
	}

	return out
}

package patrol

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"patrol/internal/claude"
	"patrol/internal/expert"
	"patrol/internal/journal"
	"patrol/internal/roles"
	"patrol/internal/security"
	"patrol/internal/selfrelease"
	"patrol/internal/session"
	"patrol/internal/supervise"
	"patrol/internal/tracker"
	"patrol/internal/usage"
	"patrol/internal/web"
)

const (
	keyPatrolRelease = "patrol_release"
	// releaseCheckFor is how long after its push a release's GitHub check is still read.
	releaseCheckFor = 24 * time.Hour
	releaseEvents   = 50
	statePushed     = "pushed"
	stateCutOff     = "failed"
	whyTextCut      = "cut off before editor answered"
	// jobReleaseCheck is the issues feature's job that runs CheckRelease.
	jobReleaseCheck = "release-check"
)

var (
	errReleaseRunning   = errors.New("a release of patrol is running")
	errTextRunning      = errors.New("editor is writing the release text")
	errNothingToRelease = errors.New("no commit since the last release tag")
	errNoText           = errors.New("editor wrote no release text")
)

func (p *Patrol) releaser() *selfrelease.Releaser {
	return &selfrelease.Releaser{
		Root:  p.paths.Root,
		Names: p.namesRun,
		Secrets: func(ctx context.Context, rev string) ([]string, error) {
			return security.SecretsAt(ctx, p.paths.Root, rev)
		},
		Journal: p.journalSelfRelease,
		Landed:  p.landedPulls,
	}
}

// landedPulls are the journaled landed pull requests whose commit is in span.
func (p *Patrol) landedPulls(ctx context.Context, span string) ([]selfrelease.Landed, error) {
	events, err := journal.List(ctx, p.readDB(), &journal.Query{Kinds: []string{tracker.EventPullLanded}})
	if err != nil {
		return nil, err
	}

	landed := make([]selfrelease.Landed, 0, len(events))

	for i := range events {
		var l tracker.LandedPull
		if err = json.Unmarshal(events[i].Payload, &l); err != nil {
			return nil, fmt.Errorf("event %d: %w", events[i].Seq, err)
		}

		landed = append(landed, selfrelease.Landed{Number: l.Number, SHA: l.SHA})
	}

	return selfrelease.InSpan(ctx, p.paths.Root, span, landed)
}

// closeReleased closes each pull request of a pushed release that is not journaled as closed for its tag.
func (p *Patrol) closeReleased(ctx context.Context, gh selfrelease.Runner) error {
	events, err := journal.List(ctx, p.readDB(),
		&journal.Query{Kinds: []string{selfrelease.KindPushed, selfrelease.KindPullClosed}})
	if err != nil {
		return err
	}

	type pull struct {
		tag    string
		number int
	}

	var pushed []selfrelease.Run

	closed := map[pull]bool{}

	for i := range events {
		var r selfrelease.Run
		if err = json.Unmarshal(events[i].Payload, &r); err != nil {
			return fmt.Errorf("event %d: %w", events[i].Seq, err)
		}

		if events[i].Kind == selfrelease.KindPushed {
			pushed = append(pushed, r)

			continue
		}

		for _, n := range r.Pulls {
			closed[pull{r.Tag, n}] = true
		}
	}

	var errs []error

	for i := range pushed {
		r := &pushed[i]

		for _, n := range r.Pulls {
			if closed[pull{r.Tag, n}] {
				continue
			}

			if cerr := selfrelease.ClosePull(ctx, gh, p.paths.Root, n, r.Tag); cerr != nil {
				errs = append(errs, fmt.Errorf("close pull request #%d: %w", n, cerr))

				continue
			}

			p.journalSelfRelease(ctx, selfrelease.NewEvent(selfrelease.KindPullClosed,
				&selfrelease.Run{Tag: r.Tag, SHA: r.SHA, Pulls: []int{n}}))
		}
	}

	return errors.Join(errs...)
}

// Release releases patrol's main with tag in the background, one release at a time; for a pushed tag with no GitHub
// Release it creates that instead.
func (p *Patrol) Release(ctx context.Context, tag, notes string) error {
	if !p.releasing.CompareAndSwap(false, true) {
		return errReleaseRunning
	}

	p.goGuarded(context.WithoutCancel(ctx), &p.inflight, "release "+tag, supervise.Drain, func() {
		defer p.releasing.Store(false)

		p.startRelease(context.WithoutCancel(ctx), tag, notes)
	})

	return nil
}

func (p *Patrol) startRelease(ctx context.Context, tag, notes string) {
	runs, err := p.releaseHistory(ctx)
	if err != nil && p.board != nil {
		p.board.Failf(ctx, "release", "read the releases: %v", err)

		return
	}

	if k := slices.IndexFunc(runs, func(r *web.ReleaseRun) bool { return r.Tag == tag && unpublished(r) }); k >= 0 {
		p.retryPage(ctx, runs[k])

		return
	}

	// A refused run's text is not published by an empty description.
	if k := slices.IndexFunc(runs, func(r *web.ReleaseRun) bool {
		return r.Tag == tag && r.Notes != "" && r.State != "refused"
	}); notes == "" && k >= 0 {
		notes = runs[k].Notes
	}

	// The job alone closes the pull requests: two closers at once would comment twice.
	if p.releaser().Release(ctx, tag, notes) == nil {
		p.RunNow(jobReleaseCheck)
	}
}

// WriteReleaseText has editor write the text of what main holds beyond the last release tag in the background, one text
// at a time; a reload cuts it.
func (p *Patrol) WriteReleaseText(ctx context.Context) error {
	if !p.writingText.CompareAndSwap(false, true) {
		return errTextRunning
	}

	s, err := selfrelease.View(ctx, p.paths.Root)
	if err == nil && (s.Tag == "" || s.Count == 0) {
		err = errNothingToRelease
	}

	if err != nil {
		p.writingText.Store(false)

		return err
	}

	t := &selfrelease.Text{Tag: s.Tag, Main: s.Main}
	p.journalSelfRelease(ctx, selfrelease.NewTextEvent(selfrelease.KindTextStarted, t))

	p.goGuarded(ctx, &p.sup, "release text", supervise.Cut, func() {
		defer p.writingText.Store(false)

		p.writeReleaseText(ctx, p.sessions, t, s.Subjects, session.HeadlessPoll)
	})

	return nil
}

// writeReleaseText runs editor through d on subjects and journals t as written or failed.
func (p *Patrol) writeReleaseText(ctx context.Context, d session.Detacher, t *selfrelease.Text, subjects []string,
	poll time.Duration,
) {
	kind := selfrelease.KindTextWritten

	text, err := p.askReleaseText(ctx, d, selfrelease.TextPrompt(t.Tag, subjects), poll)
	if t.Text = text; err != nil {
		kind, t.Why = selfrelease.KindTextFailed, err.Error()
	}

	p.journalSelfRelease(ctx, selfrelease.NewTextEvent(kind, t))
}

// askReleaseText is editor's answer to prompt from one headless run within the experts bounds, without a file tool.
func (p *Patrol) askReleaseText(ctx context.Context, d session.Detacher, prompt string, poll time.Duration) (string, error) {
	profile := p.agentProfile(tracker.RoleEditor)
	if until, rejected := p.limitRejected(ctx, profile); rejected {
		return "", fmt.Errorf("%w until %s: the %s account takes no session", usage.ErrLimited, until.Format("15:04"), profile)
	}

	now := time.Now().UnixNano()
	name := fmt.Sprintf("%s:%s:%d", expert.SessionPrefix, tracker.RoleEditor, now)
	model := p.sessions.Models().AgentProfile(tracker.RoleEditor).Model

	r, err := p.sessions.Resolve(&session.LaunchSpec{Role: tracker.RoleEditor, Kind: roles.Ask, Name: name})
	if err != nil {
		return "", fmt.Errorf("release text settings: %w", err)
	}

	args := claude.Narrow(claude.Launch(p.sessions.Roles(), tracker.RoleEditor, claude.Headless, &claude.Params{Cause: roles.Ask,
		Model: model.Model, Effort: model.Effort, Name: name, Schema: selfrelease.TextSchema(), Settings: r.Settings, MCP: r.MCP,
		Stream: true}), "Read")

	out, err := session.RunHeadless(ctx, d,
		&session.Session{Name: name, Kind: session.KindStep, Cwd: p.paths.Root, Profile: profile}, args, prompt,
		p.paths.RunPath("asks", fmt.Sprintf("%s-%d.jsonl", tracker.RoleEditor, now)),
		session.Bounds{Timeout: p.cfg.Experts.Timeout, Poll: poll, Tokens: p.cfg.Experts.Tokens}, nil)
	if err != nil {
		return "", err
	}

	var answer struct {
		Text string `json:"text"`
	}

	if out.Result != nil && json.Unmarshal(out.Result.Structured, &answer) == nil {
		if text := strings.TrimSpace(answer.Text); text != "" {
			return text, nil
		}
	}

	return "", fmt.Errorf("%w: %s", errNoText, cmp.Or(out.End, expert.EndNoAnswer))
}

// retryPage reads the check of a pushed run again, whatever its age or result, and publishes the run if it passed.
func (p *Patrol) retryPage(ctx context.Context, run *web.ReleaseRun) {
	if err := p.readCheck(ctx, run); err != nil {
		p.journalSelfRelease(ctx, selfrelease.NewEvent(selfrelease.KindPublishFailed,
			&selfrelease.Run{Tag: run.Tag, SHA: run.SHA, Why: "read the check: " + err.Error()}))

		return
	}

	if run.Check == selfrelease.CheckPassed {
		p.publishRelease(ctx, run)
	}
}

// CheckRelease records the GitHub check of each pushed release while it is unsettled and under a day old, creates the
// GitHub Release of each that passed and closes the released pull requests.
func (p *Patrol) CheckRelease(ctx context.Context) error {
	runs, err := p.releaseHistory(ctx)
	errs := []error{err, p.closeReleased(ctx, selfrelease.GH)}

	for _, run := range runs {
		if run.State != statePushed {
			continue
		}

		if run.Check != selfrelease.CheckPassed && run.Check != selfrelease.CheckFailed &&
			time.Since(time.Unix(run.At, 0)) <= releaseCheckFor {
			errs = append(errs, p.readCheck(ctx, run))
		}

		if toPublish(run) {
			p.publishRelease(ctx, run)
		}
	}

	return errors.Join(errs...)
}

// readCheck reads the GitHub check of run's commit into run and journals a change.
func (p *Patrol) readCheck(ctx context.Context, run *web.ReleaseRun) error {
	state, url, err := selfrelease.Check(ctx, selfrelease.GH, p.paths.Root, run.SHA)
	if err != nil || (state == run.Check && url == run.URL) {
		return err
	}

	run.Check, run.URL = state, url
	p.journalSelfRelease(ctx, selfrelease.NewEvent(selfrelease.KindChecked,
		&selfrelease.Run{Tag: run.Tag, SHA: run.SHA, Check: state, URL: url}))

	return nil
}

// publishRelease creates run's GitHub Release and journals how it went; one a done ctx cut is not journaled.
func (p *Patrol) publishRelease(ctx context.Context, run *web.ReleaseRun) {
	page, err := selfrelease.Publish(ctx, selfrelease.GH, p.paths.Root, run.Tag, run.Notes)
	if err != nil && ctx.Err() != nil {
		return
	}

	kind, r := selfrelease.KindPublished, &selfrelease.Run{Tag: run.Tag, SHA: run.SHA, Page: page}
	if err != nil {
		kind, r.Why = selfrelease.KindPublishFailed, err.Error()
	}

	p.journalSelfRelease(ctx, selfrelease.NewEvent(kind, r))
}

// unpublished is a pushed run with a description and no GitHub Release.
func unpublished(run *web.ReleaseRun) bool {
	return run.State == statePushed && run.Notes != "" && run.Page == ""
}

// toPublish is a run the release check creates the GitHub Release of; a failed one waits for the user's retry.
func toPublish(run *web.ReleaseRun) bool {
	return unpublished(run) && run.Check == selfrelease.CheckPassed && run.PageWhy == ""
}

// pageRetry is whether the page offers to create run's GitHub Release.
func pageRetry(run *web.ReleaseRun, now time.Time) bool {
	return unpublished(run) && (run.PageWhy != "" || run.Check == selfrelease.CheckFailed ||
		now.Sub(time.Unix(run.At, 0)) > releaseCheckFor)
}

func (p *Patrol) journalSelfRelease(ctx context.Context, e *journal.Event) {
	if _, err := journal.Record(context.WithoutCancel(ctx), p.db, e); err != nil && p.board != nil {
		p.board.Failf(ctx, "release", "journal %s: %v", e.Kind, err)
	}
}

func (p *Patrol) releaseHistory(ctx context.Context) ([]*web.ReleaseRun, error) {
	events, err := journal.List(ctx, p.readDB(), &journal.Query{Kinds: selfrelease.Kinds(), Limit: releaseEvents, Newest: true})
	if err != nil {
		return nil, err
	}

	return releaseRuns(events), nil
}

// releaseRuns are the release runs of events, newest first: each commit's last state with its newest check and publish.
func releaseRuns(events []journal.Event) []*web.ReleaseRun {
	var runs []*web.ReleaseRun

	checks, pages, seen := map[string]*selfrelease.Run{}, map[string]*selfrelease.Run{}, map[string]bool{}

	for i := range slices.Backward(events) {
		e := &events[i]

		var r selfrelease.Run
		if json.Unmarshal(e.Payload, &r) != nil {
			continue
		}

		switch e.Kind {
		case selfrelease.KindChecked:
			if checks[r.SHA] == nil {
				checks[r.SHA] = &r
			}
		case selfrelease.KindPublished, selfrelease.KindPublishFailed:
			if pages[r.SHA] == nil {
				pages[r.SHA] = &r
			}
		default:
			if seen[r.SHA] {
				continue
			}

			seen[r.SHA] = r.SHA != ""
			run := &web.ReleaseRun{Tag: r.Tag, SHA: r.SHA, State: strings.TrimPrefix(e.Kind, "patrol.release-"), Why: r.Why,
				Check: r.Check, URL: r.URL, Notes: r.Notes, At: e.At}

			if c := checks[r.SHA]; c != nil {
				run.Check, run.URL = c.Check, c.URL
			}

			if pg := pages[r.SHA]; pg != nil {
				run.Page, run.PageWhy = pg.Page, pg.Why
			}

			runs = append(runs, run)
		}
	}

	return runs
}

// releaseBoard fills what main holds beyond the last release tag and the last release run.
func (p *Patrol) releaseBoard(ctx context.Context, d *web.Dashboard) {
	if p.paths == nil {
		return
	}

	s, err := selfrelease.View(ctx, p.paths.Root)
	p.sectionErr(keyPatrolRelease, labeled("patrol release", err))

	if err != nil {
		return
	}

	r := &web.PatrolRelease{Tag: s.Tag, Count: s.Count, Subjects: s.Subjects, Patch: s.Patch, Minor: s.Minor}
	runs, err := p.releaseHistory(ctx)
	p.sectionErr(keyPatrolRelease+"_run", labeled("patrol release run", err))

	if len(runs) > 0 {
		r.Run = runs[0]
		r.Run.PageRetry = pageRetry(r.Run, time.Now())
	}

	cutOff(r.Run, p.releasing.Load())

	r.Text, err = p.boardText(ctx, s)
	p.sectionErr(keyPatrolRelease+"_text", labeled("patrol release text", err))

	d.PatrolRelease = r
}

// boardText is the release text of s's tag, nil when none was asked for.
func (p *Patrol) boardText(ctx context.Context, s *selfrelease.State) (*web.ReleaseText, error) {
	// Read before the events: a run ends after its last event.
	running := p.writingText.Load()

	events, err := journal.List(ctx, p.readDB(), &journal.Query{Kinds: selfrelease.TextKinds(), Limit: releaseEvents, Newest: true})
	if err != nil {
		return nil, err
	}

	text, main := releaseText(events, s.Tag, running)
	if main != "" && main != s.Main {
		text.Behind, err = selfrelease.Behind(ctx, p.paths.Root, main)
	}

	return text, err
}

// releaseText is the state of the newest text event of tag with the newest written text and the main commit it covers;
// started with no run in this process is failed.
func releaseText(events []journal.Event, tag string, running bool) (text *web.ReleaseText, main string) {
	for i := range slices.Backward(events) {
		e := &events[i]

		var t selfrelease.Text
		if json.Unmarshal(e.Payload, &t) != nil || t.Tag != tag {
			continue
		}

		if text == nil {
			text = &web.ReleaseText{State: strings.TrimPrefix(e.Kind, "patrol.release-text-"), Why: t.Why, At: e.At}

			if e.Kind == selfrelease.KindTextStarted && !running {
				text.State, text.Why = stateCutOff, whyTextCut
			}
		}

		if e.Kind == selfrelease.KindTextWritten {
			text.ID, text.Text = e.Seq, t.Text

			return text, t.Main
		}
	}

	return text, ""
}

// cutOff shows a started run no release of this process carries as failed, so the page offers its Retry.
func cutOff(run *web.ReleaseRun, running bool) {
	if run != nil && run.State == "started" && !running {
		run.State, run.Why = stateCutOff, "cut off before it ended; Retry pushes the same commit"
	}
}

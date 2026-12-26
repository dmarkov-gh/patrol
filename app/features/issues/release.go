package issues

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"patrol/sdk/journal"
	"patrol/sdk/selfrelease"
	"patrol/sdk/tracker"
)

const (
	// releaseCheckFor is how long after its push a release's GitHub check is still read.
	releaseCheckFor = 24 * time.Hour
	releaseEvents   = 50
	// blockReadWait bounds the block's reads: a hung git would stall every page update.
	blockReadWait = 5 * time.Second
	statePushed   = "pushed"
	stateCutOff   = "failed"
	whyTextCut    = "cut off before editor answered"
)

var (
	errReleaseRunning   = errors.New("a release of patrol is running")
	errTextRunning      = errors.New("editor is writing the release text")
	errNothingToRelease = errors.New("no commit since the last release tag")
	errNoText           = errors.New("editor wrote no release text")
)

func (i *Issues) releaser() *selfrelease.Releaser {
	return &selfrelease.Releaser{
		Root:  i.c.Root,
		Names: i.h.CheckNames,
		Secrets: func(ctx context.Context, rev string) ([]string, error) {
			return selfrelease.SecretsAt(ctx, i.c.Root, rev)
		},
		Journal: i.record,
		Landed:  i.landedPulls,
	}
}

// landedPulls are the journaled landed pull requests whose commit is in span.
func (i *Issues) landedPulls(ctx context.Context, span string) ([]selfrelease.Landed, error) {
	events, err := journal.List(ctx, i.h.Store(Name).Read(), &journal.Query{Kinds: []string{kindPullLanded}})
	if err != nil {
		return nil, err
	}

	landed := make([]selfrelease.Landed, 0, len(events))

	for k := range events {
		var l tracker.LandedPull
		if err = json.Unmarshal(events[k].Payload, &l); err != nil {
			return nil, fmt.Errorf("event %d: %w", events[k].Seq, err)
		}

		landed = append(landed, selfrelease.Landed{Number: l.Number, SHA: l.SHA})
	}

	return selfrelease.InSpan(ctx, i.c.Root, span, landed)
}

// closeReleased closes each pull request of a pushed release that is not journaled as closed for its tag.
func (i *Issues) closeReleased(ctx context.Context, gh selfrelease.Runner) error {
	events, err := journal.List(ctx, i.h.Store(Name).Read(),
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

	for k := range events {
		var r selfrelease.Run
		if err = json.Unmarshal(events[k].Payload, &r); err != nil {
			return fmt.Errorf("event %d: %w", events[k].Seq, err)
		}

		if events[k].Kind == selfrelease.KindPushed {
			pushed = append(pushed, r)

			continue
		}

		for _, n := range r.Pulls {
			closed[pull{r.Tag, n}] = true
		}
	}

	var errs []error

	for k := range pushed {
		r := &pushed[k]

		for _, n := range r.Pulls {
			if closed[pull{r.Tag, n}] {
				continue
			}

			if cerr := selfrelease.ClosePull(ctx, gh, i.c.Root, n, r.Tag); cerr != nil {
				errs = append(errs, fmt.Errorf("close pull request #%d: %w", n, cerr))

				continue
			}

			i.record(ctx, selfrelease.NewEvent(selfrelease.KindPullClosed,
				&selfrelease.Run{Tag: r.Tag, SHA: r.SHA, Pulls: []int{n}}))
		}
	}

	return errors.Join(errs...)
}

// release releases patrol's main with tag in the background, one release at a time; for a pushed tag with no GitHub
// Release it creates that instead.
func (i *Issues) release(ctx context.Context, tag, notes string) error {
	if !i.releasing.CompareAndSwap(false, true) {
		return errReleaseRunning
	}

	ctx = context.WithoutCancel(ctx)

	i.h.GoDrained(ctx, "release", tag, func() {
		defer i.releasing.Store(false)

		i.startRelease(ctx, tag, notes)
	})

	return nil
}

func (i *Issues) startRelease(ctx context.Context, tag, notes string) {
	runs, err := i.releaseHistory(ctx)
	if err != nil {
		i.h.Failf(ctx, "release", "read the releases: %v", err)

		return
	}

	if k := slices.IndexFunc(runs, func(r *ReleaseRun) bool { return r.Tag == tag && unpublished(r) }); k >= 0 {
		i.retryPage(ctx, runs[k])

		return
	}

	// A refused run's text is not published by an empty description.
	if k := slices.IndexFunc(runs, func(r *ReleaseRun) bool {
		return r.Tag == tag && r.Notes != "" && r.State != "refused"
	}); notes == "" && k >= 0 {
		notes = runs[k].Notes
	}

	// The job alone closes the pull requests: two closers at once would comment twice.
	if i.releaser().Release(ctx, tag, notes) == nil {
		i.h.RunNow(JobReleaseCheck)
	}
}

// writeReleaseText has editor write the text of what main holds beyond the last release tag in the background, one text
// at a time; a reload cuts it.
func (i *Issues) writeReleaseText(ctx context.Context) error {
	if !i.writingText.CompareAndSwap(false, true) {
		return errTextRunning
	}

	s, err := selfrelease.View(ctx, i.c.Root)
	if err == nil && (s.Tag == "" || s.Count == 0) {
		err = errNothingToRelease
	}

	if err != nil {
		i.writingText.Store(false)

		return err
	}

	t := &selfrelease.Text{Tag: s.Tag, Main: s.Main}
	i.record(ctx, selfrelease.NewTextEvent(selfrelease.KindTextStarted, t))

	i.h.GoCut(ctx, "release text", func() {
		defer i.writingText.Store(false)

		i.editorText(ctx, t, s.Subjects)
	})

	return nil
}

// editorText has editor write on subjects and journals t as written or failed.
func (i *Issues) editorText(ctx context.Context, t *selfrelease.Text, subjects []string) {
	kind := selfrelease.KindTextWritten

	text, err := i.askEditor(ctx, selfrelease.TextPrompt(t.Tag, subjects))
	if t.Text = text; err != nil {
		kind, t.Why = selfrelease.KindTextFailed, err.Error()
	}

	i.record(ctx, selfrelease.NewTextEvent(kind, t))
}

func (i *Issues) askEditor(ctx context.Context, prompt string) (string, error) {
	answer, end, err := i.h.HeadlessAnswer(ctx, agentEditor, prompt, selfrelease.TextSchema())
	if err != nil {
		return "", err
	}

	var got selfrelease.Text

	if json.Unmarshal(answer, &got) == nil {
		if text := strings.TrimSpace(got.Text); text != "" {
			return text, nil
		}
	}

	return "", fmt.Errorf("%w: %s", errNoText, end)
}

// retryPage reads the check of a pushed run again, whatever its age or result, and publishes the run if it passed.
func (i *Issues) retryPage(ctx context.Context, run *ReleaseRun) {
	if err := i.readCheck(ctx, run); err != nil {
		i.record(ctx, selfrelease.NewEvent(selfrelease.KindPublishFailed,
			&selfrelease.Run{Tag: run.Tag, SHA: run.SHA, Why: "read the check: " + err.Error()}))

		return
	}

	if run.Check == selfrelease.CheckPassed {
		i.publishRelease(ctx, run)
	}
}

// checkRelease records the GitHub check of each pushed release while it is unsettled and under a day old, creates the
// GitHub Release of each that passed and closes the released pull requests.
func (i *Issues) checkRelease(ctx context.Context) error {
	runs, err := i.releaseHistory(ctx)
	errs := []error{err, i.closeReleased(ctx, selfrelease.GH)}

	for _, run := range runs {
		if run.State != statePushed {
			continue
		}

		if run.Check != selfrelease.CheckPassed && run.Check != selfrelease.CheckFailed &&
			time.Since(time.Unix(run.At, 0)) <= releaseCheckFor {
			errs = append(errs, i.readCheck(ctx, run))
		}

		if toPublish(run) {
			i.publishRelease(ctx, run)
		}
	}

	return errors.Join(errs...)
}

// readCheck reads the GitHub check of run's commit into run and journals a change.
func (i *Issues) readCheck(ctx context.Context, run *ReleaseRun) error {
	state, url, err := selfrelease.Check(ctx, selfrelease.GH, i.c.Root, run.SHA)
	if err != nil || (state == run.Check && url == run.URL) {
		return err
	}

	run.Check, run.URL = state, url
	i.record(ctx, selfrelease.NewEvent(selfrelease.KindChecked,
		&selfrelease.Run{Tag: run.Tag, SHA: run.SHA, Check: state, URL: url}))

	return nil
}

// publishRelease creates run's GitHub Release and journals how it went; one a done ctx cut is not journaled.
func (i *Issues) publishRelease(ctx context.Context, run *ReleaseRun) {
	page, err := selfrelease.Publish(ctx, selfrelease.GH, i.c.Root, run.Tag, run.Notes)
	if err != nil && ctx.Err() != nil {
		return
	}

	kind, r := selfrelease.KindPublished, &selfrelease.Run{Tag: run.Tag, SHA: run.SHA, Page: page}
	if err != nil {
		kind, r.Why = selfrelease.KindPublishFailed, err.Error()
	}

	i.record(ctx, selfrelease.NewEvent(kind, r))
}

// unpublished is a pushed run with a description and no GitHub Release.
func unpublished(run *ReleaseRun) bool {
	return run.State == statePushed && run.Notes != "" && run.Page == ""
}

// toPublish is a run the release check creates the GitHub Release of; a failed one waits for the user's retry.
func toPublish(run *ReleaseRun) bool {
	return unpublished(run) && run.Check == selfrelease.CheckPassed && run.PageWhy == ""
}

// pageRetry is whether the page offers to create run's GitHub Release.
func pageRetry(run *ReleaseRun, now time.Time) bool {
	return unpublished(run) && (run.PageWhy != "" || run.Check == selfrelease.CheckFailed ||
		now.Sub(time.Unix(run.At, 0)) > releaseCheckFor)
}

func (i *Issues) record(ctx context.Context, e *journal.Event) {
	if _, err := journal.Record(context.WithoutCancel(ctx), i.h.Store(Name).Write(), e); err != nil {
		i.h.Failf(ctx, "release", "journal %s: %v", e.Kind, err)
	}
}

func (i *Issues) releaseHistory(ctx context.Context) ([]*ReleaseRun, error) {
	events, err := journal.List(ctx, i.h.Store(Name).Read(),
		&journal.Query{Kinds: selfrelease.Kinds(), Limit: releaseEvents, Newest: true})
	if err != nil {
		return nil, err
	}

	return releaseRuns(events), nil
}

// releaseRuns are the release runs of events, newest first: each commit's last state with its newest check and publish.
func releaseRuns(events []journal.Event) []*ReleaseRun {
	var runs []*ReleaseRun

	checks, pages, seen := map[string]*selfrelease.Run{}, map[string]*selfrelease.Run{}, map[string]bool{}

	for k := range slices.Backward(events) {
		e := &events[k]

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
			run := &ReleaseRun{Tag: r.Tag, SHA: r.SHA, State: strings.TrimPrefix(e.Kind, "patrol.release-"), Why: r.Why,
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

// releaseBlock is what main holds beyond the last release tag and the last release run; a failed read of the run or of
// the text leaves the rest.
func (i *Issues) releaseBlock(ctx context.Context) (any, error) {
	if i.c.Root == "" {
		return (*PatrolRelease)(nil), nil
	}

	// A request that goes away must not raise a read alert.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), blockReadWait)
	defer cancel()

	s, err := selfrelease.View(ctx, i.c.Root)
	if err != nil {
		return nil, labeled("patrol release", err)
	}

	r := &PatrolRelease{Tag: s.Tag, Count: s.Count, Subjects: s.Subjects, Patch: s.Patch, Minor: s.Minor}
	runs, err := i.releaseHistory(ctx)
	i.h.ReadFailed(keyRelease+"_run", labeled("patrol release run", err))

	if len(runs) > 0 {
		r.Run = runs[0]
		r.Run.PageRetry = pageRetry(r.Run, time.Now())
	}

	cutOff(r.Run, i.releasing.Load())

	r.Text, err = i.boardText(ctx, s)
	i.h.ReadFailed(keyRelease+"_text", labeled("patrol release text", err))

	return r, nil
}

func labeled(label string, err error) error {
	if err == nil {
		return nil
	}

	return fmt.Errorf("%s: %w", label, err)
}

// boardText is the release text of s's tag, nil when none was asked for.
func (i *Issues) boardText(ctx context.Context, s *selfrelease.State) (*ReleaseText, error) {
	// Read before the events: a run ends after its last event.
	running := i.writingText.Load()

	events, err := journal.List(ctx, i.h.Store(Name).Read(),
		&journal.Query{Kinds: selfrelease.TextKinds(), Limit: releaseEvents, Newest: true})
	if err != nil {
		return nil, err
	}

	text, main := releaseText(events, s.Tag, running)
	if main != "" && main != s.Main {
		text.Behind, err = selfrelease.Behind(ctx, i.c.Root, main)
	}

	return text, err
}

// releaseText is the state of the newest text event of tag with the newest written text and the main commit it covers;
// started with no run in this process is failed.
func releaseText(events []journal.Event, tag string, running bool) (text *ReleaseText, main string) {
	for k := range slices.Backward(events) {
		e := &events[k]

		var t selfrelease.Text
		if json.Unmarshal(e.Payload, &t) != nil || t.Tag != tag {
			continue
		}

		if text == nil {
			text = &ReleaseText{State: strings.TrimPrefix(e.Kind, "patrol.release-text-"), Why: t.Why, At: e.At}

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
func cutOff(run *ReleaseRun, running bool) {
	if run != nil && run.State == "started" && !running {
		run.State, run.Why = stateCutOff, "cut off before it ended; Retry pushes the same commit"
	}
}

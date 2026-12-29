// Package settingrows reads what a config.yml proposal changes as settings: by the running build, else by the build of
// the issue's code.
package settingrows

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"patrol/internal/config"
	"patrol/internal/confine"
	"patrol/internal/flow"
	"patrol/internal/proc"
	"patrol/internal/proposal"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

// What a config.yml proposal says when its settings are not read; a build's own text may quote a secret, so none has it.
const (
	waitCode    = "The rows come after the code step."
	waitRead    = "Reading the rows with this issue's build."
	failRunning = "The running build does not take this file, so there are no rows."
	failIssue   = "This issue's build does not read this file, so there are no rows."
)

const (
	settingsCached  = 100
	settingsRecheck = time.Minute // between two looks at whether the code a change was read with is still the same
)

var (
	ErrNoSettings = errors.New("the settings of config.yml are not read")
	ErrTreeBusy   = errors.New("the worktree is being written")
)

type (
	// SettingReads read a config.yml document as this build does. Secret says a `section.key` may hold a secret; Mask is
	// the document with every secret masked and no comments.
	SettingReads struct {
		View   func(data []byte) (*web.ConfigView, error)
		Secret func(key string) bool
		Mask   func(data []byte) ([]byte, error)
	}

	// Host is what a Reader takes from patrol.
	Host interface {
		Steps(ctx context.Context, issue int64) ([]tracker.Step, error)
		// IssueTree is the checkout with the issue's code and its state.
		IssueTree(ctx context.Context, issue int64) (dir, state string, err error)
		Go(ctx context.Context, name string, fn func())
		PushProposals()
		ReadBox() (*confine.Box, error)
		Errorf(ctx context.Context, key, format string, args ...any)
		Root() string
	}

	// Limits bound a build and one run of it.
	Limits struct{ Build, Judge time.Duration }

	// Hooks replace the parts of a read by an issue's build; tests set them.
	Hooks struct {
		Build func(ctx context.Context, appDir, bin string) error
		Run   func(ctx context.Context, bin string, doc []byte) ([]byte, error)
		Check func(ctx context.Context, bin string, from config.Origin, cfg string) error
	}

	// docsKey is a change of config.yml by the hashes of both documents.
	docsKey struct{ old, data string }

	// issueRead is what the build of the code that step wrote says of one change; state is the checkout's then.
	issueRead struct {
		step  int64
		state string
		at    time.Time
		res   *web.ProposalChanges
	}

	issueDocs struct {
		docsKey

		issue int64
	}

	// settingAsk is a change to read by the build of the code that step wrote; had is the read there is.
	settingAsk struct {
		issue, step int64
		old, data   []byte
		had         *issueRead
	}

	// Reader holds the reads of the changes; Wire it before use.
	Reader struct {
		SettingReads

		By Hooks

		host   Host
		limits Limits

		mu      sync.Mutex
		own     map[docsKey]*web.ProposalChanges
		issues  map[issueDocs]*issueRead
		reading *settingAsk   // the read that runs, nil for none
		unread  []*settingAsk // the changes asked during it that no build has read, oldest first
	}
)

func (a *settingAsk) key() issueDocs { return issueDocs{docsOf(a.old, a.data), a.issue} }

// Wire has r read by reads over h.
func (r *Reader) Wire(reads SettingReads, h Host, l Limits) {
	r.SettingReads, r.host, r.limits = reads, h, l
}

func docsOf(old, data []byte) docsKey { return docsKey{proposal.Sum(old), proposal.Sum(data)} }

func noRows(waits, failed string) *web.ProposalChanges {
	return &web.ProposalChanges{Rows: []web.SettingChange{}, Waits: waits, Error: failed}
}

// Changes are the settings the change from old to data sets, of issue, 0 for none.
func (r *Reader) Changes(ctx context.Context, issue int64, old, data []byte) *web.ProposalChanges {
	if res := r.ownChanges(old, data); res != nil {
		return res
	}

	if issue == 0 {
		return noRows("", failRunning)
	}

	return r.issueChanges(ctx, issue, old, data)
}

// ViewBy is doc, its secrets masked, as the build at bin shows it; the error has nothing of what the build printed.
func (r *Reader) ViewBy(ctx context.Context, bin string, from config.Origin, doc []byte) (*web.ConfigView, error) {
	masked, err := r.Mask(doc)
	if err != nil {
		return nil, err
	}

	out, err := r.ShowBy(ctx, bin, from, masked)
	if errors.Is(err, proc.ErrStopped) {
		return nil, proc.ErrStopped
	}

	if errors.Is(err, confine.ErrConfine) {
		r.host.Errorf(ctx, "proposal-settings", "  proposal settings: %v", err)
	}

	v := &web.ConfigView{}
	if err != nil || json.Unmarshal(out, v) != nil {
		return nil, ErrNoSettings
	}

	return v, nil
}

// ShowBy is what the build at bin prints of doc; the error may quote it.
func (r *Reader) ShowBy(ctx context.Context, bin string, from config.Origin, doc []byte) ([]byte, error) {
	run := r.By.Run
	if run == nil {
		run = func(ctx context.Context, bin string, doc []byte) ([]byte, error) {
			return config.RunBuild(ctx, bin, r.host.Root(), from, doc, "config", "show", "--json", "--stdin")
		}
	}

	ctx, cancel := context.WithTimeout(ctx, r.limits.Judge)
	defer cancel()

	return run(ctx, bin, doc)
}

// Record is what the apply of a config.yml proposal keeps of the change from old to data.
func (r *Reader) Record(old, data []byte) (string, error) {
	if r.View == nil {
		return "", ErrNoSettings
	}

	res := r.ownChanges(old, data)
	if res == nil {
		docs := docsOf(old, data)

		r.mu.Lock()
		for key, got := range r.issues {
			if key.docsKey == docs && got.res.Error == "" {
				res = got.res
			}
		}
		r.mu.Unlock()
	}

	return recorded(res)
}

// RecordBy is Record that asks the build at bin about a file the running build refuses.
func (r *Reader) RecordBy(bin string) func(ctx context.Context, old, data []byte) (string, error) {
	return func(ctx context.Context, old, data []byte) (string, error) {
		if text, err := r.Record(old, data); err == nil || r.View == nil {
			return text, err
		}

		res, err := r.changesBy(ctx, bin, config.Own(), old, data)
		if err != nil {
			return "", err
		}

		return recorded(res)
	}
}

// ownChanges are the changes as the running build reads them, nil when it refuses data.
func (r *Reader) ownChanges(old, data []byte) *web.ProposalChanges {
	k := docsOf(old, data)

	r.mu.Lock()
	res, ok := r.own[k]
	r.mu.Unlock()

	if ok {
		return res
	}

	if after, err := r.View(data); err == nil {
		before, berr := r.View(old)
		if berr != nil {
			before = nil
		}

		res = r.changes(&settingDocs{old: old, data: data, before: before, after: after, running: before})
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.own == nil || len(r.own) >= settingsCached {
		r.own = map[docsKey]*web.ProposalChanges{}
	}

	r.own[k] = res

	return res
}

// issueChanges are the changes as the issue's build read them; a read not made yet starts here and the answer says so.
func (r *Reader) issueChanges(ctx context.Context, issue int64, old, data []byte) *web.ProposalChanges {
	step, err := r.codeDone(ctx, issue)
	if err != nil || step == 0 {
		return noRows(waitCode, "")
	}

	ask := &settingAsk{issue: issue, step: step, old: old, data: data}

	r.mu.Lock()
	defer r.mu.Unlock()

	got := r.issues[ask.key()]
	if got != nil && got.step != step {
		got = nil
	}

	ask.had = got

	switch {
	case r.reading == nil && (got == nil || time.Since(got.at) > settingsRecheck):
		r.reading = ask
		rctx := context.WithoutCancel(ctx)

		r.host.Go(rctx, "proposal settings", func() {
			for next := ask; next != nil; {
				next = r.readIssueChanges(rctx, next)
			}
		})
	case r.reading != nil && got == nil:
		r.queue(ask)
	}

	if got == nil {
		return noRows(waitRead, "")
	}

	return got.res
}

// queue has ask read after the running read, in place of an older step's; the caller holds mu.
func (r *Reader) queue(ask *settingAsk) {
	if r.reading.step == ask.step && r.reading.key() == ask.key() {
		return
	}

	for i, a := range r.unread {
		if a.key() == ask.key() {
			r.unread[i] = ask

			return
		}
	}

	r.unread = append(r.unread, ask)
}

// codeDone is the newest code step of the issue's attempt once it ended done and no step writes the worktree, else 0.
func (r *Reader) codeDone(ctx context.Context, issue int64) (int64, error) {
	steps, err := r.host.Steps(ctx, issue)
	if err != nil {
		return 0, err
	}

	for i := range steps {
		if steps[i].Ended == 0 && (steps[i].Step == tracker.StepCode || steps[i].Step == tracker.StepMockup) {
			return 0, nil
		}
	}

	last := flow.LastEnded(steps, tracker.StepCode)
	if last == nil || last.Result != tracker.ResDone {
		return 0, nil
	}

	return last.ID, nil
}

// readIssueChanges keeps what the issue's build says of the change ask, nothing of an interrupted read, and returns the
// change to read next, nil for none.
func (r *Reader) readIssueChanges(ctx context.Context, ask *settingAsk) (next *settingAsk) {
	got, err := r.issueBuildRead(ctx, ask)

	r.mu.Lock()

	if err == nil {
		if r.issues == nil || len(r.issues) >= settingsCached {
			r.issues = map[issueDocs]*issueRead{}
		}

		r.issues[ask.key()] = got
	}

	if len(r.unread) > 0 {
		next, r.unread = r.unread[0], r.unread[1:]
	}

	r.reading = next
	r.mu.Unlock()

	if err == nil && (ask.had == nil || ask.had.res != got.res) {
		r.host.PushProposals()
	}

	return next
}

// issueBuildRead is ask.had again while the checkout is as it was then, else a new read; a checkout that moved meanwhile
// or a newer step is ErrTreeBusy.
func (r *Reader) issueBuildRead(ctx context.Context, ask *settingAsk) (*issueRead, error) {
	dir, state, err := r.askedTree(ctx, ask)
	if err != nil {
		return nil, err
	}

	if ask.had != nil && ask.had.state == state {
		return &issueRead{step: ask.step, state: state, at: time.Now(), res: ask.had.res}, nil
	}

	res, err := r.buildChanges(ctx, dir, ask.old, ask.data)
	if err != nil {
		return nil, err
	}

	_, now, err := r.askedTree(ctx, ask)
	if err != nil {
		return nil, err
	}

	if now != state {
		return nil, ErrTreeBusy
	}

	return &issueRead{step: ask.step, state: state, at: time.Now(), res: res}, nil
}

// askedTree is the checkout with the code of ask's step and its state, ErrTreeBusy once another step has the issue.
func (r *Reader) askedTree(ctx context.Context, ask *settingAsk) (dir, state string, err error) {
	if dir, state, err = r.host.IssueTree(ctx, ask.issue); err != nil {
		return "", "", err
	}

	last, err := r.codeDone(ctx, ask.issue)
	if err != nil {
		return "", "", err
	}

	if last != ask.step {
		return "", "", ErrTreeBusy
	}

	return dir, state, nil
}

// buildChanges builds the checkout at dir and has that build read both documents; only an interrupted run is an error.
func (r *Reader) buildChanges(ctx context.Context, dir string, old, data []byte) (*web.ProposalChanges, error) {
	tmp, err := os.MkdirTemp("", "patrol-settings-*")
	if err != nil {
		return nil, fmt.Errorf("proposal settings: %w", err)
	}

	defer func() { _ = os.RemoveAll(tmp) }()

	build := r.By.Build
	if build == nil {
		build = config.Build
	}

	bctx, cancel := context.WithTimeout(ctx, r.limits.Build)
	defer cancel()

	var res *web.ProposalChanges

	box, err := r.host.ReadBox()
	if err != nil {
		r.host.Errorf(ctx, "proposal-settings", "  proposal settings: %v", err)

		return nil, err
	}

	bin := filepath.Join(tmp, "patrol")
	if err = build(bctx, filepath.Join(dir, "app"), bin); err == nil {
		res, err = r.changesBy(ctx, bin, config.Worktree(box), old, data)
	}

	switch {
	case err == nil:
		return res, nil
	case errors.Is(err, proc.ErrStopped) || ctx.Err() != nil:
		return nil, ErrNoSettings
	}

	return noRows("", failIssue), nil
}

// changesBy are the changes from old to data as the patrol build at bin reads them.
func (r *Reader) changesBy(ctx context.Context, bin string, from config.Origin, old, data []byte,
) (*web.ProposalChanges, error) {
	after, err := r.ViewBy(ctx, bin, from, data)
	if err != nil {
		return nil, err
	}

	before, err := r.ViewBy(ctx, bin, from, old)
	if errors.Is(err, proc.ErrStopped) {
		return nil, err
	}

	running, rerr := r.View(old)
	if rerr != nil {
		running = &web.ConfigView{}
	}

	return r.changes(&settingDocs{old: old, data: data, before: before, after: after, running: running, known: r.known}), nil
}

func recorded(res *web.ProposalChanges) (string, error) {
	if res == nil || res.Error != "" || res.Waits != "" {
		return "", ErrNoSettings
	}

	out, err := json.Marshal(res)
	if err != nil {
		return "", fmt.Errorf("settings of the proposal: %w", err)
	}

	return string(out), nil
}

// Applied are the settings Record stored as text for proposal id.
func Applied(id int64, text string) (*web.ProposalChanges, error) {
	res := &web.ProposalChanges{}
	if err := json.Unmarshal([]byte(text), res); err != nil {
		return nil, fmt.Errorf("applied settings of proposal %d: %w", id, err)
	}

	for i := range res.Rows {
		res.Rows[i].New = false
	}

	return res, nil
}

// Waiting are the applied proposals, newest first, with one of keys that waits for a reload; a key is marked in the newest
// one that wrote it, while disk still holds that value. written is what a proposal's apply stored, nil for none.
func Waiting(disk *web.ConfigView, keys []string, applied []*proposal.Proposal,
	written func(*proposal.Proposal) (*web.ProposalChanges, error),
) (list []*proposal.Proposal, changes map[int64]*web.ProposalChanges, err error) {
	file := ViewRows(disk)
	changes = map[int64]*web.ProposalChanges{}

	for _, pr := range slices.Backward(applied) {
		if len(keys) == 0 {
			break
		}

		res, werr := written(pr)
		if werr != nil {
			return nil, nil, werr
		}

		if res == nil {
			continue
		}

		var waits bool
		if keys, waits = markWaiting(res.Rows, keys, file); waits {
			list, changes[pr.ID] = append(list, pr), res
		}
	}

	return list, changes, nil
}

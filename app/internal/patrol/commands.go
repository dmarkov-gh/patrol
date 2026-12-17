package patrol

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"patrol/internal/area"
	"patrol/internal/bus"
	"patrol/internal/card"
	"patrol/internal/cmux"
	"patrol/internal/contract"
	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/issueflow"
	"patrol/internal/journal"
	"patrol/internal/mrwatch"
	"patrol/internal/partflow"
	"patrol/internal/proc"
	"patrol/internal/profile"
	"patrol/internal/release"
	"patrol/internal/reviews"
	"patrol/internal/session"
	"patrol/internal/supervise"
	"patrol/internal/taskitem"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
)

const (
	userName = "user"
	actOK    = "ok"
)

var (
	errReloadWaits = errors.New("the update is about to replace patrol: tap again once it is done")
	errUpdateWaits = errors.New("an update already waits")
)

// errShipForm refuses a bare ship while the ask has open findings.
var errShipForm = errors.New("asks to fix or accept each finding; use the part page's Ship form")

const usageLine = "commands: start KEY, task-chat KEY [model=M] [effort=E] [browser=none|chrome|cmux], start-all, " +
	"stop|restart|task-resume|drop|purge|release|seen|home|card KEY, focus NAME, " +
	"force KEY, console KEY REPO BRANCH, worktree-remove KEY REPO BRANCH, review MR-URL, chat [model=M] [effort=E] [browser=B] [PROMPT…], " +
	"park|resume|delete NAME, session-stop NAME, item-resume|item-accept ID, item-start|item-stop|item-auto ID|KEY, " +
	"part-close|part-accept ID, part-stop|part-reset|part-threads|review-stop|review-reset|issue-stop|issue-reset ID [-- TEXT], " +
	"part-skip ID STEP -- REASON, part-retry|review-retry|issue-retry ID STEP [-- TEXT], task-item-done|task-item-drop KEY ID [confirmed], " +
	"issue-delete ID, issue-level ID LEVEL, repo-analyze REPO, repo-sync PATH, " +
	"issue-close ID -- REASON, issue-skip ID design|review -- REASON, pull-take NUMBER, " +
	"review-page|approve|need-work|skip|review-refresh|review-post ID, review-take ID [-- TEXT], review-pick ID N…, " +
	"review-verdict ID approve|need-work, review-seen ID…, delivery-read ID…, review-chat ID [model=M] [effort=E], " +
	"rule-add LEVEL AUTHORS|- REPOS|-, rule-edit ID LEVEL AUTHORS|- REPOS|-, rule-drop ID, stage MR-URL, rebase MR-URL, " +
	"merge MR-URL SHA [minor], tag MR-URL [minor], mr-draft MR-URL [draft], mr-reviewers MR-URL [NAME,NAME…], " +
	"untrack MR-URL, prod MR-URL TAG, rollout-now|stop|cancel|delete|extend|shell|skip ID, rollout-run ID OFFSET…, " +
	"request-start|request-task ID, request-decline ID -- REASON, " +
	"copy TEXT, browse KEY|ID|WORKSPACE|PAGE URL, " +
	"wide ROUTE, wide-close, show ROUTE, main-page ROUTE, panel dock|hide, " +
	"area-clear AGENT, area-deep AGENT, area-ask ID done|refused|reply [-- TEXT], " +
	"agent-chat NAME [model=M] [effort=E] [session=new], agent-sketch NAME [model=M] [effort=E] [session=new], " +
	"issue-sketch ID [model=M] [effort=E] [session=new], worktree-chat [BRANCH] [model=M] [effort=E] [browser=cmux|none], " +
	"repos-chat REPO[,REPO…] [BRANCH] [model=M] [effort=E] [browser=cmux|none], " +
	"db, plugins, profile-capture, " +
	"proposal-apply KEY REPO BRANCH FILE, proposal-reject KEY FILE, " +
	"power on|off|start|stop FEATURE, " +
	"refresh [jira|sessions|reviews|mrs|plugins…], " +
	"reload (rebuilds and replaces patrol, sessions keep running), reset (drops the history, keeps the open work, restarts patrol), " +
	"stop [force] (every planner ends at its turn end, then patrol exits; force ends them now), quit"

var (
	taskKey = regexp.MustCompile(`^` + card.TaskKey + `$`)
	mrURL   = regexp.MustCompile(`^https://[^ ]+/-/merge_requests/\d+$`)
	name    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:._-]*$`)
	sha     = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

// cmdIssueSketch opens the designer's chat on an issue's lane, cmdWorktreeChat the coder's chat on a new worktree.
const (
	cmdIssueSketch  = "issue-sketch"
	cmdWorktreeChat = "worktree-chat"
)

// tapPart answers the part's open ask with the option that ships it or posts its replies.
func (p *Patrol) tapPart(ctx context.Context, cmd, arg string) error {
	num, text, _ := strings.Cut(arg, " ")

	id, err := strconv.ParseInt(num, 10, 64)
	if err != nil {
		return fmt.Errorf("bad argument %q", arg)
	}

	action := tracker.ActShip
	if cmd == dispatch.CmdPost {
		action = tracker.ActPost
	}

	if action == tracker.ActShip {
		asks, aerr := p.tracker.Asks(ctx, id)
		if aerr != nil {
			return aerr
		}

		if a, _, ok := openAsk(asks, action); ok && len(a.Findings) > 0 {
			return fmt.Errorf("#%d %w", id, errShipForm)
		}
	}

	return p.tapAsk(ctx, id, action, text)
}

// openAsk is the newest unanswered ask holding an option of action, and that option.
func openAsk(asks []tracker.Ask, action string) (tracker.Ask, tracker.Option, bool) {
	for k := range slices.Backward(asks) {
		if asks[k].Answered != 0 {
			continue
		}

		if i := slices.IndexFunc(asks[k].Options, func(o tracker.Option) bool { return o.Action == action }); i >= 0 {
			return asks[k], asks[k].Options[i], true
		}
	}

	return tracker.Ask{}, tracker.Option{}, false
}

// ShipPart is the part's Ship form. A text or a fix finding reworks the part with both as the coder's brief, else the
// part ships with the user's edits of the MR texts; a finding picked neither way is accepted.
func (d desk) ShipPart(
	ctx context.Context, id int64, reviewers []string, text string, fix, accept []int, mr tracker.MRText,
	images, docs []tracker.Blob,
) error {
	if err := tracker.CheckUploads(images, docs); err != nil {
		return err
	}

	asks, err := d.p.tracker.Asks(ctx, id)
	if err != nil {
		return err
	}

	ask, ship, ok := openAsk(asks, tracker.ActShip)
	if !ok {
		return fmt.Errorf("#%d has no open ask to %s", id, tracker.ActShip)
	}

	fixed, accepted, err := pickFindings(ask.Findings, fix, accept)
	if err != nil {
		return err
	}

	text = strings.TrimSpace(text)

	if text == "" && len(fixed) == 0 {
		if len(images)+len(docs) > 0 {
			return fmt.Errorf("#%d: files go with a comment", id)
		}

		if rerr := d.p.refuseAmended(ctx, id, tracker.ActShip); rerr != nil {
			return rerr
		}

		if eerr := d.editMRText(ctx, id, mr); eerr != nil {
			return eerr
		}

		names := make([]string, 0, len(reviewers))
		for _, name := range reviewers {
			if name = strings.TrimSpace(name); name != "" {
				names = append(names, name)
			}
		}

		_, err = d.p.tracker.AnswerPicked(ctx, ask.ID, ship.Key, tracker.ReviewerText(names), accepted)

		return d.p.after(err, dispatch.JobItemSteps)
	}

	return d.p.after(d.rework(ctx, &ask, reworkText(text, fixed), accepted, uploads(images, docs)), dispatch.JobItemSteps)
}

// editMRText writes the user's edits of the MR texts onto the part's drafts.
func (d desk) editMRText(ctx context.Context, id int64, mr tracker.MRText) error {
	if mr == (tracker.MRText{}) {
		return nil
	}

	if err := partflow.CheckMRText(mr); err != nil {
		return fmt.Errorf("#%d: %w", id, err)
	}

	steps, err := d.p.tracker.Steps(ctx, id, 0)
	if err != nil {
		return err
	}

	draft := partflow.MRDraft(steps)
	if draft == nil {
		return fmt.Errorf("#%d has no drafted MR texts", id)
	}

	return d.p.tracker.EditMRText(ctx, id, draft.ID, cmp.Or(partflow.DescDraft(steps), draft).ID, mr)
}

// rework answers the ask with its reply option, then attaches the uploads to the answer.
func (d desk) rework(ctx context.Context, ask *tracker.Ask, text string, accepted []contract.Finding, ups []bus.Upload) error {
	_, opt, ok := openAsk([]tracker.Ask{*ask}, tracker.ActReply)
	if !ok {
		return fmt.Errorf("ask %d has no option to send it back", ask.ID)
	}

	if _, err := d.p.tracker.AnswerPicked(ctx, ask.ID, opt.Key, text, accepted); err != nil {
		return err
	}

	if len(ups) == 0 {
		return nil
	}

	return d.attachAnswer(ctx, ask.ID, ups)
}

// reworkText is the user's text, then the fix findings after a blank line.
func reworkText(text string, fixed []contract.Finding) string {
	if len(fixed) == 0 {
		return text
	}

	list := "Fix these findings:\n- " + strings.Join(contract.Lines(fixed), "\n- ")
	if text == "" {
		return list
	}

	return text + "\n\n" + list
}

// pickFindings splits the findings by the picked indices, each in range and picked once; the rest are accepted.
func pickFindings(all []contract.Finding, fix, accept []int) (fixed, accepted []contract.Finding, err error) {
	seen := map[int]bool{}
	isFix := map[int]bool{}

	for _, picks := range [][]int{fix, accept} {
		for _, n := range picks {
			if n < 0 || n >= len(all) || seen[n] {
				return nil, nil, fmt.Errorf("finding %d: out of range or picked twice", n)
			}

			seen[n] = true
		}
	}

	for _, n := range fix {
		isFix[n] = true
	}

	for n, f := range all {
		if isFix[n] {
			fixed = append(fixed, f)
		} else {
			accepted = append(accepted, f)
		}
	}

	return fixed, accepted, nil
}

// PostReplies is the part's Post tap from the page's form: the user's edits go onto the draft's replies first.
func (d desk) PostReplies(ctx context.Context, id int64, replies []tracker.Reply, answer string) error {
	asks, err := d.p.tracker.Asks(ctx, id)
	if err != nil {
		return err
	}

	if !slices.ContainsFunc(asks, func(a tracker.Ask) bool {
		return a.Answered == 0 && slices.ContainsFunc(a.Options, func(o tracker.Option) bool { return o.Action == tracker.ActPost })
	}) {
		return fmt.Errorf("#%d has no open ask to %s", id, tracker.ActPost)
	}

	if len(replies) > 0 {
		if err := d.p.tracker.EditReplies(ctx, id, replies); err != nil {
			return err
		}
	}

	return d.p.after(d.p.tapAsk(ctx, id, tracker.ActPost, answer), dispatch.JobItemSteps)
}

func (p *Patrol) resumeItem(ctx context.Context, arg string) error {
	id, err := strconv.ParseInt(arg, 10, 64)
	if err != nil {
		return fmt.Errorf("bad argument %q", arg)
	}

	return p.runner.Resume(ctx, id)
}

func (p *Patrol) acceptItem(ctx context.Context, arg string) error {
	id, err := strconv.ParseInt(arg, 10, 64)
	if err != nil {
		return fmt.Errorf("bad argument %q", arg)
	}

	return p.runner.Accept(ctx, id, tracker.AuthorUser, "", 0)
}

// runItem runs `item-start|item-stop|item-auto ID|KEY`; a task's stop also ends its planner.
func (p *Patrol) runItem(ctx context.Context, cmd, arg string) error {
	run := map[string]tracker.Run{"item-start": tracker.RunStart, "item-stop": tracker.RunStop, "item-auto": tracker.RunAuto}[cmd]

	if taskKey.MatchString(arg) {
		if err := p.tasks.SetRun(ctx, arg, run, userName); err != nil {
			return p.after(err, sessionJobs()...)
		}

		if run == tracker.RunStop {
			return p.after(p.tasks.Stop(ctx, arg), sessionJobs()...)
		}

		return p.after(nil, sessionJobs()...)
	}

	id, err := strconv.ParseInt(arg, 10, 64)
	if err != nil {
		return fmt.Errorf("bad argument %q", arg)
	}

	return p.runner.SetRun(ctx, id, run)
}

// cmdPower is `power on|off FEATURE`, or `power start|stop FEATURE` while its switch is off; it only writes a row.
const cmdPower = "power"

const cmdReviewRetry = "review-retry"

// idNote splits `ID[ -- TEXT]` into the id and the user's trimmed text.
func idNote(arg string) (id int64, note string, err error) {
	head, text, _ := strings.Cut(arg, " -- ")

	id, err = strconv.ParseInt(strings.TrimSpace(head), 10, 64)
	if err != nil {
		return 0, "", fmt.Errorf("bad argument %q", arg)
	}

	return id, strings.TrimSpace(text), nil
}

// retryCommand runs `part-retry ID STEP[ -- TEXT]` and `review-retry ID STEP[ -- TEXT]`.
func (p *Patrol) retryCommand(ctx context.Context, cmd, arg string) error {
	head, text, _ := strings.Cut(arg, " -- ")
	f := strings.Fields(head)

	id, err := strconv.ParseInt(firstOf(f), 10, 64)
	if err != nil || len(f) != 2 {
		return fmt.Errorf("bad argument %q", arg)
	}

	kind := tracker.KindPart
	if cmd == cmdReviewRetry {
		kind = tracker.KindReview
	}

	return p.runner.RetryItem(ctx, id, kind, f[1], strings.TrimSpace(text))
}

// stepCommand runs `part-stop|part-reset|review-stop|review-reset ID[ -- TEXT]` on an item of kind.
func (p *Patrol) stepCommand(ctx context.Context, kind tracker.Kind, cmd, arg string) error {
	id, text, err := idNote(arg)
	if err != nil {
		return err
	}

	i, err := p.tracker.Get(ctx, id)
	if err != nil {
		return err
	}

	if i.Kind != kind {
		return fmt.Errorf("#%d is a %s, not a %s", id, i.Kind, kind)
	}

	if strings.HasSuffix(cmd, "-reset") {
		return p.runner.ResetItem(ctx, id, kind, text)
	}

	return p.runner.StopItem(ctx, id, text)
}

// skipPart runs `part-skip ID STEP -- REASON`.
func (p *Patrol) skipPart(ctx context.Context, arg string) error {
	target, reason, ok := strings.Cut(arg, " -- ")
	idText, step, found := strings.Cut(target, " ")

	id, err := strconv.ParseInt(idText, 10, 64)
	if !ok || !found || err != nil || strings.TrimSpace(reason) == "" {
		return fmt.Errorf("bad argument %q", arg)
	}

	i, err := p.tracker.Get(ctx, id)
	if err != nil {
		return err
	}

	if i.Kind != tracker.KindPart {
		return fmt.Errorf("#%d is a %s, not a part", id, i.Kind)
	}

	return p.runner.SkipStep(ctx, id, strings.TrimSpace(step), reason)
}

const cmdPartThreads = "part-threads"

// partCommand runs part-stop, part-reset, part-threads ID [-- TEXT], part-close and part-accept on the part ID.
func (p *Patrol) partCommand(ctx context.Context, cmd, arg string) error {
	switch cmd {
	case dispatch.CmdPartStop, dispatch.CmdPartReset:
		return p.stepCommand(ctx, tracker.KindPart, cmd, arg)
	case cmdPartThreads:
		return p.startThreads(ctx, arg)
	}

	id, err := strconv.ParseInt(arg, 10, 64)
	if err != nil {
		return fmt.Errorf("bad argument %q", arg)
	}

	i, err := p.tracker.Get(ctx, id)
	if err != nil {
		return err
	}

	if i.Kind != tracker.KindPart {
		return fmt.Errorf("#%d is a %s, not a part", id, i.Kind)
	}

	if cmd == dispatch.CmdPartClose {
		return p.runner.ClosePart(ctx, id)
	}

	return p.runner.AcceptRollout(ctx, id)
}

// stopChat asks a chat to /chat-done and stops it when it is still running after the stop wait; a review chat has none.
func (p *Patrol) stopChat(ctx context.Context, s *session.Session) error {
	if _, review := session.ReviewChatOf(s.Name); !review {
		if closed, err := p.askToClose(ctx, s.Name); err == nil && closed {
			return nil
		}
	}

	if err := p.sessions.SkipHandIn(ctx, s.Name); err != nil {
		return err
	}

	if err := p.sessions.Stop(ctx, s.Name); err != nil || s.Task == "" {
		return err
	}

	return p.tasks.LogExit(ctx, s, userName, "closed from the page")
}

// askToClose has a chat hand in its result with /chat-done; true when it closed itself within the stop wait.
func (p *Patrol) askToClose(ctx context.Context, name string) (bool, error) {
	if p.askClose != nil {
		return p.askClose(ctx, name, p.cfg.ShutdownWait)
	}

	return p.sessions.AskToClose(ctx, name, p.cfg.ShutdownWait)
}

// stopStepSession stops a step session through its item; done is false for another session or one with no open step.
func (p *Patrol) stopStepSession(ctx context.Context, name string) (done bool, err error) {
	step, ok := tracker.ParseStepSession(name)
	if !ok {
		return false, nil
	}

	err = p.runner.StopItem(ctx, step.Item, "")

	return err == nil || !errors.Is(err, issueflow.ErrNoStepRunning) && !errors.Is(err, tracker.ErrNoItem), err
}

// stopPlanner ends a planner at once; its task stays stopped until the user starts it.
func (p *Patrol) stopPlanner(ctx context.Context, s *session.Session) error {
	if err := p.tasks.SetRun(ctx, s.Task, tracker.RunStop, userName); err != nil {
		return err
	}

	if err := p.sessions.Stop(ctx, s.Name); err != nil {
		return err
	}

	return p.tasks.LogExit(ctx, s, userName, "stopped from the crew")
}

// removeWorktree runs `worktree-remove KEY REPO BRANCH`, refused while the row's part works or asks.
func (p *Patrol) removeWorktree(ctx context.Context, arg string) error {
	f := strings.Fields(arg)
	if len(f) != 3 || !taskKey.MatchString(f[0]) {
		return fmt.Errorf("bad argument %q", arg)
	}

	part, err := p.tracker.PartOf(ctx, f[0], f[1], f[2])

	switch {
	case errors.Is(err, tracker.ErrNoItem):
	case err != nil:
		return err
	case part.State == tracker.StateWorking || part.State == tracker.StateAsking:
		return fmt.Errorf("part #%d is %s: stop it first", part.ID, part.State)
	}

	return p.tasks.DiscardRowWorktree(ctx, f[0], f[1], f[2])
}

// commands runs the lines the sidebar types in the background, one at a time per target; stop, quit and reload wait for them.
func (p *Patrol) commands(ctx context.Context) error {
	sc := bufio.NewScanner(os.Stdin)

	for sc.Scan() {
		cmd, arg, _ := strings.Cut(strings.TrimSpace(sc.Text()), " ")
		arg = strings.TrimSpace(arg)

		p.board.Input()

		if !exclusive(cmd, arg) {
			p.background(ctx, cmd, arg)

			continue
		}

		if exit := p.startExclusive(ctx, cmd, arg); exit {
			return nil
		}
	}

	if err := sc.Err(); err != nil {
		return fmt.Errorf("read inbox: %w", err)
	}

	return nil
}

// background runs a non-exclusive command in the background, as the sidebar's line does.
func (p *Patrol) background(ctx context.Context, cmd, arg string) {
	end := func() {}
	target, _, _ := strings.Cut(arg, " ")
	name := strings.TrimSpace(cmd + " " + dashboard.ShortTarget(target))

	if userCommand(cmd) {
		var ok bool
		if end, ok = p.userStarted(cmd + " " + dashboard.ShortTarget(target)); !ok {
			key, _ := actionKey(cmd, arg)
			p.board.Refuse(key, cmd, errReloadWaits)
			p.journalAct(ctx, cmd, arg, errReloadWaits)

			return
		}
	}

	p.inflight.Go(name, supervise.Drain, func() {
		defer end()

		p.guard(ctx, cmd, func() { p.run(ctx, cmd, arg) })
	})
}

// userCommand says the user's command does work a reload must not cut.
func userCommand(cmd string) bool {
	switch cmd {
	case dispatch.CmdMerge, dispatch.CmdTag, dispatch.CmdRelease, dispatch.CmdStage, dispatch.CmdProd, dispatch.CmdRolloutRun,
		dispatch.CmdMRDraft, dispatch.CmdMRReviewers:
		return true
	}

	return false
}

// userStarted counts a user command in flight under name; ok is false while the update holds the gate closed.
func (p *Patrol) userStarted(name string) (end func(), ok bool) {
	p.userMu.Lock()
	defer p.userMu.Unlock()

	if p.userClosed {
		return nil, false
	}

	if p.userCmds == nil {
		p.userCmds = map[string]int{}
	}

	p.userCmds[name]++

	return func() {
		p.userMu.Lock()
		defer p.userMu.Unlock()

		p.userCmds[name]--

		if p.userCmds[name] <= 0 {
			delete(p.userCmds, name)
		}
	}, true
}

// userRunning lists the user commands in flight, sorted.
func (p *Patrol) userRunning() []string {
	p.userMu.Lock()
	defer p.userMu.Unlock()

	return slices.Sorted(maps.Keys(p.userCmds))
}

// closeUsersIfIdle lists the user commands in flight; with none it closes the gate to new ones until reopenUsers.
func (p *Patrol) closeUsersIfIdle() []string {
	p.userMu.Lock()
	defer p.userMu.Unlock()

	if len(p.userCmds) == 0 {
		p.userClosed = true

		return nil
	}

	return slices.Sorted(maps.Keys(p.userCmds))
}

func (p *Patrol) reopenUsers() {
	p.userMu.Lock()
	p.userClosed = false
	p.userMu.Unlock()
}

// startExclusive runs a reload or a reset, which may wait for steps, in the background, dropping one while another runs.
func (p *Patrol) startExclusive(ctx context.Context, cmd, arg string) bool {
	if cmd != dispatch.CmdReload && cmd != dispatch.CmdReset {
		return p.runExclusive(ctx, cmd, arg)
	}

	if !p.reloading.CompareAndSwap(false, true) {
		p.board.Sayf("%v", errUpdateWaits)
		p.journalAct(ctx, cmd, arg, errUpdateWaits)

		return false
	}

	if cmd == dispatch.CmdReload {
		p.reloadFailed.Store(false)
	}

	p.sup.Go(cmd, supervise.Cut, func() {
		defer p.reloading.Store(false)

		p.exclusiveCmd.Store(&cmd)
		defer p.exclusiveCmd.Store(nil)

		p.runExclusive(ctx, cmd, arg)

		if cmd == dispatch.CmdReload {
			// A return means the reload did not replace the process.
			p.reloadFailed.Store(true)
			p.schemaReloadFailed()
			p.softenReload()
		}
	})

	return false
}

// runExclusive waits for the running commands, then runs patrol's own stop, quit or reload alone.
func (p *Patrol) runExclusive(ctx context.Context, cmd, arg string) bool {
	p.board.Action(cmd, cmd, dashboard.ActionQueued, nil)

	// A capture outlasts the drain's bound, and an exec or exit would leave its CPU profile unfinished.
	resume := p.captures.hold()
	defer resume()

	p.drain(ctx)
	p.board.Action(cmd, cmd, dashboard.ActionRunning, nil)

	exit, err := p.command(ctx, cmd, arg)
	if errors.Is(err, ErrStopping) {
		p.commandFailed(ctx, cmd, cmd, err)

		return exit
	}

	if stopCut(ctx, err) {
		p.board.Sayf("%s: %v", cmd, err)
		p.board.Refuse(cmd, cmd, err)

		return exit
	}

	if err != nil {
		p.board.Failf(ctx, "command:"+cmd, "%s: %v", cmd, err)
		p.board.Action(cmd, cmd, dashboard.ActionFailed, err)

		return exit
	}

	p.board.Action(cmd, cmd, dashboard.ActionDone, nil)

	return exit
}

// stopCut says patrol's stop cut what failed with err; an expired deadline is not a stop.
func stopCut(ctx context.Context, err error) bool {
	return err != nil && (cancelled(ctx) || errors.Is(err, proc.ErrStopped))
}

// exclusive commands wait for the running ones and run alone: patrol's own stop, quit and reload.
func exclusive(cmd, arg string) bool {
	return cmd == dispatch.CmdStop && (arg == "" || arg == dispatch.CmdForce) || cmd == dispatch.CmdQuit ||
		cmd == dispatch.CmdReload || cmd == dispatch.CmdReset
}

// actionKey is what a command's progress is published under: its target, else the command itself; lock says the
// target's commands run one at a time. force skips the lock, which the stop it ends holds.
func actionKey(cmd, arg string) (key string, lock bool) {
	switch cmd {
	case dispatch.CmdDismiss, dispatch.CmdCauseSeen, dispatch.CmdBrowse, dispatch.CmdOpen, dispatch.CmdWide, dispatch.CmdWideClose,
		dispatch.CmdKit, dispatch.CmdShow, dispatch.CmdPage, dispatch.CmdPanel, dispatch.CmdReviewPage, dispatch.CmdFocus,
		dispatch.CmdMainPage, dispatch.CmdError:
		return "", false
	case dispatch.CmdAreaAsk, dispatch.CmdAreaClear, dispatch.CmdAreaDeep, dispatch.CmdIntake, cmdPower, dispatch.CmdCleanup:
		return cmd, false
	case cmdReviewSeen, dispatch.CmdDeliveryRead:
		return "", false
	case dispatch.CmdChat, dispatch.CmdRefresh, dispatch.CmdCopy,
		dispatch.CmdPlugins, dispatch.CmdDB, dispatch.CmdLog, dispatch.CmdDump, dispatch.CmdProfileCapture, "":
		return cmd, false
	}

	target, _, _ := strings.Cut(arg, " ")
	if target == "" {
		return cmd, false
	}

	return target, cmd != dispatch.CmdForce
}

// run executes one command, acknowledging it at once and reporting its progress under its key; a failure also
// shows a banner, as the row it lands on may be folded away.
func (p *Patrol) run(ctx context.Context, cmd, arg string) {
	key, lock := actionKey(cmd, arg)

	p.board.Begin()
	defer p.board.End()

	if key != "" {
		p.board.Action(key, cmd, dashboard.ActionQueued, nil)
	}

	if lock {
		v, _ := p.locks.LoadOrStore(key, &sync.Mutex{})

		mu, ok := v.(*sync.Mutex)
		if !ok {
			p.board.Sayf("%s %s: lock is a %T, not a mutex", cmd, key, v)

			return
		}

		mu.Lock()
		defer mu.Unlock()
	}

	if key != "" {
		p.board.Action(key, cmd, dashboard.ActionRunning, nil)
	}

	_, err := p.command(ctx, cmd, arg)

	p.settle(ctx, cmd, key, err)
}

// settle records how a command ended; a focus on a session that has ended is no failure.
func (p *Patrol) settle(ctx context.Context, cmd, key string, err error) {
	switch {
	case err == nil && key != "":
		p.board.Action(key, cmd, dashboard.ActionDone, nil)
	case err == nil:
	case cmd == dispatch.CmdFocus && errors.Is(err, session.ErrNotRunning):
	case key == "":
		p.keylessFailed(ctx, cmd, err)
	default:
		p.commandFailed(ctx, cmd, key, err)
	}
}

// keylessFailed reports a failed command that has no action; a refusal raises no problem.
func (p *Patrol) keylessFailed(ctx context.Context, cmd string, err error) {
	switch {
	case errors.Is(err, area.ErrBusy):
		p.board.Sayf("%s: %v", cmd, err)
	case errors.Is(err, ErrStopping):
		p.board.Sayf("%s: %v", cmd, err)
		p.notifyFailed(ctx, cmd, err)
	default:
		p.board.Failf(ctx, "command:"+cmd, "%s: %v", cmd, err)
	}
}

// isRefusal says a command's error is a routine refusal, which raises no problem.
func isRefusal(err error) bool {
	return slices.ContainsFunc([]error{
		area.ErrBusy, errShipForm, ErrStopping, reviews.ErrHead,
		tasks.ErrPlannerRuns, tasks.ErrChatOpen, tasks.ErrKept, tasks.ErrGone, release.ErrRebaseTaken, release.ErrRebaseForeman,
		profile.ErrBusy, errCaptureHeld, issueflow.ErrNotWaiting,
	}, func(refusal error) bool { return errors.Is(err, refusal) })
}

// commandFailed reports a failed command on the board, as a failed action, and in the journal of the task it targeted,
// unless the task is gone.
func (p *Patrol) commandFailed(ctx context.Context, cmd, key string, err error) {
	p.board.Sayf("%s %s: %v", cmd, key, err)

	if isRefusal(err) {
		p.board.Refuse(key, cmd, err)
	} else {
		p.board.Action(key, cmd, dashboard.ActionFailed, err)
	}

	p.notifyFailed(ctx, cmd+" "+dashboard.ShortTarget(key), err)

	if errors.Is(err, tasks.ErrGone) {
		return
	}

	if task := p.taskOfTarget(ctx, key); task != "" {
		p.journal(ctx, kindPatrol, task, cmd+" "+dashboard.ShortTarget(key)+" failed: "+oneLine(err.Error()))
	}
}

func (p *Patrol) notifyFailed(ctx context.Context, subtitle string, err error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), p.cfg.NotifyTimeout)
	defer cancel()

	_ = cmux.Notify(ctx, patrolName, subtitle, oneLine(err.Error()), "")
}

// taskOfTarget is the task a command's target is, or whose card holds the MR; empty for any other target.
func (p *Patrol) taskOfTarget(ctx context.Context, target string) string {
	switch {
	case taskKey.MatchString(target):
		return target
	case !mrURL.MatchString(target) || p.cards == nil:
		return ""
	}

	cards, err := p.cards.Load(ctx)
	if err != nil {
		return ""
	}

	for i := range cards {
		c := &cards[i]
		if slices.ContainsFunc(slices.Concat(c.Worktrees, c.Done), func(r card.Row) bool { return r.URL == target }) {
			return c.Key
		}
	}

	return ""
}

// oneLine joins the non-empty trimmed lines of s with "; ", or a space after a line ending in a colon.
func oneLine(s string) string {
	var b strings.Builder

	for line := range strings.SplitSeq(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		switch {
		case b.Len() == 0:
		case strings.HasSuffix(b.String(), ":"):
			b.WriteString(" ")
		default:
			b.WriteString("; ")
		}

		b.WriteString(line)
	}

	return b.String()
}

func (p *Patrol) drain(ctx context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), p.cfg.ShutdownWait)
	defer cancel()

	if p.inflight.WaitCtx(ctx) != nil {
		p.board.Sayf("commands still running; going on")
	}
}

// needs checks a command's argument against re.
func needs(re *regexp.Regexp, arg string) error {
	if !re.MatchString(arg) {
		return fmt.Errorf("bad argument %q", arg)
	}

	return nil
}

var errNotConfirmed = errors.New("not confirmed")

// closeItem runs `task-item-done|task-item-drop KEY ID [confirmed]`, the user's tick or drop of a Next item.
func (p *Patrol) closeItem(ctx context.Context, cmd, arg string) error {
	key, id, confirmed, err := itemArg(arg)
	if err != nil {
		return err
	}

	if herr := p.tasks.ItemsHeld(ctx, key); herr != nil {
		return herr
	}

	items, err := p.tasks.Items(ctx, key)
	if err != nil {
		return err
	}

	i := slices.IndexFunc(items, func(it taskitem.Item) bool { return it.ID == id })
	if i < 0 {
		return fmt.Errorf("%s Next item #%d: %w", key, id, taskitem.ErrNotOpen)
	}

	if items[i].Kind == taskitem.KindRollout && !confirmed {
		return fmt.Errorf("%w: Next item #%d is checked by patrol; confirm to close it by hand", errNotConfirmed, id)
	}

	state := taskitem.StateDone
	if cmd == dispatch.CmdItemDrop {
		state = taskitem.StateDropped
	}

	return p.tasks.CloseItem(ctx, key, id, state, taskitem.ByUser, "")
}

// itemArg parses `KEY ID [confirmed]`.
func itemArg(arg string) (key string, id int64, confirmed bool, err error) {
	fields := strings.Fields(arg)
	if len(fields) < 2 || len(fields) > 3 || !taskKey.MatchString(fields[0]) {
		return "", 0, false, fmt.Errorf("bad argument %q", arg)
	}

	id, err = strconv.ParseInt(fields[1], 10, 64)
	if err != nil {
		return "", 0, false, fmt.Errorf("bad argument %q", arg)
	}

	return fields[0], id, slices.Contains(fields[2:], "confirmed"), nil
}

func (p *Patrol) command(ctx context.Context, cmd, arg string) (bool, error) {
	exit, err := p.guarded(ctx, cmd, arg)

	p.journalAct(ctx, cmd, arg, err)

	return exit, err
}

func (p *Patrol) guarded(ctx context.Context, cmd, arg string) (bool, error) {
	if p.stopping.Load() && cmd != dispatch.CmdStop && cmd != dispatch.CmdForce && cmd != dispatch.CmdQuit && cmd != dispatch.CmdCopy {
		return false, ErrStopping
	}

	if err := p.refuseOffline(cmd); err != nil {
		return false, err
	}

	return p.runCommand(ctx, cmd, arg)
}

// commandIDKey is the ctx key of a page command's id.
type commandIDKey struct{}

// withCommandID is ctx carrying the id the page's command got, "" for none.
func withCommandID(ctx context.Context, id string) context.Context {
	if id == "" {
		return ctx
	}

	return context.WithValue(ctx, commandIDKey{}, id)
}

// commandID is the id of the page command ctx runs, "" for a line of the sidebar or the inbox.
func commandID(ctx context.Context) string {
	id, _ := ctx.Value(commandIDKey{}).(string)

	return id
}

// journalAct records a command that touches state as `act.CMD`, its refusal or failure as the outcome, with the page's
// command id when it has one; navigation is recorded only when a page command of it fails.
func (p *Patrol) journalAct(ctx context.Context, cmd, arg string, err error) {
	key, _ := actionKey(cmd, arg)
	id := commandID(ctx)

	keyless := key == ""
	if keyless && (id == "" || err == nil || cmd == dispatch.CmdFocus && errors.Is(err, session.ErrNotRunning)) || p.db == nil {
		return
	}

	outcome := actOK
	if err != nil {
		outcome = err.Error()
	}

	target := key
	if cmd == dispatch.CmdDismiss {
		target = arg
	}

	payload := map[string]string{"arg": arg, "target": target, "outcome": outcome}
	if id != "" {
		payload["id"] = id
	}

	e := &journal.Event{Kind: "act." + cmd, Actor: userName, Text: strings.TrimSpace(cmd + " " + key), Payload: journal.JSON(payload)}
	if taskKey.MatchString(key) && !errors.Is(err, tasks.ErrGone) {
		e.Task = key
	}

	if _, rerr := journal.Record(context.WithoutCancel(ctx), p.db, e); rerr != nil {
		p.board.Sayf("journal act.%s: %v", cmd, rerr)
	}
}

// refuseOffline refuses a command that starts a task or a review, which read Jira and GitLab, unless its feature takes work by hand.
func (p *Patrol) refuseOffline(cmd string) error {
	feature := p.manifest.OfItem(tracker.KindPart)

	switch cmd {
	case dispatch.CmdStart, dispatch.CmdTaskChat, dispatch.CmdStartAll, dispatch.CmdRestart:
	case cmdReviewTake:
		feature = p.manifest.OfItem(tracker.KindReview)
	default:
		return nil
	}

	if p.hand(feature) {
		return nil
	}

	return fmt.Errorf("%w (%s)", ErrOffline, p.holder(feature))
}

// focusPatrol selects patrol's own workspace and its terminal tab, as the sidebar's patrol row does.
func (p *Patrol) focusPatrol(ctx context.Context) error {
	var surface string

	p.board.View(func(b *dashboard.Board) { surface = b.Surface })

	if err := cmux.Select(ctx, p.workspace); err != nil {
		return fmt.Errorf("select patrol: %w", err)
	}

	if surface == "" {
		return nil
	}

	return cmux.FocusSurface(ctx, p.workspace, surface)
}

// show asks the page to open a route.
func (p *Patrol) show(route string) error {
	if !dashboard.ShowRoute.MatchString(route) {
		return fmt.Errorf("bad route %q", route)
	}

	p.setFocus(route, true)

	return nil
}

// runCommand runs cmd in the module that owns it; a bare line is a refresh.
func (p *Patrol) runCommand(ctx context.Context, cmd, arg string) (bool, error) {
	owner, ok := p.modules().Command(cmp.Or(cmd, dispatch.CmdRefresh))
	if !ok {
		p.board.Sayf("unknown command %q; %s", cmd, usageLine)

		return false, nil
	}

	if why := p.blocked(p.modules().CommandOwner(owner.Name)); why != "" && cmd != dispatch.CmdFeature {
		return false, errors.New(why)
	}

	return owner.Run(ctx, arg)
}

func (p *Patrol) resumeTask(ctx context.Context, arg string) error {
	if err := needs(taskKey, arg); err != nil {
		return err
	}

	return p.after(p.tasks.SetRun(ctx, arg, tracker.RunAuto, userName), sessionJobs()...)
}

// showTask runs `home KEY` and `card KEY`.
func (p *Patrol) showTask(ctx context.Context, cmd, arg string) error {
	if err := needs(taskKey, arg); err != nil {
		return err
	}

	return p.after(p.tasks.Show(ctx, arg, cmd == dispatch.CmdCard, p.workspace), sessionJobs()...)
}

const reviewsRoute = "reviews"

func (p *Patrol) reviewPage(_ context.Context, arg string) error {
	if err := needs(name, arg); err != nil {
		return err
	}

	return p.show(reviewsRoute + "/" + arg)
}

func (p *Patrol) deleteResearch(ctx context.Context, arg string) error {
	if err := needs(name, arg); err != nil {
		return err
	}

	return p.after(p.tasks.DeleteResearch(ctx, arg), sessionJobs()...)
}

// shellRollout runs `rollout-shell ID`.
func (p *Patrol) shellRollout(ctx context.Context, arg string) error {
	id, err := strconv.ParseInt(arg, 10, 64)
	if err != nil {
		return fmt.Errorf("bad argument %q", arg)
	}

	return p.release.ShellRollout(ctx, id)
}

func (p *Patrol) answerAsk(ctx context.Context, arg string) error {
	head, text, _ := strings.Cut(arg, " -- ")

	idText, verdict, ok := strings.Cut(head, " ")

	id, err := strconv.ParseInt(idText, 10, 64)
	if err != nil || !ok {
		return fmt.Errorf("bad argument %q", arg)
	}

	ask, err := p.areaRuns().AskByID(ctx, id)
	if err != nil {
		return err
	}

	answer := func(ctx context.Context) error { return p.areaRuns().Answer(ctx, id, verdict, text) }
	if ask.Item == 0 {
		return answer(ctx)
	}

	return p.runner.AnswerItemAsk(ctx, ask.Item, id, ask.Bind, verdict, strings.TrimSpace(text), answer)
}

func (p *Patrol) areaClear(ctx context.Context, agent string) error {
	if _, ok := p.cfg.Areas.Get(agent); !ok {
		return fmt.Errorf("%w: no agent %q", area.ErrAreas, agent)
	}

	return p.areaRuns().Clear(ctx, agent, userName)
}

// areaDeep runs the agent's deep job now, past its interval and its intake, unless a deep pass is already queued.
func (p *Patrol) areaDeep(ctx context.Context, agent string) error {
	a, ok := p.cfg.Areas.Get(agent)
	if !ok {
		return fmt.Errorf("%w: no agent %q", area.ErrAreas, agent)
	}

	if a.Deep == 0 {
		return fmt.Errorf("%w: agent %q has no deep pass", area.ErrAreas, agent)
	}

	queued, err := p.areaRuns().QueuedDeep(ctx, agent)
	if err != nil {
		return err
	}

	if slices.ContainsFunc(queued, func(r bus.DeepRow) bool { return r.Sender == bus.SubscriberUser }) {
		return fmt.Errorf("a deep pass of %s is already queued", agent)
	}

	return p.areaRunner().RunDeepJob(ctx, &a, true)
}

// seen runs `seen KEY [ID]`: only events up to ID, the newest the page showed.
func (p *Patrol) seen(ctx context.Context, arg string) error {
	key, idArg, _ := strings.Cut(arg, " ")

	upTo, err := strconv.ParseInt(idArg, 10, 64)
	if (idArg != "" && err != nil) || !taskKey.MatchString(key) {
		return fmt.Errorf("bad argument %q", arg)
	}

	if err := p.watcher.Seen(ctx, key, upTo); err != nil {
		return err
	}

	p.board.Update(func(n *dashboard.Board) {
		for i := range n.Watch {
			if n.Watch[i].Key == key {
				n.Watch[i].DropSeen(upTo)
			}
		}
	})

	return nil
}

func (p *Patrol) untrack(ctx context.Context, arg string) error {
	if err := needs(mrURL, arg); err != nil {
		return err
	}

	err := p.setMark(ctx, "released:"+arg, "")
	if err == nil {
		p.release.JournalMR(ctx, arg, "untracked "+mrwatch.NameOf(arg))
		p.board.Update(func(n *dashboard.Board) {
			n.Releases = slices.DeleteFunc(slices.Clone(n.Releases), func(r release.Release) bool { return r.URL == arg })
		})
		p.board.Sayf("untrack %s: done", arg)
	}

	return p.after(err, dispatch.JobReleaseRows)
}

// agentLaunch runs `agent-chat NAME [pick] [session=new] [-- KEY]`, `agent-sketch NAME`, `issue-sketch ID` and `worktree-chat`.
func (p *Patrol) agentLaunch(ctx context.Context, cmd, arg string) error {
	if cmd == cmdWorktreeChat {
		return p.worktreeChatLaunch(ctx, arg)
	}

	head, key, _ := strings.Cut(arg, " -- ")
	if cmd != dispatch.CmdAgentChat {
		head, key = arg, ""
	}

	first, pick, err := headPick(head, false)
	if err != nil {
		return err
	}

	if cmd == cmdIssueSketch {
		id, perr := strconv.ParseInt(first, 10, 64)
		if perr != nil {
			return fmt.Errorf("bad argument %q", arg)
		}

		return p.areaChats().OpenIssueSketch(ctx, id, pick.Tier, pick.Fresh)
	}

	if nerr := needs(name, first); nerr != nil {
		return nerr
	}

	return p.areaChats().OpenAgentChat(ctx, first, key, cmd == dispatch.CmdAgentSketch, pick.Tier, pick.Fresh)
}

// worktreeChatLaunch runs `worktree-chat [BRANCH] [pick] [browser=cmux|none]`: a first word without `=` is the branch.
func (p *Patrol) worktreeChatLaunch(ctx context.Context, arg string) error {
	words, branch := strings.Fields(arg), ""
	if len(words) > 0 && !strings.Contains(words[0], "=") {
		branch, words = words[0], words[1:]
	}

	pick, rest, err := session.CutPick(words, true)
	if err != nil {
		return err
	}

	if len(rest) > 0 || pick.Fresh || pick.Browser == session.BrowserChrome {
		return fmt.Errorf("bad argument %q", arg)
	}

	return p.areaChats().OpenWorktreeChat(ctx, branch, pick.Tier, pick.Browser == session.BrowserCmux)
}

// reposChatLaunch runs `repos-chat REPO[,REPO…] [BRANCH] [pick] [browser=cmux|none]`, each REPO a checkout under REPOS.
func (p *Patrol) reposChatLaunch(ctx context.Context, arg string) error {
	words := strings.Fields(arg)
	if len(words) == 0 {
		return fmt.Errorf("bad argument %q: no repo", arg)
	}

	repos, branch := strings.Split(words[0], ","), ""
	if words = words[1:]; len(words) > 0 && !strings.Contains(words[0], "=") {
		branch, words = words[0], words[1:]
	}

	pick, rest, err := session.CutPick(words, true)
	if err != nil {
		return err
	}

	if len(rest) > 0 || pick.Fresh || pick.Browser == session.BrowserChrome {
		return fmt.Errorf("bad argument %q", arg)
	}

	for _, repo := range repos {
		if _, rerr := p.paths.Repo(repo); rerr != nil {
			return rerr
		}
	}

	return p.areaChats().OpenReposChat(ctx, repos, branch, pick.Tier, pick.Browser == session.BrowserCmux)
}

// headPick splits `HEAD [model=M] [effort=E] [browser=B]` into its first word and the pick; more words are refused.
func headPick(arg string, browser bool) (string, session.ChatPick, error) {
	words := strings.Fields(arg)
	if len(words) == 0 {
		return "", session.ChatPick{}, fmt.Errorf("bad argument %q", arg)
	}

	pick, rest, err := session.CutPick(words[1:], browser)
	if err == nil && len(rest) > 0 {
		err = fmt.Errorf("%w: %q", session.ErrPick, strings.Join(rest, " "))
	}

	return words[0], pick, err
}

func (p *Patrol) stop(ctx context.Context, arg string) error {
	switch {
	case taskKey.MatchString(arg):
		err := p.tasks.SetRun(ctx, arg, tracker.RunStop, userName)
		if err != nil {
			return p.after(err, sessionJobs()...)
		}

		return p.after(p.tasks.Stop(ctx, arg), sessionJobs()...)
	case arg != "" && arg != dispatch.CmdForce:
		return fmt.Errorf("bad argument %q", arg)
	}

	if arg == dispatch.CmdForce && p.stopping.Load() {
		return p.forceStop(ctx)
	}

	p.beginStop(ctx, arg == dispatch.CmdForce)

	return nil
}

func (p *Patrol) quit(ctx context.Context) error {
	p.quitting.Store(true)

	if err := p.sessions.ClearWind(ctx); err != nil {
		p.board.Errorf(ctx, "clear-wind", "clear stop marks: %v", err)
	}

	return cmux.CloseWorkspace(ctx, p.workspace)
}

// after runs the jobs a command changed, whether or not it failed.
func (p *Patrol) after(err error, jobs ...string) error {
	for _, id := range jobs {
		_ = p.sched.RunNow(id)
	}

	return err
}

// sessionJobs are the jobs that read the sessions and the workspaces, which a command on either runs.
func sessionJobs() []string {
	return []string{dispatch.JobSessionUpkeep, dispatch.JobWorkspacesDock}
}

// refreshTargets splits the job names into scheduled jobs, agent script jobs and the agents of deep jobs.
func (p *Patrol) refreshTargets(names []string) (ids, agents, deeps []string, err error) {
	for _, n := range names {
		if _, _, ok := p.agentJob(n); ok {
			agents = append(agents, n)

			continue
		}

		if a, ok := p.areaRunner().DeepJobOwner(n); ok {
			deeps = append(deeps, a.Agent)

			continue
		}

		if spec, known := p.modules().Job(n); !known || !spec.Scheduled() {
			return nil, nil, nil, fmt.Errorf("no job %q", n)
		}

		if !slices.Contains(ids, n) {
			ids = append(ids, n)
		}
	}

	return ids, agents, deeps, nil
}

// refresh runs the named jobs (agent and deep jobs at once), or the modules' refresh jobs for none.
func (p *Patrol) refresh(ctx context.Context, names []string) error {
	if len(names) == 0 {
		names = p.modules().RefreshIDs()
	}

	ids, agents, deeps, err := p.refreshTargets(names)
	if err != nil {
		return err
	}

	// A refresh runs its jobs once through a pause and leaves the pause on.
	for _, id := range ids {
		p.jobs[id].force.Store(true)
	}

	for _, id := range agents {
		owner, j, _ := p.agentJob(id)

		p.goGuarded(ctx, &p.loops, "refresh "+id, supervise.Drain, func() { _ = p.runAgentJobNow(ctx, owner, j) })
	}

	errs := make([]error, 0, len(deeps)+1)

	for _, agent := range deeps {
		errs = append(errs, p.areaDeep(ctx, agent))
	}

	return errors.Join(append(errs, p.after(nil, ids...))...)
}

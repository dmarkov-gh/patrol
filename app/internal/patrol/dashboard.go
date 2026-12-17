package patrol

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"time"

	"golang.org/x/sync/errgroup"

	"patrol/internal/areachat"
	"patrol/internal/bus"
	"patrol/internal/dashboard"
	"patrol/internal/jobrun"
	"patrol/internal/journal"
	"patrol/internal/leader"
	"patrol/internal/security"
	"patrol/internal/session"
	"patrol/internal/store"
	"patrol/internal/tasks"
	"patrol/internal/tasktracker"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

// Tones the page colours a row by.
const (
	toneDone   = web.ToneDone
	toneIdle   = web.ToneIdle
	toneClaude = web.ToneClaude
	toneAccent = web.ToneAccent
)

// Review statuses the page and the alerts name.
const (
	reviewAuthorReplied   = "author replied"
	reviewCommented       = "commented"
	reviewApproved        = "approved"
	badgeReview           = "review"
	kindAutopilot         = "autopilot"
	sevBlocker            = "blocker"
	reviewNewPush         = "new push"
	toneTeam              = web.ToneTeam
	toneYou               = web.ToneYou
	reviewNew             = "new"
	toneWork              = web.ToneWork
	toneFail              = web.ToneFail
	reviewWaitingForFixes = "waiting for fixes"
	feedRollout           = "rollout"
	sevShould             = "should"
	sevNit                = "nit"
	issueDone             = "done"
	feedPurge             = "purge"
	feedDeploy            = "deploy"
	feedReview            = "review"
	feedMR                = "mr"
	stopEnding            = "ending"
	reviewFixesPushed     = "fixes pushed"
	reviewReviewing       = "reviewing"
	reviewToSubmit        = "to submit"
)

// wantAny says the build makes at least one of the keys.
func wantAny(want web.Want, keys ...string) bool { return slices.ContainsFunc(keys, want.Has) }

// labeled is err with its read's name before it; nil stays nil.
func labeled(label string, err error) error {
	if err == nil {
		return nil
	}

	return fmt.Errorf("%s: %w", label, err)
}

// sectionErr keeps a read's error (nil: it passed) for the alerts and pushes the page when it changed.
func (p *Patrol) sectionErr(key string, err error) {
	p.readMu.Lock()
	old := p.readErrs[key]

	if err == nil {
		delete(p.readErrs, key)
	} else {
		if p.readErrs == nil {
			p.readErrs = map[string]error{}
		}

		p.readErrs[key] = err
	}

	p.readMu.Unlock()

	if p.web != nil && errText(old) != errText(err) {
		p.web.Push()
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}

	return err.Error()
}

// readAlerts are the alerts of the reads that failed, by read.
func (p *Patrol) readAlerts() []web.Alert {
	p.readMu.Lock()
	defer p.readMu.Unlock()

	out := make([]web.Alert, 0, len(p.readErrs))

	for _, k := range slices.Sorted(maps.Keys(p.readErrs)) {
		out = append(out, web.Alert{Text: p.readErrs[k].Error()})
	}

	return out
}

// developers are the team's usernames; empty without a forge.
func (p *Patrol) developers() []string {
	if p.gitlab == nil {
		return []string{}
	}

	return p.gitlab.Developers()
}

// movesFor are the user's moves when a wanted section reads them; the time it took goes to secs.
func (p *Patrol) movesFor(ctx context.Context, want web.Want, secs *[]web.Section) []web.Move {
	if !wantAny(want, "tasks", "groups", "leaders", "rules", "moves", "areas", "mechanic_run", "causes", "errors") {
		return nil
	}

	lap := time.Now()

	moves, err := p.userMoves(ctx)
	p.sectionErr("moves", labeled("moves", err))
	web.Lap(secs, "userMoves", lap)

	return moves
}

func (p *Patrol) dashboard(ctx context.Context, want web.Want) (d web.Dashboard) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cmp.Or(p.boardLimit, p.cfg.NotifyTimeout))
	defer cancel()

	var secs []web.Section

	waited, readWaited := markOf(p.db), markOf(p.readDB())
	now := time.Now()

	moves := p.movesFor(ctx, want, &secs)

	var ahead []web.AheadCommit

	lap := time.Now()

	p.board.View(func(b *dashboard.Board) {
		ahead = b.Ahead
		d = dashboard.Build(b, p.cfg.Release.Rollout.Checks, p.cards.BrowseURL(), &p.cfg.Release.Tagging)
	})

	d.Moves = moves
	d.Sections = secs
	web.Lap(&d.Sections, "dashboard.Build", lap)

	if want.Has("mrs") {
		p.markMRParts(ctx, &d)
	}

	if want.Has("developers") {
		d.Developers = p.developers()
	}

	d.ContextSave = p.cfg.Sessions.ContextSave
	d.Shell = p.text.UserShell()
	d.Chatter = journal.Chatter()
	lap = time.Now()
	d.Focus, d.FocusSeq, d.FocusExact = p.focused()
	web.Lap(&d.Sections, "focused", lap)

	// The hooks record a turn's start and end at once; the board's sessions catch up only on the next tasks pass.
	if wantAny(want, "sessions", "features") {
		lap = time.Now()

		if live, lerr := p.sessions.List(ctx, "state = ?", session.StateRunning); lerr == nil {
			p.liveSessions(&d, live)
		}

		web.Lap(&d.Sections, "liveSessions", lap)
	}

	p.buildParallel(ctx, &d, now, want, ahead)

	if want.Has("leaders") && p.tracker != nil && p.db != nil {
		var side []dashboard.SideLeader

		p.board.View(func(n *dashboard.Board) { side = n.Leaders })

		lap = time.Now()
		runs := p.leaderRuns(ctx, &d, want)

		web.Lap(&d.Sections, "leaderRuns", lap)

		lap = time.Now()

		dashboard.FillLeaders(side, &d, runs, func(role string) bool { return p.readIntake().On(ctx, role) })
		web.Lap(&d.Sections, "FillLeaders", lap)

		p.leaderNext(ctx, &d)
	}

	lap = time.Now()

	p.fillFeatureWork(&d)
	web.Lap(&d.Sections, "fillFeatureWork", lap)

	lap = time.Now()

	d.Alerts = append(d.Alerts, p.readAlerts()...)
	web.Lap(&d.Sections, "readAlerts", lap)

	d.Sections = append(d.Sections, p.dbWait(waited), p.readWait(readWaited))

	if held, ok := p.writerHeld(); ok {
		d.Sections = append(d.Sections, held)
	}

	return d
}

// markMRParts sets each MR row's part from the tracker, when there is one.
func (p *Patrol) markMRParts(ctx context.Context, d *web.Dashboard) {
	if p.tracker == nil {
		return
	}

	lap := time.Now()

	parts, err := p.boardStore().MRParts(ctx)
	p.sectionErr("mr_parts", labeled("MR parts", err))
	dashboard.MarkParts(d.MRs, parts)
	web.Lap(&d.Sections, "MRParts", lap)
}

// writerHeld names the longest writer hold since the last call; false when the writer was not held.
func (p *Patrol) writerHeld() (web.Section, bool) {
	label, took := store.WriterHeld(p.db)
	if took == 0 {
		return web.Section{}, false
	}

	return web.Section{Name: "writer held by " + label, Took: took}, true
}

// leaderRuns are each leader's runs and messages: from d.Areas when the build wanted `areas`, else read here.
func (p *Patrol) leaderRuns(ctx context.Context, d *web.Dashboard, want web.Want) map[string]dashboard.LeaderRuns {
	out := map[string]dashboard.LeaderRuns{}

	if want.Has("areas") {
		for k := range d.Areas {
			a := &d.Areas[k]
			out[a.Area.Agent] = dashboard.LeaderRuns{Runs: a.Runs, Messages: a.Messages}
		}

		return out
	}

	runs := p.areaRunsOn(p.readDB())

	var errs []error

	for _, role := range leader.Leaders() {
		list, msgs, err := p.areaBoard().AgentBoardRuns(ctx, runs, role)
		if err != nil {
			errs = append(errs, err)

			continue
		}

		out[role] = dashboard.LeaderRuns{Runs: list, Messages: msgs}
	}

	p.sectionErr("leader_runs", labeled("leader runs", errors.Join(errs...)))

	return out
}

// buildParallel runs the three groups at once, each on its own fields of d and its own laps, which it adds in order.
func (p *Patrol) buildParallel(ctx context.Context, d *web.Dashboard, now time.Time, want web.Want, ahead []web.AheadCommit) {
	var (
		g                   errgroup.Group
		secsA, secsB, secsC []web.Section
	)

	g.Go(func() error {
		var issues []tracker.ItemView

		if wantAny(want, "leaders", "ahead", "changes") {
			lap := time.Now()

			var err error

			issues, err = p.boardStore().Board(ctx, now.Add(-p.cfg.IssueKeep).Unix())
			p.sectionErr("issues", labeled("steward issues", err))
			web.Lap(&secsA, "tracker.Board", lap)
		}

		if wantAny(want, "leaders", "ahead") {
			lap := time.Now()

			p.stewardCard(ctx, d, issues, ahead)
			web.Lap(&secsA, "stewardCard", lap)
		}

		if want.Has("changes") {
			p.changesBoard(ctx, d, issues, &secsA)
		}

		if want.Has(keyPatrolRelease) {
			lap := time.Now()

			p.releaseBoard(ctx, d)
			web.Lap(&secsA, "releaseBoard", lap)
		}

		if want.Has(keyPatrolPulls) {
			p.pullsBoard(ctx, d)
		}

		return nil
	})

	g.Go(func() error {
		p.boardTail(ctx, d, want, &secsB)

		return nil
	})

	g.Go(func() error {
		if wantAny(want, "tasks", "designs", "leaders", "rules") {
			lap := time.Now()

			p.leaderBoard(ctx, d, now, want)
			web.Lap(&secsC, "leaderBoard", lap)
		}

		return nil
	})

	_ = g.Wait()

	d.Sections = slices.Concat(d.Sections, secsA, secsB, secsC)
}

// changesBoard fills the changes feed from the journal and the issues.
func (p *Patrol) changesBoard(ctx context.Context, d *web.Dashboard, issues []tracker.ItemView, secs *[]web.Section) {
	lap := time.Now()
	feed, err := p.tasks.Feed(ctx, dashboard.FeedKinds(p.manifest), feedScan)

	web.Lap(secs, "tasks.Feed", lap)
	p.sectionErr("changes", labeled("changes", err))

	dashboard.SplitChanges(d, dashboard.Changes(feed, issues, len(feed)+len(issues)))
}

// readDB is the read pool, or the writer where none is set.
func (p *Patrol) readDB() *sql.DB {
	if p.ro == nil {
		return p.db
	}

	return p.ro
}

// boardStore is the tracker the board build reads, or the writer's where none is set.
func (p *Patrol) boardStore() *tracker.Store {
	if p.boardTracker == nil {
		return p.tracker
	}

	return p.boardTracker
}

// poolMark is a pool's wait total and wait count at one reading.
type poolMark struct {
	wait  time.Duration
	count int64
}

func markOf(db *sql.DB) poolMark {
	s := db.Stats()

	return poolMark{wait: s.WaitDuration, count: s.WaitCount}
}

// readWait is dbWait for the read pool.
func (p *Patrol) readWait(since poolMark) web.Section {
	now := markOf(p.readDB())

	return web.Section{Name: fmt.Sprintf("db read wait (%d waits)", now.count-since.count), Took: now.wait - since.wait}
}

// dbWait is the section of the time goroutines waited for a database connection since the reading; it sums every
// goroutine, not only the build, so it can exceed the build's time.
func (p *Patrol) dbWait(since poolMark) web.Section {
	now := markOf(p.db)

	return web.Section{Name: fmt.Sprintf("db wait (%d waits, all goroutines)", now.count-since.count), Took: now.wait - since.wait}
}

// unbuilt is the done items whose landed commit patrol does not yet run.
func (p *Patrol) unbuilt(ctx context.Context) []int64 {
	items, err := p.boardStore().AwaitingBuild(ctx)
	p.sectionErr("unbuilt", labeled("issues awaiting a reload", err))

	var ids []int64

	for k := range items {
		if items[k].State == tracker.StateDone {
			ids = append(ids, items[k].ID)
		}
	}

	return ids
}

// stewardCard fills the steward's card with the issues and their run state, and marks the ahead commits no issue names.
func (p *Patrol) stewardCard(ctx context.Context, d *web.Dashboard, issues []tracker.ItemView, ahead []web.AheadCommit) {
	sc := d.Leader(leader.Steward)
	sc.Working, sc.Asking = 0, 0

	if p.runner != nil {
		held := p.runner.Held()
		limit, busy, waiting := p.runner.Slots(tracker.KindIssue)
		next, frozen, askWait := p.runner.NextSteps(), p.runner.Frozen(), p.runner.AskWaits()
		sketches, designerBusy := p.areaChats().SketchRuns(ctx)
		_, limitWaiting := p.runner.LimitHolds()
		breakage := p.runner.Breakage()
		preparing := p.runner.PreviewBuilds()

		items := make([]tracker.Item, len(issues))
		for k := range issues {
			items[k] = issues[k].Item
		}

		heldFor := p.runner.HeldFor(items)

		for k := range issues {
			issues[k].Breakage = slices.Contains(breakage, issues[k].ID)
			issues[k].HeldFor = heldFor[issues[k].ID]
			issues[k].LimitWait = slices.Contains(limitWaiting, issues[k].ID)
			issues[k].Held = held[issues[k].ID]
			issues[k].SlotWait = slices.Contains(waiting, issues[k].ID)
			issues[k].NextStep = next[issues[k].ID]
			issues[k].Frozen = frozen[issues[k].ID]
			issues[k].AskWait = askWait[issues[k].ID]
			issues[k].Preparing = preparing[issues[k].ID]
			issues[k].Sketch = areachat.SketchView(&issues[k], sketches, designerBusy)
		}

		paused := p.runner.Paused(ctx, tracker.KindIssue)
		sc.Slots, sc.Busy = limit, busy
		p.annotateIssues(ctx, issues, &issueSlots{limit: limit, busy: busy, paused: paused,
			leaderHold: p.runner.LeaderHold(), mainRed: p.runner.MainRed(), unbuilt: p.unbuilt(ctx)})
	}

	sc.Cards = tracker.Summaries(issues)
	sc.InWork = p.inWork(ctx, issues)

	for idx := range issues {
		if issues[idx].State == tracker.StateWorking {
			sc.Working++
		}

		if issues[idx].State == tracker.StateAsking {
			sc.Asking++
		}
	}

	sc.Pending, d.Ahead = dashboard.MarkPending(issues, ahead)
}

// finished says an issue in state is no longer in work.
func finished(state tracker.State) bool {
	return state == tracker.StateLanded || state == tracker.StateDone || state == tracker.StateWontfix ||
		state == tracker.StateMerged
}

// inWork counts the issues taken and not yet landed or closed, with or without a slot.
func (p *Patrol) inWork(ctx context.Context, issues []tracker.ItemView) int {
	var ids []int64

	for k := range issues {
		if !finished(issues[k].State) {
			ids = append(ids, issues[k].ID)
		}
	}

	taken, err := p.boardStore().FirstTakes(ctx, ids)
	p.sectionErr("in_work", labeled("issues in work", err))

	return len(taken)
}

// userMoves reads the deliveries waiting for the user and sets each board task's Asks from its open planner question; `task
// ask` writes the question between tasks passes.
func (p *Patrol) userMoves(ctx context.Context) ([]web.Move, error) {
	moves, err := moveRows(ctx, p.readDB())
	if err != nil {
		return nil, err
	}

	asking := map[string]bool{}

	for i := range moves {
		if m := &moves[i]; m.Kind == bus.KindQuestion && m.Item == 0 && m.Task != "" {
			asking[m.Task] = true
		}
	}

	p.board.View(func(b *dashboard.Board) {
		for i := range b.Tasks {
			b.Tasks[i].Asks = asking[b.Tasks[i].Key]
		}
	})

	return moves, nil
}

// moveRows are the deliveries waiting for the user as the page's moves, oldest first.
func moveRows(ctx context.Context, db *sql.DB) ([]web.Move, error) {
	open, err := bus.ToUser(ctx, db)
	if err != nil {
		return nil, err
	}

	out := make([]web.Move, 0, len(open))

	for i := range open {
		o := &open[i]
		m := web.Move{ID: o.ID, At: o.At, Kind: o.Kind, Sender: o.Sender, Text: o.Body, Item: o.Item, ItemKind: o.ItemKind,
			ItemState: o.ItemState, Task: o.Task, Ref: o.Ref, Run: o.AboutRun,
			Blocks: o.Blocks, Expects: o.Expects}

		if err = json.Unmarshal([]byte(o.Options), &m.Options); err != nil {
			return nil, fmt.Errorf("options of delivery %d: %w", o.ID, err)
		}

		var carried struct {
			Step    int64  `json:"step"`
			Bind    string `json:"bind"`
			Command string `json:"command"`
			Dir     string `json:"dir"`
			Tried   string `json:"tried"`
		}

		if err = json.Unmarshal([]byte(o.Payload), &carried); err != nil {
			return nil, fmt.Errorf("payload of delivery %d: %w", o.ID, err)
		}

		m.Step, m.Bind, m.Command, m.Dir, m.Tried = carried.Step, carried.Bind, carried.Command, carried.Dir, carried.Tried
		out = append(out, m)
	}

	return out, nil
}

// areaSections builds the agent cards, the job rows and the mechanic's takes, each only for the keys that want it.
func (p *Patrol) areaSections(ctx context.Context, d *web.Dashboard, want web.Want, secs *[]web.Section) {
	ro := p.readDB()
	runs, scripts := p.areaRunsOn(ro), p.scriptsOn(ro)

	var jobs map[string][]jobrun.Run

	if want.Has("areas") {
		lap := time.Now()

		var err error

		jobs, err = p.areaBoard().Cards(ctx, d, runs, scripts, ro)

		web.Lap(secs, "areas", lap)
		p.sectionErr("areas", labeled("areas", err))
	}

	if wantAny(want, "areas", "other_jobs", "causes", "errors") {
		lap := time.Now()
		err := p.areaBoard().OtherJobRows(ctx, d, scripts, jobs, secs)
		ticks := time.Now()
		err = errors.Join(err, p.areaBoard().JobTicks(ctx, d, scripts))

		web.Lap(secs, "other_jobs ticks", ticks)
		web.Lap(secs, "other_jobs", lap)
		p.sectionErr("other_jobs", labeled("other jobs", err))
	}

	if wantAny(want, "mechanic_run", "causes", "errors") {
		lap := time.Now()
		err := p.areaBoard().MechanicBoard(ctx, d, runs, ro)

		web.Lap(secs, "mechanic", lap)
		p.sectionErr("mechanic", labeled("mechanic", err))
	}
}

// boardTail fills the areas and their notes, checked issues and security results, and the instructions.
func (p *Patrol) boardTail(ctx context.Context, d *web.Dashboard, want web.Want, secs *[]web.Section) {
	now := time.Now()

	p.areaSections(ctx, d, want, secs)

	if wantAny(want, keyInstructions, keyInstructionUse, keyInstructionTargets) {
		lap := time.Now()
		err := p.instructionBoard(ctx, d)

		web.Lap(secs, "instructions", lap)
		p.sectionErr("instructions", labeled("instructions", err))
	}

	if want.Has("proposals") {
		lap := time.Now()
		err := p.proposalBoard(ctx, d)

		web.Lap(secs, "proposals", lap)
		p.sectionErr("proposals", labeled("proposals", err))
	}

	if want.Has("security") {
		lap := time.Now()
		sec, err := p.securityCard(ctx)
		d.Security = sec

		web.Lap(secs, "security", lap)
		p.sectionErr("security", labeled("security results", err))
	}

	db := p.readDB()
	if db == nil {
		return
	}

	if want.Has("talk") {
		lap := time.Now()

		var err error

		d.Talk, err = dashboard.SessionTalk(ctx, db, p.paths.Root, now, p.boardLimits().TalkSpan)

		web.Lap(secs, "SessionTalk", lap)
		p.sectionErr("talk", err)
	}

	if want.Has("decks") {
		lap := time.Now()

		var err error

		d.Decks, err = p.decks.Get(ctx, db, now, p.tips)

		web.Lap(secs, "decks", lap)
		p.sectionErr("decks", err)
	}

	if want.Has("mail") {
		lap := time.Now()

		var err error

		d.Mail, err = dashboard.PatrolMail(ctx, db, now, p.boardLimits().TalkSpan)

		web.Lap(secs, "PatrolMail", lap)
		p.sectionErr("mail", err)
	}

	if wantAny(want, "ended", "features") {
		lap := time.Now()

		var err error

		d.Ended, err = dashboard.EndedSessions(ctx, db, now, p.boardLimits().TalkSpan)

		web.Lap(secs, "EndedSessions", lap)
		p.sectionErr("ended", err)
	}

	p.liveBoard(ctx, d, db, want, secs)
}

// liveBoard fills the open deliveries not for the user and patrol's latest MR events.
func (p *Patrol) liveBoard(ctx context.Context, d *web.Dashboard, db *sql.DB, want web.Want, secs *[]web.Section) {
	if want.Has("deliveries") {
		lap := time.Now()

		var err error

		d.Deliveries, err = dashboard.DeliveryLog{DB: db, Limit: p.cfg.DeliveryAttempts, Live: p.cfg.LiveResult}.LiveDeliveries(ctx)

		web.Lap(secs, "LiveDeliveries", lap)
		p.sectionErr("deliveries", err)
	}

	if want.Has("mrevents") {
		lap := time.Now()
		feed, err := p.tasks.Feed(ctx, dashboard.MREventKinds(), mrEventsScan)
		d.MREvents = dashboard.MREvents(feed)

		web.Lap(secs, "tasks.Feed mrevents", lap)
		p.sectionErr("mrevents", labeled("MR events", err))
	}
}

// liveSessions brings the board's sessions up to every running one with their agents.
func (p *Patrol) liveSessions(d *web.Dashboard, live []session.Session) {
	byName := map[string]session.Session{}

	listed := map[string]bool{}
	for i := range d.Sessions {
		listed[d.Sessions[i].Name] = true
	}

	for i := range live {
		s := &live[i]

		byName[s.Name] = *s

		if !listed[s.Name] {
			d.Sessions = append(d.Sessions, web.SessionRow{Name: s.Name, Kind: s.Kind, Task: s.Task, Repo: s.Repo, State: s.State,
				Epoch: s.StartedAt})
		}
	}

	for i := range d.Sessions {
		s, ok := byName[d.Sessions[i].Name]
		if !ok {
			continue
		}

		d.Sessions[i].Busy = s.Busy()
		d.Sessions[i].Call = s.Workspace == ""
		d.Sessions[i].Item = s.Item
		d.Sessions[i].Caller = s.Caller

		mdl := p.sessions.Models().AgentProfileOf(s.Name).Model
		d.Sessions[i].Model, d.Sessions[i].Effort = mdl.Model, mdl.Effort

		p.fillCrew(&d.Sessions[i], &s)
	}
}

func (p *Patrol) fillCrew(row *web.SessionRow, s *session.Session) {
	shells := p.sessions.Shells(s)
	agents := p.sessions.Agents(s, shells)

	for _, a := range agents {
		row.Agents = append(row.Agents,
			web.AgentRow{ID: a.ID, Desc: a.Desc, Model: a.Model, Type: a.Type, Parent: a.Parent,
				Epoch: a.Since.Unix(), Effort: p.sessions.Models().AgentProfile(a.Type).Model.Effort})
	}

	for _, sh := range session.LiveShells(shells, agents) {
		row.Shells = append(row.Shells,
			web.ShellRow{ID: sh.ID, Desc: sh.Desc, Cmd: sh.Cmd, Agent: sh.Agent, Epoch: sh.Since.Unix()})
	}
}

func (p *Patrol) instructionBoard(ctx context.Context, d *web.Dashboard) error {
	list, err := p.instructions.ListAll(ctx)
	if err != nil {
		return err
	}

	targets := p.modules().Targets()
	d.Instructions, d.InstructionUse = dashboard.InstructionRows(list, targets)
	d.InstructionTargets = dashboard.InstructionTargets(targets)

	return nil
}

func (p *Patrol) securityCard(ctx context.Context) (web.Security, error) {
	at, results, err := security.Load(ctx, p.readDB())
	if err != nil || len(results) == 0 {
		return web.Security{}, err
	}

	sec := web.Security{Ts: at.Unix()}

	for _, r := range results {
		sec.Results = append(sec.Results, web.SecurityRow{ID: r.ID, Area: r.Area, What: r.What, OK: r.OK, Detail: r.Detail, Global: r.Global})

		switch {
		case r.OK:
			sec.OK++
		case r.Global:
			sec.Global++
		default:
			sec.Failed++
		}
	}

	return sec, nil
}

const (
	feedScan     = 120
	feedShown    = 12
	mrEventsScan = 20
)

// markFrozen sets the step each item waits to start while its leader's intake is off.
func (p *Patrol) markFrozen(items []tracker.ItemView) {
	if p.runner == nil {
		return
	}

	frozen := p.runner.Frozen()

	for k := range items {
		items[k].Frozen = frozen[items[k].ID]
	}
}

// leaderBoard fills the foreman's task board, the waiting designs, the inspector's review board and the review rules.
func (p *Patrol) leaderBoard(ctx context.Context, d *web.Dashboard, now time.Time, want web.Want) {
	var (
		list []tasks.Task
		st   tasktracker.Statuses
	)

	p.board.View(func(n *dashboard.Board) {
		list, st = append([]tasks.Task{}, n.Tasks...), n.Statuses
	})

	d.Tasks = []web.TaskCard{}
	d.Rules = []web.RuleRow{}

	if p.tracker == nil || p.db == nil {
		return
	}

	var err error

	if wantAny(want, "tasks", "leaders") {
		err = p.taskCards(ctx, d, list, &st)
	}

	if want.Has("designs") {
		var derr error

		d.Designs, derr = p.designViews(ctx, list)
		p.sectionErr("designs", labeled("designs", derr))
	}

	if wantAny(want, "leaders", "rules") {
		err = errors.Join(err, p.reviewBoard(ctx, d, now, want))
	}

	p.sectionErr("leaders", labeled("leaders", err))
}

// taskCards fills the foreman's task board from the board's tasks and their part chips.
func (p *Patrol) taskCards(ctx context.Context, d *web.Dashboard, list []tasks.Task, st *tasktracker.Statuses) error {
	chips, err := p.boardStore().PartChipsOf(ctx, dashboard.BoardKeys(list, st))

	var holds map[string][]string

	p.board.View(func(n *dashboard.Board) { holds = n.Holds })

	cards, cerr := dashboard.TaskCards(list, st, holds, chips)
	if err == nil {
		err = cerr
	}

	d.Tasks = cards

	for k := range d.Tasks {
		t := &d.Tasks[k]
		p.markFrozen(t.Parts)

		if t.Stage == tasks.StageDesign {
			waits, derr := p.designWaits(ctx, t.Key)
			t.Design, err = waits, errors.Join(err, derr)
		}
	}

	return err
}

// reviewBoard is the inspector's board, the review items open or settled within issue_keep, and the rules with their matches.
func (p *Patrol) reviewBoard(ctx context.Context, d *web.Dashboard, now time.Time, want web.Want) error {
	cards, err := p.boardStore().Cards(ctx, tracker.KindReview, now.Add(-p.cfg.IssueKeep).Unix())
	if err != nil {
		return err
	}

	var reviews []dashboard.Review

	p.board.View(func(n *dashboard.Board) { reviews = n.Reviews })

	for k := range cards {
		for j := range reviews {
			if reviews[j].ID == strconv.FormatInt(cards[k].ID, 10) {
				cards[k].Findings = reviews[j].Findings
			}
		}
	}

	rules, err := (&leader.Rules{DB: p.readDB(), Repos: p.paths.Checkouts}).List(ctx)
	if err != nil {
		return err
	}

	dashboard.MarkRules(rules, cards)
	p.markFrozen(cards)
	d.Leader(leader.Inspector).Cards = tracker.Summaries(cards)

	if !want.Has("rules") {
		return nil
	}

	d.Rules = dashboard.RuleRows(rules, cards)

	return nil
}

// boardLimits are the windows the board is cut by: the page's keys and the tuning keys that bound its lists.
func (p *Patrol) boardLimits() dashboard.Limits {
	ui := p.cfg.UI.Limits

	return dashboard.Limits{ActionKept: ui.ActionKept, FailedKept: ui.FailedKept, ProblemKept: ui.ProblemKept,
		PublishThrottle: ui.PublishThrottle, Heartbeat: ui.Heartbeat, NowKept: ui.NowKept, TalkSpan: ui.TalkSpan,
		StallAfter: p.cfg.StallAfter, SeenFor: p.cfg.SeenFor,
		SettledWindow: p.cfg.SettledWindow, LiveResult: p.cfg.LiveResult, ClosedWindow: p.cfg.ClosedWindow}
}

// window is the newest rows one answer of a page list holds.
func (p *Patrol) window() int { return p.cfg.UI.Filled().Window }

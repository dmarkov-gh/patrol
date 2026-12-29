package dashboard

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/agents"
	"patrol/internal/area"
	"patrol/internal/bus"
	"patrol/internal/dispatch"
	"patrol/internal/features"
	"patrol/internal/forge"
	"patrol/internal/instruction"
	"patrol/internal/jobrun"
	"patrol/internal/leader"
	"patrol/internal/mrwatch"
	"patrol/internal/release"
	"patrol/internal/rollouts"
	"patrol/internal/session"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
	build "patrol/internal/version"
	"patrol/internal/web"
)

const minSha = 7

// ShortDuration prints d without a zero minute or second tail: 6h, not 6h0m0s.
func ShortDuration(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}

	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}

	return s
}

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
	sevQuestion           = "question"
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

const epicsGroup = "Epics"

// stageTone and the tone maps below follow the sidebar's colors.

// reviewTodo is the sidebar's order of the reviews that wait for the user, then the one at work.
func reviewTodo() []string {
	return []string{reviewFixesPushed, reviewAuthorReplied, reviewToSubmit, reviewNewPush, reviewNew, reviewReviewing}
}

func stopState() map[string]string {
	return map[string]string{session.WindHeld: "waiting", session.WindAsked: "saving",
		session.WindReady: "finishing its turn", session.WindDone: stopEnding,
		session.WindForce: stopEnding}
}

// checkTone colors a rollout check by its verdict.
func checkTone() map[string]web.Tone {
	return map[string]web.Tone{rollouts.OK: toneDone, rollouts.Off: toneFail, rollouts.Error: toneFail, rollouts.Skipped: toneIdle}
}

func checkMark() map[string]string {
	return map[string]string{rollouts.OK: "✓", rollouts.Off: "✗", rollouts.Error: "!", rollouts.Skipped: "–"}
}

func mrTone() map[string]web.Tone {
	return map[string]web.Tone{
		"CI failed": toneFail, "approved": toneDone, badgeReview: toneTeam, "CI running": toneWork, "draft": toneIdle,
	}
}

func stageTone() map[string]web.Tone {
	return map[string]web.Tone{tasks.StageResearch: toneWork, tasks.StageDesign: toneYou, tasks.StageParts: toneWork,
		tasks.StageRelease: toneDone, tasks.StageDone: toneDone}
}

// MarkPending is the landed issues whose commit is ahead of the running build, and the ahead commits no issue landed.
func MarkPending(issues []tracker.ItemView, ahead []web.AheadCommit) (pending []int64, rest []web.AheadCommit) {
	named := make([]bool, len(ahead))

	for k := range issues {
		sha := issues[k].SHA
		if len(sha) < minSha {
			continue
		}

		for j, c := range ahead {
			if strings.HasPrefix(c.SHA, sha) {
				pending, named[j] = append(pending, issues[k].ID), true
			}
		}
	}

	for j, c := range ahead {
		if !named[j] {
			rest = append(rest, c)
		}
	}

	return pending, rest
}

// InstructionTargets are the declared targets as the page picks them, each reader agent once.
func InstructionTargets(targets []features.Target) []web.InstructionTarget {
	out := make([]web.InstructionTarget, 0, len(targets))

	for i := range targets {
		t := &targets[i]
		row := web.InstructionTarget{ID: t.ID, Title: t.Title, Does: t.Does, Repos: string(t.Repos),
			Request: t.Lifecycle == features.LifecycleRequest, Reads: []web.InstructionReader{}}

		for _, r := range t.Readers {
			if !slices.Contains(row.Readers, r.Agent) {
				row.Readers = append(row.Readers, r.Agent)
			}

			row.Reads = append(row.Reads, web.InstructionReader{Agent: r.Agent, At: readerAt(&r)})
		}

		out = append(out, row)
	}

	return out
}

func readerAt(r *features.TargetReader) string {
	switch {
	case r.Step != "":
		return string(r.Kind) + " " + r.Step
	case r.Run != "":
		return r.Run + " run"
	case r.Agent == tracker.AuthorDeputy:
		return "each ask it has judged"
	}

	return "session"
}

func InstructionRows(list []instruction.Instruction, targets []features.Target) ([]web.InstructionRow, []web.InstructionUse) {
	use, over, agentsOver := instruction.Use(list, targets)

	rows := slices.Grow([]web.InstructionRow(nil), len(list))

	for i := range list {
		x := &list[i]

		row := web.InstructionRow{
			ID: x.ID, Text: x.Text, Detail: x.Detail, Target: x.Target, Source: x.Source, State: x.State, AskOff: x.AskOff,
			Asker: x.Asker, Reason: x.Reason, Repo: x.Repo, Rejected: x.Rejected, Over: x.Live() && over[x.ID],
			Created: x.CreatedAt, Start: instruction.Startable(targets, x),
			Guide: instruction.IsGuide(targets, x),
		}

		for _, m := range x.Marks {
			row.Marks = append(row.Marks, web.InstructionMark{Repo: m.Repo, Task: m.Task, MR: m.MR, Done: m.DoneAt != 0, Note: m.Note,
				Offer: m.Offer, Chat: m.Chat})
		}

		rows = append(rows, row)
	}

	readers := instruction.Readers()
	meters := make([]web.InstructionUse, 0, len(readers))

	for _, agent := range readers {
		a := agents.Of(agent)
		meters = append(meters, web.InstructionUse{Agent: agent, Nick: a.Nick, Kind: a.Kind, Roles: a.Roles,
			Used: use[agent], Limit: instruction.Limit, Over: agentsOver[agent]})
	}

	return rows, meters
}

const (
	feedScan  = 120
	feedShown = 12
	// headMax cuts a closed issue's first line in the feed.
	headMax = 100
)

func kindOrder() []session.Kind {
	return []session.Kind{
		session.KindPlanner, session.KindRollout, session.KindChat,
	}
}

var (
	mergedRe = regexp.MustCompile(`^(!\d+ \S+) merged`)
)

// FeedKinds are the journal kinds the Activity feed shows: the acts and each prune job's feature's pruned event.
func FeedKinds(man *features.Manifest) []string {
	acts := []string{feedMR, kindAutopilot, feedRollout, feedPurge, feedDeploy, feedReview}
	kinds := slices.Grow(acts, len(PruneJobs(man)))

	for _, id := range PruneJobs(man) {
		kinds = append(kinds, PrunedKind(man.OwnerOfJob(id)))
	}

	return kinds
}

// netHeld says some network job waits for its feature.
func netHeld(b *Board) bool {
	return slices.ContainsFunc(b.jobs, func(s JobSpec) bool { return s.Class == JobClassNetwork && pausedJob(b, &s) })
}

const pauseNet = "network checks wait · sessions run"

func Build(b *Board, checks map[string][]string, browse string, rc *release.Tagging) web.Dashboard {
	d := web.Dashboard{Version: b.Version, At: b.At, Next: b.Next, Last: lastLine(b.Last)}

	d.Jobs = jobRows(b)

	dashboardHead(b, &d)

	ctx := sessionCtx(b)

	d.Groups = taskGroups(b, ctx, browse)
	d.OpenEpics = openEpics(b, browse)
	d.TaskQueue = queueRows(b, browse)
	d.Chats = chatRows(b)
	d.Research = researchRows(b)
	d.AgentChats = slices.Clone(b.AgentChats)
	d.Devkubes = append([]web.DevkubeRow(nil), b.Devkubes...)
	d.Plugins = append([]web.PluginVersion(nil), b.Plugins...)
	d.Disk = append([]web.DiskClass(nil), b.Disk...)
	d.Cleanup = append([]web.CleanupClass(nil), b.Cleanup...)

	if b.Reset != nil {
		r := *b.Reset
		r.Classes = slices.Clone(r.Classes)
		r.Stays = slices.Clone(r.Stays)
		d.Reset = &r
	}

	d.RepoFacts, d.Repos = repoFacts(b.RepoFacts)

	if b.Awake != nil {
		a := *b.Awake
		a.Holders = slices.Clone(a.Holders)

		for i := range a.Holders {
			a.Holders[i].Kinds = slices.Clone(a.Holders[i].Kinds)
		}

		d.Awake = &a
	}

	if b.Mac != nil {
		m := *b.Mac
		m.Holders = slices.Clone(m.Holders)

		if m.Battery != nil {
			battery := *m.Battery
			m.Battery = &battery
		}

		d.Mac = &m
	}

	d.Sessions = append(d.Sessions, sessionRows(b, ctx)...)

	for i := range b.MRs {
		d.MRs = append(d.MRs, mrRow(b, &b.MRs[i]))
	}

	sortMRs(d.MRs)

	for i := range b.Releases {
		d.Releases = append(d.Releases, releaseRow(b, &b.Releases[i]))
	}

	for _, r := range b.Rollouts {
		d.Rollouts = append(d.Rollouts, rolloutRow(b, r, checks, rc))
	}

	d.Commands = commandRows(b)

	return d
}

// repoFacts copies the cached facts and names their repos; `patrol` alone while the repos job has not read any.
func repoFacts(facts []web.RepoFact) (rows []web.RepoFact, names []string) {
	rows = append([]web.RepoFact{}, facts...)
	for i := range rows {
		names = append(names, rows[i].Repo)
	}

	if len(names) == 0 {
		names = []string{patrolName}
	}

	return rows, names
}

// PluginLines is one line per behind plugin, marketplace and version pair, in first-seen order, naming the profiles it
// is behind in: `example-rules 1.5.0 -> 1.6.0 (acme-marketplace, patrol, work)`.
func PluginLines(list []web.PluginVersion) []string {
	var (
		keys     []web.PluginVersion
		profiles [][]string
	)

	for _, p := range list {
		if p.Version == "" || p.Latest == "" || p.Version == p.Latest {
			continue
		}

		key := web.PluginVersion{Marketplace: p.Marketplace, Plugin: p.Plugin, Version: p.Version, Latest: p.Latest}

		i := slices.Index(keys, key)
		if i < 0 {
			keys, profiles = append(keys, key), append(profiles, nil)
			i = len(keys) - 1
		}

		if !slices.Contains(profiles[i], p.Profile) {
			profiles[i] = append(profiles[i], p.Profile)
		}
	}

	lines := make([]string, len(keys))

	for i, k := range keys {
		where := strings.Join(append([]string{k.Marketplace}, profiles[i]...), ", ")
		lines[i] = k.Plugin + " " + k.Version + " -> " + k.Latest + " (" + where + ")"
	}

	return lines
}

// dashboardHead fills patrol's state, the leaders' cards with the steward's head, the alerts and the causes.
func dashboardHead(b *Board, d *web.Dashboard) {
	d.State, d.Tone = stateIdle, toneAccent

	switch {
	case b.Stop != nil:
		d.State, d.Tone = stateStopping, toneWork
	case heldText(b.Features) != "":
		d.State, d.Tone, d.Next = stateHeld+" · "+heldText(b.Features), toneIdle, ""

		if netHeld(b) {
			d.Pause = pauseNet
		}
	case b.State == stateChecking:
		d.State, d.Tone, d.Step = stateChecking, toneWork, b.Step
	}

	d.Stale, d.Reload, d.Checks = b.Stale, b.Reload, slices.Clone(b.Checks)
	d.Features, d.Accounts = slices.Clone(b.Features), slices.Clone(b.Accounts)
	d.BuiltAt = build.BuiltAt()

	for _, role := range leader.Leaders() {
		d.Leader(role).Name = RoleName(role)
	}

	stewardHead(b, d.Leader(leader.Steward))

	if b.PublishError != "" {
		d.Alerts = append(d.Alerts, web.Alert{Text: "publish: " + b.PublishError})
	}

	d.ConfigPending = slices.Clone(b.ConfigPending)
	if len(b.ConfigPending) > 0 {
		d.Alerts = append(d.Alerts, web.Alert{Notice: true,
			Text: "config.yml: " + strings.Join(b.ConfigPending, ", ") + " wait for the next reload"})
	}

	for _, k := range sortedKeys(b.Problems) {
		p := b.Problems[k]
		d.Alerts = append(d.Alerts, web.Alert{ID: k, Text: p.Text, Ts: p.At, Notice: p.Alert})
	}

	d.Alerts = append(d.Alerts, limitAlerts(b)...)
	d.Causes = causesOf(b, d.Jobs)
}

// limitAlerts are the rejected accounts that raised no alert of their own.
func limitAlerts(b *Board) []web.Alert {
	var out []web.Alert

	for i := range b.Accounts {
		if a := &b.Accounts[i]; a.RejectedUntil > 0 && b.Problems["usage:"+a.Profile] == nil {
			out = append(out, web.Alert{Text: fmt.Sprintf("%s account: usage limit rejected until %s, its steps and runs wait",
				a.Profile, time.Unix(a.RejectedUntil, 0).Format("15:04"))})
		}
	}

	return out
}

func stewardHead(b *Board, c *web.LeaderCard) {
	c.State, c.Tone = "idle", toneIdle

	s := b.Steward
	if s == nil {
		return
	}

	switch {
	case s.Running:
		c.State, c.Tone = "working", toneDone
	case s.Queued > 0:
		c.State = fmt.Sprintf("%d queued", s.Queued)
	}

	c.Debriefs, c.Last = s.Debriefs, s.Last
}

func jobRows(b *Board) []web.Job {
	var rows []web.Job

	for i := range b.jobs {
		spec := &b.jobs[i]

		s := b.Jobs[spec.ID]
		if s == nil {
			continue
		}

		row := web.Job{Name: spec.ID, Label: spec.Label, Owner: s.Owner, Feature: b.man.OwnerOfJob(spec.ID), Service: spec.Service,
			Does: spec.Does, State: "ok", Every: s.Every, Error: s.Error, Paused: pausedJob(b, spec),
			Net: spec.Class == JobClassNetwork, Probe: spec.Class == JobClassProbe}

		if !s.at.IsZero() {
			row.Ran = s.at.Unix()
		}

		if !s.next.IsZero() {
			row.Due = s.next.Unix()
		}

		switch {
		case s.Running:
			row.State = web.JobStateRunning
		case row.Paused:
			row.State = stateHeld
		case s.Error != "":
			row.State = "error"
		case s.Overdue:
			row.State = jobOverdue
		}

		rows = append(rows, row)
	}

	return rows
}

// LoopJobRows are the page rows of the loops among jobs, running since started[id] (epoch seconds, absent for never).
func LoopJobRows(man *features.Manifest, jobs []JobSpec, owners map[string]string, started map[string]int64) []web.Job {
	var rows []web.Job

	for i := range jobs {
		spec := &jobs[i]
		if spec.Scheduled() {
			continue
		}

		rows = append(rows, web.Job{Name: spec.ID, Label: spec.Label, Owner: owners[spec.ID], Feature: man.OwnerOfJob(spec.ID),
			Service: spec.Service, Does: spec.Does, State: web.JobStateRunning, Ran: started[spec.ID], NoRefresh: true})
	}

	return rows
}

// jobLabel is the name of a job `FEATURE/NAME`.
func jobLabel(id string) string {
	_, name, _ := strings.Cut(id, "/")

	return name
}

// AgentJobRow is the page row of an agent's script job; a nil run is a job that never ran.
func AgentJobRow(man *features.Manifest, owner, id string, every time.Duration, run *jobrun.Run) web.Job {
	row := web.Job{Name: id, Label: jobLabel(id), Owner: owner, Feature: man.OwnerOfScript(owner, id),
		Does: []string{"runs a script of " + owner, "reports a failure"}, State: web.JobStateOK, Every: Span(every)}
	if run == nil {
		return row
	}

	row.Ran, row.Error = run.Started, run.Error

	switch {
	case run.Faulty():
		row.State, row.Output = web.JobStateError, run.Output
	case run.Exit != 0:
		row.State, row.Output = web.JobStateFinding, run.Output
	}

	return row
}

// DeepJobRow is the page row of an agent's deep job: AgentJobRow with the area run its last run started, paused while
// held names why it waits; a waiting request of an agent names it and its reason.
func DeepJobRow(man *features.Manifest, owner, feature string, every time.Duration, run *jobrun.Run, held string,
	queued []bus.DeepRow) web.Job {
	row := AgentJobRow(man, owner, features.ScriptID(feature, area.DeepJob), every, run)
	row.Feature = feature
	row.Does = []string{"decides the deep pass is due", "collects the zone delta", "queues the deep pass"}

	if run != nil {
		row.AreaRun = run.AreaRun
	}

	if held != "" {
		row.Paused, row.Held = true, held
	}

	byAgent := func(r bus.DeepRow) bool { return r.Sender != bus.SubscriberUser && r.Sender != bus.SubscriberPatrol }
	if i := slices.IndexFunc(queued, byAgent); i >= 0 {
		row.QueuedBy, row.QueuedWhy = queued[i].Sender, queued[i].Reason
	}

	return row
}

// sessionCtx is the context percent of each running session that reported one.
func sessionCtx(b *Board) map[string]int {
	ctx := map[string]int{}

	for i := range b.Sessions {
		s := &b.Sessions[i]

		if n := b.Usage.Ctx[s.Name]; n > 0 && s.State == session.StateRunning {
			ctx[s.Name] = n
		}
	}

	return ctx
}

func chatRows(b *Board) []web.ChatRow {
	var rows []web.ChatRow

	for i := range b.Sessions {
		s := &b.Sessions[i]

		if s.Kind == session.KindChat && s.Task == "" {
			rows = append(rows, web.ChatRow{Name: s.Name, Title: cmp.Or(s.Title, "new chat"), Act: actOf(b.Actions, s.Name)})
		}
	}

	for i := range b.Parked {
		s := &b.Parked[i]

		rows = append(rows, web.ChatRow{Name: s.Name, Title: cmp.Or(s.Title, s.Name), Parked: true, Act: actOf(b.Actions, s.Name)})
	}

	return rows
}

func researchRows(b *Board) []web.ResearchRow {
	rows := make([]web.ResearchRow, 0, len(b.Research))

	for _, r := range b.Research {
		rows = append(rows, web.ResearchRow{Slug: r.Slug, Title: r.Title, At: r.At, Files: r.Files, Act: actOf(b.Actions, r.Slug),
			Can: map[web.Can]bool{web.CanContinue: r.Continue, web.CanFresh: true}})
	}

	return rows
}

func sessionRows(b *Board, ctx map[string]int) []web.SessionRow {
	sessions := slices.Clone(b.Sessions)
	slices.SortStableFunc(sessions, func(x, y session.Session) int {
		return cmp.Or(cmp.Compare(slices.Index(kindOrder(), x.Kind), slices.Index(kindOrder(), y.Kind)), strings.Compare(x.Name, y.Name))
	})

	rows := make([]web.SessionRow, 0, len(sessions))

	for i := range sessions {
		s := &sessions[i]

		rows = append(rows, web.SessionRow{Name: s.Name, Kind: s.Kind, Task: s.Task, Repo: s.Repo, State: s.State,
			Wind: s.Wind, Busy: s.State == session.StateRunning && s.Busy(),
			Epoch: s.StartedAt, Ctx: ctx[s.Name], Clear: s.Clear, Profile: s.Profile})
		rows[len(rows)-1].SetRemote(s)
	}

	return rows
}

func mrRow(b *Board, m *mrwatch.MROut) web.MRRow {
	badge, tone := m.Badge, cmp.Or(mrTone()[m.Badge], toneIdle)
	if strings.Contains(m.Badge, "thread") {
		tone = toneYou
	}

	if m.Ready {
		badge, tone = "ready to merge", toneDone
	}

	a, free := b.Actions[m.URL], !busy(b.Actions, m.URL)
	merge := m.Ready && !m.Rebase && free && !mrDid(&a, dispatch.CmdMerge, m.SHA)

	act := actOf(b.Actions, m.URL)
	// A push since a refused rebase makes its error stale.
	if a.Cmd == dispatch.CmdRebase && a.State == ActionFailed && a.SHA != "" && a.SHA != m.SHA {
		act = nil
	}

	team, _ := teamState(m)

	return web.MRRow{Name: m.Name, URL: m.URL, Title: mrTitle(m.Title), Key: m.Key, Repo: m.Repo, Badge: badge, Tone: tone,
		PipelineURL: m.PipelineURL, SHA: m.SHA, Approvals: m.Approvals, Threads: m.Threads, Behind: m.Behind, Draft: m.Draft,
		NextTag: m.NextTag, NextMinor: m.NextMinor, Reviewers: m.Reviewers, ReviewerPick: m.ReviewerPick,
		Act: act, Can: mrCan(m, &a, free, merge), StageWait: m.StageWait && !m.Rebase && free, CIRunning: m.CIRunning(),
		Blocked: mergeBlock(m), ApprovalReset: team == labelApprovalReset}
}

func sortMRs(rows []web.MRRow) {
	slices.SortStableFunc(rows, func(x, y web.MRRow) int { return cmp.Compare(toneRank(x.Tone), toneRank(y.Tone)) })
}

// MarkParts sets each MR row's part; threads or a rebase a part holds are not the user's move.
func MarkParts(rows []web.MRRow, parts map[string]tracker.MRPart) {
	for i := range rows {
		p, ok := parts[rows[i].URL]
		if !ok {
			continue
		}

		rows[i].Part = &p

		if strings.Contains(rows[i].Badge, "thread") {
			rows[i].Tone = toneWork
		}

		if p.Rebase {
			markRebasing(&rows[i], p.Asks)
		}
	}

	sortMRs(rows)
}

func markRebasing(row *web.MRRow, asks bool) {
	if row.Can != nil {
		row.Can[dispatch.CmdRebase] = false
	}

	if a := row.Act; a != nil && a.Cmd == dispatch.CmdRebase && a.State == web.ActState(ActionFailed) {
		row.Act = nil
	}

	if !asks {
		row.Tone = toneWork
	}
}

// mrDid tells that the MR's last command was cmd and finished on its head.
func mrDid(a *Action, cmd, sha string) bool {
	return a.Cmd == cmd && a.State == ActionDone && (a.SHA == "" || a.SHA == sha)
}

func mrCan(m *mrwatch.MROut, a *Action, free, merge bool) map[web.Can]bool {
	return map[web.Can]bool{
		dispatch.CmdStage:  m.Stage && !m.Rebase && free && !mrDid(a, dispatch.CmdStage, m.SHA) && !mrDid(a, dispatch.CmdRebase, m.SHA),
		dispatch.CmdRebase: m.Rebase && free && !mrDid(a, dispatch.CmdRebase, m.SHA),
		dispatch.CmdMerge:  merge && (!m.Tags || m.NextTag != ""), "tags": m.Tags,
		web.CanDraft: free, web.CanReviewers: free,
	}
}

func releaseRow(b *Board, r *release.Release) web.ReleaseRow {
	a, free := b.Actions[r.URL], !busy(b.Actions, r.URL)
	did := func(cmd string) bool { return a.Cmd == cmd && a.State == ActionDone }

	return web.ReleaseRow{Name: r.Name, URL: r.URL, Title: mrTitle(r.Title), Key: r.Key,
		Tag: cmp.Or(r.Tag, "not tagged"), Next: r.Next, Newer: r.Newer, Pipeline: dash(r.Pipeline), Stage: dash(r.Stage),
		Prod: dash(r.Prod), Tone: releaseTone(r), PipelineURL: r.PipelineURL, Act: actOf(b.Actions, r.URL), Can: map[web.Can]bool{
			dispatch.CmdTag:     r.Tag == "" && r.Next != "" && free && !did(dispatch.CmdTag),
			dispatch.CmdUntrack: free,
			dispatch.CmdProd:    r.Tag != "" && r.Prod == release.ProdManual && free && !did(dispatch.CmdProd),
		}}
}

func releaseTone(r *release.Release) web.Tone {
	if slices.Contains([]string{r.Pipeline, r.Stage, r.Prod}, forge.StatusFailed) {
		return toneFail
	}

	if r.Tag == "" || r.Prod == release.ProdManual {
		return toneYou
	}

	return toneWork
}

// rolloutRow shows r; checks are the configured check offsets: tag, branch and later as presets, choices on offer.
func rolloutRow(b *Board, r *rollouts.Rollout, checks map[string][]string, rc *release.Tagging) web.RolloutRow {
	later := checks["later"]
	row := web.RolloutRow{ID: r.ID, Service: r.Service, Env: r.Env, Ref: r.Ref, Status: r.Status, JobURL: r.JobURL,
		Ts: r.DeployAt, Tone: map[string]web.Tone{rollouts.Stopped: toneFail, rollouts.Done: toneIdle,
			rollouts.Choosing: toneYou}[r.Status],
		Act: actOf(b.Actions, strconv.FormatInt(r.ID, 10))}

	rolloutAsk(&row, r, checks, rc)

	checking, ran, passed := checkChips(&row, r)

	row.Tone = cmp.Or(row.Tone, toneWork)
	row.Can = map[web.Can]bool{"now": r.Status == rollouts.Stopped || r.Status == rollouts.Running && !checking, dispatch.CmdStop: checking,
		"cancel": r.Status != rollouts.Done, "delete": r.Status == rollouts.Done || r.Status == rollouts.Stopped, dispatch.CmdShell: ran,
		web.CanRun: r.Status == rollouts.Choosing, web.CanSkip: r.Status == rollouts.Choosing,
		web.CanContinue: (r.Status == rollouts.Done || r.Status == rollouts.Stopped) && b.RolloutChats[r.ID],
		web.CanFresh:    slices.ContainsFunc(r.Checks, func(c rollouts.Check) bool { return c.Verdict != "" })}

	if rc.For(r.Repo).IsTag(r.Ref) && len(later) > 0 && r.RunAt > 0 && passed && !hasCheck(r.Checks, later) && !replaced(b.Rollouts, r) {
		row.Can["extend"] = true
	}

	return row
}

// rolloutAsk sets the task and MRs of row, and for a waiting rollout the checks on offer and those preselected.
func rolloutAsk(row *web.RolloutRow, r *rollouts.Rollout, checks map[string][]string, rc *release.Tagging) {
	if len(r.MRs) > 0 {
		row.MRURL, row.Key = r.MRs[0].URL, r.MRs[0].Key
	}

	for _, m := range r.MRs {
		row.MRs = append(row.MRs, m.URL)
	}

	if r.Status != rollouts.Choosing {
		return
	}

	kind := "branch"
	if rc.For(r.Repo).IsTag(r.Ref) {
		kind = "tag"
	}

	row.Offer, row.Pick = checks["choices"], checks[kind]
}

// checkChips adds a chip per check of r to row and tells whether a check runs, one ran, and none failed.
func checkChips(row *web.RolloutRow, r *rollouts.Rollout) (checking, ran, passed bool) {
	passed = true

	for _, c := range r.Checks {
		chip, started := checkChip(&c)
		checking = checking || started

		if c.Verdict != "" {
			if chip.Tone == toneFail {
				row.Tone = toneFail
			}

			row.Verdict = c.Text
		}

		ran = ran || c.StartedAt > 0 || c.Verdict != ""
		passed = passed && (c.Verdict == rollouts.OK || c.Verdict == "")

		row.Checks = append(row.Checks, chip)
	}

	return checking, ran, passed
}

func checkChip(c *rollouts.Check) (chip web.CheckChip, started bool) {
	chip = web.CheckChip{Name: c.Name, Mark: checkMark()[c.Verdict], Text: c.Text, Report: c.Report,
		Tone: cmp.Or(checkTone()[c.Verdict], toneIdle)}

	switch {
	case c.Verdict != "":
	case c.StartedAt > 0:
		chip.Mark, chip.Tone, started = "…", toneWork, true
	case c.DueAt > 0:
		chip.Due = c.DueAt
	}

	return chip, started
}

func commandRows(b *Board) []web.CommandRow {
	var rows []web.CommandRow

	for _, k := range sortedKeys(b.Actions) {
		if a := b.Actions[k]; a.State != ActionDone {
			target := ShortTarget(k)
			if k == a.Cmd {
				target = ""
			}

			rows = append(rows, web.CommandRow{Target: target, Cmd: a.Cmd, State: web.ActState(a.State), Error: a.Error,
				Detail: a.Detail, Ts: a.At})
		}
	}

	return rows
}

// toneRank puts what needs the user first and what idles last.
func toneRank(tone web.Tone) int {
	return slices.Index([]web.Tone{toneFail, toneYou, toneDone, toneWork, toneClaude, toneTeam, toneAccent, toneIdle}, tone)
}

func boolInt(b bool) int {
	if b {
		return 1
	}

	return 0
}

var mrPrefix = regexp.MustCompile(`^(Draft:\s*)?(\[[^\]]+\]\s*)?`)

// mrTitle drops the draft mark and the branch tag, which the row shows apart.
func mrTitle(t string) string { return cmp.Or(mrPrefix.ReplaceAllString(t, ""), t) }

// lastLine drops the time stamp patrol prints in front of each line.
func lastLine(s string) string {
	if len(s) > 9 && s[2] == ':' && s[5] == ':' && s[8] == ' ' {
		return s[9:]
	}

	return s
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}

	slices.Sort(keys)

	return keys
}

const (
	minutesPerHour = 60
	minutesPerDay  = 24 * minutesPerHour
)

func Span(d time.Duration) string {
	switch m := int(d.Minutes()); {
	case m < minutesPerHour:
		return fmt.Sprintf("%dm", max(m, 0))
	case m < minutesPerDay:
		return fmt.Sprintf("%dh", m/minutesPerHour)
	default:
		return fmt.Sprintf("%dd", m/minutesPerDay)
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}

	return *s
}

func dash(s string) string { return cmp.Or(s, "—") }

func busy(actions map[string]Action, key string) bool {
	a, ok := actions[key]

	return ok && (a.State == ActionQueued || a.State == ActionRunning)
}

// actOf is the row's last command while patrol keeps it.
func actOf(actions map[string]Action, key string) *web.Act {
	a, ok := actions[key]
	if !ok {
		return nil
	}

	return &web.Act{Cmd: a.Cmd, State: web.ActState(a.State), Error: a.Error}
}

func hasCheck(checks []rollouts.Check, names []string) bool {
	return slices.ContainsFunc(checks, func(c rollouts.Check) bool { return slices.Contains(names, c.Name) })
}

func replaced(all []*rollouts.Rollout, r *rollouts.Rollout) bool {
	return slices.ContainsFunc(all, func(n *rollouts.Rollout) bool {
		return n.Env == r.Env && n.Service == r.Service && n.ID > r.ID && n.RunAt > 0
	})
}

func browseOf(browse, key string) string {
	if browse == "" {
		return ""
	}

	return browse + key
}

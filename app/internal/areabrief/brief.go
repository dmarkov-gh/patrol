package areabrief

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"patrol/internal/agents"
	"patrol/internal/area"
	"patrol/internal/bus"
	"patrol/internal/features"
	"patrol/internal/instruction"
	"patrol/internal/leader"
	"patrol/internal/sandboxset"
	"patrol/internal/tracker"
)

// Prompt is what a run of the area reads: the rules, its instructions, its open issues, and what this kind of run is for.
func (p *Brief) Prompt(ctx context.Context, a *area.Area, run *area.Run, msgs []area.Message) (string, error) {
	if s, ok, err := p.leaderPrompt(ctx, a, run, msgs); ok {
		return s, err
	}

	var b strings.Builder

	targets := p.Targets(a.Agent)
	rules, finding, message := RuleSet(a, targets)

	fmt.Fprintf(&b, "Run #%d of %s (%s), scope %s: a %s run.%s\n%s",
		run.ID, a.Title, a.Agent, a.Scope, run.Kind, ExpertClause(p.Manifest(), a.Agent), rules)
	b.WriteString(AreaGrants(p.Roles(), a, len(targets) > 0))
	b.WriteString(agents.DocsLine(p.Root(), a.Docs))
	b.WriteString(docWritesLine(p.Roles(), a.Agent))

	if err := p.briefSubscriptions(ctx, &b, a); err != nil {
		return "", err
	}

	if err := p.Instructions(ctx, &b, AreaReader(a, run.Kind), instruction.WayStep); err != nil {
		return "", err
	}

	p.Sends(&b, a, msgs)
	p.briefNotes(&b, a.Agent, run.Kind)

	if err := p.briefAsksAndReads(ctx, &b, a.Agent, run); err != nil {
		return "", err
	}

	if run.Kind == area.KindMessage {
		b.WriteString(message)
		err := p.briefMessages(ctx, &b, a, run, msgs)

		return b.String(), err
	}

	b.WriteString(finding)

	if run.Kind == area.KindDeep {
		fmt.Fprintf(&b, jobRules, cmp.Or(every(a.Every()), "day"), area.Dir(a.JobsFeature()))
	}

	if err := p.OpenIssues(ctx, &b, a); err != nil {
		return "", err
	}

	if run.Kind == area.KindCall {
		b.WriteString("\nFollow your On call section. " + ReplyFormat() +
			" These jobs of yours failed with output their last run did not print:\n")

		err := p.briefFailures(ctx, &b, msgs)

		return b.String(), err
	}

	b.WriteString("\nFollow your Deep pass section.\n")
	err := p.briefDeep(ctx, &b, a, run)

	return b.String(), err
}

// briefSubscriptions tells how to subscribe and lists the agent's open subscriptions with their ids; nothing when off.
func (p *Brief) briefSubscriptions(ctx context.Context, b *strings.Builder, a *area.Area) error {
	if a.NoSubscriptions {
		return nil
	}

	b.WriteString(subscribeRules)

	return p.SubscriptionList(ctx, b, a)
}

// SubscriptionList lists the agent's open subscriptions with their ids; nothing when off.
func (p *Brief) SubscriptionList(ctx context.Context, b *strings.Builder, a *area.Area) error {
	if a.NoSubscriptions {
		return nil
	}

	all, err := p.Runs().Bus().SubscriptionsOf(ctx, a.Agent)
	if err != nil {
		return err
	}

	list := slices.DeleteFunc(all, func(s bus.Subscription) bool { return s.Fixed })

	if len(list) == 0 {
		b.WriteString("Your open subscriptions: none\n")

		return nil
	}

	b.WriteString("Your open subscriptions:\n")

	for i := range list {
		fmt.Fprintf(b, "- %s\n", SubscriptionLine(&list[i]))
	}

	return nil
}

// Sends tells how to write to other agents; nothing on a run that took another agent's message, which may not.
func (p *Brief) Sends(b *strings.Builder, a *area.Area, msgs []area.Message) {
	for i := range msgs {
		if _, ok := p.Areas().Get(msgs[i].Author); ok {
			return
		}
	}

	names := slices.DeleteFunc(p.Areas().Agents(), func(n string) bool { return n == a.Agent })

	fmt.Fprintf(b, sendRules, strings.Join(names, ", "), area.MaxSends)
}

// SubscriptionLine is a subscription on one line: #id, its filter or time, delay, due time, mode and text.
func SubscriptionLine(s *bus.Subscription) string {
	parts := []string{fmt.Sprintf("#%d", s.ID)}

	if s.Kind != "" {
		parts = append(parts, "kind "+s.Kind)
	}

	if s.Item != 0 {
		parts = append(parts, fmt.Sprintf("item %d", s.Item))
	}

	if s.Task != "" {
		parts = append(parts, "task "+s.Task)
	}

	for _, k := range slices.Sorted(maps.Keys(s.Match)) {
		parts = append(parts, fmt.Sprintf("match %s=%s", k, strings.Join(s.Match[k], "|")))
	}

	if s.At != 0 {
		parts = append(parts, "at "+time.Unix(s.At, 0).Format(time.DateTime))
	}

	if s.Delay != 0 {
		parts = append(parts, "delay "+s.Delay.String())
	}

	if s.Due != 0 {
		parts = append(parts, "due "+time.Unix(s.Due, 0).Format(time.DateTime))
	}

	if s.Standing {
		parts = append(parts, "standing")
	}

	return strings.Join(parts, ", ") + ": " + s.Text
}

func every(d time.Duration) string {
	if d == 0 {
		return ""
	}

	return d.String()
}

func (p *Brief) OpenIssues(ctx context.Context, b *strings.Builder, a *area.Area) error {
	list, err := p.Tracker().List(ctx, tracker.Filter{Kinds: []tracker.Kind{tracker.KindIssue}, States: tracker.OpenStates()})
	if err != nil {
		return err
	}

	all := a.Agent == Designer

	var mine []string

	for i := range list {
		if all || list[i].Origin == tracker.OriginArea+a.Agent {
			mine = append(mine, fmt.Sprintf("#%d %s", list[i].ID, list[i].Title))
		}
	}

	switch {
	case len(mine) > 0 && all:
		fmt.Fprintf(b, "\nOpen issues, whoever filed them, not to file again:\n- %s\n", strings.Join(mine, "\n- "))
	case len(mine) > 0:
		fmt.Fprintf(b, "\nYour open issues, not to file again:\n- %s\n", strings.Join(mine, "\n- "))
	case all:
		b.WriteString("\nNo issue is open.\n")
	}

	return nil
}

// NoZoneDelta is a deep brief's line in place of the zone delta of a run that took no deep request.
const NoZoneDelta = "No zone delta reached this run."

// briefDeep writes the zone delta of the deep request the run took, the last report, the jobs and the brief's sections.
func (p *Brief) briefDeep(ctx context.Context, b *strings.Builder, a *area.Area, run *area.Run) error {
	delta, ok, err := p.Runs().DeepDelta(ctx, run.ID)
	if err != nil {
		return err
	}

	if ok {
		b.WriteString(strings.TrimRight(delta, "\n") + "\n")
	} else {
		b.WriteString(NoZoneDelta + "\n")
	}

	if rerr := p.briefLastReport(ctx, b, a.Agent); rerr != nil {
		return rerr
	}

	if rerr := p.briefJobs(ctx, b, a); rerr != nil {
		return rerr
	}

	for _, section := range a.BriefDeep {
		if serr := p.briefSection(ctx, b, section, run); serr != nil {
			return serr
		}
	}

	return nil
}

// briefNotes names the agent's own folder and adds its notes.md.
func (p *Brief) briefNotes(b *strings.Builder, agent, kind string) {
	fmt.Fprintf(b, "\nYour folder: %s. Only you write it and patrol commits it; keep in `notes.md` there what your next run "+
		"should know. First do each `Next run:` line of `notes.md`, then delete the lines you did.\n",
		filepath.Join(p.Root(), sandboxset.AgentDir(agent)))
	p.NotesText(b, agent, kind)
}

// NotesText adds the agent's notes.md, a long one by its start and end; a symlinked folder or file is not read.
func (p *Brief) NotesText(b *strings.Builder, agent, kind string) {
	advice := "A deep pass compacts it; this run need not.\n"
	if kind == area.KindDeep {
		advice = NotesCompact
	}

	b.WriteString(p.AgentNotes(agent, advice))
}

// AgentNotes is the notes.md block of agent, a long one by its start and end with advice; "" without notes, and a
// symlinked folder or file is not read.
func (p *Brief) AgentNotes(agent, advice string) string {
	dir := filepath.Join(p.Root(), sandboxset.AgentDir(agent))
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return ""
	}

	file := filepath.Join(dir, "notes.md")
	if info, err := os.Lstat(file); err != nil || !info.Mode().IsRegular() {
		return ""
	}

	data, err := os.ReadFile(file)
	if err != nil || len(bytes.TrimSpace(data)) == 0 {
		return ""
	}

	text := strings.TrimSpace(string(data))
	if len(text) <= NotesMax {
		return fmt.Sprintf("Your `notes.md`:\n%s\n", text)
	}

	head, tail := text[:runeCut(text, NotesSide)], len(text)-NotesSide
	for !utf8.RuneStart(text[tail]) {
		tail++
	}

	return fmt.Sprintf("Your `notes.md` is %d bytes, over the limit of %d: only its start and end are shown; the whole file is "+
		"%s.\n%sYour `notes.md`:\n%s\n… %d bytes left out …\n%s\n",
		len(text), NotesMax, file, advice, head, tail-len(head), text[tail:])
}

// Asks lists the agent's open asks, which a new ask of the same command or text repeats.
func (p *Brief) Asks(ctx context.Context, b *strings.Builder, agent string) error {
	list, err := p.Runs().OpenAsksOf(ctx, agent)
	if err != nil || len(list) == 0 {
		return err
	}

	b.WriteString("Your open asks, which the user has not answered:\n")

	for i := range list {
		a := &list[i]

		fmt.Fprintf(b, "- ask %d: %s", a.ID, a.Text)

		if a.Command != "" {
			fmt.Fprintf(b, " (`%s`", a.Command)

			if a.Dir != "" {
				fmt.Fprintf(b, " in %s", a.Dir)
			}

			b.WriteString(")")
		}

		b.WriteString("\n")
	}

	return nil
}

func (p *Brief) briefAsksAndReads(ctx context.Context, b *strings.Builder, agent string, run *area.Run) error {
	if err := p.Asks(ctx, b, agent); err != nil {
		return err
	}

	return p.briefReads(ctx, b, run)
}

// briefReads lists the rows the run took that need only a read; the run's end marks them read.
func (p *Brief) briefReads(ctx context.Context, b *strings.Builder, run *area.Run) error {
	taken, err := p.Runs().Taken(ctx, run.ID)
	if err != nil {
		return err
	}

	reads := slices.DeleteFunc(taken, func(m area.Message) bool { return !m.ReadsOnly() })
	if len(reads) == 0 {
		return nil
	}

	b.WriteString("\nReplies and notices for you to read; they need no reply and no entry in `replies`:\n")

	for i := range reads {
		fmt.Fprintln(b, p.MessageLine(&reads[i]))
	}

	return nil
}

// briefLastReport writes the report of the agent's last deep run; nothing on a first pass.
func (p *Brief) briefLastReport(ctx context.Context, b *strings.Builder, agent string) error {
	last, ok, err := p.Runs().LastDeep(ctx, agent)
	if err != nil || !ok || strings.TrimSpace(last.Output.Report) == "" {
		return err
	}

	fmt.Fprintf(b, "Your last deep pass, run #%d, reported:\n%s\n", last.ID, Clip(strings.TrimSpace(last.Output.Report), reportMax))

	return nil
}

// briefSection writes the deep-pass section the registry's brief names.
func (p *Brief) briefSection(ctx context.Context, b *strings.Builder, section string, run *area.Run) error {
	switch section {
	case agents.BriefPlans:
		return p.briefPlans(ctx, b)
	case agents.BriefDesign:
		return p.Design(ctx, b, run)
	}

	return nil
}

// ReaderOfAgent is AreaReader of an agent by its name.
func (p *Brief) ReaderOfAgent(agent, run string) *instruction.Reader {
	return AreaReader(&area.Area{Agent: agent}, run)
}

// Clip cuts s to at most n bytes on a rune start and marks the cut.
func Clip(s string, n int) string {
	if len(s) <= n {
		return s
	}

	return s[:runeCut(s, n)] + "\n…"
}

// runeCut is the last rune start of s at or before n, which is below len(s).
func runeCut(s string, n int) int {
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}

	return n
}

func (p *Brief) briefJobs(ctx context.Context, b *strings.Builder, a *area.Area) error {
	latest, err := p.Scripts().Latest(ctx, a.JobIDs())
	if err != nil {
		return err
	}

	for i := range latest {
		r := &latest[i]
		state := "ok"

		switch {
		case r.Faulty():
			state = fmt.Sprintf("failed (exit %d), `scripts/patrol job runs %s` shows it", r.Exit, a.Agent)
		case r.Exit != 0:
			state = fmt.Sprintf("findings (exit %d), `scripts/patrol job runs %s` shows them", r.Exit, a.Agent)
		}

		fmt.Fprintf(b, "Job %s, %s: %s\n", r.Job, time.Unix(r.Started, 0).Format(time.DateTime), state)
	}

	return nil
}

// briefFailures lists each message the call run took with its job run's output; a pruned run shows the message alone.
func (p *Brief) briefFailures(ctx context.Context, b *strings.Builder, msgs []area.Message) error {
	ids := make([]int64, 0, len(msgs))

	for i := range msgs {
		if id, ok := bus.JobRun(msgs[i].Author); ok {
			ids = append(ids, id)
		}
	}

	runs, err := p.Scripts().ByID(ctx, ids)
	if err != nil {
		return err
	}

	for i := range msgs {
		id, _ := bus.JobRun(msgs[i].Author)
		body := strings.TrimSpace(msgs[i].Body)

		r, ok := runs[id]
		if !ok {
			fmt.Fprintf(b, "\n## Q%d message%s\n%s\n", msgs[i].ID, expectsNote(&msgs[i]), body)

			continue
		}

		kind := "findings"
		if r.Faulty() {
			kind = "failed"
		}

		fmt.Fprintf(b, "\n## Q%d %s (%s, exit %d, %s)%s\n%s\n%s\n", msgs[i].ID, r.Job, kind, r.Exit,
			time.Unix(r.Started, 0).Format(time.DateTime), expectsNote(&msgs[i]), body,
			cmp.Or(strings.TrimSpace(r.Output), strings.TrimSpace(r.Error)))
	}

	return nil
}

// briefUnchecked writes the oldest landed issues the steward has not checked under head, and how many more wait.
func (p *Brief) briefUnchecked(ctx context.Context, b *strings.Builder, head string) error {
	list, total, err := p.Tracker().UncheckedLanded(ctx, LandedAtATime)
	if err != nil {
		return err
	}

	if len(list) == 0 {
		b.WriteString("No landed issue waits for a done-when check.\n")

		return nil
	}

	b.WriteString(head)

	for i := range list {
		x := &list[i]
		fmt.Fprintf(b, "- #%d %s, landed %s\n", x.ID, x.Title, x.SHA)

		if len(x.DoneWhen) == 0 {
			b.WriteString("  no done-when lines\n")
		}

		for _, line := range x.DoneWhen {
			fmt.Fprintf(b, "  - done when: %s\n", line)
		}
	}

	fmt.Fprintf(b, "%d more wait.\n", total-len(list))

	return nil
}

func (p *Brief) briefPlans(ctx context.Context, b *strings.Builder) error {
	list, _ := filepath.Glob(filepath.Join(p.Root(), sandboxset.PlansDir, "*.md"))
	if len(list) == 0 {
		b.WriteString("No plan yet.\n")
	} else {
		fmt.Fprintf(b, "Your plans:\n- %s\n", strings.Join(list, "\n- "))
	}

	items, err := p.Tracker().PlanItems(ctx, tracker.OriginRenovator)
	if err != nil || len(items) == 0 {
		return err
	}

	b.WriteString("Plan items filed as issues, their state from the database; a plan's `- State:` line does not replace it:\n")

	for i := range items {
		fmt.Fprintf(b, "- %s: #%d %s", items[i].Ref, items[i].ID, items[i].State)

		if items[i].SHA != "" {
			fmt.Fprintf(b, ", landed %s", items[i].SHA)
		}

		b.WriteString("\n")
	}

	return nil
}

func (p *Brief) Debriefs(ctx context.Context, b *strings.Builder) error {
	list, err := p.PurgedDebriefs(ctx)
	if err != nil {
		return err
	}

	if len(list) == 0 {
		b.WriteString("No purged task waits for a debrief.\n")

		return nil
	}

	b.WriteString("Purged tasks to read, each with `scripts/patrol steward debrief KEY`:\n")

	for i := range list[:min(len(list), DebriefsAtATime)] {
		fmt.Fprintf(b, "- %s, purged %s\n", list[i].Task, time.Unix(list[i].At, 0).Format(time.DateTime))
	}

	return nil
}

func DesignDir(root string, run *area.Run) string {
	return filepath.Join(root, sandboxset.RunDir(run.Area, "area-"+strconv.FormatInt(run.ID, 10)))
}

// Design serves main's page on fixtures and on a fresh dump of the live board, and names the dir the shots go to.
func (p *Brief) Design(ctx context.Context, b *strings.Builder, run *area.Run) error {
	dir := DesignDir(p.Root(), run)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("design shots: %w", err)
	}

	page, err := p.Preview(ctx)
	if err != nil {
		return err
	}

	var dump, dumpPage string

	if file, derr := p.TakeDump(ctx, dir); derr != nil {
		dump, dumpPage = "No dump: "+derr.Error()+"\n", p.NoDumpPage(derr)
	} else {
		dump = "Dump of the live board: " + file + "\n"

		if url, perr := p.StartDumpMain(ctx, file); perr != nil {
			dumpPage = p.NoDumpPage(perr)
		} else {
			dumpPage = dumpPageLine(url, file)
		}
	}

	fmt.Fprintf(b, "%s%s%sShots dir: %s\n", page, dumpPage, dump, dir)

	return nil
}

func dumpPageLine(url, file string) string {
	return fmt.Sprintf("The page on a fresh dump of the live board: %s (dump: %s); the fixture page above stays for armed, "+
		"empty groups, errors and `asks you`.\n", url, file)
}

func (p *Brief) briefMessages(ctx context.Context, b *strings.Builder, a *area.Area, run *area.Run, queued []area.Message) error {
	said, err := p.Conversation(ctx, a.Agent, run.ID, queued)
	if err != nil {
		return err
	}

	if len(said) > 0 {
		fmt.Fprintf(b, "\nThe conversation so far:\n%s\n", strings.Join(said, "\n"))
	}

	b.WriteString("\nMessages to answer:\n")

	for i := range queued {
		fmt.Fprintln(b, p.MessageLine(&queued[i]))
	}

	return nil
}

// expectsNote is ", expects answer|ack", empty for any other expectation.
func expectsNote(m *area.Message) string {
	if m.Expects == bus.ExpectsAnswer || m.Expects == bus.ExpectsAck {
		return ", expects " + string(m.Expects)
	}

	return ""
}

// MessageLine is "Q<id> author, expects answer|ack: body", then the options of its question and the paths of its files when it has any.
func (p *Brief) MessageLine(m *area.Message) string {
	line := fmt.Sprintf("Q%d %s%s: %s", m.ID, m.Author, expectsNote(m), m.Body)

	if q := m.Question; q != nil && len(q.Options) > 0 {
		opts := make([]string, len(q.Options))
		for i := range q.Options {
			opts[i] = q.Options[i].Key + " " + q.Options[i].Label
		}

		line += "\noptions: " + strings.Join(opts, ", ")
		if q.Free {
			line += "; free text allowed"
		}
	}

	if len(m.Files) == 0 {
		return line
	}

	paths := make([]string, len(m.Files))
	for i, f := range m.Files {
		paths[i] = filepath.Join(area.FilesDir(p.Work(), m.Area), filepath.Base(f.File))
	}

	return line + "\nFiles: " + strings.Join(paths, ", ")
}

// Conversation is the agent's last messages, each with the answer of the run that took it, the queued and run's own left out.
func (p *Brief) Conversation(ctx context.Context, agent string, run int64, queued []area.Message) ([]string, error) {
	all, err := p.Runs().Messages(ctx, agent, History, false)
	if err != nil {
		return nil, err
	}

	runs, err := p.Runs().Of(ctx, agent, History)
	if err != nil {
		return nil, err
	}

	cleared, err := p.Runs().ClearedOf(ctx, agent)
	if err != nil {
		return nil, err
	}

	answers := answersAfter(runs, cleared.Run)

	var said []string

	for i := range all {
		m := &all[i]

		if cleared.Hides(m) || m.Run != 0 && m.Run == run || slices.ContainsFunc(queued, func(q area.Message) bool { return q.ID == m.ID }) {
			continue
		}

		past := *m
		past.Expects, past.Question = "", nil
		said = append(said, p.MessageLine(&past))

		if ans, ok := answers[m.Run]; ok {
			said = append(said, "you: "+ans)

			delete(answers, m.Run)
		}
	}

	return said, nil
}

// answersAfter are the answers of the message runs with an id above cutoff, by run.
func answersAfter(runs []area.Run, cutoff int64) map[int64]string {
	answers := map[int64]string{}

	for i := range runs {
		if text := answerText(&runs[i].Output); runs[i].ID > cutoff && runs[i].Kind == area.KindMessage && text != "" {
			answers[runs[i].ID] = text
		}
	}

	return answers
}

// answerText is what a run said to its messages: its answer, else the texts of its answered and refused replies in id order.
func answerText(o *area.Output) string {
	if o.Answer != "" {
		return o.Answer
	}

	ids := slices.Sorted(maps.Keys(o.Replies))

	var texts []string

	for _, id := range ids {
		if n, err := strconv.ParseInt(id, 10, 64); err == nil && o.ReplyText(n) != "" {
			texts = append(texts, o.ReplyText(n))
		}
	}

	return strings.Join(texts, "\n")
}

// LeaderBrief is a leader's share of its run's brief: own after the open issues, deep on a deep pass, daily after deep
// when the once-a-day lists are due; sections are the run's sections its agent file leaves out.
type LeaderBrief struct {
	Name, Rules, Sections string
	Own, Deep, Daily      func(*strings.Builder) error
	// Handed adds what the messages a message run takes hand over.
	Handed func(*strings.Builder, []area.Message) error
}

// leaderRun is what a leader's run reads: the rules, its instructions, the open issues it filed, the leader's own state
// and then the messages it takes, a call run's job failures or its deep pass.
func (p *Brief) leaderRun(ctx context.Context, a *area.Area, run *area.Run, msgs []area.Message, lb *LeaderBrief) (
	string, error,
) {
	var b strings.Builder

	targets := p.Targets(a.Agent)

	fmt.Fprintf(&b, "%s run #%d: a %s run.%s\n%s%s%s%s", lb.Name, run.ID, run.Kind, ExpertClause(p.Manifest(), a.Agent), LeaderRules,
		lb.Rules, Findings(FindingHead+FindingFind, a, targets), AnswerRules())
	b.WriteString(AreaGrants(p.Roles(), a, len(targets) > 0))

	if lb.Sections != "" {
		b.WriteString("\n" + lb.Sections)
	}

	steps := []func(*strings.Builder) error{
		func(b *strings.Builder) error {
			return p.Instructions(ctx, b, AreaReader(a, run.Kind), instruction.WayRules)
		},
		func(b *strings.Builder) error { return p.OpenIssues(ctx, b, a) }, lb.Own}
	for _, f := range steps {
		if f == nil {
			continue
		}

		if err := f(&b); err != nil {
			return "", err
		}
	}

	if err := p.briefSubscriptions(ctx, &b, a); err != nil {
		return "", err
	}

	p.Sends(&b, a, msgs)
	p.briefNotes(&b, a.Agent, run.Kind)

	if err := p.briefAsksAndReads(ctx, &b, a.Agent, run); err != nil {
		return "", err
	}

	err := p.leaderTail(ctx, &b, a, run, msgs, lb)

	return b.String(), err
}

// leaderTail ends a leader's brief by the run's kind.
func (p *Brief) leaderTail(ctx context.Context, b *strings.Builder, a *area.Area, run *area.Run, msgs []area.Message,
	lb *LeaderBrief,
) error {
	switch run.Kind {
	case area.KindMessage:
		b.WriteString("\nFollow your On call section.\n")

		if lb.Handed != nil {
			if err := lb.Handed(b, msgs); err != nil {
				return err
			}
		}

		return p.briefMessages(ctx, b, a, run, msgs)
	case area.KindCall:
		b.WriteString("\nFollow your On call section. These jobs of yours failed with output their last run did not print:\n")

		return p.briefFailures(ctx, b, msgs)
	}

	b.WriteString("\nFollow your Deep pass section.\n")

	err := p.briefLastReport(ctx, b, a.Agent)
	if err == nil && lb.Deep != nil {
		err = lb.Deep(b)
	}

	if err != nil || lb.Daily == nil {
		return err
	}

	due, err := p.markDaily(ctx, run)
	if err != nil || !due {
		return err
	}

	return lb.Daily(b)
}

// deferredMax is the bytes of a deferred issue's triage report the deep brief shows.
const deferredMax = 200

// briefDeferred lists the issues triage deferred since the last answered deep pass started, all of them with none.
func (p *Brief) briefDeferred(ctx context.Context, b *strings.Builder) error {
	last, _, err := p.Runs().LastDeep(ctx, leader.Steward)
	if err != nil {
		return err
	}

	list, err := p.Tracker().Deferred(ctx, last.Started)
	if err != nil || len(list) == 0 {
		return err
	}

	b.WriteString("Issues deferred since your last deep pass:\n")

	for _, d := range list {
		fmt.Fprintf(b, "- #%d %s: %s\n", d.ID, d.Title, Clip(strings.Join(strings.Fields(d.Report), " "), deferredMax))
	}

	return nil
}

// stewardBrief is the steward's share: on a deep pass the board, the unchecked landed issues, headed for a chat when
// chat is set, and the deferred issues.
func (p *Brief) stewardBrief(ctx context.Context, chat bool) *LeaderBrief {
	head := uncheckedRunHead
	if chat {
		head = uncheckedChatHead
	}

	deep := func(b *strings.Builder) error {
		if err := p.briefBoard(ctx, b); err != nil {
			return err
		}

		if err := p.briefUnchecked(ctx, b, head); err != nil {
			return err
		}

		return p.briefDeferred(ctx, b)
	}

	handed := func(b *strings.Builder, msgs []area.Message) error { return p.briefTriage(ctx, b, msgs) }

	return &LeaderBrief{Name: "Steward", Rules: stewardRules, Sections: stewardCall, Deep: deep, Handed: handed}
}

// markDaily marks the run daily when its leader's once-a-day lists are due.
func (p *Brief) markDaily(ctx context.Context, run *area.Run) (due bool, err error) {
	due, err = p.DailyDue(ctx, run.Area)
	if err != nil || !due {
		return false, err
	}

	if serr := p.Runs().SetDaily(ctx, run.ID); serr != nil {
		return false, serr
	}

	run.Daily = true

	return true, nil
}

// DailyDue: no answered daily pass or the last one is a daily gap old.
func (p *Brief) DailyDue(ctx context.Context, agent string) (due bool, err error) {
	last, ok, err := p.Runs().LastDaily(ctx, agent)
	if err != nil {
		return false, err
	}

	return !ok || time.Since(time.Unix(last.Started, 0)) >= p.LeaderDaily(), nil
}

// Targets are the targets agent may propose instructions into; none without an instruction store.
func (p *Brief) Targets(agent string) []features.Target {
	if p.InstructionStore() == nil {
		return nil
	}

	return p.InstructionStore().Proposable(agent)
}

// Instructions lists the instructions reader reads, worded for the way it asks one off.
func (p *Brief) Instructions(ctx context.Context, b *strings.Builder, r *instruction.Reader, way instruction.Way) error {
	if p.InstructionStore() == nil {
		return nil
	}

	list, over, err := p.InstructionStore().For(ctx, r)
	if err != nil || len(list) == 0 {
		return err
	}

	b.WriteString("\n" + instruction.Block(list, way) + instruction.Over(over))

	return nil
}

// briefBoard is every open issue with its state and why the flow holds it.
func (p *Brief) briefBoard(ctx context.Context, b *strings.Builder) error {
	list, err := p.Tracker().List(ctx, tracker.Filter{Kinds: []tracker.Kind{tracker.KindIssue}, States: tracker.OpenStates()})
	if err != nil {
		return err
	}

	if len(list) == 0 {
		b.WriteString("No issue is open.\n")

		return nil
	}

	held := p.Held()

	b.WriteString("Open issues:\n")

	for i := range list {
		x := &list[i]
		state := string(x.State)

		if x.State == tracker.StateWaiting && x.Waiting.Reason == tracker.WaitSlot {
			state += " " + tracker.WaitSlot
		}

		fmt.Fprintf(b, "- #%d %s [%s]", x.ID, x.Title, state)

		if why := held[x.ID]; why != "" {
			fmt.Fprintf(b, ", needs you: %s", why)
		}

		b.WriteString("\n")
	}

	return nil
}

// leaderPrompt is what a run of a leader reads; false for another agent.
func (p *Brief) leaderPrompt(ctx context.Context, a *area.Area, run *area.Run, msgs []area.Message) (
	prompt string, ok bool, err error,
) {
	lb, ok := p.LeaderBriefOf(ctx, a, false)
	if !ok {
		return "", false, nil
	}

	prompt, err = p.leaderRun(ctx, a, run, msgs, lb)

	return prompt, true, err
}

// LeaderBriefOf is the leader's share of a brief, worded for its chat when chat is set; false for another agent.
func (p *Brief) LeaderBriefOf(ctx context.Context, a *area.Area, chat bool) (*LeaderBrief, bool) {
	switch a.Agent {
	case leader.Steward:
		return p.stewardBrief(ctx, chat), true
	case leader.Foreman:
		return p.ForemanBrief(ctx), true
	case leader.Inspector:
		return p.InspectorBrief(ctx), true
	}

	return nil, false
}

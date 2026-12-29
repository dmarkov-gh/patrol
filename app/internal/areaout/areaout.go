// Package areaout carries out what an area run answered: the issues, jobs, asks, check results, sends and subscriptions.
package areaout

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"patrol/internal/area"
	"patrol/internal/areaplan"
	"patrol/internal/boardhealth"
	"patrol/internal/bus"
	"patrol/internal/features"
	"patrol/internal/gate"
	"patrol/internal/instruction"
	"patrol/internal/issueflow"
	"patrol/internal/leader"
	"patrol/internal/preview"
	"patrol/internal/queue"
	"patrol/internal/roles"
	"patrol/internal/secret"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

const (
	patrolName = "patrol"
	supervisor = "supervisor"

	// DebriefsAtATime is how many purged tasks' debriefs one run is given.
	DebriefsAtATime = 3
	landedAtATime   = 10
)

// Host is what the filing reads of patrol.
type Host interface {
	Tracker() *tracker.Store
	Runs() *area.Runs
	ReadDB() *sql.DB
	Areas() area.Areas
	Root() string
	MaxRefusals() int
	Runner() *issueflow.Runner
	Sessions() *session.Sessions
	Previews() *preview.Host
	Levels() *queue.Config
	ReaderOfAgent(agent, run string) *instruction.Reader
	AskOffBy(ctx context.Context, r *instruction.Reader, id int64, reason, repo string) error
	AreaAsk(ctx context.Context, run *area.Run, a *area.Ask) (int64, error)
	AreaInstruction(ctx context.Context, run *area.Run, in *area.Instruction) (int64, error)
	AreaSetting(ctx context.Context, run *area.Run, s *area.SettingAdvice) (int64, error)
	OfferTask(ctx context.Context, run *area.Run, t *area.TaskOffer) (int64, error)
	AttachShot(ctx context.Context, id int64, run *area.Run, shot string) error
	QualityRange(run *area.Run) (from, until int64)
}

// Filer files a run's answer.
type Filer struct{ h Host }

// New is a Filer over h.
func New(h Host) *Filer { return &Filer{h: h} }

func hasOutput(tb *roles.Table, agent, output string) bool {
	return slices.Contains(tb.OutputsOf(agent), output)
}

// MarkLanded marks the landed issues a run with the landed_checked output checked; a mark is no action of the run.
func (f *Filer) MarkLanded(ctx context.Context, run *area.Run, o *area.Outcome) {
	if !hasOutput(f.h.Sessions().Roles(), run.Area, features.OutputLandedChecked) {
		return
	}

	for _, id := range run.Output.LandedChecked {
		if err := f.h.Tracker().MarkLandedChecked(ctx, id); err != nil {
			o.Errors = append(o.Errors, err.Error())
		}
	}
}

// FileOutput files the run's issues and jobs, adds its instructions and offers its tasks.
func (f *Filer) FileOutput(ctx context.Context, run *area.Run, o *area.Outcome) {
	keep := func(list *[]int64, id int64, err error) {
		if err != nil {
			o.Errors = append(o.Errors, err.Error())
		} else {
			*list = append(*list, id)
		}
	}

	origin := tracker.OriginArea + run.Area

	if run.Area == supervisor && run.Kind != area.KindChat {
		o.Errors = append(o.Errors, f.proveQuality(ctx, run)...)
	}

	f.fileAreaIssues(ctx, run, o, origin)

	home, _ := f.h.Areas().Get(run.Area)

	for _, j := range run.Output.Jobs {
		issue := area.JobIssue(&home, &j)
		issue.Once = true

		id, err := f.h.Tracker().File(ctx, issue)
		keep(&o.Issues, id, err)
	}

	for i := range run.Output.Instructions {
		id, err := f.h.AreaInstruction(ctx, run, &run.Output.Instructions[i])
		keep(&o.Instructions, id, err)
	}

	f.offerTasks(ctx, run, o)

	for _, ask := range run.Output.AskOff {
		if err := f.h.AskOffBy(ctx, f.h.ReaderOfAgent(run.Area, run.Kind), ask.Instruction, ask.Reason, ask.Repo); err != nil {
			o.Errors = append(o.Errors, fmt.Sprintf("instruction #%d ask-off: %v", ask.Instruction, err))

			continue
		}

		o.Actions = append(o.Actions, fmt.Sprintf("asked the user to turn instruction #%d off", ask.Instruction))
	}
}

// FilePlanned files the run's issues that are items of the agent's own plans and refuses each other one.
func (f *Filer) FilePlanned(ctx context.Context, run *area.Run, o *area.Outcome) {
	run.Output.Issues = slices.DeleteFunc(slices.Clone(run.Output.Issues), func(is area.Issue) bool {
		if areaplan.Has(f.h.Root(), run.Area, is.Item) {
			return false
		}

		o.Errors = append(o.Errors, fmt.Sprintf("issue %q not filed: a message run files only items of your own plans, "+
			"`item` `<slug> N` with the file `plans/<slug>.md`", is.Title))

		return true
	})

	f.fileAreaIssues(ctx, run, o, tracker.OriginArea+run.Area)
}

// FileSettings files the run's setting recommendations; a refused one names its reason and leaves the others.
func (f *Filer) FileSettings(ctx context.Context, run *area.Run, o *area.Outcome) {
	if len(run.Output.Settings) == 0 {
		return
	}

	if !hasOutput(f.h.Sessions().Roles(), run.Area, features.OutputSettings) {
		o.Errors = append(o.Errors, run.Area+" settings are not accepted")

		return
	}

	for i := range run.Output.Settings {
		s := &run.Output.Settings[i]

		id, err := f.h.AreaSetting(ctx, run, s)
		if err != nil {
			o.Errors = append(o.Errors, fmt.Sprintf("setting %s: %v", s.Key, err))

			continue
		}

		o.Settings = append(o.Settings, id)
		o.Actions = append(o.Actions, fmt.Sprintf("recommended %s = %s (proposal %d)", s.Key, s.Value, id))
	}
}

// CloseChecks closes the checks the run answered, notes each result on its issue and files a failed one's follow-up.
func (f *Filer) CloseChecks(ctx context.Context, run *area.Run, o *area.Outcome) {
	for i := range run.Output.Checks {
		f.closeCheck(ctx, run, &run.Output.Checks[i], o)
	}
}

// CloseApproval closes a check an approval filed and settles the approval by its result; false: c is no approval's.
func (f *Filer) CloseApproval(ctx context.Context, run *area.Run, c *area.CheckResult, o *area.Outcome) bool {
	k, err := f.h.Runs().CheckByID(ctx, c.ID)
	if err != nil || f.h.Runner() == nil {
		return false
	}

	i, err := f.h.Tracker().Get(ctx, k.Item)
	if a := i.Approving(k.Bind); err != nil || a == nil || !a.Open || a.By != run.Area || a.Ask != c.ID {
		return false
	}

	res := *c
	if body := strings.TrimSpace(c.Body); c.Result == area.CheckFailed && body != "" {
		res.Text += "\n\n" + body
	}

	_, ask, err := f.h.Runs().CloseCheck(ctx, run.Area, run.ID, &res)
	if err != nil {
		o.Errors = append(o.Errors, err.Error())

		return true
	}

	o.NoteClosed(c, ask)

	if c.Result == area.CheckUser {
		f.handApproval(ctx, &k, c.Command, ask, o)
	} else {
		f.h.Runner().CheckApproval(ctx, k.Item, k.Bind, run.Area, res.Result, res.Text)
	}

	return true
}

// FileAsks adds the run's asks for the user; those of an agent without the asks output are refused, and so is one the
// agent has open.
func (f *Filer) FileAsks(ctx context.Context, run *area.Run, o *area.Outcome) {
	var asIs []string

	for i := range run.Output.Asks {
		if !hasOutput(f.h.Sessions().Roles(), run.Area, features.OutputAsks) {
			o.Errors = append(o.Errors, run.Area+" asks are not accepted; file an issue")

			continue
		}

		a := &run.Output.Asks[i]

		id, err := f.h.AreaAsk(ctx, run, a)
		if err != nil {
			o.Errors = append(o.Errors, err.Error())

			continue
		}

		o.Asks = append(o.Asks, id)

		if a.TextRefused != nil {
			asIs = append(asIs, fmt.Sprintf("ask %d: %v", id, a.TextRefused))
		}
	}

	f.tellFiledAsIs(ctx, run, o, asIs)
}

const FiledAsIsPrefix = "Filed as is in run #"

func FiledAsIsText(run int64, refusals []string) string {
	var b strings.Builder

	fmt.Fprintf(&b, "%s%d: patrol filed these asks with their text unchanged; do not send them again. Next time put a "+
		"command in the ask's `command` and its directory in `dir`:\n", FiledAsIsPrefix, run)

	for _, r := range refusals {
		b.WriteString("- " + r + "\n")
	}

	return strings.TrimSuffix(b.String(), "\n")
}

var (
	ErrSelfSend      = errors.New("an agent does not write to itself")
	ErrEmptySend     = errors.New("the message has no text")
	ErrUnknownTarget = errors.New("unknown recipient: not an area agent, and no planner of that task key")
)

// ApplySends writes the run's messages to other areas and task HQs; the first MaxSends only, none from a run that took
// another agent's message, so two agents cannot answer each other without end.
func (f *Filer) ApplySends(ctx context.Context, run *area.Run, o *area.Outcome) {
	sends := run.Output.Messages
	if len(sends) == 0 {
		return
	}

	taken, err := f.h.Runs().Taken(ctx, run.ID)
	if err != nil {
		o.Errors = append(o.Errors, err.Error())

		return
	}

	for i := range taken {
		if taken[i].ReadsOnly() {
			continue
		}

		if isArea, _, aerr := f.Recipient(ctx, taken[i].Author); aerr == nil && isArea {
			o.Errors = append(o.Errors, fmt.Sprintf("no message sent: this run took a message from %s; reply to it in `replies`",
				taken[i].Author))

			return
		}
	}

	for i := range sends {
		if len(run.Outcome.Sent)+i >= area.MaxSends {
			o.Errors = append(o.Errors, fmt.Sprintf("message %d to %s not sent: at most %d per run", i+1, sends[i].To, area.MaxSends))

			continue
		}

		if serr := f.Send(ctx, run.Area, &sends[i]); serr != nil {
			o.Errors = append(o.Errors, fmt.Sprintf("message %d to %s: %v", i+1, sends[i].To, serr))

			continue
		}

		o.Sent = append(o.Sent, sends[i].To)
	}
}

// Send queues one message from agent: an agent's goes to its next run, a task's to the planner's next start.
func (f *Filer) Send(ctx context.Context, from string, s *area.Send) error {
	text := strings.TrimSpace(s.Text)

	switch {
	case s.To == from:
		return ErrSelfSend
	case text == "":
		return ErrEmptySend
	}

	isArea, isPlanner, err := f.Recipient(ctx, s.To)

	switch {
	case err != nil:
		return err
	case isArea:
		_, err = f.h.Runs().Say(ctx, s.To, from, text)
	case isPlanner:
		_, err = f.h.Sessions().Say(ctx, s.To, from, text)
	default:
		return ErrUnknownTarget
	}

	return err
}

// Recipient tells whether to names an agent or a task whose the planner has a session.
func (f *Filer) Recipient(ctx context.Context, to string) (isArea, isPlanner bool, err error) {
	if _, ok := f.h.Areas().Get(to); ok {
		return true, false, nil
	}

	s, err := f.h.Sessions().Get(ctx, to)
	if err != nil {
		return false, false, fmt.Errorf("recipient %s: %w", to, err)
	}

	return false, s != nil && s.Kind == session.KindPlanner && s.Task == to, nil
}

// SubscribeSettled has the agent told once when its issue lands, is dropped or is merged away.
func (f *Filer) SubscribeSettled(ctx context.Context, agent string, id int64, title string) error {
	text := SettledText(id, title)
	if agent == area.Renovator {
		text = RenovatorSettledText(id, title)
	}

	_, err := f.h.Runs().Bus().Subscribe(ctx, &bus.Subscription{
		Subscriber: agent, Kind: tracker.EventState, Item: id,
		Match: map[string][]string{"to": {string(tracker.StateDone), string(tracker.StateWontfix), string(tracker.StateMerged)}},
		Text:  text,
		Quiet: true,
	})

	return err
}

func RenovatorSettledText(id int64, title string) string {
	return fmt.Sprintf("Issue #%d %s settled; revise the plans it touches.", id, title)
}

func SettledText(id int64, title string) string {
	return fmt.Sprintf("Issue #%d %s settled; update notes.md with the outcome and verify it yourself where needed.", id, title)
}

// MarkDebriefs marks read the purged tasks the foreman's daily deep pass was given.
func (f *Filer) MarkDebriefs(ctx context.Context, before int64) error {
	list, err := f.h.Previews().Debriefs(ctx)
	if err != nil {
		return err
	}

	var errs []error

	for i, d := range list {
		if i >= DebriefsAtATime || d.At > before {
			break
		}

		errs = append(errs, f.h.Previews().Debriefed(ctx, d.Task))
	}

	return errors.Join(errs...)
}

var errNoSubscriptions = errors.New("the area has subscriptions off")

// ApplySubscriptions closes the run's unsubscribe ids, then stores its subscribe requests for the area; an agent with
// subscriptions off gets an error per entry and stores nothing.
func (f *Filer) ApplySubscriptions(ctx context.Context, run *area.Run, o *area.Outcome) {
	out := &run.Output
	if len(out.Subscribe) == 0 && len(out.Unsubscribe) == 0 {
		return
	}

	runs := f.h.Runs()

	var barred error
	if a, _ := f.h.Areas().Get(run.Area); a.NoSubscriptions {
		barred = errNoSubscriptions
	}

	for _, id := range out.Unsubscribe {
		err := barred
		if err == nil {
			err = runs.Bus().Unsubscribe(ctx, run.Area, id)
		}

		if err != nil {
			o.Errors = append(o.Errors, fmt.Sprintf("unsubscribe %d: %v", id, err))
		}
	}

	for i := range out.Subscribe {
		id, err := StoreSubscription(ctx, runs, run.Area, &out.Subscribe[i], barred)
		if err != nil {
			o.Errors = append(o.Errors, fmt.Sprintf("subscribe %d: %v", i+1, err))

			continue
		}

		o.Subscribe = append(o.Subscribe, id)
	}
}

// offerTasks puts the tasks of a run with the tasks output to the user; a refused one leaves the others.
func (f *Filer) offerTasks(ctx context.Context, run *area.Run, o *area.Outcome) {
	if len(run.Output.Tasks) == 0 {
		return
	}

	if !hasOutput(f.h.Sessions().Roles(), run.Area, features.OutputTasks) {
		o.Errors = append(o.Errors, run.Area+" tasks are not accepted")

		return
	}

	for i := range run.Output.Tasks {
		id, err := f.h.OfferTask(ctx, run, &run.Output.Tasks[i])
		if err != nil {
			o.Errors = append(o.Errors, strings.ReplaceAll(err.Error(), "\n", "; "))

			continue
		}

		o.Actions = append(o.Actions, fmt.Sprintf("offered task #%d", id))
	}
}

// StoreSubscription stores w as a subscription of agent unless barred is set.
func StoreSubscription(ctx context.Context, runs *area.Runs, agent string, w *area.SubscribeRequest, barred error) (int64, error) {
	if barred != nil {
		return 0, barred
	}

	s, err := w.Subscription(agent, runs.Now())
	if err != nil {
		return 0, err
	}

	return runs.Bus().Subscribe(ctx, s)
}

// handApproval has the approval of check k, which went to the user, wait on their ask.
func (f *Filer) handApproval(ctx context.Context, k *area.StoredCheck, command string, ask int64, o *area.Outcome) {
	if ask == 0 {
		var err error
		if ask, err = f.openAskOfCheck(ctx, k, command); err != nil {
			o.Errors = append(o.Errors, err.Error())
		}
	}

	f.h.Runner().HandApproval(ctx, k.Item, k.Bind, k.ID, ask)
}

// openAskOfCheck is the user's open ask at k's bind that kept k from filing its own: the one with command, else with
// k's text and no command; 0 for none.
func (f *Filer) openAskOfCheck(ctx context.Context, k *area.StoredCheck, command string) (int64, error) {
	asks, err := f.h.Runs().OpenAsksOfItem(ctx, k.Item)
	command = strings.TrimSpace(command)

	n := slices.IndexFunc(asks, func(a area.StoredAsk) bool {
		return a.Bind == k.Bind && a.Command == command && (command != "" || a.Text == k.Text)
	})
	if n < 0 {
		return 0, err
	}

	return asks[n].ID, err
}

// repeatedPass tells whether c passes a check already answered, which closes nothing and is no refusal.
func (f *Filer) repeatedPass(ctx context.Context, run *area.Run, c *area.CheckResult, o *area.Outcome) bool {
	if c.Result != area.CheckPassed {
		return false
	}

	answered, err := f.h.Runs().CheckAnswered(ctx, run.Area, c.ID)
	if err != nil {
		o.Errors = append(o.Errors, err.Error())
	}

	return answered
}

// settledCheck tells whether c needs no plain close: an approval's, or a repeated pass.
func (f *Filer) settledCheck(ctx context.Context, run *area.Run, c *area.CheckResult, o *area.Outcome) bool {
	return f.CloseApproval(ctx, run, c, o) || f.repeatedPass(ctx, run, c, o)
}

func (f *Filer) closeCheck(ctx context.Context, run *area.Run, c *area.CheckResult, o *area.Outcome) {
	if f.settledCheck(ctx, run, c, o) {
		return
	}

	if c.Result == area.CheckFailed && (strings.TrimSpace(c.Title) == "" || strings.TrimSpace(c.Body) == "") {
		o.Errors = append(o.Errors, fmt.Sprintf("check %d: a failed check files an issue: give `title` and `body`", c.ID))

		return
	}

	item, ask, err := f.h.Runs().CloseCheck(ctx, run.Area, run.ID, c)
	if err != nil {
		o.Errors = append(o.Errors, err.Error())

		return
	}

	o.NoteClosed(c, ask)

	if err = f.noteCheck(ctx, run.Area, item, c); err != nil {
		o.Errors = append(o.Errors, err.Error())
	}

	if c.Result != area.CheckFailed {
		return
	}

	id, err := f.checkFollowUp(ctx, run.Area, item, c)
	if id != 0 {
		o.Issues = append(o.Issues, id)
	}

	if err != nil {
		o.Errors = append(o.Errors, fmt.Sprintf("check %d follow-up: %v", c.ID, err))
	}

	if err = f.tellPlanOwner(ctx, item, c, id); err != nil {
		o.Errors = append(o.Errors, fmt.Sprintf("check %d plan owner: %v", c.ID, err))
	}
}

// tellPlanOwner starts a run of the owner of the plan item belongs to with the failed check c and its follow-up issue.
func (f *Filer) tellPlanOwner(ctx context.Context, item int64, c *area.CheckResult, followUp int64) error {
	it, ok, err := f.h.Tracker().PlanItemOf(ctx, f.h.ReadDB(), item)
	if err != nil || !ok || !areaplan.Has(f.h.Root(), it.Owner(), it.Ref) {
		return err
	}

	if _, known := f.h.Areas().Get(it.Owner()); !known {
		return nil
	}

	_, err = f.h.Runs().SayOnce(ctx, it.Owner(), patrolName, areaplan.CheckFailed(&it, c.ID, followUp, c.Text), bus.Topic{})

	return err
}

// checkFollowUp files the issue a failed check of item asks for and has the agent told when it settles.
func (f *Filer) checkFollowUp(ctx context.Context, agent string, item int64, c *area.CheckResult) (int64, error) {
	issue := tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginArea + agent, Title: c.Title,
		Body: fmt.Sprintf("%s\n\nFound by check %d of issue #%d.", c.Body, c.ID, item)}

	id, err := f.h.Tracker().File(ctx, &issue)
	if err != nil {
		return 0, err
	}

	return id, f.SubscribeSettled(ctx, agent, id, c.Title)
}

// noteCheck writes the result of a check into the issue's banter, as the agent when it is a leader, else as patrol.
func (f *Filer) noteCheck(ctx context.Context, agent string, item int64, c *area.CheckResult) error {
	result := c.Result
	if c.Result == area.CheckLater {
		result += " until " + c.At
	}

	author, body := agent, fmt.Sprintf("Check %d %s: %s", c.ID, result, strings.TrimSpace(c.Text))
	if !leader.IsLeader(agent) {
		author, body = tracker.RolePatrol, agent+": "+body
	}

	if _, err := f.h.Tracker().AddComment(ctx, item, author, body, 0); err != nil {
		return fmt.Errorf("check %d comment: %w", c.ID, err)
	}

	return nil
}

// tellFiledAsIs tells the agent which asks were filed as is; a run that took such a note gets none.
func (f *Filer) tellFiledAsIs(ctx context.Context, run *area.Run, o *area.Outcome, refusals []string) {
	if len(refusals) == 0 {
		return
	}

	taken, err := f.h.Runs().Taken(ctx, run.ID)
	if err != nil {
		o.Errors = append(o.Errors, err.Error())

		return
	}

	for i := range taken {
		if taken[i].Author == patrolName && strings.HasPrefix(taken[i].Body, FiledAsIsPrefix) {
			return
		}
	}

	if _, err = f.h.Runs().SayAnswer(ctx, run.Area, patrolName, FiledAsIsText(run.ID, refusals)); err != nil {
		o.Errors = append(o.Errors, err.Error())
	}
}

// proveQuality drops the supervisor's issues and jobs its window's digest does not back; it names each drop.
func (f *Filer) proveQuality(ctx context.Context, run *area.Run) []string {
	if len(run.Output.Issues)+len(run.Output.Jobs) == 0 {
		return nil
	}

	from, until := f.h.QualityRange(run)

	q, err := f.h.Runs().Quality(ctx, from, until)
	if err != nil {
		run.Output.Issues, run.Output.Jobs = nil, nil

		return []string{err.Error()}
	}

	return area.DropUnproved(q, &run.Output)
}

// fileAreaIssues files the run's issues as one chain: a bad ref files none and is the one error.
func (f *Filer) fileAreaIssues(ctx context.Context, run *area.Run, o *area.Outcome, origin string) {
	issues := run.Output.Issues
	if len(issues) == 0 {
		return
	}

	chain := f.areaChain(run, o, origin)

	for k := range chain {
		chain[k].Body += f.refusedBlock(ctx, issues[k].Refusals, o)
	}

	ids, err := f.h.Tracker().FileChain(ctx, chain)
	if err != nil {
		o.Errors = append(o.Errors, err.Error())

		return
	}

	for k, id := range ids {
		o.Issues = append(o.Issues, id)

		if err = f.attachShots(ctx, run, id, chain[k].Found, issues[k].Shots); err != nil {
			o.Errors = append(o.Errors, fmt.Sprintf("#%d filed, shot not attached: %v", id, err))
		}

		if chain[k].Found || areaplan.Has(f.h.Root(), run.Area, chain[k].PlanRef) {
			continue
		}

		if err = f.SubscribeSettled(ctx, run.Area, id, chain[k].Title); err != nil {
			o.Errors = append(o.Errors, err.Error())
		}
	}
}

// attachShots attaches the answer's shots to issue id; an issue filed before gets only the names it holds no shot of.
func (f *Filer) attachShots(ctx context.Context, run *area.Run, id int64, found bool, shots []string) error {
	held := map[string]bool{}

	if found && len(shots) > 0 {
		arts, err := f.h.Tracker().Artifacts(ctx, id)
		if err != nil {
			return err
		}

		for i := range arts {
			if arts[i].Kind == tracker.ArtShot {
				held[arts[i].Label] = true
			}
		}
	}

	var errs []error

	for _, shot := range shots {
		if !held[filepath.Base(shot)] {
			errs = append(errs, f.h.AttachShot(ctx, id, run, shot))
		}
	}

	return errors.Join(errs...)
}

// refusedBlock is the whole commands of the refused calls with the audit ids, for an issue body; a command that looks
// like a secret is redacted. An id that names no refusal, one past the cap and a failed read go to o.Errors.
func (f *Filer) refusedBlock(ctx context.Context, ids []int64, o *area.Outcome) string {
	if len(ids) == 0 {
		return ""
	}

	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	if len(ids) > f.h.MaxRefusals() {
		o.Errors = append(o.Errors, fmt.Sprintf("refusals: %d ids past the first %d are not attached",
			len(ids)-f.h.MaxRefusals(), f.h.MaxRefusals()))
		ids = ids[:f.h.MaxRefusals()]
	}

	calls, err := gate.NewAudit(f.h.ReadDB()).Refused(ctx, ids)
	if err != nil {
		o.Errors = append(o.Errors, err.Error())

		return ""
	}

	var b strings.Builder

	b.WriteString("\n\nRefused commands (patrol audit):\n")

	found := map[int64]bool{}

	for i := range calls {
		c := &calls[i]
		found[c.ID] = true

		fmt.Fprintf(&b, "\n#%d %s %s\n", c.ID, time.Unix(c.At, 0).Format("01-02 15:04"), c.Session)

		for line := range strings.SplitSeq(secret.Mask(c.Command), "\n") {
			b.WriteString("    " + line + "\n")
		}
	}

	for _, id := range ids {
		if !found[id] {
			o.Errors = append(o.Errors, fmt.Sprintf("refusals: #%d is no refused call", id))
		}
	}

	return b.String()
}

// areaChain is the run's issues to file, each with the level its creator proposes where a creator may.
func (f *Filer) areaChain(run *area.Run, o *area.Outcome, origin string) []tracker.ChainItem {
	issues, lv := run.Output.Issues, f.h.Levels()
	chain := make([]tracker.ChainItem, 0, len(issues))

	for k := range issues {
		is := &issues[k]
		item := tracker.ChainItem{Category: tracker.Category(is.Kind), Origin: origin, Title: is.Title,
			Body: is.Body, PlanRef: is.Item, After: is.After, Once: true}

		switch {
		case is.Level == "":
		case !lv.Known(is.Level) || !lv.Proposable(is.Level):
			o.Errors = append(o.Errors, fmt.Sprintf("issue %q: level %s is not one a creator proposes; filed without it",
				is.Title, is.Level))
		default:
			item.Level, item.LevelBy = is.Level, run.Area
		}

		approvals, err := tracker.ParseApprovals(is.Approve)
		if err != nil {
			o.Errors = append(o.Errors, fmt.Sprintf("issue %q: %v; filed without its approvals", is.Title, err))
		}

		item.Approvals = approvals

		if is.Expect != nil {
			if item.Expect, err = boardhealth.CheckExpect(is.Expect); err != nil {
				o.Errors = append(o.Errors, fmt.Sprintf("issue %q: expect: %v; filed without it", is.Title, err))
			}
		}

		chain = append(chain, item)
	}

	return chain
}

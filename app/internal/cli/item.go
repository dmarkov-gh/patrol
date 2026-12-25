package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"patrol/internal/app"
	"patrol/internal/area"
	"patrol/internal/expert"
	"patrol/internal/flow"
	"patrol/internal/issueflow"
	"patrol/internal/journal"
	"patrol/internal/partflow"
	"patrol/internal/patrol"
	"patrol/internal/preview"
	"patrol/internal/proposal"
	"patrol/internal/reviewflow"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

// ItemCmd runs what holds for an item of any kind: a lookup of it or of one ask, and the user's answers.
type ItemCmd struct {
	Show   ItemShow   `cmd:"" help:"an issue, part or review with its groom, steps, asks, conversation and files"`
	Ask    ItemAsk    `cmd:"" help:"one ask by its id with its full text and options, without the item's history"`
	Answer ItemAnswer `cmd:"" write:"" help:"the user's option on an ask; your own terminal only"`
	Resume ItemResume `cmd:"" write:"" help:"puts an item waiting for the user back into its flow; refused in a session"`
}

// ItemShow is `item show`: `issue show`, `part show` or `review show` by the item's kind.
type ItemShow struct {
	ShowArgs
}

// Run prints the items.
func (c *ItemShow) Run(k *Ctx) error {
	return showItems(k, "", c.ShowArgs)
}

// issueExit gives the refusals of the tracker the usage exit code.
func issueExit(err error) error {
	if errors.Is(err, tracker.ErrInvalid) || errors.Is(err, tracker.ErrState) || errors.Is(err, tracker.ErrNoItem) ||
		errors.Is(err, tracker.ErrNoAsk) || errors.Is(err, errImages) || errors.Is(err, issueflow.ErrNoStepRunning) ||
		errors.Is(err, issueflow.ErrHasMR) || errors.Is(err, issueflow.ErrFlight) || errors.Is(err, issueflow.ErrSlotsFull) {
		return exitError{err, exitUsage}
	}

	return err
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")

	return line
}

var errOtherKind = errors.New("another kind of item")

// checkKind refuses an item of another kind than the group's with the usage exit code.
func checkKind(ctx context.Context, t *tracker.Store, id int64, kind tracker.Kind) error {
	i, err := t.Get(ctx, id)
	if err != nil {
		return issueExit(err)
	}

	if i.Kind != kind {
		return exitError{fmt.Errorf("%w: #%d is a %s, use `patrol %s …`", errOtherKind, id, i.Kind, i.Kind), exitUsage}
	}

	return nil
}

// ShowArgs are the arguments of every group's show.
type ShowArgs struct {
	JSON  bool      `help:"print JSON"`
	Docs  bool      `xor:"view" help:"print every version of the groom, plan and result with what each groom changed, the latest plan's files, and every expert call with its answer"`
	Steps bool      `xor:"view" help:"print only each step's id, item, step, round, attempt, result, start, end, tree and base"`
	IDs   []IssueID `arg:"" name:"id" help:"items to show"`
}

// showItems prints the items of kind, of any kind when empty, with their documents, steps, asks, conversation and files.
func showItems(k *Ctx, kind tracker.Kind, args ShowArgs) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	for _, id := range args.IDs {
		if serr := showOne(k, a, kind, int64(id), args); serr != nil {
			return serr
		}
	}

	return nil
}

// showOne prints one item of showItems.
func showOne(k *Ctx, a *app.App, kind tracker.Kind, id int64, args ShowArgs) error {
	if kind != "" {
		if err := checkKind(k.Context, a.Tracker, id, kind); err != nil {
			return err
		}
	}

	if args.Steps {
		return showSteps(k.Context, a.Tracker, id, args.JSON)
	}

	v, err := issueView(k.Context, a.Tracker, id, args.Docs)
	if err != nil {
		return issueExit(err)
	}

	if v.Proposals, err = proposalRefs(k.Context, a.Proposals, id); err != nil {
		return err
	}

	if v.Checks, err = checkRefs(k.Context, a, id); err != nil {
		return err
	}

	if !args.JSON {
		printIssue(v)

		return nil
	}

	out, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("show: %w", err)
	}

	fmt.Println(string(out))

	return nil
}

// stepRow is a step as `show --steps` prints it: no output.
type stepRow struct {
	ID      int64  `json:"id"`
	Item    int64  `json:"item"`
	Step    string `json:"step"`
	Round   int    `json:"round"`
	Attempt int    `json:"attempt"`
	Result  string `json:"result"`
	Started int64  `json:"started"`
	Ended   int64  `json:"ended"`
	Tree    string `json:"tree"`
	Base    string `json:"base"`
}

// showSteps prints every step of an item, all attempts oldest first, one line each or as one JSON array.
func showSteps(ctx context.Context, t *tracker.Store, id int64, asJSON bool) error {
	if _, err := t.Get(ctx, id); err != nil {
		return issueExit(err)
	}

	steps, err := t.AllSteps(ctx, id)
	if err != nil {
		return issueExit(err)
	}

	rows := make([]stepRow, 0, len(steps))

	for i := range steps {
		s := &steps[i]
		rows = append(rows, stepRow{s.ID, s.Item, s.Step, s.Round, s.Attempt, s.Result, s.Started, s.Ended, s.Tree, s.Base})
	}

	if asJSON {
		out, jerr := json.MarshalIndent(rows, "", "  ")
		if jerr != nil {
			return fmt.Errorf("show: %w", jerr)
		}

		fmt.Println(string(out))

		return nil
	}

	dash := func(v string) string { return cmp.Or(v, "-") }

	for _, r := range rows {
		end := "-"
		if r.Ended != 0 {
			end = stamp(r.Ended)
		}

		fmt.Printf("#%d step %d %s round %d attempt %d: %s, %s to %s, tree %s, base %s\n",
			r.Item, r.ID, r.Step, r.Round, r.Attempt, cmp.Or(r.Result, "running"), stamp(r.Started), end, dash(r.Tree), dash(r.Base))
	}

	return nil
}

// CommentArgs are the arguments of every group's comment.
type CommentArgs struct {
	ID    IssueID `arg:"" help:"item"`
	By    string  `placeholder:"NAME" help:"the author, default the caller"`
	Reply IssueID `placeholder:"CID" help:"the comment it answers"`

	Message
}

// commentItem adds a comment to an item of kind.
func commentItem(k *Ctx, kind tracker.Kind, c *CommentArgs) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	if cerr := checkKind(k.Context, a.Tracker, int64(c.ID), kind); cerr != nil {
		return cerr
	}

	text, err := c.read(a.Paths.Work)
	if err != nil {
		return err
	}

	who := k.caller()

	author, err := commentAuthor(k.Context, a, who, kind)
	if err != nil {
		return err
	}

	cid, err := a.Tracker.AddComment(k.Context, int64(c.ID), cmp.Or(c.By, author), text, int64(c.Reply))
	if err != nil {
		return issueExit(err)
	}

	fmt.Printf("comment %d on #%d\n", cid, c.ID)

	if kind != tracker.KindPart {
		return nil
	}

	tell := strings.HasPrefix(who.session, "chat-")
	if !tell {
		if tell, err = plannerUnasked(k.Context, a, who, int64(c.ID)); err != nil {
			return err
		}
	}

	if tell {
		return tellForeman(k, c.ID, cid)
	}

	return nil
}

// commentAuthor is who a comment without --by is signed by: a planner or a research chat by its own name, else the
// item's leader.
func commentAuthor(ctx context.Context, a *app.App, who caller, kind tracker.Kind) (string, error) {
	if who.session != "" && a.Sessions != nil {
		s, err := a.Sessions.Get(ctx, who.session)
		if err != nil {
			return "", fmt.Errorf("the caller's session: %w", err)
		}

		switch {
		case s != nil && s.Kind == session.KindPlanner:
			return tracker.AuthorPlanner, nil
		case s != nil && s.Kind == session.KindChat && s.Name == session.TaskChatName(s.Task):
			return tracker.AuthorChat, nil
		}
	}

	return actorOf(who, kind), nil
}

// plannerUnasked says the caller is a planner session and part id has no open ask.
func plannerUnasked(ctx context.Context, a *app.App, who caller, id int64) (bool, error) {
	if who.session == "" || a.Sessions == nil {
		return false, nil
	}

	s, err := a.Sessions.Get(ctx, who.session)
	if err != nil {
		return false, fmt.Errorf("the caller's session: %w", err)
	}

	if s == nil || s.Kind != session.KindPlanner {
		return false, nil
	}

	asks, err := a.Tracker.Asks(ctx, id)
	if err != nil {
		return false, issueExit(err)
	}

	return !slices.ContainsFunc(asks, func(q tracker.Ask) bool { return q.Answered == 0 }), nil
}

// tellForeman messages the foreman of a chat's or the planner's comment on part id, which no flow step reads on its own.
func tellForeman(k *Ctx, id IssueID, cid int64) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	runs := &area.Runs{DB: a.DB, Now: time.Now}
	from := k.caller().session
	text := fmt.Sprintf("%s commented on part #%d (comment %d): read it with `patrol part show %d` and act on it", from, id, cid, id)

	if _, err := runs.Say(k.Context, tracker.RoleForeman, from, text); err != nil {
		return fmt.Errorf("tell the foreman: %w", err)
	}

	return nil
}

// retryItem marks the step of an item of kind for a rerun at patrol's next tick.
func retryItem(k *Ctx, kind tracker.Kind, id IssueID, step, note string) error {
	who := k.caller()
	if who.session != "" && (step == tracker.StepShip || step == tracker.StepPost) {
		return exitError{fmt.Errorf("only the user's tap runs the %s step: the page", step), exitUsage}
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	if cerr := checkKind(k.Context, a.Tracker, int64(id), kind); cerr != nil {
		return cerr
	}

	if rerr := retryCap(k.Context, a, who, int64(id), step); rerr != nil {
		return rerr
	}

	actor, err := retryActor(k.Context, a, who, kind, int64(id))
	if err != nil {
		return err
	}

	if err := a.Tracker.Retry(k.Context, int64(id), actor, step, note, 0); err != nil {
		return issueExit(err)
	}

	fmt.Printf("#%d reruns %s at patrol's next tick\n", id, step)

	return nil
}

// retryCap refuses a session's retry past the round caps; the user's own terminal gets a warning.
func retryCap(ctx context.Context, a *app.App, who caller, id int64, step string) error {
	rerr := retryRefused(ctx, a, id, step)
	if rerr == nil {
		return nil
	}

	if who.session != "" || !errors.Is(rerr, errRetryRefused) {
		return rerr
	}

	fmt.Fprintf(os.Stderr, "warning: %v; rerunning as you asked\n", rerr)

	return nil
}

// retryActor is who a retry is recorded as: the user for a research chat, which may retry only its own task's parts,
// else the item's leader.
func retryActor(ctx context.Context, a *app.App, who caller, kind tracker.Kind, id int64) (string, error) {
	if who.session == "" || a.Sessions == nil {
		return actorOf(who, kind), nil
	}

	s, err := a.Sessions.Get(ctx, who.session)
	if err != nil {
		return "", err
	}

	if s == nil || s.Kind != session.KindChat || s.Task == "" {
		return actorOf(who, kind), nil
	}

	it, err := a.Tracker.Get(ctx, id)
	if err != nil {
		return "", issueExit(err)
	}

	if it.Task != s.Task {
		return "", exitError{fmt.Errorf("#%d belongs to task %s, not %s", id, it.Task, s.Task), exitUsage}
	}

	return tracker.AuthorUser, nil
}

var errRetryRefused = errors.New("retry refused")

// retryRefused is a retry past the round caps of an issue: a session's is refused, the user's own terminal is warned.
func retryRefused(ctx context.Context, a *app.App, id int64, step string) error {
	limits := flow.DefaultLimits()

	if a.Config != nil {
		fl, err := patrol.ReadFlow(a.Manifest, a.Config)
		if err != nil {
			return err
		}

		limits = fl.For(tracker.KindIssue)
	}

	rn := issueflow.Build(a.Paths, a.Tracker, a.Sessions, &issueflow.Config{Limits: limits})

	msg, err := rn.RetryRefused(ctx, id, step)
	if err != nil {
		return issueExit(err)
	}

	if msg != "" {
		return exitError{fmt.Errorf("%w: %s", errRetryRefused, msg), exitUsage}
	}

	return nil
}

// ItemAnswer is `item answer`: the user's option on an ask.
type ItemAnswer struct {
	Ask  IssueID  `arg:"" help:"ask"`
	Key  string   `arg:"" help:"the option"`
	Text []string `arg:"" optional:"" name:"text" help:"a note with the option"`
}

// Run records the answer.
func (c *ItemAnswer) Run(k *Ctx) error {
	if err := k.ownTerminal("answers an ask"); err != nil {
		return err
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	if err = a.Patrol.CheckAnswer(k.Context, int64(c.Ask), c.Key); err != nil {
		return issueExit(err)
	}

	opt, err := a.Tracker.Answer(k.Context, int64(c.Ask), c.Key, strings.Join(c.Text, " "))
	if err != nil {
		return issueExit(err)
	}

	fmt.Printf("answered %s: %s\n", opt.Key, opt.Label)

	return nil
}

// ItemResume is `item resume`: the user's Resume of an item waiting for them.
type ItemResume struct {
	ID IssueID `arg:"" help:"item"`
}

// Run resumes the item.
func (c *ItemResume) Run(k *Ctx) error {
	if k.caller().session != "" {
		return exitError{errors.New("only the user resumes an item: the page, or item resume in your own terminal"), exitUsage}
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	rn := issueflow.Build(a.Paths, a.Tracker, a.Sessions, &issueflow.Config{Proposals: a.Proposals,
		Part: partflow.Deps{Worktrees: a.Tasks}, Review: reviewflow.Deps{Reviewer: a.Reviews},
		LaneHost: preview.LaneHost{Work: a.Paths.Work}})
	if err := rn.Resume(k.Context, int64(c.ID)); err != nil {
		return issueExit(err)
	}

	fmt.Printf("#%d resumed\n", c.ID)

	return nil
}

// actorOf is who a session's change to an item of kind is by: its leader in a session, else the user.
func actorOf(who caller, kind tracker.Kind) string {
	if who.session != "" {
		return tracker.LeaderOf(kind)
	}

	return tracker.AuthorUser
}

func issueLine(i *tracker.Item) string {
	state := string(i.State)
	if i.Waiting.Reason != "" {
		state += " (" + i.Waiting.Reason + " " + i.Waiting.Ref + ")"
	}

	level := ""
	if i.Level != "" {
		level = " [" + i.Level + " by " + i.LevelBy + "]"
	}

	return fmt.Sprintf("#%d %s %s %s%s %s", i.ID, i.Category, state, cmp.Or(i.Size, "-"), level, i.Title)
}

type issueDetail struct {
	Issue     tracker.Item           `json:"issue"`
	Docs      map[string]tracker.Doc `json:"docs,omitempty"`
	Steps     []tracker.Step         `json:"steps,omitempty"`
	Asks      []tracker.Ask          `json:"asks,omitempty"`
	Comments  []tracker.Comment      `json:"comments,omitempty"`
	Artifacts []tracker.Artifact     `json:"artifacts,omitempty"`

	// History is every version of a kind, set with --docs.
	History map[string][]tracker.DocVersion `json:"history,omitempty"`

	// Calls are the item's expert calls, set with --docs.
	Calls []journal.Event `json:"calls,omitempty"`

	Proposals []proposalRef `json:"proposals,omitempty"`
	Checks    []checkRef    `json:"checks,omitempty"`

	docs bool // --docs: printIssue also prints the plan's files and the expert calls
}

type checkRef struct {
	ID    int64              `json:"id"`
	Bind  string             `json:"bind"`
	Delay string             `json:"delay,omitempty"`
	Due   int64              `json:"due,omitempty"`
	On    *tracker.EventBind `json:"on,omitempty"`
	// Seen is `N of M` events for a count above 1.
	Seen string `json:"seen,omitempty"`
}

// checkRefs are the item's open checks, oldest first.
func checkRefs(ctx context.Context, a *app.App, id int64) ([]checkRef, error) {
	list, err := (&area.Runs{DB: a.DB, Now: time.Now}).OpenChecksOfItem(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("open checks of #%d: %w", id, err)
	}

	out := make([]checkRef, 0, len(list))

	for i := range list {
		c := &list[i]
		r := checkRef{ID: c.ID, Bind: c.Bind, Delay: c.Delay, Due: c.Due, On: c.On}

		if c.On != nil && c.On.Count > 1 {
			r.Seen = fmt.Sprintf("%d of %d", c.Seen, c.On.Count)
		}

		out = append(out, r)
	}

	return out, nil
}

// checkLine is c as `show` prints it.
func checkLine(c *checkRef) string {
	line := fmt.Sprintf("check %d %s", c.ID, c.Bind)

	if c.Delay != "" {
		line += ", delay " + c.Delay
	}

	if c.Due != 0 {
		line += ", due " + stamp(c.Due)
	}

	if c.On != nil {
		line += ", on " + c.On.String()
	}

	if c.Seen != "" {
		line += ", " + c.Seen
	}

	return line
}

type proposalRef struct {
	ID    int64          `json:"id"`
	State proposal.State `json:"state"`
	Path  string         `json:"path"`
}

// proposalRefs are the item's proposals in any state, in id order.
func proposalRefs(ctx context.Context, s *proposal.Store, id int64) ([]proposalRef, error) {
	list, err := s.List(ctx, proposal.Filter{Issue: id, States: []proposal.State{
		proposal.Open, proposal.Waiting, proposal.Applied, proposal.Rejected, proposal.Superseded,
	}})
	if err != nil {
		return nil, fmt.Errorf("proposals of #%d: %w", id, err)
	}

	out := make([]proposalRef, 0, len(list))
	for _, p := range list {
		out = append(out, proposalRef{ID: p.ID, State: p.State, Path: p.Display()})
	}

	return out, nil
}

// docHistory is every version of the kinds that have one.
func docHistory(ctx context.Context, t *tracker.Store, id int64) (map[string][]tracker.DocVersion, error) {
	var out map[string][]tracker.DocVersion

	for _, kind := range []string{tracker.DocGroom, tracker.DocPlan, tracker.DocResult} {
		versions, err := t.DocHistory(ctx, id, kind)
		if err != nil {
			return nil, err
		}

		if len(versions) == 0 {
			continue
		}

		if out == nil {
			out = map[string][]tracker.DocVersion{}
		}

		out[kind] = versions
	}

	return out, nil
}

func issueView(ctx context.Context, t *tracker.Store, id int64, docs bool) (*issueDetail, error) {
	i, err := t.Get(ctx, id)
	if err != nil {
		return nil, err
	}

	v := &issueDetail{Issue: i, Docs: map[string]tracker.Doc{}, docs: docs}

	if docs {
		if v.History, err = docHistory(ctx, t, id); err != nil {
			return nil, err
		}

		if v.Calls, err = t.ExpertCalls(ctx, id); err != nil {
			return nil, err
		}
	}

	for _, kind := range []string{tracker.DocGroom, tracker.DocPlan, tracker.DocResult} {
		d, docErr := t.LatestDoc(ctx, id, kind)
		if errors.Is(docErr, tracker.ErrNoDoc) {
			continue
		}

		if docErr != nil {
			return nil, docErr
		}

		v.Docs[kind] = d
	}

	if v.Steps, err = t.AllSteps(ctx, id); err != nil {
		return nil, err
	}

	if v.Asks, err = t.Asks(ctx, id); err != nil {
		return nil, err
	}

	if v.Comments, err = t.Comments(ctx, id); err != nil {
		return nil, err
	}

	v.Artifacts, err = t.Artifacts(ctx, id)

	return v, err
}

func printIssue(v *issueDetail) {
	i := &v.Issue

	head := issueLine(i) + " · from " + i.From()
	if i.Parent != 0 {
		head += fmt.Sprintf(" · child of #%d", i.Parent)
	} else if i.FiledBy != 0 {
		head += fmt.Sprintf(" · filed by the %s of #%d", i.FiledStep, i.FiledBy)
	}

	fmt.Println(head)

	if i.Body != "" {
		fmt.Println(i.Body)
	}

	if i.Size != "" {
		sh := &i.Shape
		fmt.Printf("shape: plan %t · architect %s · coder %s · review %s×%d · design %s · land %s\n", sh.Plan,
			cmp.Or(sh.Tier(tracker.RoleArchitect).String(), "-"), cmp.Or(sh.Tier(tracker.RoleCoder).String(), "-"),
			cmp.Or(sh.Tier(tracker.RoleReviewer).String(), sh.Review), sh.Rounds, sh.Design, sh.Land)
	}

	printHistory(v.History)
	printGroom(v.Docs)

	if v.docs {
		printPlan(v.Docs)
		printCalls(v.Calls)
	}

	printTalk(v)
	printThreads(v.Steps)
}

// printHistory prints every version of the groom, plan and result, a groom's with its changes.
func printHistory(history map[string][]tracker.DocVersion) {
	for _, kind := range []string{tracker.DocGroom, tracker.DocPlan, tracker.DocResult} {
		for k := range history[kind] {
			d := &history[kind][k]
			fmt.Printf("%s v%d %s %s\n", kind, d.Version, stamp(d.At), d.Actor)

			for c := range d.Changes {
				fmt.Println("  " + changeLine(&d.Changes[c]))
			}
		}
	}
}

func changeLine(c *tracker.GroomChange) string {
	switch c.Field {
	case tracker.ChangeFix:
		sign := map[string]string{tracker.OpAdded: "+", tracker.OpRemoved: "-", tracker.OpChanged: "~"}[c.Op]

		return "fix " + sign + " " + c.Key
	case tracker.ChangeDoneWhen:
		if c.Op == tracker.OpAdded {
			return "done when + " + c.To
		}

		return "done when - " + c.From
	case tracker.ChangeCause:
		return "cause changed"
	}

	return fmt.Sprintf("%s %s -> %s", c.Field, cmp.Or(c.From, "-"), cmp.Or(c.To, "-"))
}

func printGroom(docs map[string]tracker.Doc) {
	var g tracker.Groom

	d, ok := docs[tracker.DocGroom]
	if !ok || json.Unmarshal(d.Body, &g) != nil {
		return
	}

	fmt.Printf("groom v%d: %s\n", d.Version, g.Cause)

	for _, f := range g.Fix {
		fmt.Printf("  fix %s: %s\n", f.Path, f.Change)
	}

	for _, w := range g.DoneWhen {
		fmt.Printf("  done when %s\n", w)
	}
}

func printPlan(docs map[string]tracker.Doc) {
	var p tracker.Plan

	d, ok := docs[tracker.DocPlan]
	if !ok || json.Unmarshal(d.Body, &p) != nil {
		return
	}

	fmt.Printf("plan v%d:\n", d.Version)

	for _, f := range p.Files {
		path := f.Path
		if f.To != "" {
			path += " -> " + f.To
		}

		fmt.Printf("  %s %s: %s\n", f.Op, path, indented(f.Change))
	}
}

// printCalls prints each expert call with its question's first line and its whole answer, or why there is none.
func printCalls(calls []journal.Event) {
	for i := range calls {
		e := &calls[i]

		var c expert.Call
		if err := json.Unmarshal(e.Payload, &c); err != nil {
			fmt.Printf("expert call %s %s: unreadable: %v\n", stamp(e.At), e.Text, err)

			continue
		}

		fmt.Printf("expert call %s %s by %s: %s\n  %s\n", stamp(e.At), c.Agent, e.Actor, firstLine(c.Question), indented(c.Text()))
	}
}

// indented keeps the further lines of a text under the line that starts it.
func indented(text string) string {
	return strings.ReplaceAll(text, "\n", "\n    ")
}

// closingAttempt is the attempt of the first step started once the ask closed, else the issue's attempt.
func closingAttempt(v *issueDetail, ask *tracker.Ask) int {
	for k := range v.Steps {
		if v.Steps[k].Started >= ask.Answered {
			return v.Steps[k].Attempt
		}
	}

	return v.Issue.Attempt
}

func printTalk(v *issueDetail) {
	for k := range v.Steps {
		st := &v.Steps[k]
		fmt.Printf("attempt %d %s %d: %s %s\n", st.Attempt, st.Step, st.Round, cmp.Or(st.Result, "running"), firstLine(st.Output.Report))
	}

	for k := range v.Asks {
		ask := &v.Asks[k]
		answer := "unanswered"

		switch {
		case ask.AnswerKey == tracker.AnswerClosed:
			answer = fmt.Sprintf("closed by attempt %d", closingAttempt(v, ask))
		case ask.Answered != 0:
			answer = "answered " + ask.AnswerKey + " " + ask.AnswerText
			if ask.By == tracker.AuthorDeputy {
				answer = "answered by " + ask.AnsweredBy() + " " + ask.AnswerKey + " " + ask.AnswerText
			}
		}

		fmt.Printf("ask %d: %s — %s\n", ask.ID, firstLine(ask.Question), answer)
	}

	for _, c := range v.Comments {
		who := c.By()
		if tag := c.Tag(); tag != "" {
			who += " " + tag
		}

		fmt.Printf("comment %d %s: %s\n", c.ID, who, c.Body)
	}

	for _, art := range v.Artifacts {
		fmt.Printf("file %s %s\n", art.Kind, art.Path)
	}

	for _, p := range v.Proposals {
		fmt.Printf("proposal %d %s %s\n", p.ID, p.State, p.Path)
	}

	for i := range v.Checks {
		fmt.Println(checkLine(&v.Checks[i]))
	}
}

var discussionLine = regexp.MustCompile(`^- discussion (\S+)`)

// printThreads prints every thread of each ended team review whole, each with the reply a post step posted to it.
func printThreads(steps []tracker.Step) {
	for k := range steps {
		st := &steps[k]
		if st.Step != tracker.StepTeamReview || st.Result != tracker.ResThreads {
			continue
		}

		fmt.Printf("team review, attempt %d round %d:\n", st.Attempt, st.Round)

		posted := postedReplies(steps[k+1:])

		for line := range strings.SplitSeq(st.Output.Report, "\n") {
			m := discussionLine.FindStringSubmatch(line)
			if m == nil {
				continue
			}

			fmt.Println(line)

			if body, ok := posted[m[1]]; ok {
				fmt.Println("  reply: " + strings.ReplaceAll(body, "\n", "\n    "))
			}
		}
	}
}

// postedReplies are the replies the post steps up to the next team review posted, by discussion, each once.
func postedReplies(steps []tracker.Step) map[string]string {
	out := map[string]string{}

	for k := range steps {
		st := &steps[k]
		if st.Step == tracker.StepTeamReview {
			break
		}

		if st.Step != tracker.StepPost {
			continue
		}

		for _, r := range st.Output.Replies {
			if _, seen := out[r.Thread]; !seen && !r.Skip && r.Body != "" {
				out[r.Thread] = r.Body
			}
		}
	}

	return out
}

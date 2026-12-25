package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/app"
	"patrol/internal/card"
	"patrol/internal/contract"
	"patrol/internal/instruction"
	"patrol/internal/patrol"
	"patrol/internal/session"
	"patrol/internal/taskitem"
	"patrol/internal/tasks"
	"patrol/internal/tasktracker"
	"patrol/internal/tracker"
)

const (
	maxSetText  = 80
	journalTail = 10
	cmdRestart  = "restart"
)

// TaskCmd is `patrol task`.
type TaskCmd struct {
	Start   TaskStart   `cmd:"" write:"" help:"runs the planner headless, a new conversation that reads the card"`
	Ask     TaskAsk     `cmd:"" write:"" help:"the planner's question to the user, with its options, in Your move; waits up to 9 minutes and prints the answer or note that arrives"`
	New     TaskNew     `cmd:"" write:"" help:"creates the card from Jira (exit 3: not my task), or from TITLE for NOTASK-<slug>"`
	Set     TaskSet     `cmd:"" write:"" help:"changes a card header field: title status epic epic-title links merged ship (auto|gate); jira-synced records that the Jira description follows the card's Scope; check and task show warn until the next"`
	Clear   TaskClear   `cmd:"" write:"" help:"clears the planner's context at its turn end and reruns /task-start"`
	Stop    TaskStop    `cmd:"" write:"" help:"has the part steps, then the planner, end at their turn end"`
	Restart TaskRestart `cmd:"" write:"" help:"stop, then starts the task anew"`
	Purge   TaskPurge   `cmd:"" write:"" help:"ends the sessions and purges a finished task entirely"`
	Release TaskRelease `cmd:"" write:"" help:"moves a finished task's Jira issue to the released status; patrol then purges it"`
	Show    TaskShow    `cmd:"" help:"stage with whose move it is and what ends it, sessions, repo rows, last events"`
	Resume  TaskResume  `cmd:"" write:"" help:"files the key's branches and MRs missing from the card as parts and commits the card, then prints task show, the card, check and mr, for a resuming planner"`
	Sync    TaskSync    `cmd:"" write:"" help:"recomputes every task's stage from its design and parts now, without waiting for patrol's MRs job; prints the tasks that moved"`
	Log     TaskLog     `cmd:"" help:"prints the task's last N journal events"`
	Share   TaskShare   `cmd:"" write:"" help:"hands the user files (a screenshot, a mockup, a report) in the task page's Activity"`
	Design  TaskDesign  `cmd:"" write:"" help:"checks the parts in -f _work/tasks/KEY/design.json and stores them as the design the user approves on the page; a part's repo may be a unique path suffix"`
	Item    TaskItemCmd `cmd:"" help:"the task's Next checklist: add a Next item, close it as done or dropped, list them"`
}

// taskChatHandover journals the result, commits the card, keeps the text for the planner's next run; it returns the chat's closer.
func taskChatHandover(ctx context.Context, a *app.App, s *session.Session, text string) (func() error, error) {
	result, question := splitChatQuestion(text)

	if question != "" {
		if err := contract.CheckQuestion(question); err != nil {
			return nil, exitError{err, exitUsage}
		}

		open, err := a.Tasks.HasOpenAsk(ctx, s.Task)
		if err != nil {
			return nil, err
		}

		if open {
			return nil, exitError{fmt.Errorf("%s has a question open: end the result without a Question: section", s.Task), exitUsage}
		}
	}

	if err := a.Tasks.ChatDone(ctx, s.Task, result); err != nil {
		return nil, err
	}

	if question != "" {
		if _, err := a.Tasks.AskFromChat(ctx, s.Task, question); err != nil {
			return nil, err
		}
	}

	fmt.Println("saved: patrol closes this chat in a few seconds")

	return func() error { return session.StopLater(s.Name, s.StartedAt, a.Sessions.CloseDelay()) }, nil
}

const (
	// askWait is how long `task ask` waits for the user; it stays under the Bash tool's ten-minute ceiling.
	// A Mac sleep across the tenth minute still sends the command to the background.
	askWait = 9 * time.Minute
	askPoll = 2 * time.Second
)

// TaskAsk is `task ask`.
type TaskAsk struct {
	Key  TaskKey `arg:"" help:"task key"`
	File string  `short:"f" optional:"" placeholder:"FILE" help:"the question, {\"question\": TEXT, \"options\": [{\"key\": K, \"label\": L}…]}, a path from the current directory inside _work/; without it, waits on the question already open"`
}

// Run asks the user the question and waits for the answer or any note, which it prints.
func (c *TaskAsk) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	key := string(c.Key)

	if c.File != "" {
		if serr := storeAsk(k.Context, a, key, c.File); serr != nil {
			return serr
		}
	}

	return waitAnswer(k.Context, a.Tasks, key, askWait, askPoll, os.Stdout)
}

// storeAsk reads the question file and stores its question for the task.
func storeAsk(ctx context.Context, a *app.App, key, file string) error {
	raw, err := readWorkFile(a.Paths.Work, file, "question file")
	if err != nil {
		return err
	}

	var in struct {
		Question string `json:"question"`
		Options  []struct {
			Key   string `json:"key"`
			Label string `json:"label"`
		} `json:"options"`
	}

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()

	if err = dec.Decode(&in); err != nil {
		return exitError{fmt.Errorf("question file: %w", err), exitUsage}
	}

	opts := make([]tracker.Option, len(in.Options))
	for i, o := range in.Options {
		opts[i] = tracker.Option{Key: o.Key, Label: o.Label}
	}

	_, err = a.Tasks.Ask(ctx, key, in.Question, opts)
	if errors.Is(err, tasks.ErrAskInput) || errors.Is(err, tasks.ErrNoTask) {
		return exitError{err, exitUsage}
	}

	return err
}

// waitAnswer prints the user's messages that reach the task's planner while it waits, or what to do when none does.
func waitAnswer(ctx context.Context, t *tasks.Tasks, key string, wait, poll time.Duration, w io.Writer) error {
	events, end, err := t.Wait(ctx, key, wait, poll)
	if err != nil {
		return err
	}

	switch end {
	case tasks.WaitMessages:
		for _, e := range events {
			_, _ = fmt.Fprintf(w, "- %s user: %s\n", time.Unix(e.At, 0).Format("15:04"), e.Text)
		}
	case tasks.WaitWind:
		_, _ = fmt.Fprintln(w, "Stop: end your turn now.")
	case tasks.WaitNoAsk:
		_, _ = fmt.Fprintln(w, "No question is open: go on with your work.")
	case tasks.WaitTimeout:
		_, _ = fmt.Fprintln(w, "No answer yet: end your turn; the answer starts your next run.")
	}

	return nil
}

// TaskDesign is `task design`.
type TaskDesign struct {
	Key  TaskKey `arg:"" help:"task key"`
	File string  `short:"f" required:"" placeholder:"FILE" help:"the design, {\"parts\": [spec…]} for a task or {\"tasks\": [{name, summary, description, after}…]} for an epic, a path from the current directory inside _work/"`
}

// Run checks the design and stores it pending.
func (c *TaskDesign) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	raw, err := readWorkFile(a.Paths.Work, c.File, "design file")
	if err != nil {
		return err
	}

	d, err := tasks.ParseDesign(raw)
	if err != nil {
		return exitError{err, exitUsage}
	}

	key := string(c.Key)

	if len(d.Tasks) > 0 {
		err = a.Tasks.ProposeEpicDesign(k.Context, key, d)
		if errors.Is(err, tasks.ErrDesign) {
			return exitError{err, exitUsage}
		}

		if err == nil {
			fmt.Printf("pending design of %s: %d tasks\n", key, len(d.Tasks))
		}

		return err
	}

	if err = resolveDesign(a, d); err != nil {
		return exitError{err, exitUsage}
	}

	if err = checkTaken(k.Context, a, key, d); err != nil {
		return exitError{err, exitUsage}
	}

	diff, err := a.Tasks.ProposeDesign(k.Context, key, d)
	if errors.Is(err, tasks.ErrDesign) {
		return exitError{err, exitUsage}
	}

	switch {
	case err != nil:
	case diff.Empty():
		fmt.Printf("pending design of %s withdrawn: it changes no part\n", key)
	default:
		fmt.Printf("design of %s waits for the user's approval on the page: %s\n", key, diff.String())
	}

	return err
}

// resolveUI sets the part's released UI to its full path and refuses one kind.devkube.hosts does not put on the part's repo.
func resolveUI(a *app.App, s *tracker.PartSpec) error {
	if s.UI == "" {
		return nil
	}

	path, err := resolveRepo(a, s.UI)
	if err != nil {
		return fmt.Errorf("part %s ui: %w", s.Name, err)
	}

	noteExpanded(s.UI, path)
	s.UI = path

	if h, ok := a.Devkube.Hosts[path]; !ok || h.Repo != s.Repo {
		return fmt.Errorf("%w: part %s ui: kind.devkube.hosts has no entry for %s with the host repo %s", errUsage, s.Name, path, s.Repo)
	}

	return nil
}

// resolveDesign sets each part's repo and ui to its full path, then rechecks the specs for a branch named by two spellings.
func resolveDesign(a *app.App, d *tasks.Design) error {
	for k := range d.Parts {
		s := &d.Parts[k]

		path, err := resolveRepo(a, s.Repo)
		if err != nil {
			return fmt.Errorf("part %s: %w", s.Name, err)
		}

		noteExpanded(s.Repo, path)
		s.Repo = path

		if err := resolveUI(a, s); err != nil {
			return err
		}
	}

	return a.Tracker.CheckSpecs(d.Parts)
}

// checkTaken refuses an instruction a part carries that its repo cannot take for the task.
func checkTaken(ctx context.Context, a *app.App, key string, d *tasks.Design) error {
	for k := range d.Parts {
		s := &d.Parts[k]

		for _, id := range s.Instructions {
			x, err := a.Instructions.Get(ctx, id)
			if err != nil {
				return fmt.Errorf("part %s: %w", s.Name, err)
			}

			i := slices.IndexFunc(x.Marks, func(m instruction.Mark) bool { return m.Repo == s.Repo })

			switch {
			case !x.Live():
				return fmt.Errorf("part %s: instruction %d is %s", s.Name, id, x.State)
			case !a.Instructions.IsRequest(&x):
				return fmt.Errorf("part %s: instruction %d: %w", s.Name, id, instruction.ErrNotRequest)
			case i < 0 || x.Marks[i].DoneAt != 0:
				return fmt.Errorf("part %s: instruction %d is not open in %s", s.Name, id, s.Repo)
			case x.Marks[i].Task != "" && x.Marks[i].Task != key:
				return fmt.Errorf("part %s: instruction %d is taken by %s", s.Name, id, x.Marks[i].Task)
			}
		}
	}

	return nil
}

// TaskStart is `task start`.
type TaskStart struct {
	Key         TaskKey  `arg:"" help:"task key"`
	Description []string `arg:"" optional:"" name:"description" help:"what to do, for a new task"`
}

// Run starts the task's planner.
func (c *TaskStart) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	if err := patrol.CheckReady(k.Context, a.DB, a.Manifest.OfItem(tracker.KindPart)); err != nil {
		return err
	}

	return a.Tasks.Start(k.Context, string(c.Key), strings.Join(c.Description, " "))
}

// TaskNew is `task new`.
type TaskNew struct {
	Key   TaskKey  `arg:"" help:"task key"`
	Title []string `arg:"" optional:"" name:"title" help:"the title of a NOTASK-<slug> card"`
}

// Run creates the card.
func (c *TaskNew) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	err = patrol.CheckReady(k.Context, a.DB, a.Manifest.OfItem(tracker.KindPart))
	if err != nil {
		return err
	}

	d, adopted, err := a.Tasks.NewCard(k.Context, string(c.Key), strings.Join(c.Title, " "))
	if err == nil && d != nil {
		fmt.Printf("%s [%s] %s — %s\n", d.Key, d.Type, d.Status, d.Summary)
	}

	if err == nil {
		printAdopted(adopted)
	}

	if errors.Is(err, tasktracker.ErrNotMine) {
		return exitError{err, exitNotMine}
	}

	return err
}

func printAdopted(list []tasks.Adopted) {
	for _, r := range list {
		fmt.Println(strings.TrimSpace("adopted " + r.Repo + " " + r.Branch + " " + r.State + " " + r.URL))
	}
}

// TaskSet is `task set`.
type TaskSet struct {
	Key   TaskKey `arg:"" help:"task key"`
	Field string  `arg:"" help:"header field, or jira-synced"`
	Value *string `arg:"" optional:"" help:"new value; empty clears the field"`
}

// Run changes the field.
func (c *TaskSet) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	key := string(c.Key)

	switch {
	case c.Value == nil && c.Field == "jira-synced":
		if err := a.Tasks.Written(key); err != nil {
			return err
		}

		if err := a.Cards.JiraSynced(k.Context, key); err != nil {
			return err
		}

		return a.Tasks.Log(k.Context, key, "jira", "description synced")
	case c.Value == nil:
		return fmt.Errorf("%w: task set KEY FIELD VALUE", errUsage)
	}

	if err := a.Cards.Set(k.Context, key, c.Field, *c.Value); err != nil {
		return err
	}

	_ = a.Tasks.LogAs(k.Context, key, "card", k.caller().actor(), setText(c.Field, *c.Value))

	return nil
}

func setText(field, value string) string {
	switch {
	case value == "":
		return "cleared " + field
	case field == "merged":
		return "marked merged"
	case field == "ship":
		return "set ship " + value
	}

	if r := []rune(value); len(r) > maxSetText {
		value = string(r[:maxSetText]) + "…"
	}

	return "set " + field + " " + strconv.Quote(value)
}

// TaskClear is `task clear`.
type TaskClear struct {
	Key TaskKey `arg:"" help:"task key"`
}

// Run clears the planner's context at its turn end.
func (c *TaskClear) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	now, err := a.Tasks.Clear(k.Context, string(c.Key))
	if err == nil {
		fmt.Println(session.ClearText(now))
	}

	return err
}

// TaskStop is `task stop`.
type TaskStop struct {
	Key TaskKey `arg:"" help:"task key"`
}

// Run stops the task.
func (c *TaskStop) Run(k *Ctx) error { return taskStop(k, "stop", string(c.Key)) }

// TaskRestart is `task restart`.
type TaskRestart struct {
	Key TaskKey `arg:"" help:"task key"`
}

// Run restarts the task.
func (c *TaskRestart) Run(k *Ctx) error { return taskStop(k, cmdRestart, string(c.Key)) }

func taskStop(k *Ctx, cmd, key string) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	if cmd == cmdRestart {
		if err := patrol.CheckReady(k.Context, a.DB, a.Manifest.OfItem(tracker.KindPart)); err != nil {
			return err
		}
	}

	// The stop waits for the calling session's own turn to end, so it runs on in the background.
	if s, serr := a.Sessions.Get(k.Context, os.Getenv(session.Env)); serr == nil && s != nil && s.Task == key {
		fmt.Printf("%s %s runs in the background: it ends this session after this turn\n", cmd, key)

		return detach("task", cmd, key)
	}

	if cmd == cmdRestart {
		return a.Tasks.Restart(k.Context, key)
	}

	return stopTask(k.Context, a, key, os.Getenv(session.Env) == "")
}

// stopTask: the user's stop, as the page's, keeps a waiting note from starting the planner on call.
func stopTask(ctx context.Context, a *app.App, key string, byUser bool) error {
	if byUser {
		if err := a.Tasks.SetRun(ctx, key, tracker.RunStop, userSender); err != nil && !errors.Is(err, tasks.ErrNoTask) {
			return err
		}
	}

	return a.Tasks.Stop(ctx, key)
}

// TaskPurge is `task purge`.
type TaskPurge struct {
	Key    TaskKey `arg:"" help:"task key"`
	KeepMR bool    `name:"keep-mr" help:"leave an open MR and its remote branch to the forge"`
}

// Run purges the task.
func (c *TaskPurge) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	return a.Tasks.Purge(k.Context, string(c.Key), c.KeepMR, true)
}

// TaskRelease is `task release`.
type TaskRelease struct {
	Key TaskKey `arg:"" help:"task key"`
}

// Run releases the issue.
func (c *TaskRelease) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	return a.Tasks.Release(k.Context, string(c.Key))
}

// TaskShow is `task show`.
type TaskShow struct {
	Key TaskKey `arg:"" help:"task key"`
}

// Run prints where the task stands.
func (c *TaskShow) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	return showTask(k.Context, a, string(c.Key))
}

// TaskResume is `task resume`.
type TaskResume struct {
	Key TaskKey `arg:"" help:"task key"`
}

// Run files the key's branches and MRs missing from the card as parts, commits the card and prints what a resuming the planner reads.
func (c *TaskResume) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	return resumeTask(k.Context, a, string(c.Key))
}

// TaskSync is `task sync`.
type TaskSync struct{}

// Run recomputes every stage now and prints the tasks that moved.
func (c *TaskSync) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	before, err := a.Tasks.StageMap(k.Context)
	if err != nil {
		return err
	}

	if serr := a.Tasks.SyncStages(k.Context); serr != nil {
		return serr
	}

	after, err := a.Tasks.StageMap(k.Context)
	if err != nil {
		return err
	}

	for _, key := range slices.Sorted(maps.Keys(after)) {
		if was := cmp.Or(before[key], tasks.StageResearch); was != after[key] {
			fmt.Printf("%s: %s → %s\n", key, was, after[key])
		}
	}

	return nil
}

// TaskLog is `task log`.
type TaskLog struct {
	Key TaskKey `arg:"" help:"task key"`
	N   int     `arg:"" optional:"" default:"20" help:"how many events"`
}

// Run prints the journal tail.
func (c *TaskLog) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	events, err := a.Tasks.Journal(k.Context, string(c.Key), c.N)
	if err != nil {
		return err
	}

	for _, e := range events {
		fmt.Printf("%s %-8s %s\n", time.Unix(e.At, 0).Format("01-02 15:04"), e.Kind, e.Text)
	}

	return nil
}

// TaskShare is `task share`.
type TaskShare struct {
	Key   TaskKey  `arg:"" help:"task key"`
	Text  string   `short:"m" help:"a note shown with the files"`
	Files []string `arg:"" optional:"" name:"file" help:"files inside _work/ to hand over"`
}

// Run hands the files to the user.
func (c *TaskShare) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	if len(c.Files) == 0 && c.Text == "" {
		return fmt.Errorf("%w: task share KEY [-m TEXT] FILE…", errUsage)
	}

	blobs := make([]tasks.SharedBlob, 0, len(c.Files))

	for _, f := range c.Files {
		info, serr := os.Stat(f)
		if serr != nil {
			return fmt.Errorf("share: %w", serr)
		}

		if info.Size() > tasks.MaxShared {
			return fmt.Errorf("%w: %s is over %d MB", tasks.ErrShared, f, tasks.MaxSharedMB)
		}

		data, rerr := readWorkFile(a.Paths.Work, f, "shared file")
		if rerr != nil {
			return rerr
		}

		blobs = append(blobs, tasks.SharedBlob{Name: filepath.Base(f), Data: data})
	}

	key := string(c.Key)

	names, err := a.Tasks.Share(k.Context, key, tasks.WhoPlanner, c.Text, blobs)
	for _, n := range names {
		fmt.Println(filepath.Join(a.Paths.Cards(), key, tasks.SharedDir, n))
	}

	return err
}

// TasksCmd is `patrol tasks`.
type TasksCmd struct {
	Jira *string `arg:"" optional:"" enum:"jira" help:"refresh the cached issues first"`
}

// Run prints the task list.
func (c *TasksCmd) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	if c.Jira != nil {
		if rerr := a.Tasks.RefreshJira(k.Context); rerr != nil {
			return rerr
		}
	}

	list, err := a.Tasks.List(k.Context)
	if err != nil {
		return err
	}

	return printLines(list)
}

// EpicCmd is `patrol epic`.
type EpicCmd struct {
	Sync EpicSync `cmd:"" write:"" help:"rewrites the epic card's Tasks table from Jira: every child with its assignee, status and blockers, keeping the notes"`
}

// EpicSync is `epic sync`.
type EpicSync struct {
	Epic TaskKey `arg:"" help:"epic key"`
}

// Run syncs the epic card.
func (c *EpicSync) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	summary, err := a.Tasks.SyncEpic(k.Context, string(c.Epic))
	if err != nil {
		return err
	}

	fmt.Println(summary)

	return nil
}

// CheckCmd is `patrol check`.
type CheckCmd struct {
	Key TaskKey `arg:"" optional:"" help:"task key; all cards without it"`
}

// Run validates the cards.
func (c *CheckCmd) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	key := string(c.Key)

	err = checkIssues(k.Context, a, key)
	if key != "" {
		if stage, serr := a.Tasks.Stage(k.Context, key); serr == nil {
			printHolds(releaseHolds(k.Context, a, key, stage))
		}
	}

	return err
}

func checkIssues(ctx context.Context, a *app.App, key string) error {
	issues, err := a.Tasks.Check(ctx, key)
	if err != nil {
		return err
	}

	if len(issues) == 0 {
		fmt.Println("ok")

		return nil
	}

	failed := false

	for _, i := range issues {
		fmt.Printf("%-14s %-5s %s %s\n", i.Key, i.Level, i.What, i.Detail)
		failed = failed || i.Level == "error"
	}

	if failed {
		return exitError{errors.New("errors found"), 1}
	}

	return nil
}

// releaseHolds is why a task in release or done cannot be released.
func releaseHolds(ctx context.Context, a *app.App, key, stage string) []string {
	if card.IsNoTask(key) || stage != tasks.StageRelease && stage != tasks.StageDone {
		return nil
	}

	why, err := a.Tasks.ReleaseBlockers(ctx, key)
	if err != nil {
		fmt.Fprintln(os.Stderr, "hold: cannot list:", err)

		return nil
	}

	return why
}

func printHolds(holds []string) {
	for _, w := range holds {
		fmt.Println("hold:", w)
	}
}

// moveText is the stage's move and until lines; a held done task is offered no release.
func moveText(stage string, holds []string) string {
	if stage == tasks.StageDone && len(holds) > 0 {
		return "move: patrol — the task stays in work while a hold line below stands; the user ticks or drops its open " +
			"Next items\nuntil: the hold lines clear"
	}

	return tasks.StepText(stage)
}

// showTask is where the task stands: stage, sessions, every part by the name `after` takes, and the last events.
func showTask(ctx context.Context, a *app.App, key string) error {
	stage, err := a.Tasks.Stage(ctx, key)
	if err != nil {
		return err
	}

	fmt.Printf("stage: %s\n", stage)

	holds := releaseHolds(ctx, a, key, stage)

	if step := moveText(stage, holds); step != "" {
		fmt.Println(step)
	}

	c, cardErr := a.Cards.Read(ctx, key)
	if cardErr == nil && a.Cards.JiraDrift(&c) {
		fmt.Println("jira: Scope changed since Jira sync; offer the description at the next gate, then task set jira-synced")
	}

	printHolds(holds)

	err = printTaskSessions(ctx, a, key)
	if err != nil {
		return err
	}

	err = printOpenItems(ctx, a, key)
	if err != nil {
		return err
	}

	parts, err := a.Tracker.Parts(ctx, key)
	if err != nil {
		return err
	}

	for i := range parts {
		p := &parts[i]
		fmt.Println(strings.TrimSpace(fmt.Sprintf("part %s #%d %s %s %s %s", p.Name, p.ID, p.State, p.Repo, p.Branch, p.MR)))
	}

	events, err := a.Tasks.Journal(ctx, key, journalTail)
	for _, e := range events {
		fmt.Printf("%s %-8s %s\n", time.Unix(e.At, 0).Format("01-02 15:04"), e.Kind, e.Text)
	}

	return err
}

func printOpenItems(ctx context.Context, a *app.App, key string) error {
	items, err := a.Tasks.Items(ctx, key)
	if err != nil {
		return err
	}

	for i := range items {
		if items[i].State == taskitem.StateOpen {
			fmt.Println("Next item " + itemLine(&items[i]))
		}
	}

	return nil
}

func printTaskSessions(ctx context.Context, a *app.App, key string) error {
	list, err := a.Sessions.List(ctx, `task_key = ?`, key)
	if err != nil {
		return err
	}

	for i := range list {
		s := &list[i]

		state := string(s.State)
		if s.State == session.StateRunning && !s.Alive() {
			state = "exited"
		}

		fmt.Printf("session %s %s %s\n", s.Kind, s.Name, state)
	}

	return nil
}

// resumeTask adopts the key's missing branches and MRs, then prints what a resuming the planner reads: task show, the card, check and mr; a failing section reports and goes on.
func resumeTask(ctx context.Context, a *app.App, key string) error {
	printAdopted(a.Tasks.Adopt(ctx, key))

	if err := showTask(ctx, a, key); err != nil {
		return err
	}

	runSections(os.Stdout, []section{
		{"card", func() error {
			b, err := os.ReadFile(a.Cards.File(key))
			fmt.Print(string(b))

			if err != nil {
				return fmt.Errorf("read card: %w", err)
			}

			return nil
		}},
		{"check", func() error { return checkIssues(ctx, a, key) }},
		{"mr", func() error { return printTaskMRs(ctx, a, key) }},
	})

	return nil
}

type section struct {
	name string
	run  func() error
}

func runSections(w io.Writer, list []section) {
	for _, sec := range list {
		fmt.Fprintln(w, "== "+sec.name)

		if err := sec.run(); err != nil {
			fmt.Fprintln(w, "error:", err)
		}
	}
}

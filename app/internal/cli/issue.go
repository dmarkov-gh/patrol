package cli

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"patrol/internal/app"
	"patrol/internal/issueflow"
	"patrol/internal/patrol"
	"patrol/internal/preview"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

const (
	maxImages  = 6
	kiloTokens = 1000
)

var errImages = errors.New("at most 6 images")

// IssueCmd runs the steward's issues: filing, reading and the conversation.
type IssueCmd struct {
	List      IssueList      `cmd:"" default:"withargs" help:"open issues (every one with all, settled ones with closed), by id: #ID kind state size title; --since ID keeps ids from ID, --last N the N newest"`
	Add       IssueAdd       `cmd:"" write:"" help:"files an issue with this repo itself for the steward; KIND bug|friction (default)|permission|knowledge|security; IMAGE a png or jpeg, a path from the current directory inside _work/, up to 6"`
	Show      IssueShow      `cmd:"" help:"an issue with its groom, steps, asks, conversation and files"`
	Watch     IssueWatch     `cmd:"" help:"a read-only summary of the issue queue: intake, rejected accounts, open asks, counts, what works and what needs attention"`
	Find      IssueFind      `cmd:"" help:"issues, settled too, whose title, body, groom or triage wontfix report holds every WORD, any case"`
	Overlap   IssueOverlap   `cmd:"" help:"other open issues, landed ones aside, whose planned or groomed files meet PATH…, the issue's own files by default; a dir ends in /"`
	Groups    IssueGroups    `cmd:"" help:"groups of small groomed untaken issues sharing files, the one to merge into first in each; nothing when there is none"`
	Merge     IssueMerge     `cmd:"" write:"" help:"closes the issue into another"`
	Comment   IssueComment   `cmd:"" write:"" help:"adds to the issue's conversation; a user comment no reply answers stops the flow for the steward"`
	Retry     IssueRetry     `cmd:"" write:"" help:"reruns STEP (default code) in the issue's worktree, its rounds counted anew"`
	Close     IssueClose     `cmd:"" write:"" help:"settles an open issue as wontfix"`
	Stop      IssueStop      `cmd:"" write:"" help:"stops the issue in any open state, its step and asks too; it waits for item resume; refused in a session"`
	Accept    IssueAccept    `cmd:"" write:"" help:"Skip to Land: review and design stop, their findings go to a new issue, checks still run; refused in a session"`
	Level     IssueLevel     `cmd:"" write:"" help:"sets the issue's queue level as yours, which no agent changes; refused in a session"`
	Skip      IssueSkip      `cmd:"" write:"" help:"skips the issue's design or review check with a reason; refused in a session"`
	DropDep   IssueDropDep   `cmd:"" write:"" name:"drop-dep" help:"drops a dep that is wontfix, merged, missing or closes a dep cycle from a waiting issue's groom, or from its filed deps and wait when it has no groom, with a reason; refused in a session"`
	VerifyDep IssueVerifyDep `cmd:"" write:"" name:"verify-dep" help:"marks a dep of a groomed or waiting issue verified: it releases the issue only once done, not on land"`
	Staffing  IssueStaffing  `cmd:"" help:"done issues by the tier each staffed role ran at, size and what they took, per issue"`
	Controls  IssueControls  `cmd:"" help:"who may do what to an issue: the user, the steward, its author and patrol, with the page commands, verbs and steward actions"`
}

// IssueVerifyDep is `issue verify-dep`: the issue needs the dep's live result, so only done releases it.
type IssueVerifyDep struct {
	ID  IssueID `arg:"" help:"issue"`
	Dep IssueID `arg:"" help:"its dep"`
}

// Run marks the dep verified.
func (c *IssueVerifyDep) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	if cerr := checkKind(k.Context, a.Tracker, int64(c.ID), tracker.KindIssue); cerr != nil {
		return cerr
	}

	if err = a.Tracker.VerifyDep(k.Context, int64(c.ID), int64(c.Dep), k.caller().actor()); err != nil {
		return issueExit(err)
	}

	fmt.Printf("#%d dep #%d verified\n", c.ID, c.Dep)

	return nil
}

// IssueDropDep is `issue drop-dep`: a closed dep or one that closes a cycle leaves a waiting issue's groom, or its filed deps without one.
type IssueDropDep struct {
	ID     IssueID  `arg:"" help:"issue"`
	Dep    IssueID  `arg:"" help:"its dep that is wontfix, merged, missing or closes a dep cycle"`
	Reason []string `arg:"" help:"why"`
}

// Run drops the dep.
func (c *IssueDropDep) Run(k *Ctx) error {
	if err := controlBy("drop-dep"); err != nil {
		return err
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	if cerr := checkKind(k.Context, a.Tracker, int64(c.ID), tracker.KindIssue); cerr != nil {
		return cerr
	}

	if err = a.Tracker.DropDep(k.Context, int64(c.ID), int64(c.Dep), tracker.AuthorUser, strings.Join(c.Reason, " ")); err != nil {
		return issueExit(err)
	}

	fmt.Printf("#%d dep #%d dropped\n", c.ID, c.Dep)

	return nil
}

// IssueList is `issue list`.
type IssueList struct {
	Filter *string `arg:"" optional:"" enum:"all,closed" help:"all: every issue; closed: the settled ones"`
	Since  IssueID `placeholder:"ID" help:"only issues with this id or a higher one"`
	Last   uint    `placeholder:"N" help:"only the N newest of the issues the other filters keep"`
}

// Run prints the issues.
func (c *IssueList) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	return issueExit(listIssues(k.Context, a, cmp.Or(deref(c.Filter), "open"), c.Since, c.Last))
}

func listIssues(ctx context.Context, a *app.App, name string, since IssueID, last uint) error {
	filter, err := tracker.IssueFilter(name)
	if err != nil {
		return err
	}

	filter.Since = int64(since)

	list, err := a.Tracker.List(ctx, filter)
	if err != nil {
		return err
	}

	if last > 0 && uint(len(list)) > last {
		list = list[uint(len(list))-last:]
	}

	for k := range list {
		fmt.Println(issueLine(&list[k]))
	}

	return nil
}

// IssueAdd is `issue add`: the first line of the text is the title, the rest its body.
type IssueAdd struct {
	Kind    string   `short:"k" enum:"bug,friction,permission,knowledge,security" default:"friction" help:"the kind of issue"`
	Task    TaskKey  `short:"t" placeholder:"KEY" help:"file it under this task"`
	Images  []string `short:"i" sep:"none" placeholder:"IMAGE" help:"a png or jpeg, a path from the current directory inside _work/; repeat for more, up to 6"`
	Parent  IssueID  `placeholder:"ID" help:"file it as a child of this issue"`
	Level   string   `placeholder:"LEVEL" help:"its queue level: yours outside a session, else a proposal the steward may change; the steward's instructions (instruction list) say which"`
	Approve []string `sep:"none" placeholder:"BIND:BY" help:"BY approves the work so far at BIND before the issue goes on: after:groom or before:STEP, BY user or an agent, as after:groom:user; repeat for more"`

	Message
}

// Run files the issue.
func (c *IssueAdd) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	return issueExit(c.run(k.Context, a, k.caller()))
}

// newItem is the issue the flags file, before its text and origin.
func (c *IssueAdd) newItem() (tracker.NewItem, error) {
	n := tracker.NewItem{Category: tracker.Category(c.Kind), Origin: tracker.OriginUser}
	if c.Task != "" {
		n.Origin = "task:" + string(c.Task)
	}

	approvals, err := tracker.ParseApprovals(c.Approve)
	n.Approvals = approvals

	return n, err
}

func (c *IssueAdd) run(ctx context.Context, a *app.App, who caller) error {
	n, err := c.newItem()
	if err != nil {
		return err
	}

	if perr := c.checkParent(ctx, a, &n); perr != nil {
		return perr
	}

	images, err := readImages(a.Paths.Work, c.Images)
	if err != nil {
		return err
	}

	text, err := c.required(a.Paths.Work)
	if err != nil {
		return err
	}

	if oerr := c.origin(ctx, a, who, &n); oerr != nil {
		return oerr
	}

	n.Title, n.Body, _ = strings.Cut(strings.TrimSpace(text), "\n")

	id, err := a.Tracker.File(ctx, &n)
	if err != nil {
		return err
	}

	if key, ok := strings.CutPrefix(n.Origin, "task:"); ok {
		_ = a.Tasks.LogAs(ctx, key, "steward", who.actor(), fmt.Sprintf("filed #%d: %s", id, n.Title))
	}

	for _, img := range images {
		if aerr := attach(ctx, a, id, tracker.ArtShot, img); aerr != nil {
			return aerr
		}
	}

	fmt.Printf("filed #%d for the steward\n", id)

	return nil
}

// origin fills n's origin and its --level.
func (c *IssueAdd) origin(ctx context.Context, a *app.App, who caller, n *tracker.NewItem) error {
	if err := issueOrigin(ctx, a, who, n); err != nil {
		return err
	}

	return c.level(a, who, n)
}

// level puts --level on n: the user's outside a session, else the session's proposal, which a level the issues
// section keeps from creators refuses.
func (c *IssueAdd) level(a *app.App, who caller, n *tracker.NewItem) error {
	if c.Level == "" {
		return nil
	}

	levels, err := patrol.ReadIssues(a.Manifest, a.Config)
	if err != nil {
		return err
	}

	by := cmp.Or(who.session, tracker.AuthorUser)

	switch {
	case !levels.Known(c.Level):
		return fmt.Errorf("%w %q: one of %s", issueflow.ErrLevel, c.Level, strings.Join(levels.Names(), ", "))
	case by != tracker.AuthorUser && !levels.Proposable(c.Level):
		return fmt.Errorf("%w: only the user and the steward set %s", issueflow.ErrLevel, c.Level)
	}

	n.Level, n.LevelBy = c.Level, by

	return nil
}

func (c *IssueAdd) checkParent(ctx context.Context, a *app.App, n *tracker.NewItem) error {
	if c.Parent == 0 {
		return nil
	}

	if err := checkKind(ctx, a.Tracker, int64(c.Parent), tracker.KindIssue); err != nil {
		return err
	}

	n.Parent = int64(c.Parent)

	return nil
}

// readImages reads up to maxImages pictures under the work dir.
func readImages(work string, files []string) ([]upload, error) {
	if len(files) > maxImages {
		return nil, errImages
	}

	images := make([]upload, 0, len(files))

	for _, f := range files {
		img, err := readImage(work, f)
		if err != nil {
			return nil, err
		}

		images = append(images, img)
	}

	return images, nil
}

// IssueFind is `issue find`.
type IssueFind struct {
	Words []string `arg:"" name:"word" help:"words the issue must hold"`
}

// Run prints the issues that hold every word.
func (c *IssueFind) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	list, err := a.Tracker.Find(k.Context, c.Words)
	if err != nil {
		return issueExit(err)
	}

	for i := range list {
		fmt.Println(issueLine(&list[i]))
	}

	return nil
}

// IssueOverlap is `issue overlap`.
type IssueOverlap struct {
	ID    IssueID  `arg:"" help:"issue"`
	Paths []string `arg:"" optional:"" name:"path" help:"repo-relative files, or dirs ending in /"`
}

// Run prints the open issues that share the files.
func (c *IssueOverlap) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	id := int64(c.ID)

	if cerr := checkKind(k.Context, a.Tracker, id, tracker.KindIssue); cerr != nil {
		return cerr
	}

	paths := c.Paths
	if len(paths) == 0 {
		item, gerr := a.Tracker.Get(k.Context, id)
		if gerr != nil {
			return issueExit(gerr)
		}

		steps, serr := a.Tracker.Steps(k.Context, id, 0)
		if serr != nil {
			return issueExit(serr)
		}

		paths = tracker.PlannedPaths(steps, item.Files)
	}

	matches, common, err := a.Tracker.Overlaps(k.Context, id, paths)
	if err != nil {
		return issueExit(err)
	}

	fmt.Println(cmp.Or(tracker.OverlapText(matches, common), "no open issue shares these files"))

	return nil
}

// IssueGroups is `issue groups`.
type IssueGroups struct{}

// Run prints the groups, nothing when there is none.
func (c *IssueGroups) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	levels, err := patrol.ReadIssues(a.Manifest, a.Config)
	if err != nil {
		return err
	}

	groups, err := a.Tracker.Groups(k.Context, issueflow.GroupLevels(levels))
	if err != nil {
		return issueExit(err)
	}

	if text := tracker.GroupsText(groups); text != "" {
		fmt.Println(text)
	}

	return nil
}

// IssueShow is `issue show`; each issue prints with its documents, steps, asks, conversation and files.
type IssueShow struct {
	ShowArgs
}

// Run prints the issues.
func (c *IssueShow) Run(k *Ctx) error {
	return showItems(k, tracker.KindIssue, c.ShowArgs)
}

// IssueMerge is `issue merge`.
type IssueMerge struct {
	ID   IssueID `arg:"" help:"issue to close"`
	Into IssueID `arg:"" help:"issue that covers it"`
}

// Run merges the issue.
func (c *IssueMerge) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	for _, id := range []IssueID{c.ID, c.Into} {
		if cerr := checkKind(k.Context, a.Tracker, int64(id), tracker.KindIssue); cerr != nil {
			return cerr
		}
	}

	if merr := issueRunner(a).Merge(k.Context, int64(c.ID), int64(c.Into), actorOf(k.caller(), tracker.KindIssue)); merr != nil {
		return issueExit(merr)
	}

	fmt.Printf("#%d merged into #%d\n", c.ID, c.Into)

	return nil
}

// IssueComment is `issue comment`.
type IssueComment struct {
	CommentArgs
}

// Run adds the comment.
func (c *IssueComment) Run(k *Ctx) error {
	return commentItem(k, tracker.KindIssue, &c.CommentArgs)
}

// IssueRetry is `issue retry`: the flow reruns a step of a working issue in its worktree at patrol's next tick.
type IssueRetry struct {
	ID   IssueID `arg:"" help:"issue"`
	Step string  `arg:"" optional:"" default:"code" enum:"triage,groom,plan,mockup,code,review,design,checks" help:"the step; triage of a new issue has the steward take it again, groom has the lead rewrite the card"`
	Note string  `short:"m" placeholder:"TEXT" help:"what the step should know, put in the conversation; the user's waits for the steward's reply"`
}

// Run marks the step for a rerun.
func (c *IssueRetry) Run(k *Ctx) error {
	return retryItem(k, tracker.KindIssue, c.ID, c.Step, c.Note)
}

// IssueClose is `issue close`.
type IssueClose struct {
	ID     IssueID  `arg:"" help:"issue"`
	State  string   `arg:"" enum:"wontfix" help:"how it is settled"`
	Reason []string `arg:"" help:"why"`
}

// Run settles the issue.
func (c *IssueClose) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	if cerr := checkKind(k.Context, a.Tracker, int64(c.ID), tracker.KindIssue); cerr != nil {
		return cerr
	}

	return issueExit(issueRunner(a).Close(k.Context, int64(c.ID), strings.Join(c.Reason, " ")))
}

// issueRunner is the steward's runner, for the commands that settle an issue.
func issueRunner(a *app.App) *issueflow.Runner {
	cfg := &issueflow.Config{Proposals: a.Proposals, LaneHost: preview.LaneHost{Work: a.Paths.Work}}
	if a.Patrol != nil {
		cfg.Asks = openAsks{p: a.Patrol}
	}

	return issueflow.Build(a.Paths, a.Tracker, a.Sessions, cfg)
}

// openAsks reads the issue's open step asks from the loop's patrol and files nothing.
type openAsks struct {
	issueflow.NoAsks

	p *patrol.Patrol
}

func (o openAsks) StepAsks(ctx context.Context, item int64) ([]tracker.StepAsk, error) {
	return o.p.OpenStepAsks(ctx, item)
}

// issueOrigin files the issue under the calling session: its task, or the steward.
func issueOrigin(ctx context.Context, a *app.App, who caller, n *tracker.NewItem) error {
	if who.session == "" {
		return nil
	}

	s, err := a.Sessions.Get(ctx, who.session)
	if err != nil || s == nil {
		return err
	}

	n.Transcript = a.Sessions.Transcript(s)

	switch {
	case s.Kind == session.KindStep:
		n.Origin = tracker.OriginSteward
	case n.Origin == tracker.OriginUser && s.Task != "":
		n.Origin = "task:" + s.Task
	}

	return nil
}

type upload struct {
	name string
	data []byte
}

var errImageType = errors.New("not a png or jpeg")

// readImage reads a png or jpeg under the work dir.
func readImage(work, file string) (upload, error) {
	data, err := readWorkFile(work, file, "image")
	if err != nil {
		return upload{}, err
	}

	if !bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) && !bytes.HasPrefix(data, []byte("\xff\xd8\xff")) {
		return upload{}, exitError{fmt.Errorf("image %s: %w", file, errImageType), exitUsage}
	}

	return upload{name: filepath.Base(file), data: data}, nil
}

// attach stores a file among the issue's files.
func attach(ctx context.Context, a *app.App, id int64, kind string, u upload) error {
	dir := filepath.Join(tracker.ItemDir(a.Paths.Work, id), "files")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("issue files: %w", err)
	}

	dst := filepath.Join(dir, fmt.Sprintf("%d-%s", time.Now().UnixNano(), u.name))
	if err := os.WriteFile(dst, u.data, 0o600); err != nil {
		return fmt.Errorf("issue files: %w", err)
	}

	_, err := a.Tracker.AddArtifact(ctx, &tracker.Artifact{Item: id, Kind: kind, Path: dst, Label: u.name})

	return err
}

// IssueStaffing is `issue staffing`.
type IssueStaffing struct {
	Days int `short:"d" default:"30" help:"issues done in the last DAYS"`
}

// Run prints a line per role, tier and size: issues, then code rounds, review rounds, expert calls and tokens per issue.
func (c *IssueStaffing) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	since := time.Now().AddDate(0, 0, -c.Days).Unix()

	rows, err := a.Tracker.Staffing(k.Context, since)
	if err != nil {
		return err
	}

	for _, r := range rows {
		n := float64(r.Issues)
		fmt.Printf("%-9s %-24s %s  %3d issues · code %.1f · review %.1f · retakes %d · experts %.1f · %dk tokens\n",
			r.Role, r.Tier, cmp.Or(r.Size, "-"), r.Issues, float64(r.CodeRounds)/n, float64(r.ReviewRounds)/n, r.Retakes,
			float64(r.Experts)/n, r.Tokens/r.Issues/kiloTokens)
	}

	return nil
}

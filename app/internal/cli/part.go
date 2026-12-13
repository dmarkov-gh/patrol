package cli

import (
	"fmt"

	"patrol/internal/issueflow"
	"patrol/internal/partflow"
	"patrol/internal/reviewflow"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
)

// PartCmd is `patrol part`: the parts of a task.
type PartCmd struct {
	Show    PartShow    `cmd:"" help:"a part with its steps, asks, conversation and files"`
	Comment PartComment `cmd:"" write:"" help:"adds to the part's conversation; a user comment no reply answers stops the flow for the foreman"`
	Retry   PartRetry   `cmd:"" write:"" help:"reruns STEP (default code) of the part, its rounds counted anew"`
	Link    PartLink    `cmd:"" write:"" help:"files the part of REPO and BRANCH with the MR at URL, for a branch or MR adoption missed; stores no spec"`
	Stop    PartStop    `cmd:"" write:"" help:"stops the part's running step; it waits for item resume; refused in a session"`
	Close   PartClose   `cmd:"" write:"" help:"closes a part with no MR as wontfix: stops its step and removes its worktree with uncommitted edits, the branch stays; refused in a session"`
}

// PartStop is `part stop`: the user's Stop of a part's running step.
type PartStop struct {
	ID IssueID `arg:"" help:"part"`
}

// Run stops the part's step.
func (c *PartStop) Run(k *Ctx) error {
	rn, err := userRunner(k, c.ID, "stops a part")
	if err != nil {
		return err
	}

	if err = rn.StopItem(k.Context, int64(c.ID), ""); err != nil {
		return issueExit(err)
	}

	fmt.Printf("#%d stopped; item resume %d reruns the step\n", c.ID, c.ID)

	return nil
}

// PartClose is `part close`: the user's Close of a part with no MR.
type PartClose struct {
	ID IssueID `arg:"" help:"part"`
}

// Run closes the part.
func (c *PartClose) Run(k *Ctx) error {
	rn, err := userRunner(k, c.ID, "closes a part")
	if err != nil {
		return err
	}

	if err = rn.ClosePart(k.Context, int64(c.ID)); err != nil {
		return issueExit(err)
	}

	fmt.Printf("#%d closed\n", c.ID)

	return nil
}

// userRunner is a runner for the user's own part command; a session is refused.
func userRunner(k *Ctx, id IssueID, what string) (*issueflow.Runner, error) {
	if k.caller().session != "" {
		return nil, exitError{fmt.Errorf("only the user %s: the page, or in your own terminal", what), exitUsage}
	}

	a, err := k.App()
	if err != nil {
		return nil, err
	}

	if cerr := checkKind(k.Context, a.Tracker, int64(id), tracker.KindPart); cerr != nil {
		return nil, cerr
	}

	return issueflow.Build(a.Paths, a.Tracker, a.Sessions, &issueflow.Config{Proposals: a.Proposals,
		Part: partflow.Deps{Worktrees: a.Tasks}, Review: reviewflow.Deps{Reviewer: a.Reviews}}), nil
}

// PartLink is `part link`.
type PartLink struct {
	Row
	URL string `arg:"" help:"URL of the MR"`
}

// Run files the part with the MR.
func (c *PartLink) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	repo, err := c.resolve(k.Context, a)
	if err != nil {
		return err
	}

	got, err := a.Tasks.LinkMR(k.Context, string(c.Key), repo, c.Branch, c.URL)
	if err == nil {
		printAdopted([]tasks.Adopted{got})
	}

	return err
}

// PartShow is `part show`.
type PartShow struct {
	ShowArgs
}

// Run prints the parts.
func (c *PartShow) Run(k *Ctx) error {
	return showItems(k, tracker.KindPart, c.ShowArgs)
}

// PartComment is `part comment`.
type PartComment struct {
	CommentArgs
}

// Run adds the comment.
func (c *PartComment) Run(k *Ctx) error {
	return commentItem(k, tracker.KindPart, &c.CommentArgs)
}

// PartRetry is `part retry`: the flow reruns a step of a part at patrol's next tick.
type PartRetry struct {
	ID   IssueID `arg:"" help:"part"`
	Step string  `arg:"" optional:"" default:"code" enum:"plan,code,checks,review,test,make,draft,ship,ci,team-review,merged,rollout" help:"the step of the part's route"`
	Note string  `short:"m" placeholder:"TEXT" help:"what the step should know, put in the conversation"`
}

// Run marks the step for a rerun.
func (c *PartRetry) Run(k *Ctx) error {
	return retryItem(k, tracker.KindPart, c.ID, c.Step, c.Note)
}

package cli

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"text/tabwriter"

	"patrol/internal/app"
	"patrol/internal/issueflow"
	"patrol/internal/partflow"
	"patrol/internal/patrol"
	"patrol/internal/preview"
	"patrol/internal/reviewflow"
	"patrol/internal/roles"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

// IssueStop is `issue stop`: the issue stops in any open state and waits for item resume.
type IssueStop struct {
	ID IssueID `arg:"" help:"issue"`
}

// Run stops the issue.
func (c *IssueStop) Run(k *Ctx) error {
	return issueControl(k, c.ID, "stop-step", "#%d stopped; item resume puts it back", func(rn *issueflow.Runner, id int64) error {
		return rn.StopIssue(k.Context, id, "")
	})
}

// IssueAccept is `issue accept`: the page's Skip to Land.
type IssueAccept struct {
	ID IssueID `arg:"" help:"issue"`
}

// Run accepts the issue as it stands.
func (c *IssueAccept) Run(k *Ctx) error {
	return issueControl(k, c.ID, "accept", "#%d skips to Land", func(rn *issueflow.Runner, id int64) error {
		return rn.Accept(k.Context, id, tracker.AuthorUser, "", 0)
	})
}

// IssueLevel is `issue level`.
type IssueLevel struct {
	ID    IssueID  `arg:"" help:"issue"`
	Level string   `arg:"" help:"a level of the issues section, highest first: breakage, next, high, medium, normal by default"`
	Why   []string `arg:"" optional:"" help:"why"`
}

// Run sets the level as the user's.
func (c *IssueLevel) Run(k *Ctx) error {
	return issueControl(k, c.ID, "level", "#%d level set", func(rn *issueflow.Runner, id int64) error {
		return rn.LevelIssue(k.Context, id, tracker.AuthorUser, c.Level, strings.Join(c.Why, " "))
	})
}

// IssueSkip is `issue skip`: the issue's review or design check is skipped.
type IssueSkip struct {
	ID     IssueID  `arg:"" help:"issue"`
	Step   string   `arg:"" enum:"design,review" help:"the check"`
	Reason []string `arg:"" help:"why"`
}

// Run skips the step.
func (c *IssueSkip) Run(k *Ctx) error {
	return issueControl(k, c.ID, "skip", "#%d skips "+c.Step, func(rn *issueflow.Runner, id int64) error {
		return rn.SkipIssueStep(k.Context, id, c.Step, strings.Join(c.Reason, " "))
	})
}

// issueControl runs the user's own command of the control on an issue with a runner of the config's slots and limits;
// a session is refused.
func issueControl(k *Ctx, id IssueID, control, done string, fn func(*issueflow.Runner, int64) error) error {
	if err := controlBy(control); err != nil {
		return err
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	if cerr := checkKind(k.Context, a.Tracker, int64(id), tracker.KindIssue); cerr != nil {
		return cerr
	}

	fl, err := patrol.ReadFlow(a.Manifest, a.Config)
	if err != nil {
		return err
	}

	levels, err := patrol.ReadIssues(a.Manifest, a.Config)
	if err != nil {
		return err
	}

	rn := issueflow.Build(a.Paths, a.Tracker, a.Sessions, &issueflow.Config{Proposals: a.Proposals,
		Part: partflow.Deps{Worktrees: a.Tasks}, Review: reviewflow.Deps{Reviewer: a.Reviews}, Limits: fl.For(tracker.KindIssue), PartLimits: fl.For(tracker.KindPart), Slots: map[tracker.Kind]int{tracker.KindIssue: levels.Slots()},
		Levels: levels, Protected: a.Gate.Protected, LaneHost: preview.LaneHost{Work: a.Paths.Work}})

	if err = fn(rn, int64(id)); err != nil {
		return issueExit(err)
	}

	fmt.Printf(done+"\n", id)

	return nil
}

// controlBy refuses a session the CLI verb of the control, naming who may do it.
func controlBy(control string) error {
	if os.Getenv(session.Env) == "" {
		return nil
	}

	for _, c := range controlList() {
		if c.Name == control {
			return exitError{fmt.Errorf("only the user runs this, on the page or in their own terminal: %s; who may do what: patrol issue controls", c.Does), exitUsage}
		}
	}

	return exitError{errors.New("only the user runs this: the page, or in your own terminal"), exitUsage}
}

// controlList is the issue controls of the compiled features, none when their table does not build.
func controlList() []roles.Control {
	man, err := app.NewManifest()
	if err != nil {
		return nil
	}

	tb, err := roles.New(man)
	if err != nil {
		return nil
	}

	return tb.ControlList()
}

// IssueControls is `issue controls`: who may do what to an issue.
type IssueControls struct{}

// Run prints each control with its members, page commands, verbs and the steward's action.
func (c *IssueControls) Run(*Ctx) error {
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0) //nolint:mnd // column padding
	fmt.Fprintln(w, "CONTROL\tUSER\tSTEWARD\tAUTHOR\tPATROL\tDOES")

	mark := func(c *roles.Control, who string) string {
		if slices.Contains(c.Who, who) {
			return "yes"
		}

		return "-"
	}

	for _, ctl := range controlList() {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", ctl.Name, mark(&ctl, roles.WhoUser), mark(&ctl, roles.WhoSteward),
			mark(&ctl, roles.WhoAuthor), mark(&ctl, roles.WhoPatrol), ctl.Line())
	}

	if err := w.Flush(); err != nil {
		return fmt.Errorf("controls: %w", err)
	}

	return nil
}

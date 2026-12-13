package cli

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"patrol/internal/leader"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

// ReviewCmd is `patrol review`.
type ReviewCmd struct {
	List ReviewList `cmd:"" default:"1" help:"the reviews of other people's MRs, open ones first"`
	Rule ReviewRule `cmd:"" help:"the rules that take MRs into review"`

	Show    ReviewShow    `cmd:"" help:"a review with its steps, asks, conversation and files"`
	Comment ReviewComment `cmd:"" write:"" help:"adds to the review's conversation; a user comment goes to the reviewer once a review step started, else to the inspector, whom it stops until a reply"`
	Retry   ReviewRetry   `cmd:"" write:"" help:"reruns STEP (default review) of the review, its rounds counted anew"`
}

// ReviewShow is `review show`.
type ReviewShow struct {
	ShowArgs
}

// Run prints the reviews.
func (c *ReviewShow) Run(k *Ctx) error {
	return showItems(k, tracker.KindReview, c.ShowArgs)
}

// ReviewComment is `review comment`.
type ReviewComment struct {
	CommentArgs
}

// Run adds the comment.
func (c *ReviewComment) Run(k *Ctx) error {
	return commentItem(k, tracker.KindReview, &c.CommentArgs)
}

// ReviewRetry is `review retry`: the flow reruns a step of a review at patrol's next tick.
type ReviewRetry struct {
	ID   IssueID `arg:"" help:"review"`
	Step string  `arg:"" optional:"" default:"review" enum:"review,refute,post" help:"the step of the review's route"`
	Note string  `short:"m" placeholder:"TEXT" help:"what the step should know, put in the conversation"`
}

// Run marks the step for a rerun.
func (c *ReviewRetry) Run(k *Ctx) error {
	return retryItem(k, tracker.KindReview, c.ID, c.Step, c.Note)
}

// ReviewList is `review list`.
type ReviewList struct{}

// Run prints the open reviews.
func (c *ReviewList) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	list, err := a.Tracker.List(k.Context, tracker.Filter{Kinds: []tracker.Kind{tracker.KindReview}, States: tracker.OpenStates()})
	if err != nil {
		return err
	}

	return printLines(list)
}

// ReviewRule is `review rule`.
type ReviewRule struct {
	List RuleList `cmd:"" default:"1" help:"the review rules"`
	Add  RuleAdd  `cmd:"" write:"" help:"adds a rule: the MRs of its authors in its repos at its level; the user's only"`
	Edit RuleEdit `cmd:"" write:"" help:"changes a rule's authors, repos and level; the user's only"`
	Drop RuleDrop `cmd:"" write:"" help:"drops a rule; the user's only"`
}

// RuleList is `review rule list`.
type RuleList struct{}

func (c *RuleList) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	rules, err := (&leader.Rules{DB: a.DB, Repos: a.Paths.Checkouts}).List(k.Context)
	if err != nil {
		return err
	}

	over := leader.Overridden(rules)

	for k := range rules {
		line := rules[k].String()
		if by, ok := over[rules[k].ID]; ok {
			line += fmt.Sprintf(" (overridden by #%d)", by)
		}

		fmt.Println(line)
	}

	return nil
}

// RuleAdd is `review rule add`.
type RuleAdd struct {
	Authors []string `sep:"," placeholder:"A,B" help:"GitLab usernames"`
	Repos   []string `sep:"," placeholder:"R,S" help:"repos under REPOS, by path or last name"`
	Level   string   `arg:"" enum:"review,comment,approve" help:"review, comment or approve"`
}

func (c *RuleAdd) Run(k *Ctx) error {
	if err := userOnly("adds a review rule"); err != nil {
		return err
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	rs := &leader.Rules{DB: a.DB, Now: time.Now, Repos: a.Paths.Checkouts}

	id, err := rs.Add(k.Context, c.Authors, c.Repos, c.Level)
	if err != nil {
		return err
	}

	fmt.Printf("rule #%d\n", id)

	rules, err := rs.List(k.Context)
	if err != nil {
		return err
	}

	var overrides []string

	for rid, by := range leader.Overridden(rules) {
		switch {
		case rid == id:
			fmt.Printf("rule #%d is overridden by #%d: it never applies\n", id, by)
		case by == id:
			overrides = append(overrides, fmt.Sprintf("#%d", rid))
		}
	}

	if len(overrides) > 0 {
		slices.Sort(overrides)
		fmt.Printf("rule #%d overrides %s\n", id, strings.Join(overrides, ", "))
	}

	return nil
}

// RuleEdit is `review rule edit`; the lists replace the rule's, an omitted one means none.
type RuleEdit struct {
	ID      int64    `arg:"" help:"rule id"`
	Level   string   `arg:"" enum:"review,comment,approve" help:"review, comment or approve"`
	Authors []string `sep:"," placeholder:"A,B" help:"GitLab usernames"`
	Repos   []string `sep:"," placeholder:"R,S" help:"repos under REPOS, by path or last name"`
}

func (c *RuleEdit) Run(k *Ctx) error {
	if err := userOnly("edits a review rule"); err != nil {
		return err
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	return (&leader.Rules{DB: a.DB}).Update(k.Context, c.ID, c.Authors, c.Repos, c.Level)
}

// RuleDrop is `review rule drop`.
type RuleDrop struct {
	ID int64 `arg:"" help:"rule id"`
}

func (c *RuleDrop) Run(k *Ctx) error {
	if err := userOnly("drops a review rule"); err != nil {
		return err
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	return (&leader.Rules{DB: a.DB}).Drop(k.Context, c.ID)
}

// userOnly refuses a session what only the user does.
func userOnly(what string) error {
	if os.Getenv(session.Env) == "" {
		return nil
	}

	msg := "only the user " + what + ": the page, or the command in your own terminal"

	return exitError{errors.New(strings.TrimSpace(msg)), exitUsage}
}

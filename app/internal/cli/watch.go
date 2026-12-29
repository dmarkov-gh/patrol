package cli

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"patrol/internal/config"
	"patrol/internal/contract"
	"patrol/internal/leader"
	"patrol/internal/paths"
	"patrol/internal/session"
	"patrol/internal/store"
	"patrol/internal/textcut"
	"patrol/internal/tracker"
	"patrol/internal/usage"
)

// readDB opens patrol.db read-only, without building the app; the caller closes it.
func (c *Ctx) readDB() (*sql.DB, *config.YAML, error) {
	cfg, err := c.Parser()
	if err != nil {
		return nil, nil, err
	}

	pc, err := config.ReadOptional(cfg, "app:paths", paths.DefaultConfig())
	if err != nil {
		return nil, nil, err
	}

	p, err := paths.New(paths.Root(c.Root), pc)
	if err != nil {
		return nil, nil, err
	}

	ro, err := store.OpenRead(p)
	if err != nil {
		return nil, nil, err
	}

	return ro, cfg, nil
}

// IssueWatch is `issue watch`.
type IssueWatch struct {
	JSON bool `help:"print JSON"`
}

type (
	watchView struct {
		At       int64          `json:"at"`
		Intake   leader.State   `json:"intake"`
		Rejected []watchAccount `json:"rejected"`
		tracker.Watch
	}

	// watchAccount is an account whose usage limit is rejected, named by a profile on it when one is.
	watchAccount struct {
		Name  string `json:"name"`
		Until int64  `json:"until"`
	}
)

// Run prints the queue; it opens patrol.db read-only and never builds the app.
func (c *IssueWatch) Run(k *Ctx) error {
	ro, cfg, err := k.readDB()
	if err != nil {
		return err
	}
	defer func() { _ = ro.Close() }()

	profiles, err := config.ReadOptional(cfg, "claude:profiles", new(session.Profiles))
	if err != nil {
		return err
	}

	now := time.Now()
	v := watchView{At: now.Unix()}

	if v.Intake, err = (&leader.Intake{DB: ro}).Get(k.Context, leader.Steward); err != nil {
		return err
	}

	if v.Rejected, err = rejectedAccounts(k.Context, ro, profiles, now); err != nil {
		return err
	}

	if v.Watch, err = tracker.New(ro).Watch(k.Context, now); err != nil {
		return err
	}

	if c.JSON {
		return printJSON(v)
	}

	v.print(os.Stdout)

	return nil
}

func rejectedAccounts(ctx context.Context, db *sql.DB, profiles *session.Profiles, now time.Time) ([]watchAccount, error) {
	list, err := (&usage.Accounts{DB: db}).Latest(ctx)
	if err != nil {
		return nil, fmt.Errorf("account limits: %w", err)
	}

	names := map[string][]string{}

	for _, name := range profiles.Names() {
		key := profiles.Account(name)
		names[key] = append(names[key], name)
	}

	out := []watchAccount{}

	for _, a := range list {
		if a.RejectedUntil <= now.Unix() {
			continue
		}

		name := strings.Join(names[a.Key], ", ")
		if name == "" {
			name = a.Key
		}

		out = append(out, watchAccount{Name: name, Until: a.RejectedUntil})
	}

	return out, nil
}

func (v *watchView) print(w io.Writer) {
	fmt.Fprintf(w, "time %s\nsteward intake: %s\n", clock(v.At), leader.OnOff(v.Intake.On))

	watchSection(w, "rejected accounts", len(v.Rejected))

	for _, a := range v.Rejected {
		fmt.Fprintf(w, "  %s until %s\n", a.Name, clock(a.Until))
	}

	watchSection(w, "asks", len(v.Asks))

	for i := range v.Asks {
		a := &v.Asks[i]
		fmt.Fprintf(w, "  ask %d #%d %s: %s\n    %s\n", a.ID, a.Item, a.State, a.Title, textcut.OneLine(a.Text))

		for _, o := range a.Options {
			fmt.Fprintf(w, "    option key=%s action=%s switch=%t on=%t required=%t\n", o.Key, o.Action, o.Switch, o.On, o.Required)
		}
	}

	v.printIssues(w)
}

func (v *watchView) printIssues(w io.Writer) {
	watchSection(w, "unsettled by state", len(v.Counts))

	for _, st := range slices.Sorted(maps.Keys(v.Counts)) {
		fmt.Fprintf(w, "  %s %d\n", st, v.Counts[st])
	}

	watchSection(w, "working by last step", len(v.Working))

	for _, g := range v.Working {
		fmt.Fprintf(w, "  %s: %d, longest %dm\n", stepName(g.Step, g.Result), g.Count, g.Minutes)
	}

	watchSection(w, "attention", len(v.Attention))

	for _, a := range v.Attention {
		run := string(a.Run)
		if run == "" {
			run = "auto"
		}

		stalled := ""
		if a.Reason != "" {
			stalled = " stalled: " + textcut.OneLine(a.Reason)
		}

		fmt.Fprintf(w, "  #%d run=%s %s %dm%s\n", a.Item, run, stepName(a.Step, a.Result), a.Minutes, stalled)
	}

	watchSection(w, "needs you", len(v.NeedsYou))

	for _, p := range v.NeedsYou {
		fmt.Fprintf(w, "  #%d %dm %s\n", p.Item, p.Minutes, textcut.OneLine(p.Text))
	}

	watchSection(w, "new over 60m", len(v.Stale))

	for _, n := range v.Stale {
		fmt.Fprintf(w, "  #%d %dm\n", n.Item, n.Minutes)
	}

	watchSection(w, "unanswered comments", len(v.Comments))

	for _, c := range v.Comments {
		fmt.Fprintf(w, "  comment %d #%d %s %dm %s\n", c.ID, c.Item, c.State, c.Minutes, textcut.OneLine(c.Text))
	}
}

func watchSection(w io.Writer, name string, rows int) {
	if rows == 0 {
		fmt.Fprintf(w, "%s: none\n", name)

		return
	}

	fmt.Fprintf(w, "%s:\n", name)
}

func clock(at int64) string { return time.Unix(at, 0).Format("2006-01-02 15:04") }

func stepName(step, result string) string {
	if step == "" {
		return "no step"
	}

	return step + " " + result
}

// ItemAsk is `item ask`.
type ItemAsk struct {
	JSON bool    `help:"print JSON"`
	Ask  IssueID `arg:"" help:"ask id"`
}

type askView struct {
	ID       int64              `json:"id"`
	Item     int64              `json:"item"`
	Question string             `json:"question"`
	Findings []contract.Finding `json:"findings,omitempty"`
	Options  []tracker.Option   `json:"options"`
}

// Run prints the ask; it opens patrol.db read-only and never builds the app.
func (c *ItemAsk) Run(k *Ctx) error {
	ro, _, err := k.readDB()
	if err != nil {
		return err
	}
	defer func() { _ = ro.Close() }()

	a, err := tracker.New(ro).AskByID(k.Context, int64(c.Ask))
	if err != nil {
		return issueExit(err)
	}

	v := askView{ID: a.ID, Item: a.Item, Question: a.Question, Findings: a.Findings, Options: a.Options}

	if c.JSON {
		return printJSON(v)
	}

	fmt.Printf("ask %d #%d\n%s\n", v.ID, v.Item, v.Question)

	for _, line := range contract.Lines(v.Findings) {
		fmt.Printf("finding %s\n", line)
	}

	for i := range v.Options {
		o := &v.Options[i]
		fmt.Printf("option key=%s action=%s switch=%t on=%t required=%t", o.Key, o.Action, o.Switch, o.On, o.Required)

		if o.Shot != 0 {
			fmt.Printf(" shot=%d", o.Shot)
		}

		if len(o.Pick) > 0 {
			fmt.Printf(" pick=%s", strings.Join(o.Pick, ","))
		}

		fmt.Printf(": %s\n", o.Label)
	}

	return nil
}

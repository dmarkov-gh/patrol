package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"patrol/internal/app"
	"patrol/internal/boardhealth"
	"patrol/internal/checks"
	"patrol/internal/dashboard"
	"patrol/internal/leader"
	"patrol/internal/patrol"
	"patrol/internal/queue"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

// HealthCmd is `patrol health LEADER [--job]`.
type HealthCmd struct {
	Leader string `arg:"" enum:"steward,foreman,inspector" help:"steward, foreman or inspector"`
	Job    bool   `help:"checks the board now, stores what it finds and prints only the new findings; run by patrol's health jobs, refused in a session"`
}

// Run prints the standing findings of the leader's board, or checks it for the health job.
func (c *HealthCmd) Run(k *Ctx) error {
	if c.Job && k.caller().session != "" {
		msg := "only patrol's health job records findings; health " + c.Leader + " prints the standing ones"

		return exitError{errors.New(msg), exitUsage}
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	if !c.Job {
		found, serr := boardhealth.Standing(k.Context, a.DB, c.Leader)
		if serr != nil {
			return serr
		}

		for _, f := range found {
			fmt.Printf("%s (since %s): %s\n", f.Rule, time.Unix(f.Since, 0).Format("01-02 15:04"), f.Text)
		}

		return nil
	}

	now := time.Now()

	st, err := boardState(k.Context, a, c.Leader, now)
	if err != nil {
		return err
	}

	return boardhealth.Record(k.Context, a.DB, c.Leader, st, now, func(found []boardhealth.Finding) error {
		if _, werr := fmt.Println(boardhealth.Text(c.Leader, found)); werr != nil {
			return fmt.Errorf("print the findings: %w", werr)
		}

		return nil
	})
}

// boardState reads whether the leader's feature is ready, whether a usage limit of its profile holds, and what of the
// config and the inspector's rules bounds the takes.
func boardState(ctx context.Context, a *app.App, who string, now time.Time) (boardhealth.State, error) {
	var st boardhealth.State

	rows, live := dashboard.LoadFeatureStates(ctx, a.DB, now)
	name := a.Manifest.OfItem(tracker.KindOf(who))

	if n := slices.IndexFunc(rows, func(r web.FeatureRow) bool { return r.Name == name }); live && n >= 0 {
		row := &rows[n]
		st.Ready = row.Ready
		st.Limited = slices.ContainsFunc(dashboard.LoadCheckStates(ctx, a.DB), func(r web.CheckRow) bool {
			return r.Type == checks.TypeUsage && r.State == string(checks.Down) && strings.HasPrefix(r.Target, row.Profile+" ")
		})
	}

	if who == leader.Steward {
		levels, err := patrol.ReadIssues(a.Manifest, a.Config)
		if err != nil {
			return st, err
		}

		st.Slots, st.HoldTake = levels.Slots(), levels.Holding(queue.HoldTake)

		st.Reaches = func(agent string) bool {
			_, ok := a.Patrol.Areas().Get(agent)

			return ok
		}

		return st, nil
	}

	limits, err := patrol.ReadLeaders(a.Manifest, a.Config)
	if err != nil {
		return st, err
	}

	if who == leader.Foreman {
		st.Slots = limits.Foreman.PartParallel

		return st, nil
	}

	st.Slots = limits.Inspector.Slots

	st.Rules, err = (&leader.Rules{DB: a.DB, Now: time.Now, Repos: a.Paths.Checkouts}).List(ctx)
	if err != nil {
		return st, fmt.Errorf("review rules: %w", err)
	}

	return st, nil
}

package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"patrol/internal/patrol"
	"patrol/internal/rollouts"
)

// RolloutCmd is `patrol rollout`.
type RolloutCmd struct {
	List   RolloutList   `cmd:"" default:"1" help:"deploys patrol checks or checked lately"`
	Show   RolloutShow   `cmd:"" help:"a deploy with its MRs, signals and checks"`
	Record RolloutRecord `cmd:"" write:"" help:"the verdict of a started check, run by its rollout session"`
	Tail   RolloutTail   `cmd:"" help:"follows the running check's log until it ends"`
	Cancel RolloutCancel `cmd:"" write:"" help:"takes the deploy off the schedule"`
}

// RolloutID names a rollout.
type RolloutID struct {
	ID int64 `arg:"" help:"rollout ID"`
}

// RolloutList is `rollout list`.
type RolloutList struct{}

// Run prints the rollouts.
func (c *RolloutList) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	list, err := a.Rollouts.List(k.Context)
	if err != nil {
		return err
	}

	return printLines(list)
}

// RolloutShow is `rollout show`.
type RolloutShow struct{ RolloutID }

// Run prints the rollout.
func (c *RolloutShow) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	o, err := a.Rollouts.Get(k.Context, c.ID)
	if errors.Is(err, rollouts.ErrNoRollout) {
		return fmt.Errorf("rollout #%d is gone: pruned or deleted", c.ID)
	}

	if err != nil {
		return err
	}

	return printJSON(o)
}

// RolloutRecord is `rollout record`.
type RolloutRecord struct {
	RolloutID

	Check   string   `arg:"" help:"the check"`
	Verdict string   `arg:"" enum:"ok,off" help:"ok or off"`
	Text    []string `arg:"" help:"what the check found, in one or two sentences"`
	Point   []string `sep:"none" help:"a markdown point of the report, repeatable"`
}

// Run records the verdict.
func (c *RolloutRecord) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	if err := a.Rollouts.Record(k.Context, c.ID, c.Check, c.Verdict, strings.Join(c.Text, " "), time.Now(), c.Point...); err != nil {
		return err
	}

	_ = patrol.Send("refresh rollouts")

	return nil
}

// RolloutTail is `rollout tail`.
type RolloutTail struct{ RolloutID }

// Run follows the check's log.
func (c *RolloutTail) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	o, err := a.Rollouts.Get(k.Context, c.ID)
	if err != nil {
		return err
	}

	chk, name := o.Started(), o.Session()

	s, err := a.Sessions.Get(k.Context, name)
	if err != nil {
		return err
	}

	if chk == nil || s == nil || !s.Alive() {
		fmt.Printf("rollout #%d: no running check\n", c.ID)

		return nil
	}

	alive := func() bool {
		cur, err := a.Sessions.Get(k.Context, name)

		return err == nil && cur != nil && cur.Alive()
	}

	return rollouts.Tail(k.Context, os.Stdout, rollouts.LogPath(a.Paths.Run, c.ID, chk.Name), alive)
}

// RolloutCancel is `rollout cancel`.
type RolloutCancel struct{ RolloutID }

// Run takes the deploy off the schedule.
func (c *RolloutCancel) Run(k *Ctx) error { return rolloutAct(k, c.ID, rollouts.Cancel) }

func rolloutAct(k *Ctx, id int64, act func(context.Context, *rollouts.Repository, rollouts.Stopper, int64) error) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	if err := act(k.Context, a.Rollouts, a.Sessions, id); err != nil {
		return err
	}

	_ = patrol.Send("refresh rollouts")

	return nil
}

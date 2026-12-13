package cli

// ShipCmd is `patrol ship`.
type ShipCmd struct {
	Plan ShipPlan `cmd:"" help:"per worktree with commits: mode (new|review), squash base, commits, diff stat"`
}

// ShipPlan is `ship plan`.
type ShipPlan struct {
	Key TaskKey `arg:"" help:"task key"`
}

// Run prints the ship plan.
func (c *ShipPlan) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	rows, err := a.Tasks.ShipPlan(k.Context, string(c.Key))
	if err != nil {
		return err
	}

	return printLines(rows)
}

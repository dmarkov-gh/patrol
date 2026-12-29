package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/featuregen"
	"patrol/internal/features"
	"patrol/internal/localtest"
	"patrol/internal/patrol"
	"patrol/internal/session"
	"patrol/internal/web"
)

// FeatureCmd is `patrol feature`.
type FeatureCmd struct {
	Generate FeatureGenerateCmd `cmd:"" help:"rewrite app/internal/featurelist/zz_features.go from app/features/*, as go generate does; the issue coder's step only"`
	On       FeatureOnCmd       `cmd:"" help:"turn a feature on again (refused in a session)"`
	Off      FeatureOffCmd      `cmd:"" help:"turn a feature, and every feature that needs it, off: no checks, jobs or new work (refused in a session and for core features)"`
	Check    FeatureCheckCmd    `cmd:"" help:"vets, tests and lints the live files of one local feature on patrol's checkout, in the dir its config.yml path names; exit 1 on a finding"`
	Show     FeatureShowCmd     `cmd:"" help:"a feature's needs chain and its live and ready checks with their states and what holds it down, from the running patrol's board; read-only"`
}

// FeatureOnCmd is `patrol feature on NAME`.
type FeatureOnCmd struct {
	Name string `arg:"" help:"the feature"`
}

// FeatureOffCmd is `patrol feature off NAME`.
type FeatureOffCmd struct {
	Name string `arg:"" help:"the feature"`
}

// Run turns the feature on.
func (c *FeatureOnCmd) Run(k *Ctx) error { return switchFeature(k, c.Name, true) }

// Run turns the feature off.
func (c *FeatureOffCmd) Run(k *Ctx) error { return switchFeature(k, c.Name, false) }

// switchFeature has the running patrol turn the feature on or off, as the page's command does; it is the one writer.
func switchFeature(k *Ctx, name string, on bool) error {
	if os.Getenv(session.Env) != "" {
		msg := "only the user turns a feature on or off: the feature's page, or feature in your own terminal"

		return exitError{errors.New(msg), exitUsage}
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	if _, ok := a.Features[name]; !ok {
		return exitError{fmt.Errorf("%w: no feature %q", errUsage, name), exitUsage}
	}

	if !on && !features.Switchable(a.Features, name) {
		return exitError{fmt.Errorf("%w: %s is core or needed by a core feature", errUsage, name), exitUsage}
	}

	verb := "off "
	if on {
		verb = "on "
	}

	return patrol.Send(dispatch.CmdFeature + " " + verb + name)
}

// FeatureGenerateCmd is `patrol feature generate`.
type FeatureGenerateCmd struct{}

// Run rewrites app/internal/featurelist/zz_features.go in the issue coder's worktree.
func (c *FeatureGenerateCmd) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	lane, err := laneStepDir(k.Context, a, k.caller())
	if err != nil {
		return laneExit(err)
	}

	return generateFeatureList(lane)
}

// generateFeatureList writes the declarations list of the worktree w, as `go generate` in featurelist does.
func generateFeatureList(w string) error {
	app := filepath.Join(w, "app")

	src, err := featuregen.Source(filepath.Join(app, "features"), "patrol/features")
	if err != nil {
		return fmt.Errorf("feature generate: %w", err)
	}

	if err = os.WriteFile(filepath.Join(app, "internal", "featurelist", "zz_features.go"), src, 0o600); err != nil {
		return fmt.Errorf("feature generate: %w", err)
	}

	return nil
}

// FeatureCheckCmd is `patrol feature check NAME`.
type FeatureCheckCmd struct {
	Name string `arg:"" help:"a local feature's name, as its config.yml key"`
}

// Run checks the local feature's live files on the root's app.
func (c *FeatureCheckCmd) Run(k *Ctx) error {
	if err := localTestName(c.Name); err != nil {
		return exitError{err, exitUsage}
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	dir, err := localSource(a, c.Name)
	if err != nil {
		return err
	}

	if terr := k.useHostEnv(k.Context); terr != nil {
		return terr
	}

	if err = localtest.Check(k.Context, a.Paths.Root, dir, c.Name, os.Stdout); err != nil {
		return exitError{err, 1}
	}

	return nil
}

// FeatureShowCmd is `patrol feature show`.
type FeatureShowCmd struct {
	Name string `arg:"" help:"the feature"`
}

// Run prints the feature, its needs transitively, and each one's checks.
func (c *FeatureShowCmd) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	rows, live := dashboard.LoadFeatureStates(k.Context, a.DB, time.Now())

	var checks []web.CheckRow
	if live {
		checks = dashboard.LoadCheckStates(k.Context, a.DB)
	}

	if !live {
		set := features.Set(a.Features)

		rows = rows[:0]
		for name := range set {
			rows = append(rows, web.ManifestRow(a.Roles, a.Manifest, name, set))
		}
	}

	return runFeatureShow(os.Stdout, c.Name, rows, checks, live)
}

// runFeatureShow prints name and its needs chain; without live state it says so and lists the manifest alone.
func runFeatureShow(out io.Writer, name string, rows []web.FeatureRow, checks []web.CheckRow, live bool) error {
	chain := featureChain(rows, name)
	if len(chain) == 0 {
		known := make([]string, 0, len(rows))
		for i := range rows {
			known = append(known, rows[i].Name)
		}

		slices.Sort(known)

		return exitError{fmt.Errorf("no feature %q: known are %s", name, strings.Join(known, ", ")), exitUsage}
	}

	if !live {
		fmt.Fprintln(out, "patrol is not running: no state, only the manifest's needs and checks")
	}

	state := make(map[string]web.CheckRow, len(checks))
	for i := range checks {
		state[checks[i].Name] = checks[i]
	}

	for i := range chain {
		f := &chain[i]

		if i == 1 {
			fmt.Fprintln(out, "\nNEEDS")
		}

		fmt.Fprintf(out, "%s%s\n", f.Name, featureStatus(f, live))

		if f.Holder != "" && !f.Ready {
			fmt.Fprintf(out, "  held by: %s\n", f.Holder)
		}

		printChecks(out, "live", f.LiveChecks, state, live)
		printChecks(out, "ready", f.ReadyChecks, state, live)
	}

	return nil
}

func featureStatus(f *web.FeatureRow, live bool) string {
	if !live {
		return ""
	}

	switch {
	case f.New && f.OffBy == f.Name:
		return "  new, waits to be turned on"
	case f.New:
		return "  off: " + f.OffBy + " is new and waits to be turned on"
	case f.OffBy == f.Name:
		return "  turned off by you"
	case f.OffBy != "":
		return "  off: you turned off " + f.OffBy
	case f.Asleep:
		return "  asleep"
	case f.Live && f.Ready:
		return "  live, ready"
	case f.Live:
		return "  live, not ready"
	default:
		return "  not live"
	}
}

func printChecks(out io.Writer, kind string, names []string, state map[string]web.CheckRow, live bool) {
	for _, n := range names {
		line := fmt.Sprintf("  %s check %s", kind, n)

		if c, ok := state[n]; ok && live {
			line += ": " + c.State
			if c.Output != "" {
				line += " (" + c.Output + ")"
			}
		}

		fmt.Fprintln(out, line)
	}
}

// featureChain is the feature named name followed by the features it needs, transitively and each once; empty when name is unknown.
func featureChain(rows []web.FeatureRow, name string) []web.FeatureRow {
	byName := make(map[string]*web.FeatureRow, len(rows))
	for i := range rows {
		byName[rows[i].Name] = &rows[i]
	}

	var out []web.FeatureRow

	seen := map[string]bool{}
	queue := []string{name}

	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]

		f, ok := byName[n]
		if !ok || seen[n] {
			continue
		}

		seen[n] = true

		out = append(out, *f)
		queue = append(queue, f.Needs...)
	}

	return out
}

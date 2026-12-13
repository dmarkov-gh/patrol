// Package plugins is the plugins feature: the plugin versions of the Claude profiles, tracked from their marketplaces.
package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"patrol/sdk"
	"patrol/sdk/page"
	"patrol/sdk/proc"
	"patrol/sdk/session"
)

// Name is the plugins feature.
const Name = "plugins"

const (
	parentDeps = "deps"
	needOS     = "os"
	needNet    = "net"
)

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 280

	return sdk.Entry{
		Order:  order,
		What:   "Plugin versions of the Claude profiles, tracked from their marketplaces",
		Icon:   sdk.IconPuzzle,
		Parent: parentDeps,
		Needs:  []string{needOS, needNet},
		Ready:  []string{sdk.CheckPlugins},
		Checks: []string{sdk.CheckPlugins},
	}
}

// Host is what the module reads of the core.
type Host interface {
	sdk.CoreHost
	page.Boards
}

// Deps is what the module runs the marketplace script with: the repo root that holds it and the sessions' profiles.
type Deps struct {
	Root     string
	Sessions *session.Sessions
}

// Plugins is the module over a host.
type Plugins struct {
	h Host
	c *Config
	d Deps
}

// New is the module over h, listing the marketplaces of c.
func New(h Host, c *Config, d Deps) *Plugins { return &Plugins{h: h, c: c, d: d} }

func job(spec *sdk.JobSpec) sdk.Job { return sdk.Job{JobSpec: *spec} }

// Declaration is the module with no run bound.
func Declaration() sdk.Module {
	return sdk.Module{Name: Name, Feature: Row(), Section: func() any { return new(Section) },
		Jobs: []sdk.Job{job(&sdk.JobSpec{ID: JobPlugins, Rank: 90, Class: sdk.JobClassNetwork,
			Every: time.Hour, Timeout: 2 * time.Minute,
			Label: "Plugins", Refresh: true, Does: []string{"reads the marketplaces", "counts plugins behind"}})},
		Commands: []sdk.Command{sdk.PageCommand(sdk.CmdPlugins)},
	}
}

// Module is Declaration with the job's and the command's runs set.
func (p *Plugins) Module() sdk.Module {
	m := Declaration()
	m.Jobs[0].Run = p.refresh
	m.Commands[0].Run = func(ctx context.Context, _ string) (bool, error) {
		err := p.update(ctx)

		p.h.RunNow(JobPlugins)

		return false, err
	}

	return m
}

// scriptPath is the marketplace script.
func (p *Plugins) scriptPath() string { return filepath.Join(p.d.Root, "scripts", "marketplace") }

// marketplaceEnv is the script's environment for a profile dir; claude's default dir leaves CLAUDE_CONFIG_DIR unset.
func marketplaceEnv(dir string) []string {
	env := proc.Environ("CLAUDE_CONFIG_DIR")
	if dir == "" {
		return env
	}

	return append(env, "CLAUDE_CONFIG_DIR="+dir)
}

// refresh publishes what the pairs that answered found; a failed pair is named in the error.
func (p *Plugins) refresh(ctx context.Context) error {
	var (
		behind = []page.PluginBehind{}
		errs   []error
	)

	for _, m := range p.c.Marketplaces {
		for _, prof := range p.d.Sessions.NamedProfiles() {
			list, err := p.behind(ctx, m, prof)
			if err != nil {
				errs = append(errs, fmt.Errorf("marketplace %s, profile %s: %w", m.Name, prof.Name, err))

				continue
			}

			behind = append(behind, list...)
		}
	}

	same := false

	p.h.Board().View(func(n *page.Board) { same = slices.Equal(n.BehindPlugins, behind) })

	if !same {
		p.h.Board().Update(func(n *page.Board) { n.BehindPlugins = behind })
	}

	if len(behind) > 0 || len(errs) == 0 {
		now := time.Now()

		if p.h.CheckRegistry().Feed(sdk.CheckPlugins, len(behind) == 0, strings.Join(page.PluginLines(behind), "; "), now) {
			errs = append(errs, p.h.ApplyChecks(ctx, now))
		}
	}

	return errors.Join(errs...)
}

func (p *Plugins) behind(ctx context.Context, m Marketplace, prof session.NamedProfile) ([]page.PluginBehind, error) {
	out, err := proc.OutputEnv(ctx, marketplaceEnv(prof.Dir), p.scriptPath(), m.scriptArgs("status")...)
	if err != nil {
		return nil, err
	}

	var list []page.PluginBehind

	err = json.Unmarshal(out, &list)
	if err != nil {
		return nil, fmt.Errorf("parse status: %w", err)
	}

	for i := range list {
		list[i].Marketplace, list[i].Profile = m.Name, prof.Name
	}

	return list, nil
}

// update updates every listed marketplace in every profile; a pair that fails is named in the error and the others
// still update.
func (p *Plugins) update(ctx context.Context) error {
	if len(p.c.Marketplaces) == 0 {
		return errors.New("plugins.marketplaces lists no marketplace")
	}

	var errs []error

	for _, m := range p.c.Marketplaces {
		for _, prof := range p.d.Sessions.NamedProfiles() {
			err := proc.AttachedEnv(ctx, []string{"CLAUDE_CONFIG_DIR=" + prof.Dir}, p.scriptPath(), m.scriptArgs("update")...)
			if err != nil {
				errs = append(errs, fmt.Errorf("marketplace %s, profile %s: %w", m.Name, prof.Name, err))
			}
		}
	}

	return errors.Join(errs...)
}

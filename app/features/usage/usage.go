// Package usage is the usage feature: what the launched sessions took and each account's /usage limits.
package usage

import (
	"context"
	"time"

	"patrol/sdk"
	"patrol/sdk/page"
	"patrol/sdk/session"
	"patrol/sdk/usage"
)

// Name is the usage feature.
const Name = "usage"

const (
	needClaude     = "claude"
	agentTreasurer = "treasurer"
)

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 160

	return sdk.Entry{
		Order:  order,
		What:   "What launched sessions took: tokens and minutes; each account's limits, read with /usage and no model turn",
		Icon:   sdk.IconGauge,
		Expert: agentTreasurer,
		Scripts: []sdk.Script{
			{Name: "checks-time", Every: 24 * time.Hour, Timeout: 15 * time.Minute},
			{Name: "issue-tokens", Every: 24 * time.Hour, Timeout: 15 * time.Minute},
		},
		Deep:     168 * time.Hour,
		Needs:    []string{needClaude},
		Settings: []string{"usage_probe_timeout", "usage_probe_attempts"},
		Grants: []sdk.Grant{
			{Verb: "calls", To: []string{sdk.GrantSet(sdk.SetExpert), sdk.GrantSeat("lead", Name)}},
			{Verb: "stats", To: []string{sdk.GrantSet(sdk.SetSession)}},
			{Verb: "stats-stored", To: []string{
				sdk.GrantSet(sdk.SetExpert), sdk.GrantSet(sdk.SetSession), sdk.GrantSeat("lead", Name),
			}},
		},
		Seats: []sdk.Seat{{Agent: "lead"}},
	}
}

// Host is what the module reads of the core.
type Host interface {
	page.Boards
}

// Config is what the module reads of the site: ProbeTimeout bounds one /usage read, ProbeAttempts how often a failed one is
// tried.
type Config struct {
	ProbeTimeout  time.Duration
	ProbeAttempts int
}

// Deps is what the jobs read launches and profiles from and record windows with.
type Deps struct {
	Sessions *session.Sessions
	Note     func(ctx context.Context, profile, account string, l usage.Limits)
}

// Usage is the module over a host.
type Usage struct {
	h Host
	c Config
	d Deps
	// bin is the claude the probe runs, empty for claude.
	bin string
}

// New is the module over h.
func New(h Host, c *Config, d Deps) *Usage {
	return &Usage{h: h, c: *c, d: d}
}

// Declaration is the module with no run bound.
func Declaration() sdk.Module {
	return sdk.Module{Name: Name, Feature: Row(), Section: func() any { return DefaultSection() },
		Jobs: []sdk.Job{
			job(&sdk.JobSpec{ID: JobLaunchStats, Rank: 40, Class: sdk.JobClassLocal,
				Every: time.Minute, Timeout: 5 * time.Second,
				Label: "Launches", Does: []string{"reads transcripts", "sums tokens and minutes"}}),
			job(&sdk.JobSpec{ID: JobUsageProbe, Rank: 50, Class: sdk.JobClassNetwork,
				Every: 30 * time.Minute, Timeout: 5 * time.Minute,
				Label: "Usage probe", Does: []string{"reads limits with /usage", "makes no model turn", "records their windows"}}),
		},
		Keeps: sdk.Owned{Tables: []string{"account_usage", "account_limit"}},
	}
}

func job(spec *sdk.JobSpec) sdk.Job { return sdk.Job{JobSpec: *spec} }

// Module is Declaration with the jobs' runs set.
func (u *Usage) Module() sdk.Module {
	m := Declaration()
	m.Jobs[0].Run = u.d.Sessions.CollectLaunches
	m.Jobs[1].Run = u.probe

	return m
}

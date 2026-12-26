// Package jira is the jira feature: the Jira tasks patrol reads.
package jira

import (
	"context"
	"errors"
	"time"

	"patrol/sdk"
	"patrol/sdk/tasks"
	"patrol/sdk/tasktracker"
)

// Name is the jira feature.
const Name = "jira"

// JobRead is the loop job that answers the CLI's Jira reads.
const JobRead = "jira-read"

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 210

	return sdk.Entry{
		Order:     order,
		Role:      sdk.RoleTracker,
		What:      "The Jira tasks patrol reads",
		Icon:      sdk.IconTicket,
		Needs:     []string{"os", "net"},
		Publishes: sdk.Kinds(Name),
		Grants:    grants(),
		Seats:     []sdk.Seat{{Agent: "lead"}},
	}
}

func grants() []sdk.Grant {
	session := sdk.GrantSet(sdk.SetSession)

	return []sdk.Grant{
		{Verb: Name, To: []string{sdk.GrantSet(sdk.SetExpert)}},
		{Verb: "jira get", To: []string{session, sdk.GrantSeat("lead", Name)}},
		{Verb: "jira me", To: []string{session}},
		{Verb: "jira search", To: []string{session}},
		{Verb: "jira transitions", To: []string{session}},
		{Verb: Name, Group: true, To: []string{
			sdk.GrantSession(sdk.SessionPlanner), sdk.GrantSession(sdk.SessionChat), sdk.GrantSession(sdk.SessionResearchChat),
			sdk.GrantSession(sdk.SessionAgentChat), sdk.GrantSession(sdk.SessionWorktreeChat), sdk.GrantSession(sdk.SessionReposChat),
		}},
	}
}

// Host is the facts and actions the module takes from the core.
type Host interface {
	RunNow(ids ...string)
	// SweepKept retries the cleanup of the tasks' kept worktrees.
	SweepKept(ctx context.Context)
	// TaskTracker is the configured tracker and its request timeout, nil without one.
	TaskTracker() (tasktracker.Tracker, time.Duration)
}

// Config is the parts the module reads.
type Config struct {
	Tasks *tasks.Tasks
	// Socket is where the CLI's Jira reads are answered.
	Socket func() (string, error)
}

// Jira is the module over a host.
type Jira struct {
	h Host
	c Config
}

// New is the module over h.
func New(h Host, c Config) *Jira { return &Jira{h: h, c: c} }

// Module is Declaration with the jobs' runs set.
func (j *Jira) Module() sdk.Module {
	m := Declaration()

	for i := range m.Jobs {
		switch m.Jobs[i].ID {
		case sdk.JobJiraTasks:
			m.Jobs[i].Run = j.refresh
		case JobRead:
			m.Jobs[i].Run = j.serveReads
		}
	}

	return m
}

// refresh caches the tasks, then runs what follows them, with or without a Jira config.
func (j *Jira) refresh(ctx context.Context) error {
	err := j.c.Tasks.RefreshJira(ctx)
	if err != nil && !errors.Is(err, tasktracker.ErrConfig) {
		return err
	}

	j.h.RunNow(sdk.JobSessionUpkeep)
	j.h.SweepKept(ctx)

	return nil
}

// serveReads answers the CLI's Jira reads on patrol's own client until ctx ends.
func (j *Jira) serveReads(ctx context.Context) error {
	t, timeout := j.h.TaskTracker()
	if t == nil {
		return nil
	}

	path, err := j.c.Socket()
	if err != nil {
		return err
	}

	return tasktracker.Serve(ctx, path, t, timeout)
}

// Declaration is the module with no run bound.
func Declaration() sdk.Module {
	return sdk.Module{Name: Name, Feature: Row(),
		Jobs: []sdk.Job{
			{ID: sdk.JobJiraTasks, Rank: 60, Class: sdk.JobClassNetwork,
				Every: 15 * time.Minute, Timeout: 90 * time.Second,
				Label: "Jira", Service: sdk.ServiceJira,
				Slot: sdk.SlotTasks, Refresh: true, Does: []string{"fetches tasks", "retries worktree cleanup"}},
			{ID: JobRead, Rank: 410, Class: sdk.JobClassLoop, Label: "Jira reads",
				Does: []string{"answers the CLI's Jira reads", "refuses every other request"}},
		},
		Keeps: sdk.Owned{Tables: []string{"jira_issue", "jira_epic_child"}},
	}
}

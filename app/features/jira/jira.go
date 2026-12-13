// Package jira is the jira feature: the Jira tasks patrol reads.
package jira

import (
	"time"

	"patrol/sdk"
)

// Name is the jira feature.
const Name = "jira"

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

// Declaration is the module with no run bound; the core binds the runs of its jobs by id.
func Declaration() sdk.Module {
	return sdk.Module{Name: Name, Feature: Row(),
		Jobs: []sdk.Job{
			{ID: sdk.JobJiraTasks, Rank: 60, Class: sdk.JobClassNetwork,
				Every: 15 * time.Minute, Timeout: 90 * time.Second,
				Label: "Jira", Service: sdk.ServiceJira,
				Slot: sdk.SlotTasks, Refresh: true, Does: []string{"fetches tasks", "retries worktree cleanup"}},
			{ID: sdk.JobJiraRead, Rank: 410, Class: sdk.JobClassLoop, Label: "Jira reads",
				Does: []string{"answers the CLI's Jira reads", "refuses every other request"}},
		},
		Keeps: sdk.Owned{Tables: []string{"jira_issue", "jira_epic_child"}},
	}
}

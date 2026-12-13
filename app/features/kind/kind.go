// Package kind is the kind feature: the devkube namespaces a part's test step leases.
package kind

import (
	"patrol/sdk"
	"patrol/sdk/standby"
)

// Name is the kind feature.
const Name = "kind"

// KeyDevkubes is the board key of the devkubes section.
const KeyDevkubes = "devkubes"

const (
	checkKind   = Name
	agentTester = "tester"
)

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 270

	return sdk.Entry{
		Order:  order,
		Role:   sdk.RoleCluster,
		What:   "The kind cluster whose devkube namespaces a part's test step leases",
		Icon:   sdk.IconBoxes,
		Needs:  []string{sdk.RoleRuntime},
		Ready:  []string{checkKind},
		Power:  &standby.Power{},
		Checks: []string{checkKind},
		Grants: grants(),
		Seats:  []sdk.Seat{{Agent: agentTester}},
	}
}

func grants() []sdk.Grant {
	task, tester := sdk.GrantSet(sdk.SetTask), sdk.GrantSeat(agentTester, Name)
	chat, reposChat := sdk.GrantSession(sdk.SessionChat), sdk.GrantSession(sdk.SessionReposChat)
	research, worktreeChat := sdk.GrantSession(sdk.SessionResearchChat), sdk.GrantSession(sdk.SessionWorktreeChat)

	shared := []string{"deploy", "down", "exec", "forward", "grpc", "http", "redis", "sql", "up", "wait"}
	out := make([]sdk.Grant, 0, len(shared))

	for _, verb := range shared {
		out = append(out, sdk.Grant{Verb: "devkube " + verb, To: []string{task, tester, chat, reposChat}})
	}

	return append(out, []sdk.Grant{
		{Verb: "devkube kind-load", To: []string{task, chat, reposChat}},
		{Verb: "devkube logs", To: []string{task, tester, chat, reposChat, worktreeChat}},
		{Verb: "devkube query", To: []string{task, tester}},
		{Verb: "devkube status", To: []string{task, tester, chat, reposChat, worktreeChat}},
		{Verb: "devkube ui-up", To: []string{research}},
		{Verb: "devkube", Group: true, To: []string{sdk.GrantSession(sdk.SessionPlanner), chat, research, reposChat, worktreeChat}},
	}...)
}

// Declaration is the module with no run bound; the sessions job fills the section's value in the board.
func Declaration() sdk.Module {
	return sdk.Module{Name: Name, Feature: Row(), Section: func() any { return DefaultSection() },
		Sections: []sdk.BoardSection{{Key: KeyDevkubes, Routes: []string{"tasks", "patrol"}, Keeper: true}},
	}
}

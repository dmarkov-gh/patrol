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
		Caps:   []sdk.Capability{sdk.CapStoreRead},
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

// Host is what the module reads of the core.
type Host interface {
	// Store is the feature's database access, nil without a database.
	Store(feature string) *sdk.Store
}

// Kind is the module over a host.
type Kind struct{ h Host }

// New is the module over h.
func New(h Host) *Kind { return &Kind{h: h} }

// Declaration is the module with no run bound; the sessions job fills the section's value in the board. The docker feature
// owns the power command.
func Declaration() sdk.Module {
	return sdk.Module{Name: Name, Feature: Row(), Section: func() any { return DefaultSection() },
		Sections: []sdk.BoardSection{{Key: KeyDevkubes, Routes: []string{"tasks", "patrol"}, Keeper: true}},
		Switches: []sdk.Switch{{Key: "kind-power", Doc: "Whether patrol starts the kind cluster when work needs it and stops it when idle",
			Default: sdk.StateOff, Store: "patrol.db: power", Advised: true,
			Values: sdk.Choices("power", "action", map[string]string{"feature": Name}, sdk.StateOn, sdk.StateOff)}},
	}
}

// Module is Declaration with the switch bound.
func (k *Kind) Module() sdk.Module {
	m := Declaration()
	m.Switches[0].IsSet = sdk.SetByRow(k.h, Name, `SELECT count(*) FROM power WHERE feature = ? AND by <> ''`, Name)
	m.Switches[0].InEffect = sdk.StateByRow(k.h, Name, `SELECT count(*) FROM power WHERE feature = ? AND "on" = 1`, Name)

	return m
}

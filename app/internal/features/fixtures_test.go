package features_test

import (
	"testing"
	"time"

	"patrol/internal/features"
	"patrol/internal/standby"
)

// manifestFixture is a manifest of the rows the package's tests read as the built-in set.
func manifestFixture(t *testing.T) *features.Manifest {
	t.Helper()

	man, err := features.NewManifest(fixtureRows(), nil)
	if err != nil {
		t.Fatal(err)
	}

	return man
}

func fixtureRows() features.Set {
	rows := features.Set{}

	const (
		storeOrder  = 1
		dockerOrder = 2
		keeper      = "keeper"
	)

	for name, row := range map[string]*features.Feature{
		"os":     {},
		"net":    {Jobs: []string{"online"}},
		"claude": {Checks: []string{"claude"}, Live: []string{"claude"}},
		"events": {Class: features.ClassCore},
		"app":    {Route: "patrol"},
		"page":   {Jobs: []string{"keeper/check-ui"}},
		"store": {
			Order: storeOrder, Expert: keeper, Route: "disk",
			Checks: []string{"disk-free"}, Ready: []string{"disk-free"},
			Jobs: []string{"backup", "disk", "keeper/check-app"},
		},
		"docker": {
			Order: dockerOrder, Role: features.RoleRuntime, Checks: []string{"docker"},
			Jobs: []string{"docker-usage", "docker-disk"},
		},
		"kind": {
			Needs: []string{features.RoleRuntime}, Checks: []string{"kind"}, Ready: []string{"kind"},
			Power: &standby.Power{Idle: time.Minute},
		},
		"jira": {
			Role: features.RoleTracker, Needs: []string{"os", "net"}, Jobs: []string{"jira", "jira-read"},
			Publishes: features.Kinds("jira"),
			Hears:     []features.Hear{{Kind: "item.state", Match: []string{"to"}, By: "a"}},
		},
		"gitlab": {Role: features.RoleForge},
		"tasks": {
			Lead: "foreman", Needs: []string{"os", features.RoleTracker, features.RoleForge, "claude"},
			Jobs: []string{"keeper/cards"},
		},
		"issues": {
			Lead: "steward", Needs: []string{"net", "claude", "store"}, Jobs: []string{"treasurer/issue-tokens"},
			Publishes: []features.Publish{{Kind: "item.state", Keys: []string{"from", "to"}}, {Kind: "step.ended"}},
			Hears:     []features.Hear{{Kind: "step.ended", By: "b"}},
		},
		"reviews": {
			Lead: "inspector", Needs: []string{"gitlab"},
			Hears: []features.Hear{{Kind: "item.state", Match: []string{"nope"}, By: "c"}},
		},
		"usage": {},
	} {
		rows[name] = *row
	}

	return rows
}

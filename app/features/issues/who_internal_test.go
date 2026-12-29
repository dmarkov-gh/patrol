package issues

import (
	"reflect"
	"testing"

	"patrol/sdk"
)

// TestWhoMayRunEachControl pins who may do what to an issue: a change of it is the user's to approve, as this file is.
func TestWhoMayRunEachControl(t *testing.T) {
	t.Parallel()

	got := map[string]sdk.Control{}

	for _, c := range controls() {
		if _, twice := got[c.Name]; twice {
			t.Errorf("control %s is declared twice", c.Name)
		}

		got[c.Name] = sdk.Control{Page: c.Page, CLI: c.CLI, Steward: c.Steward, Who: c.Who}
	}

	const user, steward, author, patrol = "user", "steward", "author", "patrol"

	want := map[string]sdk.Control{
		"intake":    {Page: []string{"intake"}, CLI: []string{"intake"}, Who: []string{user, patrol}},
		"run":       {Page: []string{"item-start", "item-stop", "item-auto"}, Who: []string{user}},
		"stop-step": {Page: []string{"issue-stop"}, CLI: []string{"issue stop"}, Who: []string{user}},
		"level": {Page: []string{"issue-level"}, CLI: []string{"issue level"}, Steward: "level",
			Who: []string{user, steward, author}},
		"retry": {Page: []string{"issue-retry"}, CLI: []string{"issue retry"}, Steward: "retry",
			Who: []string{user, steward, patrol}},
		"reset":     {Page: []string{"issue-reset"}, Steward: "retry", Who: []string{user, steward}},
		"comment":   {CLI: []string{"issue comment"}, Steward: "comment", Who: []string{user, steward, author}},
		"close":     {Page: []string{"issue-close"}, CLI: []string{"issue close"}, Steward: "close", Who: []string{user, steward}},
		"merge":     {CLI: []string{"issue merge"}, Steward: "merge", Who: []string{user, steward}},
		"accept":    {Page: []string{"item-accept"}, CLI: []string{"issue accept"}, Steward: "accept", Who: []string{user, steward}},
		"skip":      {Page: []string{"issue-skip"}, CLI: []string{"issue skip"}, Who: []string{user}},
		"drop-dep":  {CLI: []string{"issue drop-dep"}, Steward: "drop-dep", Who: []string{user, steward, patrol}},
		"dep":       {Steward: "dep", Who: []string{steward}},
		"land":      {Who: []string{user, patrol}},
		"take-pull": {Page: []string{"pull-take"}, Who: []string{user}},
		"sketch":    {Page: []string{"issue-sketch"}, Who: []string{user}},
		"live-page": {Page: []string{"issue-live"}, Who: []string{user}},
		"delete":    {Page: []string{"issue-delete"}, Who: []string{user}},
		"deputy":    {Page: []string{"deputy"}, Who: []string{user}},

		"deputy-summary": {Page: []string{"deputy-summary", "deputy-summary-read"}, Who: []string{user}},
		"deputy-mine":    {Page: []string{"deputy-mine"}, Who: []string{user}},
	}

	for name, c := range got {
		if !reflect.DeepEqual(c, want[name]) {
			t.Errorf("control %s: %#v, want %#v", name, c, want[name])
		}
	}

	for name := range want {
		if _, ok := got[name]; !ok {
			t.Errorf("control %s is gone", name)
		}
	}
}

//go:build preview

package web

import (
	"fmt"

	"patrol/internal/features"
)

const (
	previewSwitchID     = previewWaitingConfigID + 1
	previewSwitchMoveID = 48
	previewSwitchWhy    = "steward-intake: off → on"
	previewSwitchAge    = 1200
)

// previewSwitch is the steward's open recommendation to turn its intake on.
//
//nolint:goconst // canned fixture data
func previewSwitch(man *features.Manifest, now int64) Proposal {
	row := SettingChange{Was: "off", Key: "steward-intake", Value: "on", Builtin: "off",
		Store: "patrol.db: intake", Set: true, Live: true}

	for _, s := range man.AdvisedSwitches() {
		if s.Key == row.Key {
			row.Feature, row.Doc = s.Feature, s.Doc
		}
	}

	return Proposal{ID: previewSwitchID, Owner: "patrol", Author: "area:steward:5", Target: "file", Path: row.Key,
		Why: previewSwitchWhy, State: "open", At: now - previewSwitchAge,
		Changes: &ProposalChanges{Rows: []SettingChange{row}},
		Setting: &ProposalSetting{Agent: "steward", Key: row.Key, Doc: row.Doc, Now: row.Was, Value: row.Value,
			Why: "Groomed issues wait while every slot is free.", Reading: "scripts/patrol issue list: 9 groomed, 0 in work",
			Expect: "the groomed issues land within a day", Risk: "steps spend tokens overnight", ReadAfter: "24h",
			Command: "intake", Args: map[string]string{"leader": "steward", "state": row.Value}}}
}

// previewSwitchMove is the delivery that asks the user about previewSwitch.
//
//nolint:goconst // canned fixture data
func previewSwitchMove(now int64) Move {
	return Move{ID: previewSwitchMoveID, At: now - previewSwitchAge, Kind: "proposal", Sender: "area:steward:5",
		Text: previewSwitchWhy, Ref: fmt.Sprintf("proposal:%d", previewSwitchID)}
}

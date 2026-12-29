//go:build preview

package web

import (
	"slices"

	"patrol/internal/features"
)

// previewNew is the built-in feature the fixture shows as new.
const previewNew = "db"

// previewSwitched makes previewNew wait to be turned on and, with no custom feature in rows, adds two turned off and one on.
//
//nolint:goconst,mnd // canned fixture data
func previewSwitched(rows []FeatureRow, set features.Set, now int64) []FeatureRow {
	if i := slices.IndexFunc(rows, func(r FeatureRow) bool { return r.Name == previewNew }); i >= 0 {
		rows[i].Live, rows[i].Ready, rows[i].Hand = false, false, false
		rows[i].OffBy, rows[i].New, rows[i].Since = previewNew, true, now-240
	}

	if slices.ContainsFunc(rows, func(r FeatureRow) bool { return r.Class == classCustom }) {
		return rows
	}

	return append(rows, FeatureRow{
		Name: "dotfiles", Class: classCustom, What: "Syncs the user's dotfiles", Icon: set["os"].Icon,
		Since: now - 3600, Needs: []string{"os"}, OffBy: "dotfiles", Switch: true,
	}, FeatureRow{
		Name: "dotfiles-sync", Class: classCustom, What: "Pushes the notes to the backup", Icon: set["os"].Icon,
		Since: now - 3600, Needs: []string{"dotfiles"}, OffBy: "dotfiles", Switch: true,
	}, FeatureRow{
		Name: "sample", Class: classCustom, What: "Checks made-up links and shows its own pins", Icon: set["pins"].Icon,
		Since: now - 3600, Live: true, Ready: true, Switch: true,
	})
}

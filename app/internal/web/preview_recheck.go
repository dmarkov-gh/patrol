//go:build preview

package web

import "patrol/internal/tracker"

// previewRecheck is an answered recheck of ten issues with one wrong answer and its issue, and the count of the next one.
//
//nolint:mnd // canned fixture data
func previewRecheck(now int64) *DeputyRecheck {
	const land = "Land"

	row := func(item int64, title, answer, why string) DeputyRecheckRow {
		return DeputyRecheckRow{Item: item, Title: title, Answer: answer, Answered: now - 5*3600, Right: true, Why: why}
	}

	wrong := row(93, "The wait line says who holds the lane", "Rework",
		"The allowlist test names scripts/lane in the same diff, so nothing was missing")
	wrong.Right, wrong.Filed = false, 109

	return &DeputyRecheck{Counted: 3, Of: tracker.RecheckBatch, Checked: tracker.RecheckBatch, Wrong: 1, Sent: now - 6*3600,
		Rows: []DeputyRecheckRow{
			row(94, "Landed rows keep their spinner", land, "Only the page changed"),
			wrong,
			row(92, "Lane keeps a dead preview", land, "The stop reaches only the lane's own preview"),
			row(91, "Old groups show an empty head", land, "The new script only reads"),
			row(90, "Crew tiles cut long titles at wide", land, "No path of the change grants anything"),
			row(89, "The groom names its files twice", land, "The prompt lost a repeated line and no rule"),
			row(88, "The board keeps its place after a reload", land, "The scroll lives on the page alone"),
			row(87, "A stopped check frees its slot", land, "The slot goes back in the same transaction"),
			row(86, "The feed cuts a long event", land, "The full text stays one click away"),
			row(85, "A closed issue drops its preview", land, "The migration adds one column with a default"),
		}}
}

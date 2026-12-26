//go:build preview

//nolint:mnd // canned fixture data for the dev page
package errors

import (
	"context"

	"patrol/sdk"
)

// Preview is the hunt section with a fixture view, as of now, for the page's preview.
func Preview(now int64) []sdk.BoardSection {
	secs := Declaration().Sections
	for i := range secs {
		if secs[i].Key == sectionHunt {
			v := previewHunt(now)
			secs[i].Build = func(context.Context) (any, error) { return v, nil }

			return secs[i : i+1]
		}
	}

	return nil
}

// previewHunt: a hunt under way, a failed one before it, and packages checked whole, in part, clean, with issues and not yet.
func previewHunt(now int64) *HuntView {
	const (
		day    = 86400
		area   = "app/internal/area"
		msgs   = "app/internal/areamsg"
		bus    = "app/internal/bus"
		pins   = "app/features/pins"
		issues = uiRoot + "/issues"
	)

	open := HuntRun{ID: 5, State: huntRunning, Packages: []string{area, msgs}, Lines: 3870, Head: "c81d9f04b7",
		At: now - 5*60, Started: now - 4*60, Run: 2831}
	failed := HuntRun{ID: 4, State: huntFailed, Packages: []string{area}, Lines: 3990, Head: "b02e77aa10", At: now - 7*day,
		Started: now - 7*day, Ended: now - 7*day + 900, Run: 2790, Result: "timeout", Tokens: 41_000}
	found := HuntRun{ID: 3, State: huntDone, Packages: []string{bus}, Lines: 4000, Head: "a4b2e01c55", At: now - 14*day,
		Started: now - 14*day, Ended: now - 14*day + 1200, Run: 2702, Result: resultFindings, Tokens: 184_000, Issues: []int64{212, 214}}
	clean := HuntRun{ID: 2, State: huntDone, Packages: []string{pins, issues}, Lines: 3410, Head: "91c0d3e2fa", At: now - 21*day,
		Started: now - 21*day, Ended: now - 21*day + 1100, Run: 2641, Result: resultClean, Tokens: 152_000}

	return &HuntView{Limit: 4000, Next: now + 7*day - 5*60, Open: &open, Last: []HuntRun{failed, found, clean},
		Checked: []HuntPackage{
			{Name: bus, Files: 14, Lines: 9_200, Read: 6, Hunt: &found},
			{Name: pins, Files: 3, Lines: 1_180, Read: 3, Hunt: &clean},
			{Name: issues, Files: 31, Lines: 2_230, Read: 31, Hunt: &clean},
		},
		Unchecked: []HuntPackage{
			{Name: "app/features/app", Files: 4, Lines: 760},
			{Name: "app/features/bus", Files: 3, Lines: 540},
			{Name: "app/features/db", Files: 6, Lines: 1_310},
			{Name: "app/features/docker", Files: 5, Lines: 900},
			{Name: "app/features/team", Files: 5, Lines: 1_020},
			{Name: area, Files: 21, Lines: 5_640},
			{Name: "app/internal/areabrief", Files: 12, Lines: 3_100},
			{Name: msgs, Files: 4, Lines: 820},
			{Name: "app/internal/checkout", Files: 9, Lines: 2_440},
			{Name: "app/internal/gate", Files: 18, Lines: 4_900},
			{Name: "app/internal/store", Files: 11, Lines: 1_700},
			{Name: uiRoot + "/tasks", Files: 26, Lines: 4_100},
		}}
}

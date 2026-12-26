//go:build preview

package issues

import (
	"context"

	"patrol/sdk"
	"patrol/sdk/selfrelease"
)

// Preview is the module's release and pull request sections with fixture views, as of now, for the page's preview.
func Preview(now int64) []sdk.BoardSection {
	views := map[string]any{keyRelease: previewRelease(now), keyPulls: previewPulls()}

	var out []sdk.BoardSection

	secs := Declaration().Sections
	for i := range secs {
		if v, ok := views[secs[i].Key]; ok {
			secs[i].Build = func(context.Context) (any, error) { return v, nil }
			out = append(out, secs[i])
		}
	}

	return out
}

// previewPulls is a row per state; #6 is free without Take, as every free one is with no push right on origin.
func previewPulls() []PatrolPull {
	const (
		url      = "https://github.com/octo/patrol/pull/"
		asking   = "asking"
		passed   = selfrelease.CheckPassed
		failed   = selfrelease.CheckFailed
		checks   = "checks"
		octocat  = "octocat"
		hubot    = "hubot"
		monalisa = "monalisa"
	)

	// The issue ids are those of the preview's fixture issues.
	return []PatrolPull{
		{Number: 14, Title: "Add a dark theme to the sidebar", Author: octocat, URL: url + "14", Check: "running", Take: true},
		{Number: 13, Title: "Retry a clone that lost the connection", Author: hubot, URL: url + "13", Check: passed,
			Issue: 112, State: asking, Step: "review", Result: "clean"},
		{Number: 11, Title: "Fix a typo in the setup guide", Author: monalisa, URL: url + "11", Check: passed, Take: true},
		{Number: 9, Title: "Show the job's last run beside its period and keep the row on one line at any width",
			Author: octocat, URL: url + "9", Check: passed, Issue: 113, State: asking, Step: checks, Result: failed, Stuck: true},
		{Number: 8, Title: "Name the missing key when the config does not load", Author: octocat, URL: url + "8", Check: failed,
			Take: true},
		{Number: 7, Title: "Sort the repos by their last push", Author: monalisa, URL: url + "7", Check: passed,
			Issue: 114, State: "groomed"},
		{Number: 6, Title: "Add a Linux section to the setup guide", Author: octocat, URL: url + "6", Check: passed},
		{Number: 5, Title: "Bump the markdown parser", Author: hubot, URL: url + "5", Check: passed,
			Issue: 115, State: "working", Step: checks},
		{Number: 4, Title: "Say which port is taken", Author: monalisa, URL: url + "4", Check: passed,
			Issue: 116, State: "landed", Step: checks, Result: passed, SHA: "5c1d0e7"},
	}
}

func previewRelease(now int64) *PatrolRelease {
	const tag = "v1.0.0"

	return &PatrolRelease{Tag: tag, Count: 7, Patch: "v1.0.1", Minor: "v1.1.0",
		Subjects: []string{"Run a steward issue through one pipeline agent", "Show the release block in Updates"},
		Run: &ReleaseRun{Tag: tag, SHA: "9c1e5a7b3d2f4061a8b9c0d1e2f3a4b5c6d7e8f9", State: statePushed, Check: "passed",
			URL: "https://github.com/example/patrol/actions/runs/1", Page: "https://github.com/example/patrol/releases/tag/v1.0.0",
			At: now - 3600},
		Text: &ReleaseText{State: "written", At: now - 600, ID: 1, Behind: 2,
			Text: "## Issues\n\n- One agent carries an issue from start to land\n- Start, stop or retry a step from its row\n\n" +
				"## Updates\n\n- The Updates tab shows what the next release holds"}}
}

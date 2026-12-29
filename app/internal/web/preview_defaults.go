//go:build preview

package web

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"patrol/internal/tracker"
)

// previewDefaultItems are the lines the land ask lists for defaults.
func previewDefaultItems(defaults []tracker.DefaultChange) []string {
	out := make([]string, 0, len(defaults))
	for i := range defaults {
		d := &defaults[i]
		out = append(out, fmt.Sprintf("%#q", d.Feature+"."+d.Key+": "+cmp.Or(d.Was, "empty")+" → "+cmp.Or(d.Value, "empty")))
	}

	return out
}

// previewDefaultsQuestion is a land ask held for its defaults, as patrol words it.
func previewDefaultsQuestion(items ...string) string {
	return "\u2064This change needs your decision.\u2064\n\n\u2063Not landing on my own because:\u2063\n" +
		"- \u2063Default values in effect change, or were not compared (key: now → after the land):\u2063\n  - " +
		strings.Join(items, "\n  - ") +
		"\n\n\u2063Land runs the full checks and merges it into main once they pass, Rework sends it back with your comment, " +
		"Drop discards it.\u2063"
}

// history is every version of the issue's groom, spread between its filing and now, and its result at the close.
func (f *fixtureIssue) history() map[string][]tracker.DocVersion {
	out := map[string][]tracker.DocVersion{}
	now := PreviewNow()

	if f.groom != nil {
		all := append(slices.Clone(f.grooms), f.groom)
		created := previewAgo(f.age)

		var prev *tracker.Groom

		for i, g := range all {
			v := tracker.DocVersion{Version: i + 1, At: created + (now-created)*int64(i+1)/int64(len(all)+1),
				Actor: tracker.RoleLead, Body: rawJSON(g)}
			if prev != nil {
				v.Changes = tracker.GroomChanges(prev, g)
			}

			prev = g

			out[tracker.DocGroom] = append(out[tracker.DocGroom], v)
		}
	}

	if f.result != nil {
		at := previewAgo(f.closed)
		if at == 0 {
			at = now
		}

		out[tracker.DocResult] = []tracker.DocVersion{{Version: 1, At: at, Actor: tracker.RoleCoder, Body: rawJSON(f.result)}}
	}

	return out
}

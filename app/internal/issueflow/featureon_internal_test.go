package issueflow

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/flow"
)

func TestLaneNamesFeatureStartingOn(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)

	put(t, filepath.Join(root, needsJSON), `{"net": []}`)
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "needs")

	id := takeLane(t, r)

	for text, want := range map[string]string{
		`{"net": {"needs": []}, "core": {"needs": [], "class": "core"}, "extra": {"needs": []}}`: "core",
		`{"net": `: needsJSON,
	} {
		put(t, filepath.Join(r.Worktree(id), needsJSON), text)
		r.dropLane(id)

		for _, read := range []string{"a read", "the kept snapshot"} {
			i, err := r.t.Get(t.Context(), id)
			noErr(t, err)

			in := &flow.Input{Item: i}
			noErr(t, r.laneSnapshot(hostCtx(t, r), in))

			reasons := flow.TapReasons(in)
			k := slices.IndexFunc(reasons, func(x flow.Reason) bool { return x.Kind == flow.ReasonFeatureOn })

			if k < 0 || len(reasons[k].Items) != 1 || !strings.HasPrefix(reasons[k].Items[0], want) {
				t.Errorf("%s of %s: reasons %+v, want %s", read, text, reasons, want)
			}
		}
	}
}

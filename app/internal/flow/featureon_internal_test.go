package flow

import (
	"slices"
	"testing"
)

func TestTapReasonsFeatureStartingOn(t *testing.T) {
	t.Parallel()

	added := issue(&small).changed("docs/a.md").passed()
	added.in.StartsOn = []string{"digest"}

	if got := TapReasons(&added.in); len(got) != 1 || got[0].Kind != ReasonFeatureOn || !slices.Equal(got[0].Items, []string{"digest"}) {
		t.Errorf("a new feature that starts on: %+v", got)
	}
}

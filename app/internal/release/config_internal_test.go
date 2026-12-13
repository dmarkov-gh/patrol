package release

import (
	"slices"
	"testing"
)

func TestTagging(t *testing.T) {
	t.Parallel()

	r := &Tagging{TagPrefix: "release-", TitleKey: `^([A-Z]+-\d+):`}
	noErr(t, r.Compile())

	if r.Next("release-1.2.3", false) != "release-1.2.4" || r.Next("release-1.2.3", true) != "release-1.3.0" {
		t.Errorf("next %s, %s", r.Next("release-1.2.3", false), r.Next("release-1.2.3", true))
	}

	if c := (&Config{Release: *r}); c.refKind("release-2.0.0") != refTag || c.refKind("v2.0.0") != refBranch {
		t.Error("the tag prefix decides a release ref")
	}

	if got := r.keys([]string{"KEY-1: x", "[KEY-2] y", "KEY-3: z"}, "KEY-3"); !slices.Equal(got, []string{"KEY-1"}) {
		t.Errorf("keys %v", got)
	}

	if got := r.Versions([]string{"release-1.2.0", "v9.0.0", "release-1.10.0"}); !slices.Equal(got, []string{"release-1.10.0", "release-1.2.0"}) {
		t.Errorf("versions %v", got)
	}
}

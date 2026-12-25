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

	if c := (&Config{Release: *r}); c.refKind("gitlab/g/x", "release-2.0.0") != refTag || c.refKind("gitlab/g/x", "v2.0.0") != refBranch {
		t.Error("the tag prefix decides a release ref")
	}

	if got := r.keys([]string{"KEY-1: x", "[KEY-2] y", "KEY-3: z"}, "KEY-3"); !slices.Equal(got, []string{"KEY-1"}) {
		t.Errorf("keys %v", got)
	}

	if got := r.Versions([]string{"release-1.2.0", "v9.0.0", "release-1.10.0"}); !slices.Equal(got, []string{"release-1.10.0", "release-1.2.0"}) {
		t.Errorf("versions %v", got)
	}

	for _, prefix := range []string{"", "a v", "/v", "v/", "a//v"} {
		if err := (&Tagging{TagPrefix: "v", TitleKey: r.TitleKey, TagPrefixes: map[string]string{"g/x": prefix}}).Compile(); err == nil {
			t.Errorf("tag_prefixes takes %q", prefix)
		}

		if err := (&Tagging{TagPrefix: prefix, TitleKey: r.TitleKey}).Compile(); err == nil {
			t.Errorf("tag_prefix takes %q", prefix)
		}
	}
}

func TestTaggingFor(t *testing.T) {
	t.Parallel()

	const tag = "external/go/v1.2.3"

	c := &Config{Release: Tagging{TagPrefix: "v", TitleKey: `^([A-Z]+-\d+):`, TagPrefixes: map[string]string{"g/x": "external/go/v"}}}
	noErr(t, c.Release.Compile())

	for where, own := range map[string]bool{
		"g/x": true, "gitlab/g/x": true, "https://gitlab.test/g/x/-/merge_requests/7": true,
		"g/y": false, "gitlab/g/y": false, "gitlab/gg/x": false, "gitlab/bg/x": false,
	} {
		if kind := c.refKind(where, tag); (kind == refTag) != own {
			t.Errorf("%s: %s is a %s", where, tag, kind)
		}

		if kind := c.refKind(where, "v1.2.3"); (kind == refTag) == own {
			t.Errorf("%s: v1.2.3 is a %s", where, kind)
		}
	}
}

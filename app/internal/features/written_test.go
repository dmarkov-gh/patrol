package features_test

import (
	"testing"

	"patrol/internal/features"
)

func TestEventMatches(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		entry, kind string
		want        bool
	}{
		{"x.a", "x.a", true},
		{"x.a", "x.b", false},
		{"x.a", "x.*", false},
		{"x.*", "x.a", true},
		{"x.*", "x.*", true},
		{"x.*", "x", false},
		{"x.*", "xy.a", false},
		{"x", "x.a", false},
	} {
		if got := features.EventMatches(c.entry, c.kind); got != c.want {
			t.Errorf("EventMatches(%q, %q) = %v, want %v", c.entry, c.kind, got, c.want)
		}
	}
}

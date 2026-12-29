package flow

import (
	"slices"
	"testing"

	"patrol/internal/tracker"
)

func TestTapReasonsDefaults(t *testing.T) {
	t.Parallel()

	const file = "app/features/issues/issues.go"

	moved := tracker.GateReplay{Judged: 1, Defaults: []tracker.DefaultChange{{Feature: "a", Key: "n", Was: "1", Value: "2"}}}
	uncompared := tracker.GateReplay{Judged: 1, DefaultsError: "the build of main failed"}

	for _, c := range []struct {
		name string
		h    *hist
		want []string
	}{
		{"moved defaults", issue(&small).changed(file).replayed(&moved).passed(), []string{ReasonDefaults}},
		{"defaults not compared", issue(&small).changed(file).replayed(&uncompared).passed(), []string{ReasonDefaults}},
		{"no code under app", issue(&small).changed("docs/a.md").replayed(&moved).passed(), []string{}},
	} {
		if got := reasonKinds(TapReasons(&c.h.in)); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

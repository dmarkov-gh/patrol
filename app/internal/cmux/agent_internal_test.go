package cmux

import "testing"

func TestStripControl(t *testing.T) {
	t.Parallel()

	for _, c := range []struct{ name, in, want string }{
		{"escape and nul", "\x1b[31mred\x1b[0m\x00", "[31mred[0m"},
		{"keeps newline and tab", "a\nb\tc", "a\nb\tc"},
		{"keeps non-ASCII", "café ✓", "café ✓"},
		{"drops DEL and CR", "a\x7fb\rc", "abc"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			if got := stripControl(c.in); got != c.want {
				t.Fatalf("stripControl(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

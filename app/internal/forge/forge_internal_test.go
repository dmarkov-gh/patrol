package forge

import (
	"testing"
)

func TestTitle(t *testing.T) {
	t.Parallel()

	for _, c := range []struct{ current, subject, want string }{
		{"old", "new", "new"},
		{"Draft: old", "new", "Draft: new"},
		{"[Draft] old", "new", "[Draft] new"},
	} {
		if got := Title(c.current, c.subject); got != c.want {
			t.Errorf("Title(%q, %q) = %q, want %q", c.current, c.subject, got, c.want)
		}
	}
}

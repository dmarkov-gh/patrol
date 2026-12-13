package cli

import (
	"errors"
	"testing"
)

func TestTestoverlapPkg(t *testing.T) {
	t.Parallel()

	for _, p := range []string{"./internal/cli", "./internal/..."} {
		if err := testoverlapPkg(p); err != nil {
			t.Errorf("%q refused: %v", p, err)
		}
	}

	for _, p := range []string{"-exec=x", "./../x", "internal/cli", "./a b", ""} {
		if err := testoverlapPkg(p); !errors.Is(err, errUsage) {
			t.Errorf("%q: got %v, want usage error", p, err)
		}
	}
}

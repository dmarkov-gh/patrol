package patrol

import (
	"fmt"
	"os"
	"testing"

	"patrol/internal/repotest"
)

func TestMain(m *testing.M) {
	// Builds under test fill a host cache root of their own, never the user's.
	home, err := os.MkdirTemp("", "patrol-home-*")
	if err == nil {
		err = os.Setenv("HOME", home)
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	code := repotest.Run(m)

	_ = os.RemoveAll(home)

	os.Exit(code)
}

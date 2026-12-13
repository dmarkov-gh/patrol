package cli

import (
	"os"
	"testing"
)

func TestIsTerminalRefusesCharDevices(t *testing.T) {
	t.Parallel()

	for _, path := range []string{"/dev/null", "/dev/zero", "/dev/urandom"} {
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}

		if isTerminal(f) {
			t.Errorf("%s counted as a terminal", path)
		}

		_ = f.Close()
	}
}

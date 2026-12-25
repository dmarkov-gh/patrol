package cli

import (
	"os"
	"path/filepath"
	"testing"

	"patrol/internal/cmux"
)

func TestCmuxGetAnswersStepSession(t *testing.T) { //nolint:paralleltest // swaps os.Stdout
	bin := filepath.Join(t.TempDir(), "cmux")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	k := &Ctx{Context: cmux.WithBinary(t.Context(), bin), as: &caller{session: "item:1:coder:1"}}

	var err error

	out := captureStdout(t, func() {
		err = (&CmuxGet{What: "identify"}).Run(k)
	})
	if err != nil {
		t.Fatal(err)
	}

	if out != "identify\n" {
		t.Errorf("reply %q", out)
	}
}

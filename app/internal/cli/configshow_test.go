package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"patrol/internal/web"
)

// A document on stdin is read in place of the config, whose loader is not called.
func TestConfigShowStdin(t *testing.T) { //nolint:paralleltest // swaps os.Stdin and os.Stdout
	file := filepath.Join(t.TempDir(), "config.yml")
	noErr(t, os.WriteFile(file, []byte("issues: {parallel: 3}\n"), 0o600))

	in, err := os.Open(file)
	noErr(t, err)

	defer in.Close()

	stdin := os.Stdin
	os.Stdin = in

	defer func() { os.Stdin = stdin }()

	var v web.ConfigView

	out := captureStdout(t, func() {
		noErr(t, (&ConfigShow{Feature: "issues", JSON: true, Stdin: true}).Run(&Ctx{as: &caller{}}))
	})
	noErr(t, json.Unmarshal([]byte(out), &v))

	if len(v.Sections) != 1 || !slices.ContainsFunc(v.Sections[0].Rows, func(r web.ConfigRow) bool {
		return r.Key == "parallel" && r.Value == "3" && r.Set && r.Doc != "" && r.Store != ""
	}) {
		t.Errorf("show --json --stdin:\n%s", out)
	}
}

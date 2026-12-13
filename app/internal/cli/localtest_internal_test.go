package cli

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestLocalSource(t *testing.T) {
	t.Parallel()

	a := stewardApp(t, "")
	conf := filepath.Join(a.Paths.Root, "config.yml")
	noErr(t, os.WriteFile(conf, []byte("far: {enable: true, path: /x/src}\nidle: {enable: false, path: /y}\nnear: {enable: true}\n"), 0o600))

	inRoot := filepath.Join(a.Paths.Root, "local", "features")

	for name, want := range map[string]string{
		"far": "/x/src", "near": filepath.Join(inRoot, "near"), "unlisted": filepath.Join(inRoot, "unlisted"),
	} {
		if got, err := localSource(a, name); err != nil || got != want {
			t.Errorf("%s: %q, %v, want %q", name, got, err, want)
		}
	}

	if got, err := externalSources(a); err != nil || !slices.Equal(got, []string{"/x/src"}) {
		t.Errorf("external sources %v, %v, want the enabled one's", got, err)
	}

	noErr(t, os.WriteFile(conf, []byte("far: [\n"), 0o600))

	if _, err := localSource(a, "far"); err == nil {
		t.Error("a config that does not parse gave a source")
	}

	if _, err := externalSources(a); err == nil {
		t.Error("a config that does not parse gave no external sources and no error")
	}
}

func TestLocalTestName(t *testing.T) {
	t.Parallel()

	if err := localTestName("dotfiles"); err != nil {
		t.Errorf("refused: %v", err)
	}

	for _, n := range []string{"", ".", "..", "a/b", `a\b`, "../x", "-run"} {
		if err := localTestName(n); !errors.Is(err, errUsage) {
			t.Errorf("%q: got %v, want usage error", n, err)
		}
	}
}

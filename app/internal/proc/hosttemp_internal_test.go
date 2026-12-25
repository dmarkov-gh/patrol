package proc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

var errNoGetconf = errors.New("no getconf")

func lookupTemp(out string, err error) func(context.Context) (string, error) {
	return func(context.Context) (string, error) { return out, err }
}

func TestTempVars(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := filepath.Join(dir, "file")

	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{filepath.Join(dir, "none"), file} {
		if got := TempVars(path); got != nil {
			t.Errorf("%s: got %v", path, got)
		}
	}

	if got, want := TempVars(dir), []string{"TMPDIR=" + dir, "GOTMPDIR=" + dir}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestUseHostTemp(t *testing.T) {
	inherited, host := t.TempDir(), t.TempDir()
	file := filepath.Join(host, "file")

	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("TMPDIR", inherited)
	t.Setenv("GOTMPDIR", inherited)

	for name, lookup := range map[string]func(context.Context) (string, error){
		"failing":  lookupTemp(host, errNoGetconf),
		"empty":    lookupTemp("\n", nil),
		"relative": lookupTemp(".", nil),
		"missing":  lookupTemp(filepath.Join(host, "none"), nil),
		"file":     lookupTemp(file, nil),
	} {
		if err := useHostTemp(t.Context(), lookup); !errors.Is(err, errHostTemp) {
			t.Errorf("%s: got %v", name, err)
		}

		if os.Getenv("TMPDIR") != inherited || os.Getenv("GOTMPDIR") != inherited {
			t.Errorf("%s: env changed", name)
		}
	}

	if err := useHostTemp(t.Context(), lookupTemp(host+"/\n", nil)); err != nil {
		t.Fatal(err)
	}

	if got := os.TempDir(); got != host {
		t.Errorf("TempDir %q, want %q", got, host)
	}

	if v, ok := os.LookupEnv("GOTMPDIR"); ok {
		t.Errorf("GOTMPDIR still set: %q", v)
	}
}

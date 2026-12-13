package proc_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"patrol/internal/proc"
)

func TestHashFilesMatchesPerFile(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if out, err := exec.CommandContext(t.Context(), "git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}

	names := []string{"plain", "with space", "sub/nested", "new\nline", `"quoted\n`, "cr\r", "заметка"}

	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}

	for i, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(strconv.Itoa(i)+"\r\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	h := proc.NewHost()
	ctx := proc.With(t.Context(), h)

	want := make([]string, 0, len(names))

	for _, name := range names {
		blob, err := proc.Git(ctx, dir, "hash-object", "--", name)
		if err != nil {
			t.Fatal(err)
		}

		want = append(want, blob)
	}

	var calls []string

	stop := h.TraceGit(func(_ string, args []string) { calls = append(calls, args[0]) })
	defer stop()

	if got, err := proc.HashFiles(ctx, dir, nil); err != nil || got != nil || len(calls) != 0 {
		t.Fatalf("no paths: %q %v, git calls %q", got, err, calls)
	}

	got, err := proc.HashFiles(ctx, dir, names)
	if err != nil || !slices.Equal(got, want) || len(calls) != 1 {
		t.Fatalf("blobs %q %v, want %q; git calls %q", got, err, want, calls)
	}
}

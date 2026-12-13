package proc

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestIndexStampHoldsOverARacyRewrite(t *testing.T) {
	t.Parallel()

	dir, _ := gitRepo(t)
	file := filepath.Join(dir, "a.txt")
	later := time.Now().Add(time.Hour)

	add := func() {
		t.Helper()

		cmd := rawGit(t, dir, "add", "-A")

		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")

		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("add: %v: %s", err, out)
		}
	}
	write := func(body string) {
		t.Helper()

		if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}

		// A future mtime keeps the entry racy.
		if err := os.Chtimes(file, later, later); err != nil {
			t.Fatal(err)
		}
	}
	stamp := func() (string, os.FileInfo) {
		t.Helper()

		s, ok := IndexStamp(dir)
		if !ok {
			t.Fatal("no stamp")
		}

		fi, err := os.Lstat(filepath.Join(dir, ".git", "index"))
		if err != nil {
			t.Fatal(err)
		}

		return s, fi
	}

	write("a\n")
	add()

	first, before := stamp()

	add()

	second, after := stamp()
	if os.SameFile(before, after) {
		t.Fatal("the racy add did not rewrite the index")
	}

	if second != first {
		t.Error("a rewrite of an unchanged worktree moved the stamp")
	}

	write("b\n")
	add()

	if changed, _ := stamp(); changed == second {
		t.Error("a changed file kept the stamp")
	}
}

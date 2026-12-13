package gate

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAreaWritesGrantedDoc(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	docs := filepath.Join(env.Root, "docs")
	arch := filepath.Join(docs, "architecture.md")

	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(env.Root, "CLAUDE.md"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(filepath.Join(env.Root, "CLAUDE.md"), arch); err != nil {
		t.Fatal(err)
	}

	if sessionWrites("area:renovator:2", arch, &env) {
		t.Error("a symlinked granted doc was allowed")
	}

	if err := os.Remove(arch); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		name, file string
		may        bool
	}{
		{"area:renovator:2", arch, true},
		{"chat-agent-renovator", arch, true},
		{"area:renovator:2", filepath.Join(docs, "sessions.md"), false},
		{"area:renovator:2", filepath.Join(docs, "vocabulary.md"), false},
		{"area:renovator:2", filepath.Join(env.Root, "CLAUDE.md"), false},
		{"area:guard:2", arch, false},
		{"ask:renovator:2", arch, false},
	} {
		if got := sessionWrites(c.name, c.file, &env); got != c.may {
			t.Errorf("%s writing %s: %v", c.name, c.file, got)
		}
	}
}

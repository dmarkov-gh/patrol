package usage

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadAccount(t *testing.T) {
	t.Parallel()

	write := func(dir, body string) {
		t.Helper()

		if err := os.WriteFile(filepath.Join(dir, ".claude.json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	logged, empty, half := t.TempDir(), t.TempDir(), t.TempDir()
	write(logged, `{"oauthAccount":{"accountUuid":"uuid-1","organizationUuid":"org"}}`)
	write(empty, `{"oauthAccount":{}}`)
	write(half, `{"oauthAccount":{"accountUu`)

	for name, tc := range map[string]struct{ dir, want string }{
		"logged in":    {logged, "uuid-1"},
		"no account":   {empty, "dir:" + empty},
		"half written": {half, "dir:" + half},
		"missing file": {"/nonexistent/dir", "dir:/nonexistent/dir"},
	} {
		if got := ReadAccount(tc.dir); got != tc.want {
			t.Errorf("%s: ReadAccount = %q, want %q", name, got, tc.want)
		}
	}
}

func TestReadAccountDefaultDir(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	home, _ := os.UserHomeDir()
	if got, want := ReadAccount(""), "dir:"+filepath.Join(home, ".claude"); got != want {
		t.Errorf("ReadAccount empty = %q, want %q", got, want)
	}

	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"oauthAccount":{"accountUuid":"uuid-home"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	if got := ReadAccount(""); got != "uuid-home" {
		t.Errorf("ReadAccount empty = %q, want uuid-home", got)
	}
}

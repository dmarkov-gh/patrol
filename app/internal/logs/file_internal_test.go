package logs

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileKeepsFourPredecessors(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "patrol.log")
	w := &file{path: path, max: 10}

	for i := 1; i <= 6; i++ {
		if _, err := fmt.Fprintf(w, "line %d xxxxxxxxxxxx\n", i); err != nil {
			t.Fatal(err)
		}
	}

	for i, want := range []string{"line 6", "line 5", "line 4", "line 3", "line 2"} {
		name := path
		if i > 0 {
			name = fmt.Sprintf("%s.%d", path, i)
		}

		got, err := os.ReadFile(name)
		if err != nil || !strings.HasPrefix(string(got), want+" ") {
			t.Fatalf("%s = %q, %v; want line %q", name, got, err, want)
		}
	}

	if _, err := os.Stat(path + ".5"); err == nil {
		t.Fatal("patrol.log.5 exists")
	}
}

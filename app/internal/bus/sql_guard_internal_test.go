package bus

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var busTables = regexp.MustCompile(`(?i)\b(from|into|update|join)\s+(delivery|subscription)\b`)

// offenders are the non-test .go files under root, outside internal/bus and the migrations, that are not in allow and
// whose SQL names the delivery or subscription table.
func offenders(root string, allow []string) ([]string, error) {
	var out []string

	fsys := os.DirFS(root)

	err := fs.WalkDir(fsys, ".", func(rel string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir() && (rel == "internal/bus" || d.Name() == "migrations"):
			return fs.SkipDir
		case d.IsDir() || !checked(rel, allow):
			return nil
		}

		src, rerr := fs.ReadFile(fsys, rel)
		if rerr != nil {
			return rerr
		}

		if busTables.Match(src) {
			out = append(out, rel)
		}

		return nil
	})

	return out, err
}

// checked tells whether the guard reads the file rel: a non-test .go file that is not allowed.
func checked(rel string, allow []string) bool {
	return strings.HasSuffix(rel, ".go") && !strings.HasSuffix(rel, "_test.go") && !slices.Contains(allow, rel)
}

func TestNoDeliverySQLOutsideBus(t *testing.T) {
	t.Parallel()

	got, err := offenders("../..", nil)
	if err != nil {
		t.Fatal(err)
	}

	if len(got) > 0 {
		t.Errorf("SQL on delivery or subscription outside internal/bus: %v; call bus", got)
	}
}

func TestOffendersCatchesNewFile(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write := func(rel, body string) {
		path := filepath.Join(root, filepath.FromSlash(rel))

		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	const sql = "package x\n\nconst q = `UPDATE delivery SET transport = 'read'`\n"

	write("internal/stray/stray.go", sql)
	write("internal/known/known.go", sql)
	write("internal/stray/stray_test.go", sql)
	write("internal/bus/bus.go", sql)
	write("internal/store/migrations/m.go", sql)
	write("internal/clean/clean.go", "package x\n\nconst q = `SELECT 1 FROM item`\n")

	got, err := offenders(root, []string{"internal/known/known.go"})
	if err != nil {
		t.Fatal(err)
	}

	if want := []string{"internal/stray/stray.go"}; !slices.Equal(got, want) {
		t.Errorf("offenders %v; want %v", got, want)
	}
}

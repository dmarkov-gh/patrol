package repotest

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestTrimTestlog(t *testing.T) {
	t.Parallel()

	temps := []string{"/var/T", "/private/var/T"}

	tests := []struct {
		name      string
		log, want []string
	}{
		{"empty", nil, nil},
		{
			"temp paths under either spelling",
			[]string{"open /var/T", "stat /var/T/a/b", "open /private/var/T/a", "stat /private/var/T", "open /var/T/a b"},
			nil,
		},
		{
			"paths outside the temp dir",
			[]string{"open /var/Tother/a", "stat /var", "open /var/T/../mod/a.go", "open testdata/a", "stat ../b", "getenv /var/T/a"},
			[]string{"open /var/Tother/a", "stat /var", "open /var/T/../mod/a.go", "open testdata/a", "stat ../b", "getenv /var/T/a"},
		},
		{
			"repeats",
			[]string{"getenv HOME", "open /mod/a", "stat /mod/a", "getenv HOME", "open /mod/a", "open b", "open b", "stat /mod/a"},
			[]string{"getenv HOME", "open /mod/a", "stat /mod/a", "open b"},
		},
		{
			"an equal line after a chdir",
			[]string{"open a", "chdir /mod/x", "open a", "open a", "chdir /mod/x", "open a", "chdir /var/T/x"},
			[]string{"open a", "chdir /mod/x", "open a", "chdir /mod/x", "open a", "chdir /var/T/x"},
		},
		{
			"every kind of module line without keys",
			[]string{"open /mod/pkg/a", "stat a", "getenv PWD", "chdir /mod/pkg"},
			[]string{"open /mod/pkg/a", "stat a", "getenv PWD", "chdir /mod/pkg"},
		},
	}
	for _, tc := range tests {
		if got, want := string(trimTestlog(testlog(tc.log), temps, "/mod/pkg", nil)), string(testlog(tc.want)); got != want {
			t.Errorf("%s: trimTestlog = %q, want %q", tc.name, got, want)
		}
	}
}

func TestTrimTestlogKeys(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	stamp := time.Now().Add(-time.Hour)
	older, newer := stamp.Add(-time.Hour), stamp.Add(time.Minute)

	for _, file := range []string{"go.mod", "pkg/a.go", "pkg/data/in", "a/b/f", "a_b/f", "newfile/f", "newfile/g", "newdir/f", "same/f", "nokey/f", "internal/web/dist/assets/x"} {
		path := filepath.Join(root, file)
		noErr(t, os.MkdirAll(filepath.Dir(path), 0o750))
		noErr(t, os.WriteFile(path, nil, 0o600))
	}

	noErr(t, filepath.WalkDir(root, func(path string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}

		return os.Chtimes(path, older, older) //nolint:gosec // a temp dir path
	}))
	noErr(t, os.Chtimes(filepath.Join(root, "newfile", "g"), newer, newer))
	noErr(t, os.Chtimes(filepath.Join(root, "newdir"), newer, newer))
	noErr(t, os.Chtimes(filepath.Join(root, "same", "f"), stamp, stamp))

	env := map[string]string{
		appKeysStamp:               strconv.FormatInt(stamp.UnixMicro(), 10),
		appKeysRoot:                root,
		"PATROL_APPDIR__2e":        "1",
		"PATROL_APPDIR_pkg":        "2",
		"PATROL_APPDIR_pkg_2fdata": "3",
		"PATROL_APPDIR_a":          "4",
		"PATROL_APPDIR_a_2fb":      "5",
		"PATROL_APPDIR_a_5fb":      "6",
		"PATROL_APPDIR_newfile":    "7",
		"PATROL_APPDIR_newdir":     "8",
		"PATROL_APPDIR_same":       "9",

		"PATROL_APPDIR_internal_2fweb": "10",
	}
	otherRoot := map[string]string{appKeysStamp: env[appKeysStamp], appKeysRoot: t.TempDir(), "PATROL_APPDIR_pkg": "2"}
	noStamp := map[string]string{appKeysRoot: root, "PATROL_APPDIR_pkg": "2"}

	pkg := filepath.Join(root, "pkg")
	temps := []string{"/scratch"}

	tests := []struct {
		name      string
		env       map[string]string
		log, want []string
	}{
		{"a file and a listing", env, []string{"open a.go", "stat " + pkg + "/data/in", "open data"},
			[]string{"getenv PATROL_APPDIR_pkg", "getenv PATROL_APPDIR_pkg_2fdata"}},
		{"a missing path", env, []string{"stat gone", "open data/gone/x", "stat ../gone/x"},
			[]string{"getenv PATROL_APPDIR__2e", "getenv PATROL_APPDIR_pkg", "getenv PATROL_APPDIR_pkg_2fdata"}},
		{"names that differ in one separator", env, []string{"open ../a/b/f", "open ../a_b/f"},
			[]string{"getenv PATROL_APPDIR_a_2fb", "getenv PATROL_APPDIR_a_5fb"}},
		{"a file newer than the keys", env, []string{"open ../newfile/f"}, []string{"open ../newfile/f"}},
		{"a file as old as the keys", env, []string{"open ../same/f"}, []string{"open ../same/f"}},
		{"a dir newer than the keys", env, []string{"stat ../newdir/f"}, []string{"stat ../newdir/f"}},
		{"a dir without a key", env, []string{"open ../nokey"}, []string{"open ../nokey"}},
		{"the built bundle's dirs and a file in it", env,
			[]string{"stat ../internal/web/dist", "open ../internal/web/dist/assets", "open ../internal/web/dist/assets/x"},
			[]string{"getenv PATROL_APPDIR_internal_2fweb", "open ../internal/web/dist/assets/x"}},
		{"a path outside the module", env, []string{"open ../../x"}, []string{"open ../../x"}},
		{"keys of another root", otherRoot, []string{"open a.go", "getenv PWD"}, []string{"open a.go", "getenv PWD"}},
		{"keys without a stamp", noStamp, []string{"open a.go"}, []string{"open a.go"}},
		{"chdir and PWD", env,
			[]string{"getenv PWD", "chdir " + root + "/nokey", "open f", "chdir " + pkg, "open ../nokey/f", "chdir /scratch/x", "open f"},
			[]string{"open ../nokey/f", "open " + root + "/nokey/f", "stat " + root + "/nokey"}},
		{"a chdir into a keyed dir", env, []string{"chdir " + pkg + "/data"}, []string{"getenv PATROL_APPDIR_pkg_2fdata"}},
		{"another order", env, []string{"open data", "getenv HOME", "open a.go", "getenv HOME"},
			[]string{"getenv HOME", "getenv PATROL_APPDIR_pkg", "getenv PATROL_APPDIR_pkg_2fdata"}},
	}
	for _, tc := range tests {
		keys := newAppKeys(pkg, func(name string) (string, bool) {
			v, ok := tc.env[name]

			return v, ok
		})

		if got, want := string(trimTestlog(testlog(tc.log), temps, pkg, keys)), string(testlog(tc.want)); got != want {
			t.Errorf("%s: trimTestlog = %q, want %q", tc.name, got, want)
		}
	}
}

func noErr(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

// testlog is the file a test binary leaves go test for lines.
func testlog(lines []string) []byte {
	return []byte(strings.Join(append([]string{"# test log"}, lines...), "\n") + "\n")
}

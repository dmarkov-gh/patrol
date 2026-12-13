package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVendorTarget(t *testing.T) {
	t.Parallel()

	targets := []string{"deps-download", "check-lints", "check-tests"}
	outputs := map[string][]string{"deps-download": {"node_modules"}}

	second := []string{"deps-download", "check-deps-vendor", "check-lints"}
	both := map[string][]string{"deps-download": {"node_modules"}, "check-deps-vendor": {"node_modules"}}

	worktree := func(pkg, modules bool, rules ...string) string {
		w := t.TempDir()

		if rules == nil {
			rules = []string{"deps-download"}
		}

		profileWrite(t, filepath.Join(w, "Makefile"), strings.Join(rules, ":\n")+":\n")

		if pkg {
			profileWrite(t, filepath.Join(w, "package.json"), "{}")
		}

		if modules {
			if err := os.Mkdir(filepath.Join(w, "node_modules"), 0o750); err != nil {
				t.Fatal(err)
			}
		}

		return w
	}

	for name, tc := range map[string]struct {
		w, target string
		targets   []string
		outputs   map[string][]string
		want      string
	}{
		"lint without node_modules":         {worktree(true, false), "check-lints", targets, outputs, "deps-download"},
		"test without node_modules":         {worktree(true, false), "check-tests", targets, outputs, "deps-download"},
		"node_modules exists":               {worktree(true, true), "check-lints", targets, outputs, ""},
		"no package.json":                   {worktree(false, false), "check-lints", targets, outputs, ""},
		"the vendor target itself":          {worktree(true, false), "deps-download", targets, outputs, ""},
		"not a repo target":                 {worktree(true, false), "check-all", targets, outputs, ""},
		"no vendor target":                  {worktree(true, false), "check-lints", []string{"check-lints"}, map[string][]string{}, ""},
		"vendor target not in the Makefile": {worktree(true, false, "check-lints"), "check-lints", targets, outputs, ""},
		"the second vendor target is there": {
			worktree(true, false, "check-deps-vendor"), "check-lints", second, both, "check-deps-vendor",
		},
	} {
		if got := vendorTarget(tc.w, tc.target, tc.targets, tc.outputs); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

func TestVendorFirstFails(t *testing.T) {
	t.Parallel()

	var ran []string

	if err := vendorFirst("", "check-lints", func(string) error {
		ran = append(ran, "x")

		return nil
	}); err != nil || len(ran) != 0 {
		t.Errorf("no vendor: %v, ran %v", err, ran)
	}

	if err := vendorFirst("deps-download", "check-lints", func(s string) error {
		ran = append(ran, s)

		return nil
	}); err != nil || len(ran) != 1 || ran[0] != "deps-download" {
		t.Errorf("a passed vendor: %v, ran %v", err, ran)
	}

	boom := exitError{errYarnFailed, 7}
	err := vendorFirst("deps-download", "check-lints", func(string) error { return boom })

	var ee exitError

	if err == nil || !errors.As(err, &ee) || ee.code != 7 || !strings.Contains(err.Error(), "deps-download failed, check-lints not run") {
		t.Errorf("a failed vendor: %v", err)
	}
}

var errYarnFailed = errors.New("yarn failed")

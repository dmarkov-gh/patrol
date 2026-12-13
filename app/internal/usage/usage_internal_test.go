package usage

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"patrol/internal/repotest"
)

// testKeep is how long a saved reading stays in the tests.
const testKeep = 7 * 24 * time.Hour

func TestScan(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	now := time.Now()
	old := now.Add(-8 * 24 * time.Hour)

	for name, body := range map[string]string{
		"a.json":     `{"name":"DEMO-1","ctx":41.7}`,
		"b.json":     `{"ctx":50}`,
		"c.json":     `{"name":"x"}`,
		"stale.json": `{"name":"old","ctx":10}`,
		"w.json":     `{"name":"W-1","ctx":1,"dir":"/cfg/work","limits":{"seven_day":{"used_percentage":55.04,"resets_at":1794369600}}}`,
		"n.json":     `{"name":"N-1","dir":"/cfg/work","limits":null}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.Chtimes(filepath.Join(dir, "stale.json"), old, old); err != nil {
		t.Fatal(err)
	}

	u := Scan(dir, now, testKeep)
	if got := u.Ctx; len(got) != 2 || got["DEMO-1"] != 41 || got["W-1"] != 1 {
		t.Errorf("Ctx = %v, want DEMO-1:41 and W-1:1", got)
	}

	if len(u.Limits) != 1 || len(u.Limits["/cfg/work"].Windows) != 1 {
		t.Fatalf("Limits = %v, want one config dir with one window", u.Limits)
	}

	if w := u.Limits["/cfg/work"].Windows[0]; w.Name != "seven_day" || w.Percent != 55 || w.ResetsAt != 1794369600 {
		t.Errorf("window = %+v, want seven_day 55 resetting at 1794369600", w)
	}

	if _, err := os.Stat(filepath.Join(dir, "stale.json")); !os.IsNotExist(err) {
		t.Errorf("stale file kept: %v", err)
	}
}

func TestStatusline(t *testing.T) {
	t.Parallel()

	const fallback = "ctx \x1b[32m41%\x1b[0m · 5h \x1b[32m10%\x1b[0m · 7d \x1b[33m60%\x1b[0m\n"

	for _, tc := range []struct{ name, stub, want string }{
		{"no stub", "", fallback},
		{"stub draws", "echo drawn", "drawn\n"},
		{"stub fails after output", "echo part; exit 1", fallback},
		{"stub succeeds silently", "exit 0", fallback},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			if got := runStatusline(t, root, tc.stub); got != tc.want {
				t.Errorf("stdout = %q, want %q", got, tc.want)
			}

			rec, err := os.ReadFile(filepath.Join(root, ".run", "usage", "KEY_repo.json"))
			if err != nil {
				t.Fatal(err)
			}

			want := `{"name":"KEY:repo","ctx":41.7,"dir":"","limits":{"five_hour":{"used_percentage":10},"seven_day":{"used_percentage":60}}}`
			if strings.TrimSpace(string(rec)) != want {
				t.Errorf("record = %s, want %s", rec, want)
			}
		})
	}
}

// runStatusline runs a copy of scripts/statusline under root with a claude-statusline stub body, if any.
func runStatusline(t *testing.T, root, stub string) string {
	t.Helper()

	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh missing")
	}

	path, bin := installStatusline(t, root, stub)

	var stderr strings.Builder

	cmd := exec.CommandContext(t.Context(), zsh, path)
	cmd.Env = []string{"PATROL_SESSION=KEY:repo", "PATH=" + bin, "TMPPREFIX=" + root + "/zsh"}
	cmd.Stdin = strings.NewReader(`{"context_window":{"used_percentage":41.7},` +
		`"rate_limits":{"five_hour":{"used_percentage":10},"seven_day":{"used_percentage":60}}}`)
	cmd.Stderr = &stderr

	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%v: %s", err, stderr.String())
	}

	return string(out)
}

func installStatusline(t *testing.T, root, stub string) (path, bin string) {
	t.Helper()

	jq, err := exec.LookPath("jq")
	if err != nil {
		t.Skip("jq missing")
	}

	script, err := os.ReadFile(repotest.Path("scripts", "statusline"))
	if err != nil {
		t.Fatal(err)
	}

	bin = filepath.Join(root, "bin")
	path = filepath.Join(root, "scripts", "statusline")

	for _, d := range []string{bin, filepath.Dir(path)} {
		if err = os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}

	if err = os.Symlink(jq, filepath.Join(bin, "jq")); err != nil {
		t.Fatal(err)
	}

	if err = os.WriteFile(path, script, 0o600); err != nil { //nolint:gosec // path is under t.TempDir
		t.Fatal(err)
	}

	if stub != "" {
		body := []byte("#!/bin/sh\n" + stub + "\n")
		if err = os.WriteFile(filepath.Join(bin, "claude-statusline"), body, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	return path, bin
}

func TestFile(t *testing.T) {
	t.Parallel()

	if got, want := File("rollout:svc:stage:feat/x"), "rollout_svc_stage_feat_x.json"; got != want {
		t.Errorf("File = %q, want %q", got, want)
	}
}

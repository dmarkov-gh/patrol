package usage

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/dashboard"
	"patrol/internal/paths"
	"patrol/internal/session"
	"patrol/internal/usage"
)

type probeHost struct{ board *dashboard.Keeper }

func (h *probeHost) Board() *dashboard.Keeper { return h.board }

type noted struct {
	profile, account string
	limits           usage.Limits
}

type probeRig struct {
	u     *Usage
	host  *probeHost
	runs  string
	logs  bytes.Buffer
	notes []noted
}

const printUsage = `printf '%s\n' '{"type":"assistant","local_command_run":{"command":"usage"},"usage_report":` +
	`{"rate_limits":{"limits":[{"kind":"session","percent":30,"resets_at":null}]}}}'`

// newProbeRig is a usage module over profiles patrol and work in the given dirs, whose fake claude appends its
// CLAUDE_CONFIG_DIR, hooks switch and argv, one per line, to runs, then runs body.
func newProbeRig(t *testing.T, patrolDir, workDir, body string) *probeRig {
	t.Helper()

	root := t.TempDir()
	r := &probeRig{host: &probeHost{board: dashboard.NewKeeper("", nil, nil)}, runs: filepath.Join(root, "runs")}
	r.host.board.SetLogger(slog.New(slog.NewTextHandler(&r.logs, nil)))

	sessions := session.NewWith(&paths.Paths{}, nil, nil, nil, &session.Profiles{Dirs: map[string]session.Profile{
		session.RoutePatrol: {ConfigDir: patrolDir}, session.RouteWork: {ConfigDir: workDir}}})
	r.u = New(r.host, &Config{ProbeTimeout: testTimeout, ProbeAttempts: testAttempts}, Deps{Sessions: sessions, Note: func(_ context.Context, profile, account string, l usage.Limits) {
		r.notes = append(r.notes, noted{profile, account, l})
	}})
	r.u.bin = filepath.Join(root, "claude")
	script := "#!/bin/sh\n{ echo run; echo \"dir=${CLAUDE_CONFIG_DIR-unset}\"; " +
		"echo \"hooks=$CMUX_CLAUDE_HOOKS_DISABLED\"; printf '%s\\n' \"$@\"; } >> '" + r.runs + "'\n" + body + "\n"

	if err := os.WriteFile(r.u.bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	return r
}

// ran is each run's lines.
func (r *probeRig) ran(t *testing.T) [][]string {
	t.Helper()

	b, err := os.ReadFile(r.runs)
	if err != nil {
		t.Fatal(err)
	}

	runs := strings.Split(string(b), "run\n")[1:]
	out := make([][]string, 0, len(runs))

	for _, run := range runs {
		out = append(out, strings.Split(strings.TrimSuffix(run, "\n"), "\n"))
	}

	return out
}

func loginDir(t *testing.T, dir, uuid string) string {
	t.Helper()

	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, ".claude.json"), []byte(`{"oauthAccount":{"accountUuid":"`+uuid+`"}}`),
		0o600); err != nil {
		t.Fatal(err)
	}

	return dir
}

func probeArgv(dir string) []string {
	return []string{"dir=" + dir, "hooks=1", "-p", "/usage", "--output-format", "stream-json", "--verbose", "--safe-mode",
		"--strict-mcp-config", "--no-session-persistence", "--setting-sources", "", "--tools", ""}
}

// The probe bounds a test site sets.
const (
	testTimeout  = 40 * time.Second
	testAttempts = 3
)

func TestProbeUsageFeedsLimits(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	patrolDir := loginDir(t, filepath.Join(root, "patrol"), "uuid-shared")
	shared := newProbeRig(t, patrolDir, loginDir(t, filepath.Join(root, "work"), "uuid-shared"), printUsage)

	if err := shared.u.probe(t.Context()); err != nil {
		t.Fatal(err)
	}

	if runs := shared.ran(t); len(runs) != 1 || !slices.Equal(runs[0], probeArgv(patrolDir)) {
		t.Errorf("runs %q, want one for the shared account with %q", runs, probeArgv(patrolDir))
	}

	want := []usage.Window{{Name: "five_hour", Percent: 30}}
	if len(shared.notes) != 1 || shared.notes[0].account != "uuid-shared" || shared.notes[0].profile != "patrol" ||
		!shared.notes[0].limits.Complete || !slices.Equal(shared.notes[0].limits.Windows, want) {
		t.Errorf("noted %+v, want the account's complete windows", shared.notes)
	}
}

func TestProbeUsageDefaultDir(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "/stale")

	byDefault := newProbeRig(t, "", "", printUsage)

	if err := byDefault.u.probe(t.Context()); err != nil {
		t.Fatal(err)
	}

	if runs := byDefault.ran(t); len(runs) != 1 || !slices.Equal(runs[0], probeArgv("unset")) {
		t.Errorf("runs %q, want one without CLAUDE_CONFIG_DIR", runs)
	}
}

func TestProbeUsageRetries(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	dir := loginDir(t, filepath.Join(root, "patrol"), "uuid-shared")
	failed := filepath.Join(root, "failed")
	r := newProbeRig(t, dir, loginDir(t, filepath.Join(root, "work"), "uuid-shared"),
		"if [ ! -e '"+failed+"' ]; then : > '"+failed+"'; exit 1; fi\n"+printUsage)

	if err := r.u.probe(t.Context()); err != nil {
		t.Fatal(err)
	}

	if n := len(r.ran(t)); n != 2 {
		t.Errorf("%d runs, want 2", n)
	}

	if said := r.logs.String(); said != "" {
		t.Errorf("logged %q, want nothing", said)
	}

	if len(r.notes) != 1 || r.notes[0].profile != "patrol" || r.notes[0].account != "uuid-shared" {
		t.Errorf("noted %+v, want the account's limits", r.notes)
	}
}

func TestProbeUsageFailure(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name, fail, workAccount string
		warn                    bool
	}{
		{"exit 1", "exit 1", "uuid-work", false},
		{"no usage line", `echo '{"type":"result"}'; exit 0`, "uuid-work", true},
		{"empty limits", `echo '{"type":"assistant","local_command_run":{"command":"usage"},"usage_report":` +
			`{"rate_limits":{"limits":[]}}}'; exit 0`, "uuid-work", true},
		{"another profile of the account", "exit 1", "uuid-patrol", false},
	} {
		root := t.TempDir()
		patrolDir := loginDir(t, filepath.Join(root, "patrol"), "uuid-patrol")
		workDir := loginDir(t, filepath.Join(root, "work"), c.workAccount)
		r := newProbeRig(t, patrolDir, workDir,
			`if [ "$CLAUDE_CONFIG_DIR" = '`+patrolDir+`' ]; then `+c.fail+"; fi\n"+printUsage)

		if err := r.u.probe(t.Context()); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}

		if n := len(r.ran(t)); n != testAttempts+1 {
			t.Errorf("%s: %d runs, want %d", c.name, n, testAttempts+1)
		}

		said := r.logs.String()
		level := map[bool]string{true: "level=WARN", false: "level=ERROR"}[c.warn]
		other := map[bool]string{true: "level=ERROR", false: "level=WARN"}[c.warn]

		if strings.Count(said, level) != 1 || strings.Contains(said, other) || !strings.Contains(said, "probe patrol") {
			t.Errorf("%s: logged %q, want one %s named by profile", c.name, said, level)
		}

		if len(r.notes) != 1 || r.notes[0].profile != "work" || r.notes[0].account != c.workAccount {
			t.Errorf("%s: noted %+v, want the work profile alone", c.name, r.notes)
		}
	}
}

func TestProbeAttemptsAndTimeoutAreConfigured(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	patrolDir := loginDir(t, filepath.Join(root, "patrol"), "uuid-patrol")
	workDir := loginDir(t, filepath.Join(root, "work"), "uuid-work")
	r := newProbeRig(t, patrolDir, workDir, `if [ "$CLAUDE_CONFIG_DIR" = '`+patrolDir+`' ]; then exit 1; fi`+"\n"+printUsage)
	r.u.c.ProbeAttempts = 2

	if err := r.u.probe(t.Context()); err != nil {
		t.Fatal(err)
	}

	if n := len(r.ran(t)); n != 2+1 {
		t.Errorf("%d runs with usage_probe_attempts 2, want the 2 failed ones and the work profile's", n)
	}

	slow := newProbeRig(t, patrolDir, workDir, "exec sleep 30")
	slow.u.c.ProbeAttempts, slow.u.c.ProbeTimeout = 1, 100*time.Millisecond

	began := time.Now()

	if err := slow.u.probe(t.Context()); err != nil {
		t.Fatal(err)
	}

	if took := time.Since(began); took > 10*time.Second {
		t.Errorf("a read took %v, want it cut at usage_probe_timeout", took)
	}

	if !strings.Contains(slow.logs.String(), "level=ERROR") {
		t.Errorf("no failure logged: %q", slow.logs.String())
	}
}

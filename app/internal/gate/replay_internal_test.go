package gate

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/secret"
)

func driftIDs(ds []Drift) []int64 {
	ids := make([]int64, 0, len(ds))

	for i := range ds {
		ids = append(ids, ds[i].Call.ID)
	}

	return ids
}

func TestReplay(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	snap := &Snapshot{Cwd: env.Root}

	const (
		push   = "git push"
		status = "git status"
	)

	calls := []Call{
		{ID: 1, Session: "KEY", Command: push, Verdict: Allow, Env: snap},
		{ID: 2, Session: "KEY", Command: status, Verdict: Deny, Env: snap},
		{ID: 3, Session: "KEY", Command: secret.Redacted, Verdict: Allow, Env: snap},
		{ID: 4, Session: "KEY", Command: status, Verdict: Allow, Env: snap},
		{ID: 5, Session: "KEY", Command: push, Verdict: Deny, Env: snap},
		{ID: 6, Session: "KEY", Command: status, Verdict: "", Env: snap},
		{ID: 7, Session: "KEY", Command: push, Verdict: Allow},
		{ID: 8, Session: "KEY", Command: "rg git -g '*.go'", Verdict: Deny, Env: snap},
		{ID: 9, Session: "KEY", Tool: "Read", Command: push, Verdict: Allow, Env: snap},
	}

	got := Replay(calls, func(string) Env { return env })

	if got.Total != len(calls) || got.Skipped != 2 || got.NoSnapshot != 1 {
		t.Errorf("total %d skipped %d no snapshot %d", got.Total, got.Skipped, got.NoSnapshot)
	}

	if ids := driftIDs(got.NewlyRefused); !slices.Equal(ids, []int64{1}) {
		t.Errorf("newly refused %v", ids)
	}

	if ids := driftIDs(got.NewlyAllowed); !slices.Equal(ids, []int64{2, 6, 8}) || got.NewlyAllowed[2].Now != "" {
		t.Errorf("newly allowed %+v", got.NewlyAllowed)
	}

	if r := got.NewlyRefused[0]; r.Was != Allow || r.Now != Deny || r.Reason == "" {
		t.Errorf("drift %+v", r)
	}
}

func TestReplayRestoresSnapshot(t *testing.T) {
	t.Parallel()

	base, chat := chatTreeEnv(t)
	tree := chat.ChatTree

	step := base
	step.RootStep = true
	step.StepLane = filepath.Join(base.Root, "_work", "issues", "lanes", "i1")

	if err := os.MkdirAll(filepath.Join(step.StepLane, "app"), 0o755); err != nil {
		t.Fatal(err)
	}

	rec := &recorder{}

	for _, c := range []struct {
		name, cwd, cmd string
		env            Env
	}{
		{"chat-agent-coder", tree, "touch app/x.go", chat},
		{"chat-agent-coder", tree, "touch " + filepath.Join(base.Root, "app", "x.go"), chat},
		{"chat-agent-coder", tree, "git -C " + tree + " status", chat},
		{"item:1:coder:1", base.Root, "cd " + step.StepLane + " && git log -1", step},
		{"item:1:coder:1", base.Root, "git -C " + step.StepLane + " status", step},
		{"item:1:coder:1", base.Root, "touch " + filepath.Join(step.StepLane, "app", "x.go"), step},
	} {
		in := fmt.Sprintf(`{"cwd":%q,"tool_name":"Bash","tool_input":{"command":%q}}`, c.cwd, c.cmd)

		var o, e bytes.Buffer
		if err := BashHook(t.Context(), strings.NewReader(in), &o, &e, rec, c.env, c.name, func() string { return c.cwd }); err != nil {
			t.Fatal(err)
		}
	}

	calls := append(slices.Clone(rec.calls), Call{Session: "item:1:coder:1", Command: "git push", Verdict: Allow})
	for i := range calls {
		calls[i].ID = int64(i + 1)
	}

	got := Replay(calls, func(string) Env { return base })
	if len(got.NewlyAllowed)+len(got.NewlyRefused) != 0 || got.NoSnapshot != 1 || got.Total != len(calls) {
		t.Errorf("replay with snapshots: %+v", got)
	}

	for i, v := range Judge(calls, func(string) Env { return base }) {
		if c := calls[i]; v.ID != c.ID || v.Verdict != c.Verdict || v.Reason != c.Reason {
			t.Errorf("call %d %q: stored %s, judged %+v", c.ID, c.Command, c.Verdict, v)
		}
	}

	bare := slices.Clone(rec.calls)
	for i := range bare {
		bare[i].ID, bare[i].Env = int64(i+1), &Snapshot{Cwd: base.Root}
	}

	changed := 0

	for i, v := range Judge(bare, func(string) Env { return base }) {
		if v.Verdict != bare[i].Verdict {
			changed++
		}
	}

	if changed < 2 {
		t.Errorf("%d calls depend on their snapshot", changed)
	}
}

func TestCompareMismatch(t *testing.T) {
	t.Parallel()

	snap := &Snapshot{}
	calls := []Call{
		{ID: 1, Command: "a", Env: snap}, {ID: 2, Command: secret.Redacted, Env: snap}, {ID: 3, Command: "b", Env: snap},
		{ID: 4, Command: "c"}, {ID: 5, Command: "d", Env: snap}, {ID: 6, Command: "e", Env: snap},
		{ID: 7, Command: "f", Env: snap},
	}
	was := []Verdict{
		{ID: 1, Verdict: Allow}, {ID: 3, Verdict: Deny}, {ID: 5, Verdict: ""}, {ID: 6, Verdict: Deny},
		{ID: 7, Verdict: Allow},
	}
	now := []Verdict{
		{ID: 1, Verdict: Deny, Reason: "r"}, {ID: 3, Verdict: Allow}, {ID: 5, Verdict: ""}, {ID: 6, Verdict: ""},
		{ID: 7, Verdict: ""},
	}

	got, err := Compare(calls, was, now)
	if err != nil || got.Skipped != 1 || got.NoSnapshot != 1 || got.Total != len(calls) {
		t.Fatalf("%+v %v", got, err)
	}

	if !slices.Equal(driftIDs(got.NewlyRefused), []int64{1}) || !slices.Equal(driftIDs(got.NewlyAllowed), []int64{3, 6}) ||
		got.NewlyRefused[0].Reason != "r" {
		t.Errorf("drifts %+v", got)
	}

	for _, bad := range [][]Verdict{now[:2], append(slices.Clone(now), Verdict{ID: 6}), {now[0], now[2], now[1]}} {
		if _, err = Compare(calls, was, bad); !errors.Is(err, ErrVerdicts) {
			t.Errorf("%+v: %v", bad, err)
		}

		if _, err = Compare(calls, bad, now); !errors.Is(err, ErrVerdicts) {
			t.Errorf("was %+v: %v", bad, err)
		}
	}
}

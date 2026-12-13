package cli

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"patrol/internal/app"
	"patrol/internal/journal"
	"patrol/internal/roles"
	"patrol/internal/roles/rolestest"
)

func isReadWord(last, first string) bool {
	return first == "hook" || slices.Contains([]string{"show", "list", "get", "find", "log", "staffing", "tail"}, last)
}

func TestWriteMarkerReadCommands(t *testing.T) {
	t.Parallel()

	k, err := newParser(&CLI{})
	if err != nil {
		t.Fatal(err)
	}

	marked := map[string]bool{}

	for _, leaf := range k.Model.Leaves(false) {
		path := nodePath(leaf)
		marked[path] = leaf.Tag != nil && leaf.Tag.Has("write")

		if words := strings.Fields(path); marked[path] && isReadWord(words[len(words)-1], words[0]) {
			t.Errorf("%s is a read command but carries write", path)
		}
	}

	for _, path := range []string{"task set", "issue add", "issue comment", "say", "propose", "repos-sync", "worktree cherry-pick", "chat done", "chat research"} {
		if !marked[path] {
			t.Errorf("%s lacks write", path)
		}
	}

	for _, path := range []string{"run", "send", "version", "task show", "issue list", "issue overlap", "issue groups", "hook bash", "profile show", "stats-stored", "issue watch", "item ask"} {
		if marked[path] {
			t.Errorf("%s carries write", path)
		}
	}
}

func TestHeadlessRowsHoldNoWriteVerb(t *testing.T) {
	t.Parallel()

	k, err := newParser(&CLI{})
	if err != nil {
		t.Fatal(err)
	}

	marked := map[string]bool{}
	for _, leaf := range k.Model.Leaves(false) {
		marked[nodePath(leaf)] = leaf.Tag != nil && leaf.Tag.Has("write")
	}

	allowed := map[roles.Kind][]string{roles.Area: {"propose", "steward debrief [KEY]"}}

	for _, agent := range rolestest.Must().AgentNames() {
		for _, kind := range []roles.Kind{roles.Ask, roles.Area} {
			for _, verb := range rolestest.Must().For(agent, kind).Verbs {
				paths := verbCommands(t, marked, verb)
				if len(paths) == 0 {
					t.Errorf("%s %s: verb %q names no command", agent, kind, verb)
				}

				for _, path := range paths {
					if marked[path] && !slices.Contains(allowed[kind], verb) {
						t.Errorf("%s %s: verb %q reaches the write command %q", agent, kind, verb, path)
					}
				}
			}
		}
	}
}

// verbCommands are the commands of marked that verb names or covers, else the default command it passes an argument to,
// as `issue all` does.
func verbCommands(t *testing.T, marked map[string]bool, verb string) []string {
	t.Helper()

	prefix, _, _ := strings.Cut(verb, " [")

	var paths []string

	for path := range marked {
		if path == prefix || strings.HasPrefix(path, prefix+" ") {
			paths = append(paths, path)
		}
	}

	if len(paths) > 0 {
		return paths
	}

	k, err := newParser(&CLI{})
	if err != nil {
		t.Fatal(err)
	}

	kc, _, err := parse(k, strings.Fields(prefix))
	if err != nil || kc == nil || kc.Selected() == nil {
		return nil
	}

	return []string{nodePath(kc.Selected())}
}

// parsed is journalCLI over the command args parse to.
func parsed(t *testing.T, args ...string) func(c *Ctx, session string, err error) {
	t.Helper()

	var cli CLI

	k, err := newParser(&cli)
	if err != nil {
		t.Fatal(err)
	}

	kc, _, err := parse(k, args)
	if kc == nil {
		t.Fatalf("parse %v: %v", args, err)
	}

	return func(c *Ctx, session string, runErr error) { journalCLI(c, kc, session, args, runErr) }
}

func actsIn(t *testing.T, a *app.App) []journal.Event {
	t.Helper()

	events, err := journal.List(t.Context(), a.DB, &journal.Query{KindPrefixes: []string{"act."}})
	if err != nil {
		t.Fatal(err)
	}

	return events
}

func TestJournalCLISession(t *testing.T) {
	t.Parallel()

	a := stewardApp(t, "issues")
	c := &Ctx{Context: t.Context(), app: a}
	run := parsed(t, "task", "set", "DEMO-1", "title", "New")
	run(c, "item:12:coder:3", nil)

	fail := parsed(t, "issue", "comment", "5", "text")
	fail(c, "item:12:coder:3", errBoom)

	events := actsIn(t, a)
	if len(events) != 2 {
		t.Fatalf("%d acts, want 2: %+v", len(events), events)
	}

	for k, w := range []struct{ kind, args, outcome string }{
		{"act.task.set", "task set DEMO-1 title New", "ok"},
		{"act.issue.comment", "issue comment 5 text", errBoom.Error()},
	} {
		var got struct {
			Args    string `json:"args"`
			Outcome string `json:"outcome"`
		}

		e := &events[k]
		if err := json.Unmarshal(e.Payload, &got); err != nil {
			t.Fatal(err)
		}

		if e.Kind != w.kind || e.Actor != "coder" || e.Session != "item:12:coder:3" || got.Args != w.args || got.Outcome != w.outcome {
			t.Errorf("act %d: %+v %+v", k, e, got)
		}
	}
}

func TestJournalCLITarget(t *testing.T) {
	t.Parallel()

	for _, w := range []struct {
		args   []string
		task   string
		item   int64
		target string
	}{
		{[]string{"task", "set", "DEMO-1", "title", "New"}, "DEMO-1", 0, "task:DEMO-1"},
		{[]string{"issue", "comment", "5", "text"}, "", 5, "item:5"},
		{[]string{"issue", "merge", "7", "9"}, "", 7, "item:7"},
	} {
		a := stewardApp(t, "issues")
		run := parsed(t, w.args...)
		run(&Ctx{Context: t.Context(), app: a}, "", nil)

		events := actsIn(t, a)
		if len(events) != 1 {
			t.Fatalf("%v: acts %+v", w.args, events)
		}

		var got struct {
			Target string `json:"target"`
		}

		e := &events[0]
		if err := json.Unmarshal(e.Payload, &got); err != nil {
			t.Fatal(err)
		}

		if e.Task != w.task || e.Item != w.item || got.Target != w.target {
			t.Errorf("%v: %+v %+v", w.args, e, got)
		}

		if w.item != 0 {
			checkItemQuery(t, a, w.item)
		}
	}
}

func checkItemQuery(t *testing.T, a *app.App, item int64) {
	t.Helper()

	found, err := journal.List(t.Context(), a.DB, &journal.Query{Item: item})
	if err != nil || len(found) != 1 {
		t.Errorf("query item %d: %+v %v", item, found, err)
	}
}

func TestJournalCLINoTarget(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{{"say", "planner", "hi"}, {"propose", "some/path", "-m", "why"}} {
		a := stewardApp(t, "issues")
		run := parsed(t, args...)
		run(&Ctx{Context: t.Context(), app: a}, "", nil)

		events := actsIn(t, a)
		if len(events) != 1 {
			t.Fatalf("%v: acts %+v", args, events)
		}

		if e := &events[0]; e.Task != "" || e.Item != 0 || strings.Contains(string(e.Payload), "target") {
			t.Errorf("%v: %+v %s", args, e, e.Payload)
		}
	}
}

func TestJournalCLINoSession(t *testing.T) {
	t.Parallel()

	a := stewardApp(t, "issues")
	run := parsed(t, "task", "set", "DEMO-1", "title", "New")
	run(&Ctx{Context: t.Context(), app: a}, "", nil)

	events := actsIn(t, a)
	if len(events) != 1 || events[0].Actor != "user" || events[0].Session != "" || events[0].Kind != "act.task.set" {
		t.Fatalf("acts %+v", events)
	}
}

func TestJournalCLIReadOnly(t *testing.T) {
	t.Parallel()

	a := stewardApp(t, "issues")
	c := &Ctx{Context: t.Context(), app: a}

	for _, args := range [][]string{{"task", "show", "DEMO-1"}, {"issue", "list"}, {"run"}, {"send", "start", "DEMO-1"}, {"version"}} {
		run := parsed(t, args...)
		run(c, "item:12:coder:3", nil)
	}

	if events := actsIn(t, a); len(events) != 0 {
		t.Fatalf("acts %+v", events)
	}
}

func TestJournalCLIRecordFailure(t *testing.T) { //nolint:paralleltest // captureStderr swaps os.Stderr
	a := stewardApp(t, "issues")
	run := parsed(t, "task", "set", "DEMO-1", "title", "New")

	out := captureStderr(t, func() { run(&Ctx{Context: t.Context(), app: a}, "nonsense", nil) })
	if !strings.HasPrefix(out, "patrol: journal act.task.set: ") || strings.Count(out, "\n") != 1 {
		t.Errorf("stderr %q", out)
	}

	if events := actsIn(t, a); len(events) != 0 {
		t.Fatalf("acts %+v", events)
	}
}

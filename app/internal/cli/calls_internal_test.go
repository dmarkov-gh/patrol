package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"patrol/internal/textcut"
)

func callsWork(t *testing.T, commands, outputs []string) string {
	t.Helper()

	work := t.TempDir()
	dir := filepath.Join(work, "shared", "items", "7", "steps")

	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}

	var log bytes.Buffer

	for i := range commands {
		cmd, cerr := json.Marshal(commands[i])
		out, oerr := json.Marshal(outputs[i])

		if err := errors.Join(cerr, oerr); err != nil {
			t.Fatal(err)
		}

		at := time.Date(2026, 1, 2, 10, 0, i%60, 0, time.UTC).Add(time.Duration(i/60) * time.Minute).Format(time.RFC3339)

		fmt.Fprintf(&log, `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t%d","name":"Bash",`+
			`"input":{"command":%s}}]},"timestamp":%q}`+"\n", i, cmd, at)
		fmt.Fprintf(&log, `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t%d",`+
			`"content":%s}]},"timestamp":%q}`+"\n", i, out, at)
	}

	if err := os.WriteFile(filepath.Join(dir, "1-code-2.jsonl"), log.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	return work
}

func printedCalls(t *testing.T, work, text string, limit int) string {
	t.Helper()

	var out bytes.Buffer
	if err := (&CallsCmd{Text: strings.Fields(text), Limit: limit}).print(&out, work, filepath.Join(work, "run")); err != nil {
		t.Fatal(err)
	}

	return out.String()
}

func TestCallsOutput(t *testing.T) {
	t.Parallel()

	work := callsWork(t, []string{"make  demo\nsecond line", "make demo"}, []string{"built\nmore", ""})
	at := time.Unix(time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC).Unix(), 0).Format("01-02 15:04")

	want := at + " #7 1-code-2 exit 0\n  $ make  demo\n  built\n"
	joined := at + " #7 1-code-2 exit 0\n  $ make demo\n"

	if got := printedCalls(t, work, "make demo", 20); got != joined {
		t.Errorf("words joined by one space, no output line: %q, want %q", got, joined)
	}

	if got := printedCalls(t, work, "second", 20); got != want {
		t.Errorf("output = %q, want %q", got, want)
	}

	if got := printedCalls(t, work, "absent", 20); got != "no step or area run call holds this text\n" {
		t.Errorf("no match = %q", got)
	}

	for _, limit := range []int{0, -1} {
		err := (&CallsCmd{Text: []string{"make"}, Limit: limit}).print(&bytes.Buffer{}, work, filepath.Join(work, "run"))
		if !errors.Is(err, errUsage) {
			t.Errorf("limit %d: err = %v, want usage", limit, err)
		}
	}

	many := make([]string, 130)
	for i := range many {
		many[i] = fmt.Sprintf("run %d", i)
	}

	work = callsWork(t, many, many)

	for limit, count := range map[int]int{3: 3, 100: 100, 500: 100} {
		got := printedCalls(t, work, "run", limit)
		if n := strings.Count(got, "  $ "); n != count || !strings.HasSuffix(got, "  run 129\n") {
			t.Errorf("limit %d printed %d calls, want %d with the newest last", limit, n, count)
		}
	}
}

func TestCallsOutputCutsAndRedacts(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("я", callLineMax+50)
	token := "gl" + "pat-abc"
	bearer := "Authorization: " + "Bearer " + strings.Repeat("a1", 8)
	jwt := "ey" + "J" + strings.Repeat("b2", 8)
	cut := strings.Repeat("c", callLineMax-2) + " " + token

	work := callsWork(t,
		[]string{"go " + long, "go " + cut, "go\necho " + token, "go curl", "go jwt"},
		[]string{long, cut, "fine", bearer, jwt})

	got := printedCalls(t, work, "go", 20)

	for _, leak := range []string{token, "gl" + "pat", bearer, jwt, strings.Repeat("c", 20)} {
		if strings.Contains(got, leak) {
			t.Errorf("output leaks %q:\n%s", leak, got)
		}
	}

	if n := strings.Count(got, callRedacted); n != 5 {
		t.Errorf("%d redacted fields, want 5:\n%s", n, got)
	}

	for _, line := range []string{"  $ " + textcut.Ellipsis("go "+long, callLineMax), "  " + textcut.Ellipsis(long, callLineMax), "  fine"} {
		if !strings.Contains(got, line+"\n") {
			t.Errorf("output lacks %q:\n%s", line, got)
		}
	}
}

// areaCall is the log text of one Bash tool call and its result.
func areaCall(t *testing.T, id, cmd, out, at string) string {
	t.Helper()

	c, err := json.Marshal(cmd)
	if err != nil {
		t.Fatal(err)
	}

	o, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}

	return fmt.Sprintf(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":%q,"name":"Bash","input":{"command":%s}}]},"timestamp":%q}`+"\n"+
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":%q,"content":%s}]},"timestamp":%q}`+"\n", id, c, at, id, o, at)
}

// writeAreaLog writes an area run's log under work's run/areas.
func writeAreaLog(t *testing.T, work, name, text string) {
	t.Helper()

	areas := filepath.Join(work, "run", "areas")
	if err := os.MkdirAll(areas, 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(areas, name), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCallsAreaRuns(t *testing.T) {
	t.Parallel()

	token := "gl" + "pat-abc"
	long := strings.Repeat("x", callLineMax+50)
	work := t.TempDir()

	writeAreaLog(t, work, "steward-3197.jsonl", areaCall(t, "a", "preview selfdiff one", "58 same", "2026-01-02T10:00:05Z")+
		areaCall(t, "b", "preview selfdiff "+token, long, "2026-01-02T10:00:09Z"))

	other := areaCall(t, "c", "preview selfdiff other", "x", "2026-01-02T10:00:01Z")
	for _, name := range []string{"notes.jsonl.1", "steward.jsonl"} {
		writeAreaLog(t, work, name, other)
	}

	// With no _items dir the area calls are still found, newest last.
	got := printedCalls(t, work, "preview selfdiff", 20)
	if !strings.Contains(got, " area:steward:3197 exit 0\n  $ preview selfdiff one\n  58 same\n") || strings.Contains(got, "other") {
		t.Fatalf("area calls:\n%s", got)
	}

	if strings.Contains(got, token) || strings.Contains(got, long[:callLineMax+1]) || !strings.Contains(got, callRedacted) {
		t.Errorf("an area call is not cut or redacted:\n%s", got)
	}
}

func TestCallsLimitCoversStepAndAreaCalls(t *testing.T) {
	t.Parallel()

	steps := callsWork(t, []string{"preview selfdiff step"}, []string{"ok"})
	writeAreaLog(t, steps, "steward-1.jsonl", areaCall(t, "d", "preview selfdiff late", "ok", "2026-01-02T11:00:00Z"))

	both := printedCalls(t, steps, "preview selfdiff", 20)
	if i, j := strings.Index(both, "#7 1-code-2"), strings.Index(both, "area:steward:1"); i < 0 || j < i {
		t.Errorf("a step call, then the newer area call:\n%s", both)
	}

	if one := printedCalls(t, steps, "preview selfdiff", 1); strings.Contains(one, "#7") || !strings.Contains(one, "area:steward:1") {
		t.Errorf("limit 1 keeps the newest across both:\n%s", one)
	}
}

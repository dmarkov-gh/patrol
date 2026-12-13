package issueflow

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func fixtureJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}

	return string(b)
}

func useLine(at, id, command string) string {
	return fmt.Sprintf(`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":%q,`+
		`"name":"Bash","input":{"command":%s}}]},"timestamp":%q}`, id, fixtureJSON(command), at)
}

func resultOf(at, id string, content any, isError bool) string {
	return fmt.Sprintf(`{"type":"user","message":{"role":"user","content":[{"tool_use_id":%q,"type":"tool_result",`+
		`"content":%s,"is_error":%t}]},"timestamp":%q}`, id, fixtureJSON(content), isError, at)
}

func writeStepLog(t *testing.T, work, item, name string, lines ...string) {
	t.Helper()

	dir := filepath.Join(work, "shared", "items", item, "steps")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, name), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func callLines(calls []StepCall) []string {
	out := make([]string, 0, len(calls))
	for k := range calls {
		c := &calls[k]
		out = append(out, fmt.Sprintf("#%d %d-%s-%d %s %s | %s | %s", c.Item, c.Attempt, c.Step, c.Round,
			c.At.Format("15:04:05"), c.Status, c.Command, c.Output))
	}

	return out
}

func TestFindCalls(t *testing.T) {
	t.Parallel()

	const day = "2026-01-02T10:00:"

	work := t.TempDir()
	writeStepLog(t, work, "7", "1-code-2.jsonl",
		`{"type":"system","subtype":"init"}`,
		useLine(day+"00Z", "a", "make demo"),
		resultOf(day+"01Z", "a", "\nbuilt\nmore", false),
		"{broken \"tool_use\"",
		useLine(day+"02Z", "b", "make demo FAIL=1"),
		resultOf(day+"03Z", "b", "Exit code 2\n\nboom", true),
		useLine(day+"04Z", "c", "make demo denied"),
		resultOf(day+"05Z", "c", "use the other command", true),
		useLine(day+"06Z", "d", "make demo cut"),
		useLine(day+"07Z", "e", "make demo blocks"),
		resultOf(day+"08Z", "e", []map[string]string{{
			"type": "text",
			"text": "patrol: this build is 1 commit behind\npatrol: this dirty build of abc is 2 commits behind\nok",
		}}, false),
		useLine(day+"09Z", "f", "scripts/patrol calls 'make demo'"),
		resultOf(day+"10Z", "f", "x", false),
		useLine(day+"11Z", "g", "Make Demo"),
		useLine(day+"12Z", "h", "make demo "+strings.Repeat("x", callLineCap)),
		useLine(day+"13Z", "i", "make demo last"),
		resultOf(day+"14Z", "i", "", false),
	)
	writeStepLog(t, work, "7", "0-dev-env-1.jsonl", `{"type":"result","result":"done"}`)
	writeStepLog(t, work, "7", "notes.jsonl", useLine(day+"20Z", "z", "make demo stray"))
	writeStepLog(t, work, "8", "0-dev-env-1.jsonl", useLine(day+"30Z", "a", "make demo old"))

	got, err := FindCalls(work, t.TempDir(), "make demo", 20)
	if err != nil {
		t.Fatal(err)
	}

	want := []string{
		"#7 1-code-2 10:00:01 exit 0 | make demo | built",
		"#7 1-code-2 10:00:03 exit 2 | make demo FAIL=1 | boom",
		"#7 1-code-2 10:00:05 error | make demo denied | use the other command",
		"#7 1-code-2 10:00:06 - | make demo cut | ",
		"#7 1-code-2 10:00:08 exit 0 | make demo blocks | ok",
		"#7 1-code-2 10:00:14 exit 0 | make demo last | ",
		"#8 0-dev-env-1 10:00:30 - | make demo old | ",
	}
	if lines := callLines(got); !slices.Equal(lines, want) {
		t.Errorf("calls:\n%s\nwant:\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}

	if got, err := FindCalls(t.TempDir(), t.TempDir(), "make", 20); err != nil || len(got) != 0 {
		t.Errorf("no logs: %v, %v", got, err)
	}
}

func TestFindCallsNewest(t *testing.T) {
	t.Parallel()

	work := t.TempDir()
	writeStepLog(t, work, "1", "0-code-1.jsonl",
		useLine("2026-01-02T10:00:01Z", "a", "go one"),
		useLine("2026-01-02T10:00:05Z", "b", "go five"))
	writeStepLog(t, work, "2", "0-code-1.jsonl",
		useLine("2026-01-02T10:00:04Z", "a", "go four"),
		useLine("2026-01-02T10:00:02Z", "b", "go two"))
	writeStepLog(t, work, "3", "0-code-1.jsonl", useLine("2026-01-02T10:00:03Z", "a", "go three"))

	got, err := FindCalls(work, t.TempDir(), "go ", 3)
	if err != nil {
		t.Fatal(err)
	}

	commands := make([]string, 0, len(got))
	for _, c := range got {
		commands = append(commands, c.Command)
	}

	if want := []string{"go three", "go four", "go five"}; !slices.Equal(commands, want) {
		t.Errorf("commands = %v, want %v", commands, want)
	}
}

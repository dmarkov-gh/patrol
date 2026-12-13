package issueflow

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func backgroundResult(at, id, task, text string) string {
	return fmt.Sprintf(`{"type":"user","message":{"role":"user","content":[{"tool_use_id":%q,"type":"tool_result",`+
		`"content":%s,"is_error":false}]},"timestamp":%q,"tool_use_result":{"stdout":"","backgroundTaskId":%q}}`,
		id, fixtureJSON(text), at, task)
}

func taskEndLine(task, at string) string {
	end, err := time.Parse(time.RFC3339, at)
	if err != nil {
		panic(err)
	}

	return fmt.Sprintf(`{"type":"system","subtype":"task_updated","task_id":%q,"patch":{"status":"completed","end_time":%d}}`,
		task, end.UnixMilli())
}

func TestCodeCallsDurations(t *testing.T) {
	t.Parallel()

	const (
		day   = "2026-01-02T10:"
		moved = "Command did not complete within its 600s timeout and was moved to the background (ID: t1)."
	)

	work := t.TempDir()
	lines := []string{
		useLine(day+"00:00Z", "a", "make app-test"),
		resultOf(day+"00:30Z", "a", "Exit code 2\nboom", true),
		useLine(day+"01:00Z", "b", "make app-lint"),
		backgroundResult(day+"01:10Z", "b", "t1", moved),
		`{"type":"system","subtype":"task_updated","task_id":"t1","patch":{"is_backgrounded":true}}`,
		taskEndLine("t1", day+"13:00Z"),
		useLine(day+"14:00Z", "c", "go test ./x"),
		taskEndLine("t2", day+"14:40Z"),
		backgroundResult(day+"14:01Z", "c", "t2", "partial output"),
		useLine(day+"15:00Z", "d", "go vet ./x"),
		backgroundResult(day+"15:01Z", "d", "t3", "Command running in background with ID: t3"),
		useLine(day+"16:00Z", "e", "make check"),
		useLine(day+"17:00Z", "f", "go test ./y"),
		`{"type":"user","message":{"role":"user","content":[{"tool_use_id":"f","type":"tool_result",` +
			`"content":"Command running in background with ID: t1","is_error":false}]},` +
			`"timestamp":"2026-01-02T10:17:02Z","tool_use_result":"a string"}`,
	}

	refusals := neverRan()
	lines = slices.Grow(lines, 2*len(refusals))

	for i, refusal := range refusals {
		id := fmt.Sprintf("r%d", i)
		lines = append(lines, useLine(day+"18:00Z", id, "make app-test"), resultOf(day+"18:01Z", id, refusal+" no", true))
	}

	writeStepLog(t, work, "1", "0-code-1.jsonl", lines...)
	writeStepLog(t, work, "1", "0-code-2.jsonl", `{"type":"result","result":"done"}`)
	writeStepLog(t, work, "1", "0-code-3.jsonl", useLine(day+"00:00Z", "a", "ls"))

	logPath := func(name string) string { return filepath.Join(work, "shared", "items", "1", "steps", name) }

	got, whole, err := CodeCalls(logPath("0-code-1.jsonl"))
	if err != nil || !whole {
		t.Fatalf("whole %t, %v", whole, err)
	}

	want := []CodeCall{
		{CodeTest, 30 * time.Second, true},
		{CodeLint, 12 * time.Minute, true},
		{CodeTest, 40 * time.Second, true},
		{Class: CodeLint},
		{Class: CodeBoth},
		{CodeTest, 2 * time.Second, true},
	}
	if !slices.Equal(got, want) {
		t.Errorf("calls %+v, want %+v", got, want)
	}

	for name, whole := range map[string]bool{"0-code-2.jsonl": false, "0-code-3.jsonl": true, "0-code-9.jsonl": false} {
		got, w, err := CodeCalls(logPath(name))
		if err != nil || w != whole || len(got) != 0 {
			t.Errorf("%s: %+v, whole %t, %v", name, got, w, err)
		}
	}
}

func TestCodeCallsClass(t *testing.T) {
	t.Parallel()

	for class, commands := range map[string][]string{
		CodeTest: {
			`go -C $W/app test -trimpath -run '^(TestA|TestB)$' ./internal/x`, "go test ./...",
			"make -C /w app-test", "npm --prefix $W/ui run test -- src/a.test.ts", "npm run test:related",
			"scripts/patrol checks vitest src/a.test.ts", "/r/scripts/patrol checks profile ./internal/x",
			"scripts/patrol testoverlap ./internal/x", "$W/scripts/patrol localtest demo",
			"time go test ./x", "/usr/bin/time -p make app-test", "nice -n 10 go test ./x",
			"env A=1 go test ./x", "A=1 go test ./x 2>&1 | tail -5", "scripts/onbase $W ./internal/x TestA TestB",
			"/r/scripts/withdrafts --draft a.md=/d/a.md $W ./internal/x TestA",
		},
		CodeLint: {
			`go -C "$W/app" vet ./x`, "make -C $W app-vet app-lint PKGS='./x'", "npm --prefix W/ui run lint",
			"npm --prefix W/ui run lint:files -- a.ts", "npm run typecheck && npm run format:check",
			"scripts/patrol checks lint ./internal/x",
		},
		CodeBoth: {
			"make check", "make -C W check-app", "make check-ui", "make -C W ui-check",
			"make app-lint app-test", "go vet ./x; go test ./x",
		},
		"": {
			"grep -rn app-lint .", "echo 'go test'", "make app-test --help",
			"scripts/patrol checks profile --help", "scripts/onbase --help", "scripts/patrol checks wall", "go -C W tool tygo generate",
			"make -C W ui-bundle", "npm --prefix W/ui run build", "go test 'unterminated",
		},
	} {
		for _, command := range commands {
			if got := codeClass(command); got != class {
				t.Errorf("%s: class %q, want %q", strings.TrimSpace(command), got, class)
			}
		}
	}
}

package claude

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDropResultCopies(t *testing.T) {
	t.Parallel()

	line := func(result string) string {
		return `{"type":"user","message":{"content":[{"text":"x","tool_use_result":{"stdout":"nested"}}]},` +
			`"tool_use_result": ` + result + `,"timestamp":"t"}`
	}
	log := func(a, b, c string) string {
		return line(a) + "\n" + line(b) + "\n" + line(c) + "\n" + `{"tool_use_result":{"stdout":"broken"` + "\n"
	}

	in := log(`{"originalFile":"old","backgroundTaskId":"b1","stdout":"out"}`, `{"file":{"content":"x"}}`, `"Error: no"`)
	want := log(`{"backgroundTaskId":"b1"}`, `{}`, `{}`)

	got := DropResultCopies([]byte(in))
	if string(got) != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}

	if again := DropResultCopies(got); string(again) != want {
		t.Errorf("second run got %s", again)
	}
}

func TestSlimLog(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "0-code-1.jsonl")
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	for _, tc := range []struct{ text, want string }{
		{`{"data":"` + strings.Repeat("A", imageMin) + `"}` + "\n", `{"data":""}` + "\n"},
		{`{"data":"c2hvcnQ="}` + "\n", `{"data":"c2hvcnQ="}` + "\n"},
		{`{"tool_use_result":{"stdout":"out"}}` + "\n", `{"tool_use_result":{}}` + "\n"},
	} {
		if err := os.WriteFile(path, []byte(tc.text), 0o600); err != nil {
			t.Fatal(err)
		}

		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}

		if err := SlimLog(path); err != nil {
			t.Fatal(err)
		}

		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}

		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}

		if string(got) != tc.want || !info.ModTime().Equal(at) || info.Mode().Perm() != 0o600 {
			t.Errorf("got %q at %v mode %v, want %q at %v", got, info.ModTime(), info.Mode(), tc.want, at)
		}
	}

	if err := SlimLog(filepath.Join(dir, "missing.jsonl")); err != nil {
		t.Fatal(err)
	}

	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Errorf("files %v, err %v, want only the log", files, err)
	}
}

func TestBrowserFailure(t *testing.T) {
	t.Parallel()

	call := func(id, tool string) string {
		return `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"` + id +
			`","name":"mcp__browser__` + tool + `"}]}}` + "\n"
	}
	result := func(id, content string, isError bool) string {
		return fmt.Sprintf(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":%q,"content":%s,`+
			`"is_error":%t}]}}`+"\n", id, content, isError)
	}
	failed := call("a", "navigate") + result("a", `"workspace gone"`, true) +
		call("b", "reset") + result("b", `"reset"`, false) +
		call("c", "snapshot") + result("c", `[{"type":"text","text":"later"}]`, true)

	for name, c := range map[string]struct{ log, want string }{
		"all failed but reset": {failed, "workspace gone"},
		"one success":          {failed + call("d", "navigate") + result("d", `"ok"`, false), ""},
		"no browser calls":     {result("x", `"boom"`, true), ""},
		"reset alone":          {call("b", "reset") + result("b", `"reset"`, false), ""},
	} {
		if got := BrowserFailure([]byte(c.log)); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestDropImages(t *testing.T) {
	t.Parallel()

	img := strings.Repeat("ab+/", imageMin/4) + "=="
	text := strings.Repeat("plain text ", 200)
	line := func(data, base64 string) string {
		return `{"type":"user","source":{"type":"base64","data":"` + data + `"},"file":{"base64": "` + base64 + `"}}` + "\n" +
			`{"data":"c2hvcnQ=","result":"` + text + `","data_long":"` + img + `","data":"` + text + `"}` + "\n"
	}

	got := DropImages([]byte(line(img, img)))
	if want := line("", ""); string(got) != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}

	for l := range bytes.SplitSeq(bytes.TrimSpace(got), []byte("\n")) {
		if _, ok := ParseLine(l); !ok {
			t.Errorf("line does not parse: %s", l)
		}
	}
}

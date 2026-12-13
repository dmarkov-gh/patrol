package area

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStartedAndLogTail(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	write := func(name, body string) string {
		path := filepath.Join(dir, name)
		checkOK(t, os.WriteFile(path, []byte(body), 0o600))

		return path
	}

	init := write("init", `{"type":"system","subtype":"init"}`+"\n")
	if !Started(init) || Started(write("err", "claude: boom\n")) || Started(write("empty", "")) || Started(filepath.Join(dir, "none")) {
		t.Errorf("Started wrong: want true only for the log with a system line")
	}

	if got := LogTail(write("tail", "first\nboom: no config\n\n  \n")); got != "boom: no config" {
		t.Errorf("LogTail = %q, want the last non-empty line", got)
	}

	if got := LogTail(write("long", strings.Repeat("x", 300)+"\n")); len(got) != 200 {
		t.Errorf("LogTail has %d bytes, want 200", len(got))
	}

	if LogTail(write("blank", "\n\n")) != "" || LogTail(filepath.Join(dir, "none")) != "" {
		t.Errorf("LogTail of an empty or missing log should be empty")
	}
}

func TestResultReason(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	long := strings.Repeat("ё", 200)

	for name, c := range map[string]struct {
		log, want   string
		ok, apiFail bool
	}{
		"text after zero usage": {
			log: `{"type":"result","subtype":"success","duration_api_ms":0,"usage":{"input_tokens":0},"is_error":true,` +
				`"terminal_reason":"api_error","result":"API Error:\n529"}` + "\n\n  \n",
			want: "claude result success, is_error true: API Error: 529", ok: true, apiFail: true,
		},
		"errors only": {
			log:  `{"type":"result","subtype":"error_during_execution","is_error":true,"errors":["boom","bang"]}`,
			want: "claude result error_during_execution, is_error true: boom; bang", ok: true,
		},
		"errors not strings": {
			log:  `{"type":"result","subtype":"x","errors":[{"code":1}]}`,
			want: `claude result x, is_error false: [{"code":1}]`, ok: true,
		},
		"long": {
			log:  `{"type":"result","subtype":"x","result":"a` + long + `"}`,
			want: "claude result x, is_error false: a" + long[:298], ok: true,
		},
		"result then another line": {
			log: `{"type":"result","is_error":true,"terminal_reason":"api_error"}` + "\nboom\n",
		},
		"empty": {},
	} {
		path := filepath.Join(dir, name)
		checkOK(t, os.WriteFile(path, []byte(c.log), 0o600))

		if got, ok := ResultReason(path); got != c.want || ok != c.ok {
			t.Errorf("%s: ResultReason = %q, %t, want %q, %t", name, got, ok, c.want, c.ok)
		}

		if got := APIFailed(path); got != c.apiFail {
			t.Errorf("%s: APIFailed = %t, want %t", name, got, c.apiFail)
		}
	}
}

func TestLastResult(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()

	if got, err := r.LastResult(ctx, "keeper", 100); err != nil || got != "" {
		t.Fatalf("LastResult = %q, %v, want empty with no runs", got, err)
	}

	first := endRun(t, r, "keeper", KindDeep, EndNotStarted)
	second := endRun(t, r, "keeper", KindDeep, EndNoAnswer)

	open, err := r.Start(ctx, "keeper", KindDeep, "h", nil)
	checkOK(t, err)

	for _, c := range []struct {
		before int64
		want   string
	}{{first.ID, ""}, {second.ID, EndNotStarted}, {open.ID, EndNoAnswer}, {open.ID + 1, EndNoAnswer}} {
		if got, gerr := r.LastResult(ctx, "keeper", c.before); gerr != nil || got != c.want {
			t.Errorf("LastResult(before %d) = %q, %v, want %q", c.before, got, gerr, c.want)
		}
	}
}

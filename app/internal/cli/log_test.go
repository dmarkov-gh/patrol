package cli

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"patrol/internal/web"
)

func TestLogCmdBoardSplit(t *testing.T) {
	t.Parallel()

	line := func(at, sections string) string {
		return `{"time":"` + at + `","level":"INFO","msg":"` + web.SlowLinePrefix + `1, worst 250ms: ` + sections + `"}` + "\n"
	}

	const at = "2026-05-01T12:00:00Z"

	// 201 lines with areas, past the default limit: fill is 1ms to 201ms.
	var current strings.Builder
	for i := 2; i <= 201; i++ {
		current.WriteString(line(at, fmt.Sprintf("areas 1ms, fill %dms", i)))
	}

	current.WriteString(line(at, "fill 1ms, encode 10ms"))
	current.WriteString(line(at, "fill 2ms"))
	current.WriteString(line(at, "fill 4ms, encode 30ms; keys areas=3"))
	current.WriteString(line(at, "fill 9ms"))
	current.WriteString(line(at, "broken"))
	current.WriteString(line("2026-05-01T09:00:00Z", "fill 1h"))
	current.WriteString(`{"time":"` + at + `","level":"INFO","msg":"slow step"}` + "\n")

	path := filepath.Join(t.TempDir(), "patrol.log")

	for file, text := range map[string]string{path: current.String(), path + ".1": line(at, "areas 7ms, fill 1ms")} {
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	now := time.Date(2026, 5, 1, 13, 0, 0, 0, time.UTC)
	split := func(section string) string {
		var out bytes.Buffer
		if err := (&LogCmd{Since: "2h", Limit: logLimit, BoardSplit: section}).run(&out, path, now); err != nil {
			t.Fatal(err)
		}

		return out.String()
	}

	const note = "Each line holds only the worst build of its window: these are not all builds.\n"

	want := note +
		"with areas: 201 lines\n" +
		"  areas: lines 201, median 1ms, p90 1ms\n" +
		"  fill: lines 201, median 101ms, p90 181ms\n" +
		"without areas: 4 lines\n" +
		"  encode: lines 2, median 20ms, p90 30ms\n" +
		"  fill: lines 4, median 3ms, p90 9ms\n" +
		"unparsed lines: 1\n"
	if got := split("areas"); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}

	if got := split("nosuch"); !strings.HasPrefix(got, note+"with nosuch: 0 lines\nwithout nosuch: 205 lines\n") {
		t.Errorf("an empty group:\n%s", got)
	}

	for _, c := range []LogCmd{{BoardSplit: "areas", JSON: true}, {BoardSplit: "areas", Grep: "x"}} {
		if err := c.run(&bytes.Buffer{}, path, now); !errors.Is(err, errUsage) {
			t.Errorf("%+v: got %v, want usage error", c, err)
		}
	}
}

func TestLogCmdJSON(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "patrol.log")
	raw := `{"time":"2026-05-01T12:00:00Z","level":"WARN","msg":"slow step","item":1385,"step":"code"}`

	if err := os.WriteFile(path, []byte(raw+"\n"+"plain text\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 5, 1, 13, 0, 0, 0, time.UTC)

	var out bytes.Buffer
	if err := (&LogCmd{Item: "1385", Limit: logLimit, JSON: true}).run(&out, path, now); err != nil {
		t.Fatal(err)
	}

	if out.String() != raw+"\n" {
		t.Fatalf("json: got %q", out.String())
	}

	out.Reset()

	if err := (&LogCmd{Level: "warn", Since: "2h", Limit: logLimit}).run(&out, path, now); err != nil {
		t.Fatal(err)
	}

	if want := "2026-05-01T12:00:00Z WARN slow step item=1385 step=code\n"; out.String() != want {
		t.Fatalf("text: got %q, want %q", out.String(), want)
	}

	for _, c := range []LogCmd{{Level: "loud"}, {Since: "yesterday"}} {
		if err := c.run(&out, path, now); !errors.Is(err, errUsage) {
			t.Fatalf("%+v: got %v, want usage error", c, err)
		}
	}
}

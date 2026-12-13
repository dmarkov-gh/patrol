package logs_test

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/logs"
)

func TestToFileLevels(t *testing.T) { //nolint:paralleltest // sets the default logger
	old := slog.Default()

	t.Cleanup(func() { slog.SetDefault(old) })

	path := filepath.Join(t.TempDir(), "patrol.log")

	l := new(logs.Logger)
	l.Set(&logs.Config{Level: slog.LevelWarn})
	l.ToFile(path)
	slog.Info("quiet")
	slog.Warn("loud", "key", "k")

	if _, err := fmt.Fprintln(l, "direct print"); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("log = %q; want the warning and the Stderr line", data)
	}

	for i, want := range []string{"loud", "direct print"} {
		var rec map[string]any
		if err := json.Unmarshal([]byte(lines[i]), &rec); err != nil {
			t.Fatalf("line %q: %v", lines[i], err)
		}

		if rec["time"] == nil || rec["level"] != "WARN" || rec["msg"] != want {
			t.Fatalf("line %q; want a WARN record %q with time", lines[i], want)
		}
	}

	if strings.Contains(lines[1], `"source"`) {
		t.Fatalf("Stderr line %q has a source", lines[1])
	}
}

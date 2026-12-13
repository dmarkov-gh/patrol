package patrol

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/dashboard"
	"patrol/internal/paths"
	"patrol/internal/preview"
)

func TestEndPreviewLogsEndedServer(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	ps := &paths.Paths{Root: root, Work: filepath.Join(root, "_work")}
	p := &Patrol{manifest: testManifest(), board: &dashboard.Keeper{}, paths: ps, previews: preview.New(ps, nil, nil)}

	var buf bytes.Buffer

	p.board.SetLogger(slog.New(slog.NewTextHandler(&buf, nil)))

	run := filepath.Join(paths.RunOf(ps.Work), "steward")
	noErr(t, os.MkdirAll(run, 0o750))

	dead := []struct{ name, lock, log string }{
		{"lane", "preview-lane-i1.lock", "preview-i1.log"},
		{"dump", "dump-lane-i1.lock", "dump-i1.log"},
		{"main", "preview-beside.lock", "preview-beside.log"},
	}
	for _, d := range dead {
		noErr(t, os.WriteFile(filepath.Join(run, d.lock), []byte("i1 4242 10:00\n"), 0o600))
		noErr(t, os.WriteFile(filepath.Join(run, d.log), []byte(preview.PreviewEnded+"why-"+d.name+"\n"), 0o600))
	}

	p.endPreview(t.Context(), "i1", false)

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != len(dead) {
		t.Fatalf("logged %q, want one line per dead preview", lines)
	}

	for k, d := range dead {
		for _, want := range []string{"level=ERROR", "key=preview-ended", "i1: " + d.name, "why-" + d.name, filepath.Join(run, d.log)} {
			if !strings.Contains(lines[k], want) {
				t.Errorf("%s: line %q lacks %q", d.name, lines[k], want)
			}
		}
	}

	buf.Reset()
	p.endPreview(t.Context(), "i1", true)

	if buf.Len() != 0 {
		t.Errorf("with no dead preview left it logged %q", buf.String())
	}
}

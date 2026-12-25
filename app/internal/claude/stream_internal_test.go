package claude

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDropLogImages(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "0-code-1.jsonl")
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	for _, tc := range []struct{ text, want string }{
		{`{"data":"` + strings.Repeat("A", imageMin) + `"}` + "\n", `{"data":""}` + "\n"},
		{`{"data":"c2hvcnQ="}` + "\n", `{"data":"c2hvcnQ="}` + "\n"},
	} {
		if err := os.WriteFile(path, []byte(tc.text), 0o600); err != nil {
			t.Fatal(err)
		}

		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}

		if err := DropLogImages(path); err != nil {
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

	if err := DropLogImages(filepath.Join(dir, "missing.jsonl")); err != nil {
		t.Fatal(err)
	}

	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Errorf("files %v, err %v, want only the log", files, err)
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

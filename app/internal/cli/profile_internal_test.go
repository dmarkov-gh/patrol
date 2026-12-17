package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	pprofile "github.com/google/pprof/profile"

	"patrol/internal/sock"
	"patrol/internal/vitals"
)

func copyCaptures(t *testing.T) string {
	t.Helper()

	dst := t.TempDir()
	if err := os.CopyFS(dst, os.DirFS(filepath.Join("..", "profile", "testdata"))); err != nil {
		t.Fatal(err)
	}

	return dst
}

func TestProfileShowOutput(t *testing.T) {
	t.Parallel()

	dir := copyCaptures(t)

	var out bytes.Buffer
	if err := showProfile(dir, 1, "", &out); err != nil {
		t.Fatal(err)
	}

	got := out.String()
	for _, want := range []string{"capture 20261121T001500Z-slow-board", "against 20261120T234900Z-slow-board", "writer", "WaitCount", "+15", "2 x [select] [waiting on database connection]"} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%s", want, got)
		}
	}

	if strings.Index(got, "2 x [select]") > strings.Index(got, "3 x [select]") {
		t.Errorf("database wait group is not first:\n%s", got)
	}

	out.Reset()

	if err := showProfile(dir, 2, "", &out); err != nil {
		t.Fatal(err)
	}

	if got = out.String(); !strings.Contains(got, "capture 20261120T234900Z-slow-board") || strings.Contains(got, "against") {
		t.Errorf("N=2 output:\n%s", got)
	}

	if !strings.Contains(got, "no CPU profile") {
		t.Errorf("a capture without cpu.pb.gz:\n%s", got)
	}

	out.Reset()

	if err := showProfile(dir, 2, "spin", &out); err != nil {
		t.Fatal(err)
	}

	if got = out.String(); !strings.Contains(got, "no CPU profile") || strings.Contains(got, "0s") {
		t.Errorf("--func on a capture without cpu.pb.gz:\n%s", got)
	}

	writeCPU(t, filepath.Join(dir, "20261121T001500Z-slow-board"))

	checkFuncRow(t, dir, "pi", "  3s  100.0%  spin\n")
	checkFuncRow(t, dir, "absent", "  0s  0.0%  absent (not in the samples)\n")
	out.Reset()

	if err := showProfile(dir, 1, "", &out); err != nil {
		t.Fatal(err)
	}

	got = out.String()
	for _, want := range []string{"cpu 3s over 10s: 30.0% of a core", "top by flat time\n  3s  spin\n", "top by cumulative time\n  3s  main\n  3s  spin\n", "cpu by task\n  3s  0s  -\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%s", want, got)
		}
	}

	err := showProfile(dir, 3, "", &out)
	if err == nil || !strings.Contains(err.Error(), dir) {
		t.Errorf("N=3 error = %v, want one naming %s", err, dir)
	}
}

// checkFuncRow checks that --func part prints the row right after the CPU line and no pools.
func checkFuncRow(t *testing.T, dir, part, row string) {
	t.Helper()

	var out bytes.Buffer
	if err := showProfile(dir, 1, part, &out); err != nil {
		t.Fatal(err)
	}

	if got := out.String(); !strings.HasSuffix(got, "of a core\n"+row) || strings.Contains(got, "pools") {
		t.Errorf("--func %s output, want only the row %q:\n%s", part, row, got)
	}
}

// writeCPU puts a CPU profile of 3s in spin, called by main, over 10s into the capture dir.
func writeCPU(t *testing.T, dir string) {
	t.Helper()

	main, spin := &pprofile.Function{ID: 1, Name: "main"}, &pprofile.Function{ID: 2, Name: "spin"}
	outer := &pprofile.Location{ID: 1, Line: []pprofile.Line{{Function: main}}}
	leaf := &pprofile.Location{ID: 2, Line: []pprofile.Line{{Function: spin}}}
	p := &pprofile.Profile{
		SampleType:    []*pprofile.ValueType{{Type: "cpu", Unit: "nanoseconds"}},
		Sample:        []*pprofile.Sample{{Location: []*pprofile.Location{leaf, outer}, Value: []int64{int64(3 * time.Second)}}},
		Location:      []*pprofile.Location{outer, leaf},
		Function:      []*pprofile.Function{main, spin},
		DurationNanos: int64(10 * time.Second),
	}

	var buf bytes.Buffer
	if err := p.Write(&buf); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "cpu.pb.gz"), buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestProfileCapture(t *testing.T) {
	t.Parallel()

	var sent []string

	send := func(line string) error {
		sent = append(sent, line)

		return nil
	}

	root, err := os.MkdirTemp("", "pc") //nolint:usetesting // t.TempDir can pass the socket path cap
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = os.RemoveAll(root) })

	path := filepath.Join(root, "runtime.sock")

	var out bytes.Buffer
	if err = captureProfile(t.Context(), socketAt(path), send, time.Minute, &out); !errors.Is(err, ErrNotRunning) || len(sent) != 0 {
		t.Fatalf("no loop: %v, sent %v, want ErrNotRunning and nothing sent", err, sent)
	}

	l, err := sock.Listen(t.Context(), path)
	if errors.Is(err, os.ErrPermission) {
		t.Skip("the sandbox forbids binding a unix socket:", err)
	}

	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = l.Close() })

	go func() {
		conn, aerr := l.Accept()
		if aerr != nil {
			return
		}

		if eerr := json.NewEncoder(conn).Encode(vitals.Reading{}); eerr != nil {
			t.Error(eerr)
		}

		_ = conn.Close()
	}()

	if err = captureProfile(t.Context(), socketAt(path), send, time.Minute, &out); err != nil || !slices.Equal(sent, []string{"profile-capture"}) {
		t.Fatalf("running loop: %v, sent %v, want profile-capture", err, sent)
	}
}

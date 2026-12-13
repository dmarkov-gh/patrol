package cmux

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestGetAllowed(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name, what string
		args       []string
		want       string
	}{
		{"rpc", "extension.sidebar.snapshot", nil, "rpc extension.sidebar.snapshot {}"},
		{"rpc with empty params", "system.identify", []string{"{}"}, "rpc system.identify {}"},
		{"rpc verb", "rpc", []string{"workspace.list"}, "rpc workspace.list {}"},
		{"read", "list-workspaces", []string{"--window", "W"}, "list-workspaces --window W"},
		{"two-word read", "workspace", []string{"status", "--workspace", "w1"}, "workspace status --workspace w1"},
		{"events", "events", []string{"--limit", "10", "--after", "5"}, "events --no-ack --no-heartbeat --limit 10 --after 5"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			ctx, log := fakeCmux(t, "echo reply")

			got, err := Get(ctx, c.what, c.args)
			if err != nil || strings.TrimSpace(string(got)) != "reply" {
				t.Fatalf("Get = %q, %v", got, err)
			}

			calls, _ := os.ReadFile(log)
			if strings.TrimSpace(string(calls)) != c.want {
				t.Errorf("argv %q, want %q", calls, c.want)
			}
		})
	}
}

func TestGetPaneList(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		what string
		args []string
	}{{"pane.list", nil}, {"rpc", []string{"pane.list", "{}"}}} {
		ctx, log := fakeCmux(t, "echo reply")

		if _, err := Get(ctx, c.what, c.args); err != nil {
			t.Fatalf("Get %s: %v", c.what, err)
		}

		calls, _ := os.ReadFile(log)
		if strings.TrimSpace(string(calls)) != "rpc pane.list {}" {
			t.Errorf("argv %q", calls)
		}
	}
}

func TestShotRunsOneCaptureVerb(t *testing.T) {
	t.Parallel()

	ctx, log := fakeCmux(t, "echo 1200x800 4096 out.png")

	if err := Shot(ctx, "/w/K-1/shots/a.png"); err != nil {
		t.Fatal(err)
	}

	calls, _ := os.ReadFile(log)
	if strings.TrimSpace(string(calls)) != "shot --out /w/K-1/shots/a.png" {
		t.Errorf("argv %q", calls)
	}

	for _, what := range []string{"shot", "screenshot"} {
		if _, err := Get(ctx, what, []string{"--out", "/x.png"}); !errors.Is(err, ErrGetRefused) {
			t.Errorf("Get %s = %v, want ErrGetRefused", what, err)
		}
	}
}

func TestGetRefused(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name, what string
		args       []string
	}{
		{"unknown verb", "frobnicate", nil},
		{"nothing", "", nil},
		{"send", "send", []string{"--surface", "s", "ls"}},
		{"read-screen", "read-screen", nil},
		{"capture-pane", "capture-pane", nil},
		{"paste", "paste-buffer", nil},
		{"close", "close-workspace", []string{"--workspace", "w"}},
		{"mark-read", "agent", []string{"inbox", "--mark-read"}},
		{"rpc unlisted method", "rpc", []string{"surface.close", "{}"}},
		{"rpc without method", "rpc", nil},
		{"rpc of a read verb", "rpc", []string{"tree"}},
		{"rpc params", "workspace.list", []string{`{"x":1}`}},
		{"rpc extra args", "workspace.list", []string{"{}", "{}"}},
		{"read extra flag", "tree", []string{"--all"}},
		{"read flag without value", "tree", []string{"--window"}},
		{"read flag with flag value", "tree", []string{"--window", "--all"}},
		{"read repeated flag", "tree", []string{"--window", "a", "--window", "b"}},
		{"read positional", "list-panes", []string{"x"}},
		{"events over limit", "events", []string{"--limit", "51"}},
		{"events zero limit", "events", []string{"--limit", "0"}},
		{"events other flag", "events", []string{"--name", "x"}},
		{"events cursor file", "events", []string{"--cursor-file", "f"}},
		{"events bad after", "events", []string{"--after", "x"}},
		{"events heartbeat", "events", []string{"--heartbeat"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			ctx, log := fakeCmux(t, "echo reply")

			_, err := Get(ctx, c.what, c.args)
			if !errors.Is(err, ErrGetRefused) {
				t.Fatalf("error = %v, want ErrGetRefused", err)
			}

			for _, w := range []string{"extension.sidebar.snapshot", "list-pane-surfaces", "workspace status", "--limit"} {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error does not name %q: %v", w, err)
				}
			}

			if calls, _ := os.ReadFile(log); len(calls) != 0 {
				t.Errorf("reached cmux: %s", calls)
			}
		})
	}
}

const testKey = "0123456789abcdef0123456789abcdef"

func TestGetRedactsKey(t *testing.T) {
	t.Parallel()

	ctx, _ := fakeCmux(t, "echo 'tab http://127.0.0.1:1/patrol/?x=1&k="+testKey+"#frag'\necho 'tab http://127.0.0.1:1/p/?k="+testKey+"'")

	got, err := Get(ctx, "tree", nil)
	if err != nil {
		t.Fatal(err)
	}

	want := "tab http://127.0.0.1:1/patrol/?x=1&k=-#frag\ntab http://127.0.0.1:1/p/?k=-\n"
	if string(got) != want {
		t.Errorf("Get = %q, want %q", got, want)
	}
}

func TestGetRedactsKeyJSON(t *testing.T) {
	t.Parallel()

	ctx, _ := fakeCmux(t, `echo '{"a":"http://h/?x=1&k=`+testKey+`","b":"http://h/?k=`+testKey+`","c":"http://h/?a=1&k=`+testKey+`","d":"http://h/?kk=1&back=2"}'`)

	got, err := Get(ctx, "workspace.list", nil)
	if err != nil {
		t.Fatal(err)
	}

	want := `{"a":"http://h/?x=1&k=-","b":"http://h/?k=-","c":"http://h/?a=1&k=-","d":"http://h/?kk=1&back=2"}` + "\n"
	if string(got) != want {
		t.Errorf("Get = %q, want %q", got, want)
	}
}

func TestGetEventsTimeoutKeepsPartial(t *testing.T) {
	t.Parallel()

	ctx, _ := fakeCmux(t, "echo 'partial http://h/?k="+testKey+"'\nexec sleep 30")

	got, err := get(ctx, "events", nil, 3*time.Second)
	if err != nil || strings.TrimSpace(string(redactKeys(got))) != "partial http://h/?k=-" {
		t.Fatalf("Get = %q, %v", got, err)
	}
}

func TestGetEventsFailure(t *testing.T) {
	t.Parallel()

	ctx, _ := fakeCmux(t, "echo boom >&2\nexit 1")

	_, err := Get(ctx, "events", nil)
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("error = %v", err)
	}
}

package cmux

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Trimmed replies of `cmux rpc pane.list {}` as cmux 0.65.2 prints them (patrol sidebar, then with patrol-demo opened).
const (
	panesPatrol = `{
  "container_frame" : { "height" : 1056, "width" : 1058 },
  "panes" : [
    { "focused" : true, "pixel_frame" : { "height" : 1056, "width" : 1058, "x" : 240, "y" : 28 },
      "ref" : "pane:1000260021", "surface_refs" : [ "surface:1000260133" ] },
    { "dock_scope" : "global", "focused" : true, "ref" : "pane:1000260001", "surface_refs" : [ "surface:1000260003" ] }
  ]
}`
	panesDemo = `{
  "panes" : [
    { "pixel_frame" : { "height" : 1056, "width" : 529, "x" : 240, "y" : 28 },
      "ref" : "pane:1000260021", "surface_refs" : [ "surface:1000260133" ] },
    { "pixel_frame" : { "height" : 1056, "width" : 529, "x" : 769, "y" : 28 },
      "ref" : "pane:1000260022", "surface_refs" : [ "surface:1000260134" ] },
    { "dock_scope" : "global", "ref" : "pane:1000260001", "surface_refs" : [ "surface:1000260003" ] }
  ]
}`
	opened = "Opened patrol-demo as pane surface:1000260134\n"
)

// Trimmed `rpc pane.list {}` replies: panesElsewhere as captured with another workspace selected than the caller's,
// panesCaller the same shape after selecting the caller's.
const (
	callerID       = "1C35CBB9-5DD8-4DC3-A474-0C90C4540D9A"
	previousID     = "6405661B-E9BE-40D7-838D-69E8E28868C1"
	openedElse     = "Opened patrol-demo as pane surface:1000440013.\n"
	panesElsewhere = `{
  "panes" : [
    { "focused" : true, "pixel_frame" : { "height" : 1056, "width" : 1058, "x" : 240, "y" : 28 },
      "ref" : "pane:1000440003", "surface_refs" : [ "surface:1000440005" ] },
    { "dock_scope" : "global", "ref" : "pane:1000440002", "surface_refs" : [ "surface:1000440004" ] }
  ],
  "workspace_id" : "` + previousID + `",
  "workspace_ref" : "workspace:1000440002"
}`
	panesCaller = `{
  "panes" : [
    { "pixel_frame" : { "height" : 1056, "width" : 529, "x" : 240, "y" : 28 },
      "ref" : "pane:1000440000", "surface_refs" : [ "surface:1000440000", "surface:1000440012" ] },
    { "pixel_frame" : { "height" : 1056, "width" : 529, "x" : 769, "y" : 28 },
      "ref" : "pane:1000440006", "surface_refs" : [ "surface:1000440013" ] }
  ],
  "workspace_id" : "` + callerID + `",
  "workspace_ref" : "workspace:1000440000"
}`
	selectCaller   = `rpc workspace.select {"workspace_id":"` + callerID + `"}`
	selectPrevious = `rpc workspace.select {"workspace_id":"` + previousID + `"}`
	closeElse      = `rpc surface.close {"surface_id":"surface:1000440013"}`
)

var (
	errShot    = errors.New("cmux shot: no window")
	errCapture = errors.New("cmux shot: Error: internal_error: The operation couldn’t be completed. " +
		"(cmux.OwnWindowFrameCapture.Failure error 0.)")
)

// fakeRun answers cmux calls by their first words and records every argv; later, when set, answers each pane.list after
// the first.
type fakeRun struct {
	calls     [][]string
	panes     string
	later     string
	opened    string
	shotErr   error
	selectErr error
}

func (f *fakeRun) run(ctx context.Context, args ...string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	f.calls = append(f.calls, args)

	switch strings.Join(args[:min(len(args), 2)], " ") {
	case "rpc pane.list":
		reply := f.panes
		if f.later != "" {
			f.panes = f.later
		}

		return []byte(reply), nil
	case "rpc workspace.select":
		return nil, f.selectErr
	case "sidebar open":
		return []byte(f.opened), nil
	case "shot --region":
		return nil, f.shotErr
	}

	return nil, nil
}

func (f *fakeRun) argv() []string {
	out := make([]string, len(f.calls))
	for i, c := range f.calls {
		out[i] = strings.Join(c, " ")
	}

	return out
}

func TestSidebarRegionDemo(t *testing.T) {
	t.Parallel()

	f := &fakeRun{panes: panesDemo, opened: opened}
	out := t.TempDir()
	rendered := 0

	render := func() error {
		rendered++

		return nil
	}

	if _, err := sidebarShot(t.Context(), out, sidebarDemo, callerID, render, f.run, 0); err != nil {
		t.Fatal(err)
	}

	want := []string{
		"sidebar reload",
		"sidebar open patrol-demo",
		"rpc pane.list {}",
		"shot --region 769,28,240,1056 --out " + filepath.Join(out, "sidebar-demo.png"),
		`rpc surface.close {"surface_id":"surface:1000260134"}`,
	}

	if rendered != 1 || !slices.Equal(f.argv(), want) {
		t.Errorf("rendered %d, calls %q, want %q", rendered, f.argv(), want)
	}
}

func TestSidebarShotClosesPane(t *testing.T) {
	t.Parallel()

	closeCall := `rpc surface.close {"surface_id":"surface:1000260134"}`

	for _, c := range []struct {
		name string
		f    *fakeRun
		demo func() error
		open bool
	}{
		{"shot fails", &fakeRun{panes: panesDemo, opened: opened, shotErr: errShot}, func() error { return nil }, true},
		{"pane missing", &fakeRun{panes: panesPatrol, opened: opened}, func() error { return nil }, true},
		{"no surface in the reply", &fakeRun{panes: panesDemo, opened: "Opened\n"}, func() error { return nil }, false},
		{"render fails", &fakeRun{panes: panesDemo, opened: opened}, func() error { return errShot }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			_, err := sidebarShot(t.Context(), t.TempDir(), sidebarDemo, "", c.demo, c.f.run, 0)
			if err == nil {
				t.Fatal("no error")
			}

			argv := c.f.argv()
			closeAt, openAt := slices.Index(argv, closeCall), slices.Index(argv, "sidebar open patrol-demo")

			switch {
			case c.open && (openAt < 0 || closeAt < openAt):
				t.Errorf("surface.close does not follow the open: %q", argv)
			case !c.open && closeAt >= 0:
				t.Errorf("closed a pane that was never opened: %q", argv)
			}
		})
	}
}

func TestSidebarShotNamesCaptureFailure(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name   string
		err    error
		hinted bool
	}{
		{"capture failure", errCapture, true},
		{"another error", errShot, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			f := &fakeRun{panes: panesDemo, opened: opened, shotErr: c.err}

			_, err := sidebarShot(t.Context(), t.TempDir(), sidebarDemo, "", func() error { return nil }, f.run, 0)
			if !errors.Is(err, c.err) {
				t.Fatalf("err = %v, want it to wrap %v", err, c.err)
			}

			hinted := strings.Contains(err.Error(), "display is off or asleep")
			if errors.Is(err, ErrShot) != c.hinted || hinted != c.hinted || !strings.Contains(err.Error(), c.err.Error()) {
				t.Errorf("err = %v, want hinted %v", err, c.hinted)
			}
		})
	}
}

func TestSidebarShotFindsOpenedPane(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name    string
		shotErr error
	}{
		{"shot taken", nil},
		{"shot fails", errShot},
		{"cancelled during the shot", context.Canceled},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			f := &fakeRun{panes: panesElsewhere, later: panesCaller, opened: openedElse, shotErr: c.shotErr}
			out := t.TempDir()
			call := func(ctx context.Context, args ...string) ([]byte, error) {
				reply, err := f.run(ctx, args...)
				if args[0] == "shot" && errors.Is(c.shotErr, context.Canceled) {
					cancel()
				}

				return reply, err
			}

			_, err := sidebarShot(ctx, out, sidebarDemo, callerID, func() error { return nil }, call, 0)
			if !errors.Is(err, c.shotErr) {
				t.Fatalf("err = %v, want %v", err, c.shotErr)
			}

			want := []string{
				"sidebar reload",
				"sidebar open patrol-demo",
				"rpc pane.list {}",
				selectCaller,
				"rpc pane.list {}",
				"shot --region 769,28,240,1056 --out " + filepath.Join(out, "sidebar-demo.png"),
				closeElse,
				selectPrevious,
			}

			if !slices.Equal(f.argv(), want) {
				t.Errorf("calls %q, want %q", f.argv(), want)
			}
		})
	}
}

func TestSidebarShotMissingPane(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name     string
		caller   string
		f        fakeRun
		reason   string
		restores bool
	}{
		{"no caller id", "", fakeRun{panes: panesElsewhere}, "CMUX_WORKSPACE_ID is unset", false},
		{"caller on screen", previousID, fakeRun{panes: panesElsewhere}, "which is on screen", false},
		{"absent after the select", callerID, fakeRun{panes: panesElsewhere}, "after selecting it", true},
		{"select fails", callerID, fakeRun{panes: panesElsewhere, selectErr: errors.New("not_found:\nworkspace")}, "not_found: workspace", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			f := c.f
			f.opened = openedElse

			_, err := sidebarShot(t.Context(), t.TempDir(), sidebarDemo, c.caller, func() error { return nil }, f.run, 0)
			if !errors.Is(err, ErrShot) {
				t.Fatalf("err = %v, want ErrShot", err)
			}

			msg := err.Error()
			if !strings.Contains(msg, "surface:1000440013") || !strings.Contains(msg, c.reason) || strings.ContainsAny(msg, "\n{") {
				t.Errorf("err = %q, want one line naming the surface and %q, no JSON", msg, c.reason)
			}

			argv := f.argv()
			if !slices.Contains(argv, closeElse) || count(argv, "shot ") != 0 {
				t.Errorf("want the pane closed and no shot: %q", argv)
			}

			if restored := slices.Index(argv, selectPrevious) > slices.Index(argv, closeElse); c.restores != restored {
				t.Errorf("previous workspace restored %v, want %v: %q", restored, c.restores, argv)
			}
		})
	}
}

func shotSpec(t *testing.T, patrol string) *ShotSpec {
	t.Helper()

	return &ShotSpec{
		Home: t.TempDir(), Root: t.TempDir(), From: sidebarCheckout(t, patrol, plainDemo), Out: t.TempDir(),
		Replay: filepath.Join(t.TempDir(), "patrol-demo.js"), Runtime: standIn(t),
	}
}

func liveSnapshot(title string) func(context.Context) (*Snapshot, error) {
	return func(context.Context) (*Snapshot, error) {
		return &Snapshot{Workspaces: []map[string]any{{"id": "W9", "title": title, "directory": "/x"}}, Clock: 1}, nil
	}
}

func count(argv []string, prefix string) int {
	n := 0

	for _, a := range argv {
		if strings.HasPrefix(a, prefix) {
			n++
		}
	}

	return n
}

func TestShootSidebarsTwoShots(t *testing.T) {
	t.Parallel()

	f := &fakeRun{panes: panesDemo, opened: opened}
	spec := shotSpec(t, plainPatrol)

	shots, err := shootSidebars(t.Context(), spec, "", f.run, liveSnapshot("live row"), 0)
	if err != nil {
		t.Fatal(err)
	}

	want := Shots{Demo: filepath.Join(spec.Out, "sidebar-demo.png"), Live: filepath.Join(spec.Out, "sidebar-live.png")}
	if shots != want {
		t.Errorf("shots %+v, want %+v", shots, want)
	}

	argv := f.argv()
	for _, call := range []string{"sidebar reload", "sidebar open patrol-demo", "rpc surface.close"} {
		if n := count(argv, call); n != 2 {
			t.Errorf("%d %q calls, want 2: %q", n, call, argv)
		}
	}

	for _, png := range []string{want.Demo, want.Live} {
		if !slices.Contains(argv, "shot --region 769,28,240,1056 --out "+png) {
			t.Errorf("no shot of %s: %q", png, argv)
		}
	}

	replay, err := os.ReadFile(spec.Replay)
	if err != nil {
		t.Fatal(err)
	}

	if ops := replayOps(t, replay); !slices.ContainsFunc(ops, func(op SceneOp) bool { return op.Value == "live row" }) {
		t.Errorf("the last replay is not the live scene: %+v", ops)
	}
}

func TestShootSidebarsNoSnapshot(t *testing.T) {
	t.Parallel()

	f := &fakeRun{panes: panesDemo, opened: opened}
	spec := shotSpec(t, plainPatrol)

	shots, err := shootSidebars(t.Context(), spec, "", f.run, func(context.Context) (*Snapshot, error) { return nil, ErrNoBoard }, 0)
	if err != nil {
		t.Fatal(err)
	}

	if shots.Demo != filepath.Join(spec.Out, "sidebar-demo.png") || shots.Live != "" || !errors.Is(shots.NoLive, ErrNoBoard) {
		t.Errorf("shots %+v", shots)
	}

	if n := count(f.argv(), "shot --region"); n != 1 {
		t.Errorf("%d shots, want 1: %q", n, f.argv())
	}
}

func TestShootSidebarsEvalFails(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		patrol, live string
	}{
		"fixture throws": {`const ROOT = ""; throw new Error("boom");`, "live row"},
		"live throws":    {plainPatrol, "boom"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := &fakeRun{panes: panesDemo, opened: opened}
			spec := shotSpec(t, c.patrol)

			if _, err := shootSidebars(t.Context(), spec, "", f.run, liveSnapshot(c.live), 0); !errors.Is(err, ErrScene) {
				t.Errorf("err = %v, want ErrScene", err)
			}

			if len(f.calls) != 0 {
				t.Errorf("cmux called: %q", f.argv())
			}

			if _, err := os.Stat(spec.Replay); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("replay written: %v", err)
			}
		})
	}
}

func TestSurfaceOpened(t *testing.T) {
	t.Parallel()

	for in, want := range map[string]string{
		"Opened patrol-demo as pane surface:1000260134\n": "surface:1000260134",
		"Opened patrol-demo as pane surface:7":            "surface:7",
		"Opened patrol-demo\n":                            "",
	} {
		m := surfaceOpened.FindStringSubmatch(in)

		got := ""
		if m != nil {
			got = m[1]
		}

		if got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

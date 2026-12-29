package cmux

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/textcut"
)

// ErrShot matches a sidebar shot that found no frame or surface, or whose cmux call failed.
var ErrShot = errors.New("sidebar shot")

const (
	sidebarDemo   = "demo"
	sidebarLive   = "live"
	demoName      = "patrol-demo"
	replyMax      = 300
	demoSettle    = 700 * time.Millisecond
	regionParts   = 4
	methodPane    = "pane.list"
	methodSurface = "surface.close"
	methodSelect  = "workspace.select"
	callerEnv     = "CMUX_WORKSPACE_ID"

	captureFailure = "OwnWindowFrameCapture.Failure"
	captureHint    = "cmux could not capture its window, most likely because the display is off or asleep " +
		"(a locked screen is possible, unverified): rerun with the display on and unlocked; " +
		"if the step cannot wait, say in the report that the sidebar was not looked at"
)

// SidebarWidth is cmux's sidebar width in points, fixed.
const SidebarWidth = 240.0

var surfaceOpened = regexp.MustCompile(`as pane (surface:[\w-]+)`)

type runner func(ctx context.Context, args ...string) ([]byte, error)

// frame is a pane's rectangle in window points, the unit `cmux shot --region` takes.
type frame struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

type pane struct {
	PixelFrame  *frame   `json:"pixel_frame"`
	SurfaceRefs []string `json:"surface_refs"`
}

// ShotSpec is what ShootSidebars shoots: From's cmux/*.js with the Root checkout path, evaluated on Runtime, the replay written to
// Replay and the PNGs to Out.
type ShotSpec struct {
	Home, Root, From, Out, Replay string
	Runtime                       []byte
}

// Shots are the PNG paths; without a live shot NoLive says why.
type Shots struct {
	Demo, Live string
	NoLive     error
}

// ShootSidebars evaluates the fixture scene and, when the live cmux has a board, the live scene outside cmux, then
// shoots each as a still replay; an evaluation error returns before cmux is called.
func ShootSidebars(ctx context.Context, spec *ShotSpec) (Shots, error) {
	return shootSidebars(ctx, spec, os.Getenv(callerEnv), run, TakeSnapshot, demoSettle)
}

func shootSidebars(ctx context.Context, spec *ShotSpec, caller string, call runner,
	snapshot func(context.Context) (*Snapshot, error), settle time.Duration,
) (Shots, error) {
	var shots Shots

	demo, err := DemoScene(ctx, spec.Runtime, spec.Root, spec.From, time.Now())
	if err != nil {
		return shots, err
	}

	var live *Scene

	snap, err := snapshot(ctx)
	if err != nil {
		shots.NoLive = err
	} else if live, err = LiveScene(ctx, spec.Runtime, spec.Root, spec.From, snap); err != nil {
		return shots, err
	}

	shoot := func(name string, s *Scene) (string, error) {
		return sidebarShot(ctx, spec.Out, name, caller, func() error {
			_, ierr := InstallReplay(spec.Home, spec.Replay, s, SidebarWidth)

			return ierr
		}, call, settle)
	}

	if shots.Demo, err = shoot(sidebarDemo, demo); err != nil {
		return shots, err
	}

	if live != nil {
		if shots.Live, err = shoot(sidebarLive, live); err != nil {
			return shots, err
		}
	}

	return shots, nil
}

func sidebarShot(ctx context.Context, out, name, caller string, demo func() error, call runner, settle time.Duration,
) (path string, err error) {
	if err = os.MkdirAll(out, 0o755); err != nil {
		return "", fmt.Errorf("%w: %w", ErrShot, err)
	}

	path = filepath.Join(out, "sidebar-"+name+".png")

	region, closePane, err := demoRegion(ctx, caller, demo, call, settle)
	if closePane != nil {
		defer func() { err = errors.Join(err, closePane()) }()
	}

	if err != nil {
		return "", err
	}

	if _, err = call(ctx, "shot", "--region", region, "--out", path); err != nil {
		if strings.Contains(err.Error(), captureFailure) {
			err = fmt.Errorf("%w: %w; %s", ErrShot, err, captureHint)
		}

		return "", err
	}

	return path, nil
}

// openDemo renders and opens the demo sidebar as a pane and returns its surface and the call that closes the pane.
func openDemo(ctx context.Context, demo func() error, call runner) (ref string, closePane func() error, err error) {
	err = demo()
	if err != nil {
		return "", nil, err
	}

	_, err = call(ctx, "sidebar", "reload")
	if err != nil {
		return "", nil, err
	}

	opened, err := call(ctx, "sidebar", "open", demoName)
	if err != nil {
		return "", nil, err
	}

	m := surfaceOpened.FindSubmatch(opened)
	if m == nil {
		return "", nil, fmt.Errorf("%w: no surface in the reply %s", ErrShot, replyText(opened))
	}

	ref = string(m[1])

	return ref, func() error {
		bg, cancel := detached(ctx)
		defer cancel()

		_, cerr := call(bg, verbRPC, methodSurface, `{"surface_id":"`+ref+`"}`)

		return cerr
	}, nil
}

// demoRegion opens the demo sidebar as a pane and returns its left SidebarWidth and the call that undoes what it did.
// The pane opens in the caller's workspace, but pane.list answers for the selected one, so a miss selects the caller.
func demoRegion(ctx context.Context, caller string, demo func() error, call runner, settle time.Duration,
) (box string, closePane func() error, err error) {
	ref, closePane, err := openDemo(ctx, demo, call)
	if err != nil {
		return "", nil, err
	}

	list, err := settledPanes(ctx, call, settle)
	if err != nil {
		return "", closePane, err
	}

	if box, ok := list.region(ref); ok {
		return box, closePane, nil
	}

	switch caller {
	case "":
		return "", closePane, missing(ref, callerEnv+" is unset")
	case list.WorkspaceID:
		return "", closePane, missing(ref, "absent from the caller workspace, which is on screen")
	}

	if serr := selectWorkspace(ctx, call, caller); serr != nil {
		return "", closePane, missing(ref, "selecting the caller workspace failed: "+strings.Join(strings.Fields(serr.Error()), " "))
	}

	closeOpened, previous := closePane, list.WorkspaceID
	closePane = func() error {
		cerr := closeOpened()

		bg, cancel := detached(ctx)
		defer cancel()

		return errors.Join(cerr, selectWorkspace(bg, call, previous))
	}

	list, err = settledPanes(ctx, call, settle)
	if err != nil {
		return "", closePane, err
	}

	if box, ok := list.region(ref); ok {
		return box, closePane, nil
	}

	return "", closePane, missing(ref, "absent from the caller workspace after selecting it")
}

func missing(ref, reason string) error {
	return fmt.Errorf("%w: no pane holds %s: %s", ErrShot, ref, reason)
}

func selectWorkspace(ctx context.Context, call runner, id string) error {
	params, err := json.Marshal(map[string]string{keyWorkspaceID: id})
	if err != nil {
		return fmt.Errorf("%w: %w", ErrShot, err)
	}

	_, err = call(ctx, verbRPC, methodSelect, string(params))

	return err
}

// detached outlives the cancellation of ctx, for the calls that undo what a shot did.
func detached(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), From(ctx).limits().CLITimeout)
}

// paneList is the reply of `cmux rpc pane.list {}`: the panes of the selected workspace.
type paneList struct {
	WorkspaceID string `json:"workspace_id"`
	Panes       []pane `json:"panes"`
}

// region is the sidebar's rectangle in the pane that holds ref.
func (l paneList) region(ref string) (string, bool) {
	for _, p := range l.Panes {
		if p.PixelFrame != nil && slices.Contains(p.SurfaceRefs, ref) {
			return region(frame{X: p.PixelFrame.X, Y: p.PixelFrame.Y, Width: SidebarWidth, Height: p.PixelFrame.Height}), true
		}
	}

	return "", false
}

// settledPanes lists the panes once settle has passed.
func settledPanes(ctx context.Context, call runner, settle time.Duration) (paneList, error) {
	var list paneList

	select {
	case <-time.After(settle):
	case <-ctx.Done():
		return list, fmt.Errorf("%w: %w", ErrShot, ctx.Err())
	}

	reply, err := call(ctx, verbRPC, methodPane, noParams)
	if err != nil {
		return list, err
	}

	if err := json.Unmarshal(reply, &list); err != nil {
		return list, fmt.Errorf("%w: pane.list reply %s: %w", ErrShot, replyText(reply), err)
	}

	return list, nil
}

// region is the x,y,w,h of f as `cmux shot --region` takes it.
func region(f frame) string {
	parts := make([]string, 0, regionParts)

	for _, v := range []float64{f.X, f.Y, f.Width, f.Height} {
		parts = append(parts, strconv.FormatFloat(v, 'f', -1, 64))
	}

	return strings.Join(parts, ",")
}

func replyText(reply []byte) string {
	return textcut.Ellipsis(strings.TrimSpace(string(reply)), replyMax)
}

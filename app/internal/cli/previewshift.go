package cli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"patrol/internal/cmux"
	"patrol/internal/preview"
	"patrol/internal/session"
	"patrol/internal/textcut"
)

var (
	errShifted          = errors.New("preview shift: a block moved or resized")
	errUnread           = errors.New("preview shift: not every route was read")
	errNothingToMeasure = errors.New("the page is drawn but has no block with an id to measure")
)

// shiftTolerance is the pixels a block may move or resize between the two reads.
const shiftTolerance = 1.0

// PreviewShift is `preview shift`.
type PreviewShift struct {
	Sessions int      `default:"4" help:"browser REPL sessions that share the routes"`
	Page     string   `arg:"" help:"the page, http://127.0.0.1:PORT/patrol"`
	Routes   []string `arg:"" optional:"" placeholder:"ROUTE" help:"routes to read, each starting with ? or #/; none: preview diff's built-in list"`

	look  lookNote
	slept sleepGauge
}

// Run prints the blocks of each route that moved or resized by more than a pixel between the loaded and the settled page;
// it fails on any or on an unread route, not on an unmeasured one. States only a click reaches, and two origins, are
// not covered.
func (c *PreviewShift) Run(k *Ctx) error {
	page, err := pageAddr(k.Parser)
	if err != nil {
		return err
	}

	c.look = stepLook(k)

	ctx, stop := signal.NotifyContext(k.Context, syscall.SIGTERM)
	defer stop()

	return c.read(ctx, page, os.Stdout)
}

func (c *PreviewShift) read(ctx context.Context, live string, out io.Writer) error {
	origin, err := diffOrigin(c.Page, live)
	if err != nil {
		return err
	}

	for _, r := range c.Routes {
		if !diffRouteShape(r) {
			return fmt.Errorf("%w: a route starts with ? or #/ and holds no space: %q", errUsage, r)
		}
	}

	name := os.Getenv(session.Env)
	if name == "" {
		name = strconv.Itoa(os.Getpid())
	}

	repl := "shift-" + session.BrowserSession(name)
	locked := livePagePatterns(live)
	ctx = inBrowserWorkspace(ctx)

	routes := c.routes()

	repls, closeAll, err := openSessions(ctx, repl, locked, min(c.Sessions, len(routes)), c.look)
	if err != nil {
		return fmt.Errorf("preview shift: %w", err)
	}

	defer closeAll()

	type result struct {
		reads shiftReads
		err   error
	}

	// Set once the fresh-session retry of a hung route hung too.
	var noRetry atomic.Bool

	next, wait := spreadRoutes(repls, routes, func(repl, route string) result {
		reads, rerr := retryShift(ctx, repl, locked, origin, route, c.slept, &noRetry)

		return result{reads, rerr}
	})
	defer wait()

	return shiftRoutes(ctx, routes, out, func(string) (shiftReads, error) {
		r := next()

		return r.reads, r.err
	})
}

// retryShift is readShift, tried again after a sleep of the Mac or an about:blank timeout; each retry first locks
// the session out of locked. A first read that hung otherwise is tried once in a fresh session unless noRetry is set,
// which a hung retry sets.
func retryShift(ctx context.Context, repl string, locked []string, origin, route string, gauge sleepGauge, noRetry *atomic.Bool) (shiftReads, error) {
	reads, err := readShift(ctx, repl, origin, route, gauge)

	again := func() bool { return errors.Is(err, errSlept) || err != nil && blankTimedOut(err) }

	if hungEval(err) && !again() && ctx.Err() == nil && !noRetry.Load() {
		lerr := inFreshSession(ctx, repl, locked, route, func(repl string) {
			reads, err = readShift(ctx, repl, origin, route, gauge)
		})
		if lerr != nil {
			return reads, fmt.Errorf("%w; retry: %w", err, lerr)
		}

		if hungEval(err) {
			noRetry.Store(true)
		}

		return reads, err
	}

	for retry := 1; retry <= diffRetries && again(); retry++ {
		select {
		case <-ctx.Done():
			return reads, err
		case <-time.After(time.Duration(retry) * diffRetryPause):
		}

		if lerr := lockRoute(ctx, repl, locked, route); lerr != nil {
			return reads, fmt.Errorf("%w; retry: %w", err, lerr)
		}

		reads, err = readShift(ctx, repl, origin, route, gauge)
	}

	return reads, err
}

// routes are the ROUTE arguments, else the built-in diff list.
func (c *PreviewShift) routes() []string {
	if len(c.Routes) == 0 {
		return defaultDiffRoutes()
	}

	return c.Routes
}

// shiftReads are the boxes of each block, x, y, width and height, once the data loaded and once settled: the
// `section[id]` panels, or on a page with none the elements with an id inside `main`. Drawn says `main` holds text.
type shiftReads struct {
	First  map[string][4]float64 `json:"first"`
	Second map[string][4]float64 `json:"second"`
	Drawn  bool                  `json:"drawn"`
}

// shiftRoutes prints each route that has a block moved or resized beyond the tolerance, has none to measure, or failed
// to read, and the total; it returns errShifted when a block moved and errUnread when a route failed to read. A read
// that fails once ctx ended stops the run with no total.
func shiftRoutes(ctx context.Context, routes []string, out io.Writer, read func(route string) (shiftReads, error)) error {
	shifted, unread, unmeasured := 0, 0, 0

	for _, route := range routes {
		reads, err := read(route)
		if err != nil && ctx.Err() != nil {
			return fmt.Errorf("preview shift: %w", context.Cause(ctx))
		}

		if errors.Is(err, errNothingToMeasure) {
			unmeasured++

			fmt.Fprintf(out, "unmeasured %s: %s\n", route, err)

			continue
		}

		if err != nil {
			unread++

			fmt.Fprintf(out, "failed %s: %s\n", route, textcut.Ellipsis(textcut.OneLine(err.Error()), diffRawRunes))

			continue
		}

		if moved := movedBlocks(reads); len(moved) > 0 {
			shifted++

			fmt.Fprintf(out, "shift %s\n%s\n", route, strings.Join(moved, "\n"))
		}
	}

	total := fmt.Sprintf("%d routes: %d shifted or failed", len(routes), shifted+unread)
	if unmeasured > 0 {
		total += fmt.Sprintf(", %d unmeasured", unmeasured)
	}

	fmt.Fprintln(out, total)

	switch {
	case shifted > 0:
		return errShifted
	case unread > 0:
		return errUnread
	}

	return nil
}

// movedBlocks are the lines of the blocks that appeared, vanished, or moved or resized beyond the tolerance.
func movedBlocks(reads shiftReads) []string {
	var moved []string

	for _, id := range slices.Sorted(maps.Keys(reads.Second)) {
		after := reads.Second[id]

		before, had := reads.First[id]
		if !had || maxDelta(before, after) > shiftTolerance {
			moved = append(moved, fmt.Sprintf("  %s: %s -> %s", id, boxText(before, had), boxText(after, true)))
		}
	}

	for _, id := range slices.Sorted(maps.Keys(reads.First)) {
		if _, still := reads.Second[id]; !still {
			moved = append(moved, fmt.Sprintf("  %s: %s -> gone", id, boxText(reads.First[id], true)))
		}
	}

	return moved
}

func maxDelta(a, b [4]float64) float64 {
	d := 0.0
	for i := range a {
		d = math.Max(d, math.Abs(a[i]-b[i]))
	}

	return d
}

func boxText(b [4]float64, had bool) string {
	if !had {
		return "absent"
	}

	f := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

	return f(b[0]) + "," + f(b[1]) + " " + f(b[2]) + "x" + f(b[3])
}

func readShift(ctx context.Context, repl, origin, route string, gauge sleepGauge) (shiftReads, error) {
	var reads shiftReads

	random := make([]byte, diffNonceBytes)
	if _, err := rand.Read(random); err != nil {
		return reads, fmt.Errorf("nonce: %w", err)
	}

	nonce := hex.EncodeToString(random)

	args, err := json.Marshal(map[string]string{pageKey: origin, routeKey: route, nonceKey: nonce})
	if err != nil {
		return reads, fmt.Errorf("encode the route: %w", err)
	}

	ectx, cancel := context.WithTimeout(ctx, diffTimeout)
	defer cancel()

	code := scriptCode(preview.ShiftScript, args)
	start := time.Now()

	raw, err := cmux.ReplEval(ectx, &cmux.Repl{Session: repl, Code: code, Timeout: diffTimeout, MaxOutput: diffMaxOutput})
	if err != nil {
		err = fmt.Errorf("eval of %d bytes: %w", len(code), err)
		if ctx.Err() == nil {
			err = evalCause(err, gauge.since(start), func() bool { return answersEval(ctx, repl) })
		}

		return reads, err
	}

	payload, err := diffPayload(raw, nonce)
	if err != nil {
		return reads, err
	}

	if err = json.Unmarshal(payload, &reads); err != nil {
		return reads, fmt.Errorf("decode the boxes: %w", err)
	}

	if len(reads.First) == 0 && len(reads.Second) == 0 {
		if reads.Drawn {
			return reads, errNothingToMeasure
		}

		return reads, errEmptyTree
	}

	return reads, nil
}

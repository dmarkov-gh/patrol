package cli

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unicode"

	"patrol/internal/cmux"
	"patrol/internal/issueflow"
	"patrol/internal/preview"
	"patrol/internal/sandboxset"
	"patrol/internal/session"
	"patrol/internal/textcut"
	"patrol/internal/tracker"
)

var (
	errPagesDiffer = errors.New("preview diff: not every route is the same")
	errNoPayload   = errors.New("no payload between this call's markers")
	errEmptyTree   = errors.New("the page is empty")
)

const (
	// diffTimeout bounds the eval of one route, both origins.
	diffTimeout = time.Minute
	// closeTimeout bounds a page close, inside the grace a stopped sweep command gets.
	closeTimeout = 10 * time.Second
	// diffMaxOutput holds both trees of the largest page: a cut payload loses its end marker.
	diffMaxOutput = 16 << 20

	// diffRetries bounds the same-session repeats of a route whose eval failed in passing; the n-th waits n pauses.
	diffRetries      = 2
	diffRetryPause   = time.Second
	diffSocketClosed = "Socket closed before reply"
	diffSocketRead   = "Socket read error"

	diffNonceBytes = 8
	nonceKey       = "nonce"
	pageKey        = "page"
	routeKey       = "route"
	diffRawRunes   = 400
	// diffCells bounds the line diff's table.
	diffCells = 4_000_000
	maxPort   = 65535

	diffReportName = "preview-diff.txt"
	// runNameParts are the parts of KIND:AGENT:N.
	runNameParts = 3
)

// PreviewDiff is `preview diff`.
type PreviewDiff struct {
	Only     bool     `help:"compare only the ROUTE arguments, not the built-in list"`
	Out      string   `placeholder:"DIR" help:"directory under the work dir for preview-diff.txt, default a new temp dir"`
	Sessions int      `default:"4" help:"browser REPL sessions that share the routes"`
	Layout   bool     `help:"also measure both pages' layout at three window sizes into preview-layout.json beside the report"`
	Pairs    string   `placeholder:"JSON" help:"also shoot the views that differ, main's page beside the changed one, into pairs beside the report; a JSON list of done_when page lines to shoot first, [] for none"`
	Before   string   `arg:"" help:"main's page, http://127.0.0.1:PORT/patrol"`
	After    string   `arg:"" help:"the changed page, http://127.0.0.1:PORT/patrol"`
	Routes   []string `arg:"" optional:"" placeholder:"ROUTE" help:"more routes, each starting with ? or #/"`

	look     lookNote
	slept    sleepGauge
	measured issueflow.LayoutReport // what the last compare with Layout found
}

// Run compares the DOM of both pages route by route, writes the details to the report file and fails unless every
// route is the same.
func (c *PreviewDiff) Run(k *Ctx) error {
	page, err := pageAddr(k.Parser)
	if err != nil {
		return err
	}

	if c.Out != "" {
		work, werr := workDir(k.Root, k.Parser)
		if werr != nil {
			return werr
		}

		if c.Out, err = c.outDir(work); err != nil {
			return err
		}

		if rerr := c.runOut(k.Root, os.Getenv(session.Env)); rerr != nil {
			return rerr
		}
	}

	c.look = stepLook(k)

	ctx, stop := signal.NotifyContext(k.Context, syscall.SIGTERM)
	defer stop()

	return c.compare(ctx, page, os.Stdout)
}

// outDir is --out resolved, which lies under work.
func (c *PreviewDiff) outDir(work string) (string, error) {
	dir, ok := underWork(work, c.Out)
	if !ok {
		return "", fmt.Errorf("%w: preview diff: --out %s is outside %s", errUsage, c.Out, work)
	}

	return dir, nil
}

// runOut refuses a resolved --out outside the own folder of an ask or area run named name; nil for any other name.
func (c *PreviewDiff) runOut(root, name string) error {
	s, ok := tracker.ParseSession(name)
	if !ok || s.Kind != tracker.SessionAsk && s.Kind != tracker.SessionArea {
		return nil
	}

	parts := strings.Split(name, ":")

	n := parts[len(parts)-1]
	if len(parts) != runNameParts || n == "" || strings.Trim(n, "0123456789") != "" {
		return fmt.Errorf("%w: preview diff: session %s names no run folder, so it takes no --out", errUsage, name)
	}

	rel := sandboxset.RunDir(s.Agent, s.Kind+"-"+n)
	own := filepath.Join(resolvePath(root), rel)

	if resolvePath(filepath.Join(root, rel)) != own {
		return fmt.Errorf("%w: preview diff: the run folder %s is a link elsewhere, so it takes no --out", errUsage, own)
	}

	if _, in := underWork(own, c.Out); !in {
		return fmt.Errorf("%w: preview diff: --out %s is outside this run's folder %s", errUsage, c.Out, own)
	}

	return nil
}

// reportDir is --out, made, or a new temp dir.
func (c *PreviewDiff) reportDir() (string, error) {
	if c.Out == "" {
		dir, err := os.MkdirTemp("", "preview-diff-")
		if err != nil {
			return "", fmt.Errorf("make a temp dir: %w", err)
		}

		return dir, nil
	}

	if err := os.MkdirAll(c.Out, 0o755); err != nil {
		return "", fmt.Errorf("make --out: %w", err)
	}

	return c.Out, nil
}

// createReport is a new empty report in reportDir; a file or link already there is removed.
func (c *PreviewDiff) createReport() (*os.File, error) {
	dir, err := c.reportDir()
	if err != nil {
		return nil, fmt.Errorf("preview diff: report dir: %w", err)
	}

	path, err := filepath.Abs(filepath.Join(dir, diffReportName))
	if err != nil {
		return nil, fmt.Errorf("preview diff: report: %w", err)
	}

	if err = os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("preview diff: report: %w", err)
	}

	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return nil, fmt.Errorf("preview diff: report: %w", err)
	}

	return f, nil
}

func (c *PreviewDiff) compare(ctx context.Context, page string, out io.Writer) error {
	before, err := diffOrigin(c.Before, page)
	if err != nil {
		return err
	}

	after, err := diffOrigin(c.After, page)
	if err != nil {
		return err
	}

	routes, err := c.routes()
	if err != nil {
		return err
	}

	lines, err := c.pairLines()
	if err != nil {
		return err
	}

	name := os.Getenv(session.Env)
	if name == "" {
		name = strconv.Itoa(os.Getpid())
	}

	ctx = inBrowserWorkspace(ctx)
	locked := livePagePatterns(page)
	repl := "diff-" + session.BrowserSession(name)

	repls, closeAll, err := openSessions(ctx, repl, locked, min(c.Sessions, len(routes)), c.look)
	if err != nil {
		return fmt.Errorf("preview diff: %w", err)
	}

	defer closeAll()

	report, err := c.createReport()
	if err != nil {
		return err
	}

	pages := &pagePair{before: before, after: after}
	c.measured = issueflow.LayoutReport{}

	if c.Layout {
		pages.layout = &layoutSessions{}

		dropLayoutFile(report.Name())
	}

	if c.Pairs != "" {
		dropPairs(report.Name())
	}

	var (
		found  []routeResult
		unread int
	)

	// Set once the fresh-session retry of a hung route hung too.
	var noRetry atomic.Bool

	next, wait := spreadRoutes(repls, routes, func(repl, route string) comparedRoute {
		if ctx.Err() != nil {
			return comparedRoute{err: fmt.Errorf("preview diff: %w", context.Cause(ctx))}
		}

		return diffRoute(ctx, repl, locked, pages, route, c.slept, &noRetry)
	})
	defer wait()

	err = writeReport(ctx, report, out, routes, func(route string) (string, string, []diffHunk, error) {
		r := next()
		switch r.verdict {
		case diffDiffers:
			found = append(found, routeResult{route, r.verdict, r.failure, r.hunks})
		case diffFailed:
			unread++
		}

		c.measured.Breaches = append(c.measured.Breaches, r.layout.Breaches...)
		c.measured.Failed = append(c.measured.Failed, r.layout.Failed...)

		return r.verdict, r.failure, r.hunks, r.err
	})

	if c.Layout {
		err = errors.Join(err, issueflow.WriteLayout(report.Name(), &c.measured))
	}

	if c.Pairs != "" && ctx.Err() == nil {
		rep := c.shootPairs(ctx, repls, locked, pages, report.Name(), lines, found)
		rep.Unread = unread
		reportPairs(out, report.Name(), rep)
	}

	return err
}

// pagePair is the two pages a diff compares; layout is nil unless it measures them too.
type pagePair struct {
	before, after string
	layout        *layoutSessions
}

// comparedRoute is one route's verdict, the indented text of its failure, the hunks of its difference and its layout.
type comparedRoute struct {
	verdict, failure string
	hunks            []diffHunk
	layout           issueflow.LayoutReport
	err              error
}

// diffHunk is a run of changed lines with no unchanged line between them, under its parent line: the nearest line of
// the before tree above it with a smaller indent.
type diffHunk struct {
	parent string
	lines  []string
}

// key tells equal hunks apart: the parent and every line, indent included.
func (h diffHunk) key() string { return h.parent + "\x00" + strings.Join(h.lines, "\n") }

// routeDiff is the verdict of one route, the text of its failure and its hunks.
type routeDiff func(route string) (verdict, failure string, hunks []diffHunk, err error)

// writeReport runs the routes into report, closes it, prints the total and its path, and fails unless every route is
// the same.
func writeReport(ctx context.Context, report *os.File, out io.Writer, routes []string, diff routeDiff) error {
	// A route that failed once ctx ended was not compared, so the run prints no total.
	count, err := reportRoutes(routes, report, out, func(route string) (string, string, []diffHunk, error) {
		verdict, failure, hunks, err := diff(route)
		if err == nil && verdict == diffFailed && ctx.Err() != nil {
			err = fmt.Errorf("preview diff: %w", context.Cause(ctx))
		}

		return verdict, failure, hunks, err
	})

	if cerr := report.Close(); cerr != nil {
		err = errors.Join(err, fmt.Errorf("preview diff: report: %w", cerr))
	}

	if err != nil {
		if ctx.Err() != nil {
			fmt.Fprintln(out, report.Name())
		}

		return err
	}

	fmt.Fprintf(out, "%d routes: %d same, %d differs, %d failed\n%s\n",
		len(routes), count[diffSame], count[diffDiffers], count[diffFailed], report.Name())

	if count[diffSame] != len(routes) {
		return errPagesDiffer
	}

	return nil
}

// routeResult is one compared route.
type routeResult struct {
	route, verdict, failure string
	hunks                   []diffHunk
}

// reportRoutes runs the routes, then writes to report first a section per set of routes that share hunks, then a
// section per failed route and per differing route with hunks of its own, names each in out with the line of its
// header, and counts the verdicts. A run that stops on an error still writes the routes compared before it.
func reportRoutes(routes []string, report, out io.Writer, diff routeDiff) (map[string]int, error) {
	count, done, stopped := runRoutes(routes, diff)
	shared, own := splitHunks(done)
	w := &sectionWriter{report: report, out: out, line: 1}

	for _, g := range shared {
		name := "shared " + strconv.Itoa(len(g.routes)) + " routes"
		if err := w.write("shared by "+strconv.Itoa(len(g.routes))+" routes", name, sharedBody(g)); err != nil {
			return count, err
		}
	}

	for _, r := range done {
		body, ok := routeBody(r, own)
		if !ok {
			continue
		}

		if err := w.write(r.verdict+" "+r.route, r.verdict+" "+r.route, body); err != nil {
			return count, err
		}
	}

	return count, stopped
}

// runRoutes diffs each route, counts the verdicts and keeps the routes that differ or failed; it stops at the first error.
func runRoutes(routes []string, diff routeDiff) (count map[string]int, done []routeResult, stopped error) {
	count = map[string]int{}

	for _, route := range routes {
		verdict, failure, hunks, err := diff(route)
		if err != nil {
			return count, done, err
		}

		count[verdict]++

		if verdict != diffSame {
			done = append(done, routeResult{route, verdict, failure, hunks})
		}
	}

	return count, done, nil
}

// sectionWriter writes sections to report and names each in out with the line of its header.
type sectionWriter struct {
	report, out io.Writer
	line        int
}

func (w *sectionWriter) write(head, name, body string) error {
	section := head + "\n" + body
	if _, err := io.WriteString(w.report, section); err != nil {
		return fmt.Errorf("preview diff: report: %w", err)
	}

	fmt.Fprintf(w.out, "%s line %d\n", name, w.line)

	w.line += strings.Count(section, "\n")

	return nil
}

// sharedBody is the routes of a group, then its hunks.
func sharedBody(g sharedHunks) string {
	var b strings.Builder

	for _, r := range g.routes {
		b.WriteString("  " + r + "\n")
	}

	for _, h := range g.hunks {
		if h.parent != "" {
			b.WriteString("  context: " + h.parent + "\n")
		}

		writeHunkLines(&b, h)
	}

	return b.String()
}

func writeHunkLines(b *strings.Builder, h diffHunk) {
	for _, l := range h.lines {
		b.WriteString("  " + l + "\n")
	}
}

// routeBody is a route's section text; false for a differing route with no hunk of its own.
func routeBody(r routeResult, own map[string][]diffHunk) (string, bool) {
	if r.verdict != diffDiffers {
		return r.failure, true
	}

	hunks := own[r.route]
	if len(hunks) == 0 {
		return "", false
	}

	var b strings.Builder

	for _, h := range hunks {
		writeHunkLines(&b, h)
	}

	return b.String(), true
}

// sharedHunks are hunks found on the same set of routes, in run order.
type sharedHunks struct {
	routes []string
	hunks  []diffHunk
}

// foundHunk is a hunk and the routes that hold it.
type foundHunk struct {
	hunk   diffHunk
	routes []string
}

// sharedMin is the number of routes that must hold a hunk for it to be shared.
const sharedMin = 2

// splitHunks finds the hunks that two or more routes hold and groups them by the routes holding them; the n-th equal
// hunk of a route matches only the n-th of another. The rest are each route's own.
func splitHunks(done []routeResult) (shared []sharedHunks, own map[string][]diffHunk) {
	byKey, order, keys := keyHunks(done)
	groups := map[string]*sharedHunks{}

	var groupOrder []string

	for _, k := range order {
		f := byKey[k]
		if len(f.routes) < sharedMin {
			continue
		}

		id := strings.Join(f.routes, "\x00")
		if groups[id] == nil {
			groups[id] = &sharedHunks{routes: f.routes}
			groupOrder = append(groupOrder, id)
		}

		groups[id].hunks = append(groups[id].hunks, f.hunk)
	}

	for _, id := range groupOrder {
		shared = append(shared, *groups[id])
	}

	own = map[string][]diffHunk{}

	for _, r := range done {
		for n, h := range r.hunks {
			if len(byKey[keys[r.route][n]].routes) < sharedMin {
				own[r.route] = append(own[r.route], h)
			}
		}
	}

	return shared, own
}

// keyHunks keys each hunk by its text and its count on the route, and lists who holds each key, in first-seen order.
func keyHunks(done []routeResult) (byKey map[string]*foundHunk, order []string, keys map[string][]string) {
	byKey, keys = map[string]*foundHunk{}, map[string][]string{}

	for _, r := range done {
		seen := map[string]int{}

		for _, h := range r.hunks {
			k := h.key() + "\x00" + strconv.Itoa(seen[h.key()])
			seen[h.key()]++

			keys[r.route] = append(keys[r.route], k)

			if byKey[k] == nil {
				byKey[k] = &foundHunk{hunk: h}
				order = append(order, k)
			}

			byKey[k].routes = append(byKey[k].routes, r.route)
		}
	}

	return byKey, order, keys
}

// routes is the built-in list and the arguments, each once; with --only the arguments alone.
func (c *PreviewDiff) routes() ([]string, error) {
	for _, r := range c.Routes {
		if !diffRouteShape(r) {
			return nil, fmt.Errorf("%w: a route starts with ? or #/ and holds no space: %q", errUsage, r)
		}
	}

	if c.Only && len(c.Routes) == 0 {
		return nil, fmt.Errorf("%w: --only needs a ROUTE", errUsage)
	}

	var all []string
	if !c.Only {
		all = defaultDiffRoutes()
	}

	for _, r := range c.Routes {
		if !slices.Contains(all, r) {
			all = append(all, r)
		}
	}

	return all, nil
}

func diffRouteShape(r string) bool {
	return (strings.HasPrefix(r, "?") || strings.HasPrefix(r, "#/")) &&
		!strings.ContainsFunc(r, func(c rune) bool { return unicode.IsSpace(c) || unicode.IsControl(c) })
}

// defaultDiffRoutes is the embedded list; a line `#` and a space starts is a comment.
func defaultDiffRoutes() []string {
	var routes []string

	for line := range strings.Lines(preview.DiffRoutes) {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "# ") {
			routes = append(routes, line)
		}
	}

	return routes
}

// diffOrigin is raw when it is a loopback page address other than patrol's own page's port.
func diffOrigin(raw, page string) (string, error) {
	host, port, ok := loopbackPage(raw)
	if !ok {
		return "", fmt.Errorf("%w: a page is http://127.0.0.1:PORT/patrol or http://localhost:PORT/patrol, not %q", errUsage, raw)
	}

	if port == pagePort(page) {
		return "", fmt.Errorf("%w: %q is patrol's own page; pass a preview's address", errUsage, raw)
	}

	return "http://" + host + ":" + strconv.Itoa(port) + "/patrol", nil
}

// loopbackPage is the host and port of a bare loopback page address.
func loopbackPage(raw string) (host string, port int, ok bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Path != "/patrol" || strings.ContainsAny(raw, "?#") ||
		!slices.Contains([]string{"127.0.0.1", "localhost"}, u.Hostname()) {
		return "", 0, false
	}

	port, err = strconv.Atoi(u.Port())

	return u.Hostname(), port, err == nil && port > 0 && port <= maxPort
}

// livePagePatterns are the origins of patrol's page a browser REPL session is locked out of.
func livePagePatterns(addr string) []string {
	return []string{"http://" + addr, "http://localhost:" + strconv.Itoa(pagePort(addr))}
}

const (
	diffSame    = "same"
	diffDiffers = "differs"
	diffFailed  = "failed"
)

func diffRoute(ctx context.Context, repl string, locked []string, pages *pagePair, route string, gauge sleepGauge, noRetry *atomic.Bool) comparedRoute {
	var layout issueflow.LayoutReport

	trees, attempts, err := retryTrees(ctx, repl, locked, pages, route, gauge, noRetry)
	if pages.layout != nil {
		layout = routeLayout(route, &trees, err)
	}

	if err != nil {
		var b strings.Builder

		for i := range attempts {
			a := &attempts[i]
			kind := "same session"

			if a.fresh {
				kind = "fresh session"
			}

			fmt.Fprintf(&b, "  attempt %d, %s, %s, %s: %s\n", i+1, kind, a.start.UTC().Format(time.RFC3339), a.took.Round(time.Millisecond),
				textcut.Ellipsis(textcut.OneLine(a.err.Error()), diffRawRunes))

			if a.raw != "" {
				b.WriteString("    output: " + textcut.Ellipsis(textcut.OneLine(a.raw), diffRawRunes) + "\n")
			}
		}

		return comparedRoute{verdict: diffFailed, failure: b.String(), layout: layout}
	}

	if trees.Before == trees.After {
		return comparedRoute{verdict: diffSame, layout: layout}
	}

	return comparedRoute{verdict: diffDiffers, layout: layout,
		hunks: lineDiff(strings.Split(trees.Before, "\n"), strings.Split(trees.After, "\n"))}
}

// blankTimedOut is a sweep script's page.goto of about:blank that ran out of time.
func blankTimedOut(err error) bool {
	return strings.Contains(err.Error(), `while navigating to "about:blank"`)
}

// evalBroke is a failed eval that another try may pass.
func evalBroke(err error) bool {
	return strings.Contains(err.Error(), diffSocketClosed) || strings.Contains(err.Error(), diffSocketRead) || blankTimedOut(err)
}

// diffAttempt is one try of a route: its session, when it started, how long it took, lock included, and how it ended.
type diffAttempt struct {
	fresh bool
	start time.Time
	took  time.Duration
	raw   string
	err   error
}

// retryTrees is readTrees, tried again, locked first, after a sleep or an evalBroke failure, the latter at last by
// freshTrees. A hung first attempt is tried once by freshTrees unless noRetry is set, which a hung retry sets. It
// returns every attempt made; err is the last one's.
func retryTrees(ctx context.Context, repl string, locked []string, pages *pagePair, route string, gauge sleepGauge, noRetry *atomic.Bool) (trees pageTrees, attempts []diffAttempt, err error) {
	try := func(fresh bool, run func() (string, pageTrees, error)) {
		start := time.Now()
		raw, t, rerr := run()
		attempts = append(attempts, diffAttempt{fresh: fresh, start: start, took: time.Since(start), raw: raw, err: rerr})
		trees, err = t, rerr
	}

	read := func() (string, pageTrees, error) { return readTrees(ctx, repl, pages, route, gauge) }

	fresh := func() (string, pageTrees, error) { return freshTrees(ctx, repl, locked, pages, route, gauge) }

	try(false, read)

	if err == nil || !evalBroke(err) && !errors.Is(err, errSlept) {
		if hungEval(err) && ctx.Err() == nil && !noRetry.Load() {
			try(true, fresh)

			if hungEval(err) {
				noRetry.Store(true)
			}
		}

		return trees, attempts, err
	}

	slept := !evalBroke(err)

	for retry := 1; retry <= diffRetries; retry++ {
		select {
		case <-ctx.Done():
			return trees, attempts, err
		case <-time.After(time.Duration(retry) * diffRetryPause):
		}

		try(false, func() (string, pageTrees, error) {
			if lerr := lockRoute(ctx, repl, locked, route); lerr != nil {
				return "", pageTrees{}, lerr
			}

			return read()
		})

		if err == nil {
			return trees, attempts, nil
		}

		if slept && !errors.Is(err, errSlept) && !evalBroke(err) {
			break
		}
	}

	if slept || ctx.Err() != nil {
		return trees, attempts, err
	}

	try(true, fresh)

	return trees, attempts, err
}

// freshTrees is readTrees in a fresh session.
func freshTrees(ctx context.Context, repl string, locked []string, pages *pagePair, route string, gauge sleepGauge) (raw string, trees pageTrees, err error) {
	lerr := inFreshSession(ctx, repl, locked, route, func(repl string) {
		if pages.layout != nil {
			pages.layout.forget(repl)
		}

		raw, trees, err = readTrees(ctx, repl, pages, route, gauge)
	})
	if lerr != nil {
		return "", trees, lerr
	}

	return raw, trees, err
}

// inFreshSession runs run in a second REPL session beside repl, locked out of locked, then closes its page and ends it,
// so that no later retry meets a hung session.
func inFreshSession(ctx context.Context, repl string, locked []string, route string, run func(repl string)) error {
	repl += "-fresh"

	if err := lockRoute(ctx, repl, locked, route); err != nil {
		return err
	}

	defer func() {
		closePage(ctx, repl)

		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), closeTimeout)
		defer cancel()

		_ = cmux.ReplReset(rctx, repl)
	}()

	run(repl)

	return nil
}

// lockRoute locks the session out of locked before an eval of route.
func lockRoute(ctx context.Context, repl string, locked []string, route string) error {
	if err := cmux.LockPage(ctx, repl, "", locked); err != nil {
		return fmt.Errorf("route %s: page lock: %w", route, lockRefusal(err))
	}

	return nil
}

// closePage closes the session's page, after ctx is cancelled too.
func closePage(ctx context.Context, repl string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), closeTimeout)
	defer cancel()

	_, _ = cmux.ReplEval(ctx, &cmux.Repl{Session: repl, Code: "await page.close()", Timeout: closeTimeout, MaxOutput: diffMaxOutput})
}

type pageTrees struct {
	Before string        `json:"before"`
	After  string        `json:"after"`
	Layout []*layoutRead `json:"layout"` // main's page, then the change's; nil where it was not measured

	installErr error // why the layout scripts are not in the session
}

func readTrees(ctx context.Context, repl string, pages *pagePair, route string, gauge sleepGauge) (raw string, trees pageTrees, err error) {
	random := make([]byte, diffNonceBytes)
	if _, err = rand.Read(random); err != nil {
		return "", trees, fmt.Errorf("nonce: %w", err)
	}

	nonce := hex.EncodeToString(random)

	fields := map[string]any{"before": pages.before, "after": pages.after, routeKey: route, nonceKey: nonce}

	if pages.layout != nil {
		fields["layout"] = true
		trees.installErr = pages.layout.install(ctx, repl)

		defer func() {
			if err != nil {
				pages.layout.forget(repl)
			}
		}()
	}

	args, err := json.Marshal(fields)
	if err != nil {
		return "", trees, fmt.Errorf("encode the route: %w", err)
	}

	ectx, cancel := context.WithTimeout(ctx, diffTimeout)
	defer cancel()

	code := diffCode(args)
	start := time.Now()

	raw, err = cmux.ReplEval(ectx, &cmux.Repl{Session: repl, Code: code, Timeout: diffTimeout, MaxOutput: diffMaxOutput})
	if err != nil {
		err = fmt.Errorf("route %s: eval of %d bytes: %w", route, len(code), err)
		if ctx.Err() == nil {
			err = evalCause(err, gauge.since(start), func() bool { return answersEval(ctx, repl) })
		}

		return raw, trees, err
	}

	payload, err := diffPayload(raw, nonce)
	if err != nil {
		return raw, trees, err
	}

	if err = json.Unmarshal(payload, &trees); err != nil {
		return raw, trees, fmt.Errorf("decode the trees: %w", err)
	}

	if trees.Before == "" || trees.After == "" {
		return raw, trees, errEmptyTree
	}

	return raw, trees, nil
}

func diffCode(args []byte) string { return scriptCode(preview.DiffScript, args) }

// scriptCode is script without full-line comments, indentation and the spaces and line ends around operators and
// brackets, those in its strings included, applied to args: the cmux CLI drops requests over 4 KB.
func scriptCode(script string, args []byte) string {
	var b strings.Builder

	squeeze := strings.NewReplacer(" = ", "=", " === ", "===", " !== ", "!==", " => ", "=>", " && ", "&&",
		" || ", "||", " + ", "+", ", ", ",", "{ ", "{", " }", "}", " ? ", "?", " : ", ":", "if (", "if(", ") {", "){",
		" < ", "<", " > ", ">", " - ", "-", " ||= ", "||=", "for (", "for(")
	join := strings.NewReplacer("\n.", ".", ",\n", ",", "{\n", "{", "(\n", "(", "\n}", "}", "\n)", ")")

	for line := range strings.Lines(script) {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "//") {
			b.WriteString(squeeze.Replace(line) + "\n")
		}
	}

	return join.Replace(strings.TrimSuffix(b.String(), "\n")) + "(" + string(args) + ")"
}

// diffPayload is the decoded base64url between the begin and end markers of nonce, anywhere in raw.
func diffPayload(raw, nonce string) ([]byte, error) {
	_, rest, begun := strings.Cut(raw, "<<patrol-diff:"+nonce+":begin>>")
	body, _, ended := strings.Cut(rest, "<<patrol-diff:"+nonce+":end>>")

	if !begun || !ended {
		return nil, errNoPayload
	}

	body = strings.NewReplacer("+", "-", "/", "_", "=", "").Replace(strings.TrimSpace(body))

	out, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return nil, fmt.Errorf("decode the payload: %w", err)
	}

	return out, nil
}

package cli

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/cmux"
	"patrol/internal/issueflow"
	"patrol/internal/preview"
	"patrol/internal/textcut"
	"patrol/internal/tracker"
)

const (
	// pairViewsMax bounds the addresses one diff shoots.
	pairViewsMax = 8
	pairsTimeout = 3 * time.Minute
	// slugMax keeps a shot's file name under the system's limit.
	slugMax = 80
)

// pairSize is a window size a view is shot at.
type pairSize struct{ width, height int }

// lookoutSize and bridgeSize draw the page in Lookout and in Bridge.
func lookoutSize() pairSize { return pairSize{390, 844} }

func bridgeSize() pairSize { return pairSize{1280, 800} }

// pairView is an address to shoot; result names the shot of a view main's page lacks, "" for a pair.
type pairView struct {
	route, result string
	sizes         []pairSize
}

// pairJob is one view at one size, name being its files' names after the side, extension aside.
type pairJob struct {
	view *pairView
	size pairSize
	name string
}

// shotPair is what a job left: its files, whether both sides are equal, or why it failed.
type shotPair struct {
	files []string
	same  bool
	err   error
}

// pairLines is --pairs decoded, nil without it.
func (c *PreviewDiff) pairLines() ([]issueflow.PairLine, error) {
	if c.Pairs == "" {
		return nil, nil
	}

	var lines []issueflow.PairLine
	if err := json.Unmarshal([]byte(c.Pairs), &lines); err != nil {
		return nil, fmt.Errorf("%w: --pairs is no JSON list of page lines: %w", errUsage, err)
	}

	for i := range lines {
		if !diffRouteShape(lines[i].Address) {
			return nil, fmt.Errorf("%w: --pairs: an address starts with ? or #/ and holds no space: %q", errUsage, lines[i].Address)
		}
	}

	return lines, nil
}

// dropPairs removes the pairs an earlier run left beside report.
func dropPairs(report string) {
	_ = os.Remove(issueflow.PairsFile(report))
	_ = os.RemoveAll(issueflow.PairsDir(report))
}

// reportPairs writes the pairs report beside report and prints its counts; a failure is printed alone.
func reportPairs(out io.Writer, report string, rep *issueflow.PairReport) {
	if err := issueflow.WritePairs(report, rep); err != nil {
		fmt.Fprintf(out, "pairs: %v\n", err)

		return
	}

	fmt.Fprintf(out, "pairs: %d shots, %d pairs equal, %d not shot, %d by clicks, %d views past the limit\n",
		len(rep.Shots), rep.Same, len(rep.Failed), rep.Clicks, rep.Left)
}

// pairViews are the views to shoot, each address once: the page lines without clicks, then each found route with a hunk
// of its own, then a route of each shared group with none chosen yet; left counts those past the limit.
func pairViews(lines []issueflow.PairLine, found []routeResult) (views []pairView, left, clicks int) {
	add := func(v pairView) {
		k := slices.IndexFunc(views, func(o pairView) bool { return o.route == v.route })
		if k < 0 {
			views = append(views, v)

			return
		}

		for _, s := range v.sizes {
			if !slices.Contains(views[k].sizes, s) {
				views[k].sizes = append(views[k].sizes, s)
			}
		}
	}

	for i := range lines {
		l := &lines[i]
		if l.Clicks {
			clicks++

			continue
		}

		v := pairView{route: l.Address, sizes: sizesOf(l.Address, l.Layout)}
		if l.New {
			v.result = issueflow.PairResult(l.N)
		}

		add(v)
	}

	chosen := func(route string) bool {
		return slices.ContainsFunc(views, func(v pairView) bool { return v.route == route })
	}

	shared, own := splitHunks(found)

	for i := range found {
		if route := found[i].route; len(own[route]) > 0 && !chosen(route) {
			add(pairView{route: route, sizes: sizesOf(route, "")})
		}
	}

	for _, g := range shared {
		if !slices.ContainsFunc(g.routes, chosen) {
			add(pairView{route: g.routes[0], sizes: sizesOf(g.routes[0], "")})
		}
	}

	if len(views) > pairViewsMax {
		left = len(views) - pairViewsMax
		views = views[:pairViewsMax]
	}

	return views, left, clicks
}

// sizesOf are the sizes a route is shot at: those of its page line's layout, else of the one layout the route draws,
// else both.
func sizesOf(route, layout string) []pairSize {
	query, _, _ := strings.Cut(strings.TrimPrefix(route, "?"), "#")
	bridge := strings.HasPrefix(route, "?") && slices.Contains(strings.Split(query, "&"), "bridge")

	switch {
	case layout == tracker.LayoutLookout, layout == "" && pairedRoute(route):
		return []pairSize{lookoutSize()}
	case layout == tracker.LayoutBridge, layout == "" && bridge:
		return []pairSize{bridgeSize()}
	}

	return []pairSize{lookoutSize(), bridgeSize()}
}

// stillRoute is route with reduced motion.
func stillRoute(route string) string {
	query, hash, _ := strings.Cut(route, "#")
	if query == "" {
		query = "?"
	} else {
		query += "&"
	}

	return query + "motion=reduce#" + hash
}

// viewSlug is the route as a file name: `#/issues` is `issues`, `?state=tailnet#/issues` is `tailnet-issues`.
func viewSlug(route string) string {
	if plain, err := url.PathUnescape(route); err == nil {
		route = plain
	}

	route = strings.ToLower(strings.ReplaceAll(route, "state=", ""))
	words := strings.FieldsFunc(route, func(r rune) bool { return (r < 'a' || r > 'z') && (r < '0' || r > '9') })
	slug := strings.Join(words, "-")

	return cmp.Or(strings.Trim(slug[:min(len(slug), slugMax)], "-"), "page")
}

// pairJobs are the views at each of their sizes, no two with one name.
func pairJobs(views []pairView) []pairJob {
	var jobs []pairJob

	used := make([]string, 0, len(views))

	for i := range views {
		v := &views[i]

		stem := v.result
		if stem == "" {
			slug := viewSlug(v.route)

			stem = slug
			for n := 2; slices.Contains(used, stem); n++ {
				stem = slug + "-" + strconv.Itoa(n)
			}
		}

		used = append(used, stem)

		for _, s := range v.sizes {
			jobs = append(jobs, pairJob{view: v, size: s, name: stem + "-" + strconv.Itoa(s.width)})
		}
	}

	return jobs
}

// shootPairs shoots the views of lines and found on both pages, spread over repls, into PairsDir beside report.
func (c *PreviewDiff) shootPairs(ctx context.Context, repls, locked []string, pages *pagePair, report string, lines []issueflow.PairLine,
	found []routeResult,
) *issueflow.PairReport {
	views, left, clicks := pairViews(lines, found)
	rep := &issueflow.PairReport{Shots: []string{}, Left: left, Clicks: clicks, Failed: []string{}}
	jobs := pairJobs(views)

	ctx, cancel := context.WithTimeout(ctx, pairsTimeout)
	defer cancel()

	s := &pairShooter{locked: locked, pages: pages, dir: issueflow.PairsDir(report)}
	made := os.MkdirAll(s.dir, 0o755)

	names := make([]string, len(jobs))
	byName := map[string]*pairJob{}

	for i := range jobs {
		names[i] = jobs[i].name
		byName[names[i]] = &jobs[i]
	}

	next, wait := spreadRoutes(repls, names, func(repl, name string) shotPair {
		if made != nil {
			return shotPair{err: made}
		}

		return s.pair(ctx, repl, byName[name])
	})
	defer wait()

	for i := range jobs {
		switch p := next(); {
		case p.err != nil:
			rep.Failed = append(rep.Failed, fmt.Sprintf("%s %d: %s", jobs[i].view.route, jobs[i].size.width,
				textcut.Ellipsis(textcut.OneLine(p.err.Error()), diffRawRunes)))
		case p.same:
			rep.Same++
		default:
			rep.Shots = append(rep.Shots, p.files...)
		}
	}

	return rep
}

// pairShooter shoots both pages into dir.
type pairShooter struct {
	locked []string
	pages  *pagePair
	dir    string
}

// pair shoots the job; a failed or equal pair leaves no file.
func (s *pairShooter) pair(ctx context.Context, repl string, j *pairJob) shotPair {
	sides := []struct{ page, file string }{{s.pages.before, "before-" + j.name + ".png"}, {s.pages.after, "after-" + j.name + ".png"}}
	if j.view.result != "" {
		sides = sides[1:]
		sides[0].file = j.name + ".png"
	}

	var files, masks []string

	drop := func(names []string) {
		for _, f := range names {
			_ = os.Remove(filepath.Join(s.dir, f))
		}
	}

	defer func() { drop(masks) }()

	for _, side := range sides {
		files, masks = append(files, side.file), append(masks, "mask-"+side.file)

		if err := s.shot(ctx, repl, j, side.page, side.file); err != nil {
			drop(files)

			return shotPair{err: err}
		}
	}

	if j.view.result != "" {
		return shotPair{files: files}
	}

	same, err := samePixels(filepath.Join(s.dir, masks[0]), filepath.Join(s.dir, masks[1]))
	if err != nil || same {
		drop(files)
	}

	return shotPair{files: files, same: same, err: err}
}

// shot takes one side of the job, once more after a relock when the browser call broke.
func (s *pairShooter) shot(ctx context.Context, repl string, j *pairJob, page, file string) error {
	err := s.eval(ctx, repl, j, page, file)
	if err == nil || !evalBroke(err) || ctx.Err() != nil {
		return err
	}

	if lerr := lockRoute(ctx, repl, s.locked, j.view.route); lerr != nil {
		return lerr
	}

	return s.eval(ctx, repl, j, page, file)
}

func (s *pairShooter) eval(ctx context.Context, repl string, j *pairJob, page, file string) error {
	if ctx.Err() != nil {
		return fmt.Errorf("not shot: %w", context.Cause(ctx))
	}

	random := make([]byte, diffNonceBytes)
	if _, err := rand.Read(random); err != nil {
		return fmt.Errorf("nonce: %w", err)
	}

	nonce := hex.EncodeToString(random)

	code, err := pairCode(page, j, filepath.Join(s.dir, file), filepath.Join(s.dir, "mask-"+file), nonce)
	if err != nil {
		return err
	}

	ectx, cancel := context.WithTimeout(ctx, diffTimeout)
	defer cancel()

	// The REPL saves files under its working directory alone.
	raw, err := cmux.ReplEval(ectx, &cmux.Repl{Session: repl, Code: code, Dir: s.dir, Timeout: diffTimeout, MaxOutput: diffMaxOutput})
	if err != nil {
		return fmt.Errorf("eval of %d bytes: %w", len(code), err)
	}

	_, err = diffPayload(raw, nonce)

	return err
}

// pairCode is the page script of one shot of the job on page.
func pairCode(page string, j *pairJob, path, mask, nonce string) (string, error) {
	args, err := json.Marshal(map[string]any{pageKey: page, routeKey: stillRoute(j.view.route), "width": j.size.width,
		"height": j.size.height, "path": path, "mask": mask, nonceKey: nonce})
	if err != nil {
		return "", fmt.Errorf("encode the shot: %w", err)
	}

	return scriptCode(preview.PairScript, args), nil
}

// samePixels says two PNG files draw the same picture.
func samePixels(a, b string) (bool, error) {
	x, xerr := pixelsOf(a)
	y, yerr := pixelsOf(b)

	if err := errors.Join(xerr, yerr); err != nil {
		return false, err
	}

	return x.Rect == y.Rect && bytes.Equal(x.Pix, y.Pix), nil
}

func pixelsOf(path string) (*image.RGBA, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("read a shot: %w", err)
	}

	defer func() { _ = f.Close() }()

	img, err := png.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("read a shot: %w", err)
	}

	out := image.NewRGBA(img.Bounds())
	draw.Draw(out, out.Rect, img, out.Rect.Min, draw.Src)

	return out, nil
}

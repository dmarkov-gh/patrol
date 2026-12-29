package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"patrol/internal/issueflow"
	"patrol/internal/tracker"
)

// pairReplies answers a shot by its route: #/boom fails, #/equal has equal masked shots, any other two that differ by
// one pixel; the visible shots always differ. What else it gets goes to diffReplies.
func pairReplies(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()

	for name, shade := range map[string]uint8{"before": 1, "after": 2, "mask": 3} {
		img := image.NewRGBA(image.Rect(0, 0, 3, 3))
		img.Set(2, 2, color.Gray{Y: shade})

		var b bytes.Buffer
		if err := errors.Join(png.Encode(&b, img), os.WriteFile(filepath.Join(dir, name+".png"), b.Bytes(), 0o600)); err != nil {
			t.Fatal(err)
		}
	}

	return `arg() { printf '%s' "$*" | grep -o "\"$key\":\"[^\"]*\"" | cut -d'"' -f4; }
case "$*" in
(*'"mask":'*)
  case "$*" in (*'#/boom"'*) echo boom >&2; exit 1;; esac
  key=nonce; nonce=$(arg "$*"); key=path; path=$(arg "$*"); key=mask; mask=$(arg "$*")
  case "$*" in (*:7310/patrol*) side=before;; (*) side=after;; esac
  cp '` + dir + `'/$side.png "$path"
  case "$*" in (*'#/equal"'*) side=mask;; esac
  cp '` + dir + `'/$side.png "$mask"
  echo "<<patrol-diff:$nonce:begin>>e30<<patrol-diff:$nonce:end>>"
  exit 0;;
esac
` + diffReplies()
}

type sentShot struct {
	Page   string `json:"page"`
	Route  string `json:"route"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

// comparePairs is `preview diff --pairs lines` over routes: its error, pairs report, kept files and sent shots.
func comparePairs(t *testing.T, lines []issueflow.PairLine, routes ...string) (rep *issueflow.PairReport, files []string,
	sent []sentShot, err error,
) {
	t.Helper()

	ctx, log := diffCmuxCtx(t, pairReplies(t))
	dir := t.TempDir()

	raw, err := issueflow.EncodePairLines(lines)
	if err != nil {
		t.Fatal(err)
	}

	var b bytes.Buffer

	c := &PreviewDiff{Only: true, Out: dir, Pairs: raw, Before: diffMain, After: diffNew, Routes: routes}
	err = c.compare(ctx, diffLive, &b)

	report := filepath.Join(dir, diffReportName)

	rep, rerr := issueflow.ReadPairs(report)
	if rerr != nil || rep == nil {
		t.Fatalf("pairs report: %v\n%s", rerr, b.String())
	}

	kept, _ := os.ReadDir(issueflow.PairsDir(report))
	for _, f := range kept {
		files = append(files, f.Name())
	}

	logged, _ := os.ReadFile(log)
	for _, m := range regexp.MustCompile(`\{[^{}]*"mask"[^{}]*\}`).FindAll(logged, -1) {
		var s sentShot
		if json.Unmarshal(m, &s) == nil && s.Route != "" {
			sent = append(sent, s)
		}
	}

	return rep, files, sent, err
}

func TestPairsExistingView(t *testing.T) {
	t.Parallel()

	boom := issueflow.PairLine{N: 4, Address: "#/boom", Layout: tracker.LayoutBridge}
	if rep, _, _, err := comparePairs(t, []issueflow.PairLine{boom}, "#/same"); err != nil || len(rep.Failed) != 1 {
		t.Errorf("a failed shot changed the verdict: %v, failed %q", err, rep.Failed)
	}

	rep, files, sent, err := comparePairs(t, []issueflow.PairLine{
		{N: 1, Address: "?state=armed#/line", Layout: tracker.LayoutLookout},
		{N: 3, Address: "#/new", New: true}, boom,
	}, "#/differs", "#/same", "#/empty")
	if !errors.Is(err, errPagesDiffer) || rep.Unread != 1 {
		t.Errorf("verdict = %v, %d routes unread, want 1", err, rep.Unread)
	}

	want := []string{
		"before-armed-line-390.png", "after-armed-line-390.png", "result-done-when-3-390.png", "result-done-when-3-1280.png",
		"before-differs-390.png", "after-differs-390.png", "before-differs-1280.png", "after-differs-1280.png",
	}
	if !slices.Equal(rep.Shots, want) {
		t.Errorf("shots = %q, want %q", rep.Shots, want)
	}

	slices.Sort(want)

	if !slices.Equal(files, want) {
		t.Errorf("files = %q, want %q", files, want)
	}

	if len(rep.Failed) != 1 || !strings.HasPrefix(rep.Failed[0], "#/boom 1280: ") {
		t.Errorf("failed = %q", rep.Failed)
	}

	line := slices.DeleteFunc(sent, func(s sentShot) bool { return !strings.HasSuffix(s.Route, "#/line") })
	if !slices.Equal(line, []sentShot{
		{diffMain, "?state=armed&motion=reduce#/line", 390, 844}, {diffNew, "?state=armed&motion=reduce#/line", 390, 844},
	}) {
		t.Errorf("shots of the line = %+v", line)
	}
}

func TestPairViewsChosen(t *testing.T) {
	t.Parallel()

	differs := func(route string, lines ...string) routeResult {
		r := routeResult{route: route, verdict: diffDiffers}
		for _, l := range lines {
			r.hunks = append(r.hunks, hunk("p", l))
		}

		return r
	}

	found := []routeResult{differs("#/a", "+ all"), differs("#/b", "+ all"), differs("?bridge#/c", "+ all", "+ own")}

	views, left, _ := pairViews(nil, found)
	if len(views) != 1 || views[0].route != "?bridge#/c" || !slices.Equal(views[0].sizes, []pairSize{bridgeSize()}) || left != 0 {
		t.Errorf("a group with a chosen route: %+v, %d left", views, left)
	}

	if views, _, _ = pairViews(nil, found[:2]); len(views) != 1 || views[0].route != "#/a" {
		t.Errorf("a shared group alone: %+v", views)
	}

	many := make([]routeResult, 0, pairViewsMax+2)
	for i := range pairViewsMax + 2 {
		many = append(many, differs("#/r"+strconv.Itoa(i), "+ "+strconv.Itoa(i)))
	}

	views, left, _ = pairViews([]issueflow.PairLine{{N: 1, Address: "#/line"}}, many)
	if len(views) != pairViewsMax || views[0].route != "#/line" || left != 3 {
		t.Errorf("past the limit: %d views from %q, %d left", len(views), views[0].route, left)
	}
}

func TestPairsEqualDropped(t *testing.T) {
	t.Parallel()

	rep, files, sent, err := comparePairs(t, []issueflow.PairLine{
		{N: 1, Address: "#/equal", Layout: tracker.LayoutLookout},
		{N: 2, Address: "#/pixel", Layout: tracker.LayoutLookout},
		{N: 3, Address: "#/clicks", Clicks: true},
	}, "#/same")
	if err != nil {
		t.Fatal(err)
	}

	if want := []string{"after-pixel-390.png", "before-pixel-390.png"}; !slices.Equal(files, want) {
		t.Errorf("files = %q, want %q", files, want)
	}

	if rep.Same != 1 || rep.Clicks != 1 || len(rep.Failed) != 0 || len(rep.Shots) != 2 {
		t.Errorf("report = %+v", rep)
	}

	if slices.ContainsFunc(sent, func(s sentShot) bool { return strings.HasSuffix(s.Route, "#/clicks") }) {
		t.Errorf("a line with clicks was shot: %+v", sent)
	}
}

func TestPairScriptWaitsForLayout(t *testing.T) {
	t.Parallel()

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("no node: %v", err)
	}

	code, err := pairCode(diffNew, &pairJob{view: &pairView{route: "#/x"}, size: lookoutSize()}, "v.png", "m.png", "n")
	if err != nil {
		t.Fatal(err)
	}

	url := diffNew + "?motion=reduce#/x"
	load := "size 390\ngoto " + url + "\nclear\ngoto about:blank\ngoto " + url + "\n"

	for name, c := range map[string]struct{ reads, want string }{
		// The first two reads still have the old width, the third loads, then the boxes move once.
		"settles": {
			`[[1280, 0, 'a'], [1280, 0, 'a'], [390, 1, 'a'], [390, 0, 'a'], [390, 0, 'b'], [390, 0, 'b']][n++]`,
			load + strings.Repeat("read\n", 6) + "shot v.png\nmask\nshot m.png\n",
		},
		"never settles": {`[390, 0, n++]`, load + strings.Repeat("read\n", 40) + "the page did not settle: " + url + "\n"},
	} {
		script := "let n = 0\nconst say = s => console.log(s)\n" +
			"const page = {setDefaultTimeout() {}, setDefaultNavigationTimeout() {}, waitForTimeout: async () => {},\n" +
			"setViewportSize: async s => say('size ' + s.width), goto: async u => say('goto ' + u),\n" +
			"screenshot: async o => say('shot ' + o.path),\n" +
			"locator: () => ({evaluateAll: async f => {\n" +
			"  const src = String(f)\n" +
			"  if (src.includes('localStorage')) return say('clear')\n" +
			"  if (src.includes('getAnimations')) { say('read'); const [width, busy, boxes] = " + c.reads + "; return {width, busy, boxes} }\n" +
			"  if (src.includes('LIVE')) return say('mask')\n" +
			"  return 'e30'\n}})}\n" +
			"try {\n" + code + "\n} catch (e) { say(e.message) }"
		cmd := exec.CommandContext(t.Context(), node, "--input-type=module")
		cmd.Stdin = strings.NewReader(script)

		raw, err := cmd.CombinedOutput()

		got, _, _ := strings.Cut(string(raw), "<<patrol-diff:n:begin>>e30<<patrol-diff:n:end>>")
		if err != nil || got != c.want {
			t.Errorf("%s: %v\n%s\nwant:\n%s", name, err, got, c.want)
		}
	}
}

package cli

import (
	"encoding/json"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"patrol/internal/issueflow"
	"patrol/internal/preview"
)

const phoneRoute = "?state=tailnet#/tasks"

func TestLayoutRules(t *testing.T) {
	t.Parallel()

	title := func(size string, lines, clamp int, over float64) layoutMeasure {
		return layoutMeasure{Rule: issueflow.LayoutTitle, Size: size, Key: "h2 a", Lines: lines, Clamp: clamp, Over: over}
	}
	target := func(size string, side float64, still bool) layoutMeasure {
		return layoutMeasure{Rule: issueflow.LayoutTarget, Size: size, Key: "button a", W: 100, H: side, Still: still}
	}
	fade := func(edges ...string) layoutMeasure {
		return layoutMeasure{Rule: issueflow.LayoutFade, Size: phoneSize, Key: "nav", Edges: edges}
	}
	row := func(over float64) layoutMeasure {
		return layoutMeasure{Rule: issueflow.LayoutRow, Size: phoneSize, Key: "button a", Over: over}
	}
	line := func(gap float64, text string) layoutMeasure {
		return layoutMeasure{Rule: issueflow.LayoutSeparator, Size: phoneSize, Key: "div", With: "#a div", Gap: gap, Text: text}
	}
	list := func(m ...layoutMeasure) []layoutMeasure { return m }

	for name, c := range map[string]struct {
		route         string
		before, after []layoutMeasure
		want          []string // the rules of the new breaches
	}{
		"title on one line":          {"#/a", nil, list(title(phoneSize, 1, 0, 0)), nil},
		"title wraps":                {"#/a", nil, list(title(phoneSize, 2, 0, 0)), []string{"title"}},
		"title cut":                  {"#/a", nil, list(title(phoneSize, 1, 1, 9)), []string{"title"}},
		"two-line title":             {"#/a", nil, list(title(phoneSize, 2, 2, 9)), nil},
		"title wraps on the phone":   {phoneRoute, nil, list(title(phoneSize, 2, 0, 0)), nil},
		"title cut on the phone":     {phoneRoute, nil, list(title(phoneSize, 2, 2, 9)), []string{"title"}},
		"target of 24":               {"#/a", nil, list(target(phoneSize, 24, false)), nil},
		"target of 16":               {"#/a", nil, list(target(phoneSize, 16, false)), []string{"target"}},
		"target of 24 on the phone":  {phoneRoute, nil, list(target(phoneSize, 24, false)), []string{"target"}},
		"target of 44 on the phone":  {phoneRoute, nil, list(target(phoneSize, 44, false)), nil},
		"scene target on the phone":  {phoneRoute, nil, list(target(phoneSize, 24, true)), nil},
		"phone target at 1280":       {phoneRoute, nil, list(target("1280x800", 24, false)), nil},
		"cut edge without its fade":  {"#/a", nil, list(fade("right")), []string{"fade"}},
		"faded edges":                {"#/a", nil, list(fade()), nil},
		"control in its row":         {"#/a", nil, list(row(1)), nil},
		"control out of its row":     {"#/a", nil, list(row(20)), []string{"row"}},
		"breach main has":            {"#/a", list(row(20)), list(row(25)), nil},
		"breach main has elsewhere":  {"#/a", list(title("1280x800", 2, 0, 0)), list(title(phoneSize, 2, 0, 0)), []string{"title"}},
		"another edge of one list":   {"#/a", list(fade("right")), list(fade("right", "left")), []string{"fade"}},
		"one more of an equal key":   {"#/a", list(row(20)), list(row(20), row(20)), []string{"row"}},
		"breach the change repaired": {"#/a", list(row(20), fade("top")), list(row(0)), nil},
		"double line":                {"#/a", nil, list(line(0, "")), []string{"separator"}},
		"double line main has":       {"#/a", list(line(0, "old")), list(line(2, "new")), nil},
		"identical pages": {phoneRoute,
			list(row(20), row(20), fade("top", "left"), target(phoneSize, 9, false), title(phoneSize, 1, 0, 9), line(1, "a")),
			list(row(20), row(20), fade("top", "left"), target(phoneSize, 9, false), title(phoneSize, 1, 0, 9), line(1, "a")), nil},
	} {
		got := newBreaches(c.route, c.before, c.after)

		rules := make([]string, 0, len(got))

		for _, b := range got {
			rules = append(rules, b.Rule)

			if b.Route != c.route || b.Size == "" || b.Element == "" || b.What == "" {
				t.Errorf("%s: a breach lacks its place: %+v", name, b)
			}
		}

		if !slices.Equal(rules, c.want) {
			t.Errorf("%s: breaches %+v, want rules %v", name, got, c.want)
		}
	}
}

// The separator pass as sent, over a stubbed page: each pair of elements sits far below the one before.
func TestLayoutSeparatorsMeasure(t *testing.T) {
	t.Parallel()

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("no node: %v", err)
	}

	code := `const got = [], all = []
const colour = 'rgb(0, 0, 0)'
const el = (name, top, height, sides, o = {}) => {
const s = {overflowX: o.overflow || 'visible', overflowY: o.overflow || 'visible'}
for (const side of ['Top', 'Bottom', 'Left', 'Right']) {
s['border' + side + 'Width'] = sides.includes(side[0]) ? '1px' : '0px'
s['border' + side + 'Style'] = 'solid'
s['border' + side + 'Color'] = o.colour || colour
}
const left = o.left || 0
return {name, tagName: 'DIV', s, parentElement: o.parent, checkVisibility: () => true, closest: () => null,
textContent: '', getAttribute: () => name,
b: {top, bottom: top + height, left, right: left + 100, width: 100}}
}
const pair = (name, top, gap, up = {}, low = {}, upSides = 'B', lowSides = 'T') =>
all.push(el('above', top, 10, upSides, up), el(name, top + 10 + gap, 10, lowSides, low))
pair('double', 0, 1)
all.push(el('single', 100, 10, 'B'))
pair('apart', 200, 3)
pair('beside', 300, 1, {}, {left: 100})
pair('coinciding', 400, -1)
pair('framed', 500, 1, {}, {}, 'BLR', 'TLR')
pair('transparent', 600, 1, {}, {colour: 'rgba(0, 0, 0, 0)'})
pair('faded', 700, 1, {}, {colour: 'oklab(0 0 0 / 0)'})
pair('black', 800, 1, {colour: 'rgba(0, 0, 0, 1)'}, {colour: 'rgb(0, 0, 0)'})
const hidden = el('box', 900, 5, '', {overflow: 'hidden'})
pair('clipped', 900, 1, {}, {parent: hidden})
all.push(el('divider', 1000, 1, 'T'), el('under', 1002, 10, 'T'))
const root = el('root', 1100, 5, '', {overflow: 'hidden'})
const scroller = el('main', 1100, 5, '', {overflow: 'auto', parent: root})
pair('scrolled', 1200, 1, {parent: scroller}, {parent: scroller})
pair('under the fold', 1300, 1, {}, {parent: scroller})
globalThis.document = {body: undefined, querySelectorAll: () => all}
globalThis.window = {patrolTools: {css: e => e.s, box: e => e.b, still: '.still', add: (rule, e, more) => got.push(e.name + ' ' + more.gap + ' ' + more.text)}}
;` + scriptCode(preview.LayoutLinesScript, nil) + `
patrolLayoutLines()
console.log(got.join())`
	cmd := exec.CommandContext(t.Context(), node, "--input-type=module")
	cmd.Stdin = strings.NewReader(code)

	raw, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, raw)
	}

	if got, want := strings.TrimSpace(string(raw)), "double 1 double,black 1 black,under 1 under,scrolled 1 scrolled"; got != want {
		t.Errorf("pairs %q, want %q", got, want)
	}
}

// The script as sent, over a page that after a resize keeps the old layout, then draws a Skeleton, then settles.
func TestLayoutWaitsForSettledSize(t *testing.T) {
	t.Parallel()

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("no node: %v", err)
	}

	code := `const real = setTimeout
globalThis.setTimeout = f => real(f, 300)
let width = 1280, waits = 0, moving = false
const phase = () => width !== 390 || waits > 4 ? 'settled' : waits > 2 ? 'skeleton' : 'old'
globalThis.location = {hash: '#/x'}
globalThis.document = {querySelectorAll: () => ({length: phase() === 'skeleton' ? 3 : 0}),
querySelector: () => width === 390 && phase() === 'old' ? {} : null}
globalThis.patrolLayoutLines = () => {}
globalThis.patrolLayoutBoxes = () => {}
const page = {waitForTimeout: () => (waits++, new Promise(r => real(r, 1))),
setViewportSize: async s => { if (s.width !== width) waits = 0; width = s.width },
locator: () => ({evaluateAll: async (f, arg) => {
if (f === patrolLayoutBoxes) return moving && width === 390 ? [{over: waits}] : [{size: width, key: phase()}]
if (f !== patrolLayoutLines && typeof arg !== 'string') return f([], arg)
}})}
;await ` + scriptCode(preview.LayoutScript, nil) + `
const settled = await patrolLayout(page)
moving = true
console.log(JSON.stringify([settled, await patrolLayout(page)]))`
	cmd := exec.CommandContext(t.Context(), node, "--input-type=module")
	cmd.Stdin = strings.NewReader(code)

	raw, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, raw)
	}

	var got []struct {
		List []struct {
			Key string `json:"key"`
		} `json:"list"`
		Failed string `json:"failed"`
	}
	if err = json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("%v\n%s", err, raw)
	}

	keys := make([]string, 0, len(got[0].List))
	for _, m := range got[0].List {
		keys = append(keys, m.Key)
	}

	if want := []string{"settled", "settled", "settled"}; got[0].Failed != "" || !slices.Equal(keys, want) {
		t.Errorf("late rebuild: %s, want the settled page at each size", raw)
	}

	if got[1].Failed == "" {
		t.Errorf("a size that never settles was measured: %s", raw)
	}
}

// The scripts as sent, in one session, against a page whose second origin alone has a breach.
func TestLayoutScriptsMeasureBothPages(t *testing.T) {
	t.Parallel()

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("no node: %v", err)
	}

	code := `let at = '', now = '', reads = 0
const page = {setDefaultTimeout() {}, setDefaultNavigationTimeout() {}, goto: async u => { at = u }, waitForTimeout: async () => {},
setViewportSize: async s => { now = s.width + 'x' + s.height },
locator: () => ({evaluateAll: async (f, arg) => {
if (f === globalThis.patrolLayoutBoxes) return at.startsWith('` + diffNew + `') ? [{rule: 'row', size: now, key: 'button a', over: 20}] : []
if (arg?.startsWith?.('{')) return Buffer.from(arg).toString('base64')
return 'main'
}})}
` + "await " + scriptCode(preview.LayoutBoxesScript, nil) + "\nawait " + scriptCode(preview.LayoutLinesScript, nil) +
		"\nawait " + scriptCode(preview.LayoutScript, nil) + "\n" +
		diffCode([]byte(`{"before":"`+diffMain+`","after":"`+diffNew+`","route":"#/x","nonce":"n","layout":true}`))
	cmd := exec.CommandContext(t.Context(), node, "--input-type=module")
	cmd.Stdin = strings.NewReader(code)

	raw, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, raw)
	}

	payload, err := diffPayload(string(raw), "n")
	if err != nil {
		t.Fatalf("%v\n%s", err, raw)
	}

	var trees pageTrees
	if err = json.Unmarshal(payload, &trees); err != nil {
		t.Fatal(err)
	}

	got := routeLayout("#/x", &trees, nil)

	sizes := make([]string, 0, len(got.Breaches))
	for _, b := range got.Breaches {
		sizes = append(sizes, b.Size)
	}

	if want := []string{"1280x800", "1488x994", phoneSize}; len(got.Failed) > 0 || !slices.Equal(sizes, want) {
		t.Errorf("layout %+v, want a breach at each of %v", got, want)
	}

	trees.Layout[1].Failed = "boom"
	if bad := routeLayout("#/x", &trees, nil); len(bad.Failed) != 1 || len(bad.Breaches) > 0 {
		t.Errorf("a failed measurement gave %+v", bad)
	}
}

package gate

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/repotest"
	"patrol/internal/roles"
	"patrol/internal/store/storetest"
)

type recorder struct {
	calls []Call
	err   error
}

func (r *recorder) Record(_ context.Context, c Call) error { //nolint:gocritic // satisfies Recorder
	r.calls = append(r.calls, c)

	return r.err
}

func TestSessionRow(t *testing.T) {
	t.Parallel()

	chat, ok := SessionRow(testRoles, "chat-agent-renovator", "", nil)
	if !ok || !slices.Equal(chat.Verbs, testRoles.For("renovator", roles.Session).Verbs) {
		t.Errorf("agent chat row %+v %v", chat, ok)
	}

	for role, row := range map[string]func() (*roles.Row, bool){
		roles.WorktreeChat: func() (*roles.Row, bool) { return SessionRow(testRoles, "chat-agent-coder", "/w", nil) },
		roles.ReposChat:    func() (*roles.Row, bool) { return SessionRow(testRoles, "chat-agent-coder", "", []string{"/r"}) },
	} {
		if got, has := row(); !has || !slices.Equal(got.Verbs, testRoles.For(role, roles.Session).Verbs) {
			t.Errorf("coder's %s row %+v %v", role, got, has)
		}
	}

	if _, ok = SessionRow(testRoles, "DEMO-1", "", nil); !ok {
		t.Error("a planner key has no row")
	}

	for _, name := range []string{"area:renovator:1", "item:1:coder:1"} {
		if _, ok = SessionRow(testRoles, name, "", nil); ok {
			t.Errorf("%s has a session row", name)
		}
	}
}

func TestJudgeBrowser(t *testing.T) { //nolint:maintidx // one table of cases
	t.Parallel()

	ports := []int{7307, 7327}

	cases := []struct {
		code string
		deny bool
	}{
		{"page.goto('http://127.0.0.1:7307/patrol')", true},
		{"page.goto('http://localhost:7307/patrol')", true},
		{"page.goto('http://127.0.0.1:7327/patrol')", true},
		{"tabs.list({all: true})", true},
		{"tabs.list({['a'+'ll']: true})", true},
		{"const o = {}; o['al'+'l'] = 1; tabs.list(o)", true},
		{"const t = tabs; t.list()", true},
		{"page.goto('http://127.0.0.1:' + (7300+7))", true},
		{"fetch(u)", true},
		{"(()=>0).constructor('x')()", true},
		{"tabs.use('surface:9')", true},
		{"tabs.use(id)", true},
		{"page.goto('http://x", true},
		{"page.goto(u)", true},
		{"if (1) /'/; tabs.list({all: true}); 1 //'", true},
		{"a++ /1; tabs.list({all: true}); a = a /2", true},
		{"x.of /1; tabs.list({all: true}); a = a /2", true},
		{"(1) / 2; page.goto(u)", true},
		{"while (a) /'/; page.goto(u); //'", true},
		{"for await (const q of rows) /'/; page.goto(u); //'", true},
		{"a++ / 2", true},
		{"{} / 2", true},
		{"// x\r tabs.list({all: true})", true},
		{"(()=>0)[String.fromCharCode(99,111,110,115,116,114,117,99,116,111,114)]('x')()", true},
		{"(()=>0)?.['const'+'ructor']('x')()", true},
		{"(()=>0)?.[k]('x')()", true},
		{"const {['cons'+'tructor']: C} = f", true},
		{"const {'constructor': C} = f", true},
		{"global.x", true},
		{"window.x", true},
		{"page.context().pages()", true},
		{"const p = page; p.url()", true},
		{"Object.getPrototypeOf(f)", true},
		{"const o = {evaluate: f => f()}; o.evaluate(async () => tabs.list({all: true}))", true},
		{"const page = o; page.evaluate(() => 1)", true},
		{"(page => page.evaluate(() => tabs.list({all: true})))({evaluate: f => f()})", true},
		{"page.evaluate(function () { tabs.list({all: true}) }())", true},
		{"page.$eval('a')\n(() => tabs.list({all: true}))", true},
		{"page.evaluate(() => tabs.list({all: true}))", true},
		{"page.evaluate(() => (0).constructor)", true},
		{"tabs.new(u)", true},
		{"rows[i + 1].text", true},
		{"1..constructor", true},
		{"1.5.x", true},
		{"1e3.x", true},
		{"x[1..constructor]", true},
		{"(__cmuxScope) => 0; __cmuxScope.tabs.use('surface:9')", true},
		{"((scope) => 0); scope.tabs.use('surface:9')", true},
		{"(scope) => 0; x.tabs.list()", true},
		{"try { f() } catch (e) { e.x }; e.y", true},
		{"const f2 = (a = fs) => 0; fs.readFile(x)", true},
		{"function g(a = sites) {}; sites.x", true},
		{"const {a = fs} = rows; fs.readFile(x)", true},
		{"const [a = fs] = rows; fs.readFile(x)", true},
		{"const {[fs]: a} = rows; fs.readFile(x)", true},
		{"const {b: {c = Object}} = rows; Object.getPrototypeOf(rows)", true},
		{"try { f() } catch ({e = fs}) {}; fs.readFile(x)", true},
		{"(function fs() {}); fs.readFile(x)", true},
		{"(class Object {}); Object.getPrototypeOf(rows)", true},
		{"const h = function Object() {}; Object.getPrototypeOf(rows)", true},
		{"for (const fs of rows) {}; fs.readFile(x)", true},
		{"for (let fs = 0; fs < 1; fs++) 0; fs.readFile(x)", true},
		{"for (const fs of rows) a++\nfs.readFile(x)", true},
		{"const secrets = secrets; secrets.list()", true},
		{"sites.x; let sites", true},
		{"const fs = fs; fs.rmSync(x)", true},
		{"const fs = 0; fs.readFileSync('/path')", true},
		{"fs.readFileSync('/path'); const fs = 0", true},
		{"URLSearchParams; const URLSearchParams = 0", true},
		{"setTimeout(f, 0); const setTimeout = 0", true},
		{"clearTimeout(x); const clearTimeout = 0", true},
		{"setInterval(f, 0); const setInterval = 0", true},
		{"clearInterval(x); const clearInterval = 0", true},
		{"queueMicrotask(f); const queueMicrotask = 0", true},
		{"__cmuxImport('node:fs'); const __cmuxImport = 0", true},
		{"void\nfunction sites() {}\nsites.x", true},
		{"typeof\nfunction sites() {}\nsites.x", true},
		{"new\nfunction sites() {}\nsites.x", true},
		{"delete\nfunction sites() {}\nsites.x", true},
		{"await\nfunction sites() {}\nsites.x", true},
		{"case\nfunction sites() {}\nsites.x", true},
		{"1 in\nfunction sites() {}\nsites.x", true},
		{"a instanceof\nfunction sites() {}\nsites.x", true},
		{"void\nclass sites {}\nsites.x", true},
		{"class A extends\nclass sites {}\nsites.x", true},
		{"if (a) { const q = 1 }; q + 1", true},
		{"for (const r of rows) { const q = 1 }; q + 1", true},
		{"function g3() { const q = 1 }; q + 1", true},
		{"if (a) { a++ }; const q = 1; q + 1", false},
		{"for (const r of rows) { a += r }; const q = 1; q + 1", false},
		{"function g4() { return 1 }; const q = g4(); q + 1", false},
		{"const b0 = 1; if (a) { a++ }\nconst after = 2; ({after, b0})", false},
		{"const f3 = (a = 1, {b, c: [d]} = {}, ...r) => a + b + d + r.length", false},
		{"function g2(a, b = 2) { return a + b }; g2(1)", false},
		{"const h2 = function inner() { return inner }; h2()", false},
		{"for (const r of rows) a += r", false},
		{"for (const r of rows) { a += r }", false},
		{"const {p, q: [r], ...s} = rows; p + r + s.length", false},
		{"const DIR = '/tmp/x'; page.screenshot({path: DIR + \"/design-1.png\"})", false},
		{"[1.5, 1e3, 0x1f][1]", false},
		{"tabs.list()", true},
		{"tabs.current()", true},
		{"tabs.new('https://example.com/')", false},
		{"const v = 1; tabs.open(`https://example.com/${v}`)", false},
		{"const rows = tabs.list(); rows[0].id", true},
		{"const [a, b] = JSON.parse('[4, 2]'); let n = a / 2", false},
		{"const o = {}; for (const [k, v] of Object.entries(o)) console.log(k, v)", false},
		{"const f = (x, y) => x + y; f(1, 2) + /a/.source.length", false},
		{"tabs?.list()", true},
		{"(await tabs.current()).url()", true},
		{"tabs['list']()", true},
		{"await tabs.use('surface:1')", true},
		{"const all = 1", false},
		{"page.goto('https://example.com')", false},
		{"page.goto('http://127.0.0.1:7308/patrol/…')", false},
		{"const v = 1; page.goto(`https://example.com/${v}`)", false},
		{`page.screenshot({path: "/tmp/design-1.png"})`, false},
		{"await page.evaluate(async () => { const r = await fetch('/x', {method: 'POST'}); return r.status })", false},
		{"await page.evaluate(function () { return fetch('/x') })", false},
		{"await page.$eval('#a', el => fetch(el.href))", false},
		{"page.x = {evaluate: f => f()}; page.x.evaluate(() => fetch(u))", true},
		{"page.evaluate = f => f; page.evaluate(() => fetch(u))", true},
		{"const m = page.mouse; m.evaluate = f => f(); page.mouse.evaluate(() => fetch(u))", true},
		{"const m = page.mouse; m.evaluate = f => f()", true},
		{"((m) => { m.evaluate = g => g() })(page.mouse); page.mouse.evaluate(() => fetch(u))", true},
		{"page.locator = f", true},
		{"page['locator'] = f", true},
		{"page.x[0] = f", true},
		{"rows[0] = f", true},
		{"page.x += f", true},
		{"page.x -= f", true},
		{"page.x *= f", true},
		{"page.x **= f", true},
		{"page.x %= f", true},
		{"page.x /= f", true},
		{"page.x &= f", true},
		{"page.x |= f", true},
		{"page.x ^= f", true},
		{"page.x <<= f", true},
		{"page.x >>= f", true},
		{"page.x >>>= f", true},
		{"page.x &&= f", true},
		{"page.x ||= f", true},
		{"page.x ??= f", true},
		{"page.x++", true},
		{"page.x--", true},
		{"++page.x", true},
		{"--page.x", true},
		{"rows[0]++", true},
		{"(page.x)++", true},
		{"(page.x)++\nf", true},
		{"++(page.x)", true},
		{"if (a) ++page.x", true},
		{"if (a) {} else ++\npage.x", true},
		{"a\n++page.x", true},
		{"++new f().x", true},
		{"++f``.x", true},
		{"delete page.x", true},
		{"delete (page.x)", true},
		{"[...delete page.x]", true},
		{"(page.x) = f", true},
		{"((page.x)) = f", true},
		{"[page.x] = [f]", true},
		{"[a, ...page.x] = [f]", true},
		{"[[page.x] = []] = rows", true},
		{"[(page.x)] = [f]", true},
		{"({k: page.x} = rows)", true},
		{"({k: [page.x = 1]} = rows)", true},
		{"({[k]: page.x} = rows)", true},
		{"({...page.x} = rows)", true},
		{"for (page.x of rows) 0", true},
		{"for (page.x in rows) 0", true},
		{"for await (page.x of rows) 0", true},
		{"for ([page.x] of rows) 0", true},
		{"for ({k: page.x} of rows) 0", true},
		{"for ((page.x) of rows) 0", true},
		{"const of = page.mouse; of[k] = f", true},
		{"const get = page.mouse; get[k] = f", true},
		{"x.const[k] = f", true},
		{"var let = page.mouse; (let[k] = f)", true},
		{"let = page.mouse; (let[k] = f)", true},
		{"var evaluate; with (page.mouse) { evaluate = g => g() }", true},
		{"function B(o) { return o }; class A extends B { evaluate = g => g() }; new A(page.mouse)", true},
		{"page.__defineGetter__('x', f)", true},
		{"page.__defineSetter__('x', f)", true},
		{"const o = {'__defineGetter__': f}", true},
		{"a == 1", false},
		{"a === 1", false},
		{"a != 1", false},
		{"a !== 1", false},
		{"rows.length == 1", false},
		{"rows.length !== 1", false},
		{"rows.length <= 1", false},
		{"rows.length >= 1", false},
		{"rows[0] === 1", false},
		{"a >>= 1", false},
		{"a += rows.length", false},
		{"a ??= rows.length", false},
		{"a = rows.length; const n = rows.length", false},
		{"a++; ++a; a--\nrows.at(0)", false},
		{"for (let i = 0; i < rows.length; ++i) a += i", false},
		{"if (a) ++a", false},
		{"const {p, q: [r]} = rows", false},
		{"let [b, , c = rows.length] = rows; [b, c] = [c, b]", false},
		{"({k: a = rows.length} = rows)", false},
		{"for (a of rows) 0; for ([a, f] of rows) 0", false},
		{"for (const [k, v] of Object.entries(rows)) k", false},
		{"class C { a = 1; static f = rows.length }", false},
		{"const o = {delete: 1, with: rows.length}; rows.with(0, 1); o.delete", false},
		{"page.evaluate(() => { document.body.style.color = 'red' })", false},
		{"page.evaluate(() => { const o = {}; o.n = 1; o.n++; delete o.n; for (o.k of [1]) 0 })", false},
		{"const of = f; of[k]", true},
		{"const get = f; get[k]", true},
		{"const set = f; set[k]", true},
		{"const static = f; static[k]", true},
		{"const async = f; async[k]", true},
		{"const await = f; await[k]", true},
		{"const yield = f; yield[k]", true},
		{"of['constructor']", true},
		{"for (a = await of[k];;) 0", true},
		{"for (; of[k];) 0", true},
		{"for (const r of of[k]) r", true},
		{"x.of[k]", true},
		{"x.get[k]", true},
		{"x.return[k]", true},
		{"x?.new[k]", true},
		{"[...await of[k]]", true},
		{"for (var let of [f]) (let[k])", true},
		{"for (var let in rows) (let[k])", true},
		{"for (let in rows) (let[k])", true},
		{"[...fs]", true},
		{"f(...sites)", true},
		{"({...secrets})", true},
		{"[...goto('https://example.com')]", true},
		{"for (const r of [1, 2]) r", false},
		{"for (const [p, q] of [[1, 2]]) q", false},
		{"for await (const r of [a]) r", false},
		{"for (const {length} of ['a']) length", false},
		{"for (const get of ['a']) get", false},
		{"for (x of [1]) x", false},
		{"for (x.y of [1]) 0", true},
		{"for (let r in rows) r", false},
		{"[...rows]", false},
		{"f(...rows)", false},
		{"({...x})", false},
		{"x.fs", false},
		{"x?.sites", false},
		{"x.of[0]", false},
		{"typeof [a]", false},
		{"page.evaluate(() => getComputedStyle(document.body).color)", false},
		{"page.locator('a').evaluateAll(els => els.map(el => getComputedStyle(el).color))", false},
		{"page.getByRole('button').first().evaluateAll(els => document.title)", false},
		{"page.frameLocator('f').locator('a').evaluateAll(function (els) { return fetch('/x') })", false},
		{"const o = {evaluateAll: f => f()}; o.evaluateAll(() => fetch(u))", true},
		{"page.evaluateAll(() => fetch(u))", true},
		{"page.mouse.evaluateAll(() => fetch(u))", true},
		{"const l = page.locator('a'); l.evaluateAll(() => fetch(u))", true},
		{"o.locator('a').evaluateAll(() => fetch(u))", true},
		{"page.locator('a').evaluateAll(() => tabs.list())", true},
		{"page.locator('a').evaluateAll(() => (0).constructor)", true},
		{"const g = () => fetch(u); page.locator('a').evaluateAll(g)", true},
		{"page.locator('a').evaluateAll(function () { return fetch(u) }())", true},
		{"const link = page.locator('a'); link.evaluate(el => getComputedStyle(el).color)", true},
		{"new Map()", true},
		{"new Set()", true},
		{"page.evaluate(() => [...new Set([1])].length + new Map().size)", false},
		{"const pairs = []; pairs.push(['a', 1]); pairs.find(([key]) => key === 'a')", false},
		{"const names = ['a', 'a']; names.filter((v, i) => names.indexOf(v) === i)", false},
		{"page.keyboard.insertText('x')", false},
		{"(1) / 2", false},
		{"Math.round(a * 10) / 10", false},
		{"page.evaluate(() => Math.round(a * 10) / 10)", false},
		{"rows[0] / 2", false},
		{"a.if(x) / 2", false},
		{"await (x) / 2", false},
	}

	for _, c := range cases {
		// declared names, so a refusal comes from the shape and not from an unknown name
		d := JudgeBrowser("let a = 1, f = 0, k = 'k', x = 0, u = '', id = '', rows = []; "+c.code, ports)
		if (d.Verdict == Deny) != c.deny || d.Verdict != Deny && d.Verdict != "" {
			t.Errorf("%q: %+v", c.code, d)
		}
	}
}

func TestJudgeBrowserDataKey(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		code string
		deny bool
	}{
		{"const base = {actor: 'planner', session: 'user'}", false},
		{"const o = {'session': 'x'}", false},
		{`const o = {"session": 'x'}`, false},
		{"const base = {a: 1}; const o = {...base, seq: 1, session: 'x'}", false},
		{"const o = [{a: {session: 'x'}}]", false},
		{"await page.route('**/x', async route => { await route.fulfill({json: [{session: 'user'}]}) })", false},
		{"rows.map(r => ({session: r}))", false},
		{"const g = () => { return {session: 1} }", false},
		{"session", true},
		{"session.tabs", true},
		{"f(session)", true},
		{"({k: session})", true},
		{"({session: session})", true},
		{"({session})", true},
		{"const a = 1; ({a, session})", true},
		{"({[session]: 1})", true},
		{"({['session']: 1})", true},
		{"rows.session", true},
		{"rows['session']", true},
		{"({session() {}})", true},
		{"switch (a) { case 0, session: break }", true},
		{`({'\u0073ession': 1})`, true},
		{"({__proto__: x})", true},
		{"({tools: 1})", true},
		{"const {session: s} = rows", true},
		{"({session: s} = rows)", true},
		{"const [{session: s}] = rows", true},
		{"const {a: {session: s} = {}} = rows", true},
		{"(({session: s}) => s)", true},
		{"function g({session: s}) {}", true},
		{"try {} catch ({session: s}) {}", true},
		{"for (const {session: s} of rows) 0", true},
		{"for ({session: s} of rows) 0", true},
		{"const a = 1, {'session': s} = rows", true},
	} {
		d := JudgeBrowser("let a = 1, f = 0, x = 0, s = 0, rows = []; "+c.code, nil)
		if (d.Verdict == Deny) != c.deny || c.deny && !strings.Contains(d.Reason, "ession") && !strings.Contains(d.Reason, "computed") && !strings.Contains(d.Reason, "__proto__") && !strings.Contains(d.Reason, "tools") {
			t.Errorf("%q: %+v", c.code, d)
		}
	}

	if d := JudgeBrowser("let rows = []; rows.session", nil); !strings.Contains(d.Reason, "`session:` key of an object literal") {
		t.Errorf("reason: %+v", d)
	}
}

func TestJudgeBrowserLexPosition(t *testing.T) {
	t.Parallel()

	for _, c := range []struct{ code, want string }{
		{"a = 1;\r\nb = a++ / 2", "line 2, column 9"},
		{"a = 1;\nb = 'x\nc", "line 2, column 5"},
		{"a = 1;\n/* x", "line 2, column 1"},
		{"a = 1;\nb = `x${ 1 }y ${ 2", "line 2, column 5"},
		{"a = 1;\nb = `x${ 'y", "line 2, column 10"},
	} {
		d := JudgeBrowser(c.code, nil)
		if d.Verdict != Deny || !strings.Contains(d.Reason, "does not lex at "+c.want) {
			t.Errorf("%q: %+v", c.code, d)
		}
	}
}

func TestJudgeBrowserMemberWrite(t *testing.T) {
	t.Parallel()

	for _, code := range []string{
		"page.x = {evaluate: f => f()}; page.x.evaluate(() => fetch(u))",
		"page.evaluate = f => f; page.evaluate(() => fetch(u))",
		"const m = page.mouse; m.evaluate = f => f(); page.mouse.evaluate(() => fetch(u))",
		"page.locator = f",
		"page['locator'] = f",
	} {
		d := JudgeBrowser("let f = 0, u = ''; "+code, nil)
		if d.Verdict != Deny || !strings.Contains(d.Reason, "writes no properties") {
			t.Errorf("%q: %+v", code, d)
		}
	}
}

func TestJudgeBrowserNameBypassReason(t *testing.T) {
	t.Parallel()

	for code, reason := range map[string]string{
		"of[k]":       "computed property name",
		"[...fs]":     "`fs` is not a name",
		"f(...sites)": "`sites` is not a name",
	} {
		d := JudgeBrowser("let f = 0, k = 'k'; "+code, nil)
		if d.Verdict != Deny || !strings.Contains(d.Reason, reason) {
			t.Errorf("%q: %+v", code, d)
		}
	}
}

func TestJudgeBrowserEarlierName(t *testing.T) {
	t.Parallel()

	for code, name := range map[string]string{
		"measure('a')": "measure",
		`page.screenshot({path: DIR + "/a.png"})`: "DIR",
		`page.screenshot({path: D + "/a.png"})`:   "D",
		`page.screenshot({path: OUT + "/a.png"})`: "OUT",
	} {
		d := JudgeBrowser(code, nil)
		if d.Verdict != Deny {
			t.Errorf("%q: %+v", code, d)
		}

		if want := "`" + name + "` is not a name"; !strings.Contains(d.Reason, want) {
			t.Errorf("%q: reason lacks %q: %q", code, want, d.Reason)
		}
	}
}

func TestJudgeBrowserGoto(t *testing.T) {
	t.Parallel()

	const prefix = "const u = '', r = '/a', base = 'http://127.0.0.1:7310', port = 7310; "

	for _, code := range []string{
		"page.goto(u)",
		"page.goto(base + '/x')",
		"page.goto(`${base}/x`)",
		"page.goto('http://127.0.0.1:7310' + r)",
		"page.goto(`http://127.0.0.1:${port}/patrol`)",
	} {
		d := JudgeBrowser(prefix+code, nil)
		if d.Verdict != Deny {
			t.Errorf("%q: %+v", code, d)
		}
	}

	for _, code := range []string{
		"for (const route of ['#/a', '#/b']) { await page.goto(`http://127.0.0.1:7310/patrol${route}`) }",
		"for (const route of ['#/a', '#/b']) { await page.goto('http://127.0.0.1:7310/patrol' + route) }",
	} {
		if d := JudgeBrowser(code, nil); d.Verdict != "" {
			t.Errorf("%q: %+v", code, d)
		}
	}
}

// A designer's ports leave out its own dump previews, so it may open them.
func TestJudgeBrowserDump(t *testing.T) {
	t.Parallel()

	const code = "page.goto('http://127.0.0.1:7327/patrol')"

	if d := JudgeBrowser(code, []int{7307}); d.Verdict == Deny {
		t.Errorf("a port left out is refused: %+v", d)
	}

	if d := JudgeBrowser(code, []int{7307, 7327}); d.Verdict != Deny {
		t.Errorf("a listed port is allowed: %+v", d)
	}
}

// The remote entry is refused by its port and by its ts.net and short names.
func TestJudgeBrowserRemote(t *testing.T) {
	t.Parallel()

	ports, hosts := []int{7307, 7306}, []string{"patrol.tail0.ts.net", "patrol"}

	for _, code := range []string{
		"fetch('http://127.0.0.1:7306/patrol')",
		"page.goto('https://patrol.tail0.ts.net/patrol')",
		"page.goto('http://patrol/patrol')",
	} {
		if d := JudgeBrowser(code, ports, hosts...); d.Verdict != Deny {
			t.Errorf("%q: %+v, want deny", code, d)
		}
	}
}

// A tester's browser reaches localhost or 127.0.0.1 on a forwarded devkube port and nothing else.
func TestJudgeTesterBrowser(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		code string
		deny bool
	}{
		{"page.goto('http://localhost:18080/')", false},
		{"page.goto('http://127.0.0.1:18099/login')", false},
		{"page.goto('HTTP://LOCALHOST:18081/x')", true},
		{"page.goto(`http://localhost:18080/${p}`)", false},
		{"page.screenshot({path: '/work/steps/a.png'})", false},
		{"page.keyboard.insertText('x')", false},
		{"page.goto('http://localhost:18080/'); page.goto('http://127.0.0.1:18090/x')", false},
		{"page.goto('http://localhost:18100/')", true},
		{"page.goto('http://localhost:7307/patrol')", true},
		{"page.goto('http://localhost/')", true},
		{"page.goto('http://example.com/')", true},
		{"page.goto('https://localhost:18080.evil.example/')", true},
		{"page.goto('http://user@example.com:18080/')", true},
		{"page.goto('http://[::1]:18080/')", true},
		{"page.goto('ws://example.com:18080/')", true},
		{"page.goto('wss://localhost:9/')", true},
		{"page.goto('http://localhost:18080/'); page.goto('http://example.com/')", true},
		{"tabs.list({all: true})", true},
		{"fetch('http://localhost:18080/')", true},
	} {
		d := JudgeTesterBrowser("let p = 1; "+c.code, 18080, 18099)
		if (d.Verdict == Deny) != c.deny || d.Verdict != Deny && d.Verdict != "" {
			t.Errorf("%q: %+v", c.code, d)
		}
	}
}

func runHook(t *testing.T, env *Env, in string, rec *recorder) (out, errOut string, err error) {
	t.Helper()

	var o, e bytes.Buffer

	err = BashHook(t.Context(), strings.NewReader(in), &o, &e, rec, *env, "KEY", func() string { return env.Root })

	return o.String(), e.String(), err
}

func TestBashHook(t *testing.T) {
	t.Parallel()

	env, rec := testEnv(t), &recorder{}

	out, _, err := runHook(t, &env, `{"session_id":"s","tool_name":"Bash","tool_input":{"command":"git push"}}`, rec)
	if err != nil || !strings.Contains(out, `"permissionDecision":"deny"`) || len(rec.calls) != 1 {
		t.Fatalf("deny: %q %v %+v", out, err, rec.calls)
	}

	if c := rec.calls[0]; c.Session != "KEY" || c.Verdict != Deny {
		t.Errorf("call %+v", c)
	}
}

func TestAuditHintBySession(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	env.State = filepath.Join(env.Root, "_work", "_tasks")

	hinted := func(tool, key, value, name string) (denied, hint bool) {
		in := fmt.Sprintf(`{"tool_name":%q,"tool_input":{%q:%q}}`, tool, key, value)

		var o, e bytes.Buffer

		err := BashHook(t.Context(), strings.NewReader(in), &o, &e, &recorder{}, env, name, func() string { return env.Root })
		if err != nil {
			t.Fatal(err)
		}

		return strings.Contains(o.String(), `"deny"`), strings.Contains(o.String(), "patrol audit")
	}

	check := func(name string, want bool) {
		for _, c := range [][3]string{
			{"Bash", "command", "git push"},
			{"Write", "file_path", filepath.Join(env.State, "x")},
		} {
			if denied, hint := hinted(c[0], c[1], c[2], name); !denied || hint != want {
				t.Errorf("%s (%q): denied %v, hint %v, want %v", c[0], name, denied, hint, want)
			}
		}

		web := ForSession(testRoles, Decision{Verdict: Deny, Reason: WebMsg}, name)
		if strings.Contains(web.Reason, "patrol audit") != want {
			t.Errorf("web (%q): %q", name, web.Reason)
		}
	}

	without := []string{
		"item:5:coder:1", "item:5:reviewer:1", "item:5:tester:1", "item:5:steward:1", "item:5:architect:1",
		"item:5:designer:1", "ask:designer:1", "area:designer:1", "chat-review-1", "rollout:svc:stage:v1",
	}
	with := []string{"area:mechanic:1", "ask:sage:1", "DEMO-1", "chat-x", ""}

	all := slices.Concat(without, with)
	for i, name := range all {
		check(name, i >= len(without))
	}

	for _, name := range append(all, "item:5:lead:1") {
		allowed := name == "" || judgeCall("scripts/patrol audit", name, env).Verdict != Deny
		web := ForSession(testRoles, Decision{Verdict: Deny, Reason: WebMsg}, name)

		if hint := strings.Contains(web.Reason, "patrol audit"); hint != allowed {
			t.Errorf("%q: hint %v, audit allowed %v", name, hint, allowed)
		}
	}
}

func TestAreaRefused(t *testing.T) {
	t.Parallel()

	env := testEnv(t)

	for command, want := range map[string]string{
		"scripts/patrol issue list\nscripts/patrol security\nscripts/patrol audit": "scripts/patrol security",
		"scripts/patrol issue list\nscripts/patrol audit":                          "",
		"make check": "",
	} {
		if got := AreaRefused(&env, "steward", command); got != want {
			t.Errorf("%q: %q, want %q", command, got, want)
		}
	}
}

func TestAuditJudgeRefused(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	names := []string{"item:5:coder:1", "item:5:steward:1", "chat-x", "ask:sage:1", "area:mechanic:1", "DEMO-1"}

	for _, cmd := range []string{
		"scripts/patrol audit judge",
		"scripts/patrol audit --session X judge",
		"scripts/patrol --config x audit judge",
		"bin/patrol audit judge --settings s.json",
		"scripts/patrol audit replay $W",
		`sh -c 'scripts/patrol audit judge'`,
	} {
		for _, name := range names {
			if d := judgeCall(cmd, name, env); d.Verdict != Deny || d.Reason != auditJudgeMsg {
				t.Errorf("%q (%q): %+v", cmd, name, d)
			}
		}

		if d := judgeCall(cmd, "", env); d.Reason == auditJudgeMsg {
			t.Errorf("%q outside a session: %+v", cmd, d)
		}
	}

	for _, cmd := range []string{"scripts/patrol audit", "scripts/patrol audit replay", "scripts/patrol audit groups 50"} {
		for _, name := range names {
			if d := judgeCall(cmd, name, env); d.Reason == auditJudgeMsg {
				t.Errorf("%q (%q): %+v", cmd, name, d)
			}
		}
	}
}

func TestBashHookCdDenyAudited(t *testing.T) {
	t.Parallel()

	env, lane := laneEnv(t)
	orig := "cd " + lane + " && git log -1"
	rec := &recorder{}

	var o, e bytes.Buffer

	in := fmt.Sprintf(`{"tool_name":"Bash","tool_input":{"command":%q}}`, orig)
	if err := BashHook(t.Context(), strings.NewReader(in), &o, &e, rec, env, "KEY", func() string { return env.Root }); err != nil {
		t.Fatal(err)
	}

	want := "Rerun: `git -C " + lane + " log -1`"

	if !strings.Contains(o.String(), `"permissionDecision":"deny"`) || strings.Contains(o.String(), "updatedInput") {
		t.Errorf("answer %q", o.String())
	}

	if len(rec.calls) != 1 || rec.calls[0].Command != orig || rec.calls[0].Verdict != Deny ||
		!strings.Contains(rec.calls[0].Reason, want) {
		t.Errorf("audit %+v", rec.calls)
	}
}

func TestBashHookScriptsOutsideRoot(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	in := fmt.Sprintf(`{"cwd":%q,"tool_name":"Bash","tool_input":{"command":"scripts/patrol tasks"}}`,
		filepath.Join(env.Repos, "pictures", ".claude", "worktrees", "b"))

	out, _, err := runHook(t, &env, in, &recorder{})
	if err != nil || !strings.Contains(out, `"permissionDecision":"deny"`) {
		t.Errorf("%q %v", out, err)
	}
}

func TestBashHookInput(t *testing.T) {
	t.Parallel()

	env := testEnv(t)

	if _, _, err := runHook(t, &env, "{", &recorder{}); !errors.Is(err, ErrBadInput) {
		t.Errorf("bad input: %v", err)
	}

	for _, in := range []string{`{"tool_name":"Edit"}`, `{"tool_name":"Bash","tool_input":{}}`} {
		rec := &recorder{}
		if out, _, err := runHook(t, &env, in, rec); out != "" || err != nil || len(rec.calls) != 0 {
			t.Errorf("%q: %q %v %+v", in, out, err, rec.calls)
		}
	}
}

func TestBashHookFailedAudit(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	rec := &recorder{err: errors.New("db")}

	out, errOut, err := runHook(t, &env, `{"tool_name":"Bash","tool_input":{"command":"git push"}}`, rec)
	if err != nil || !strings.Contains(out, `"permissionDecision":"deny"`) || !strings.Contains(errOut, "db") {
		t.Errorf("deny, failed audit: %q %q %v", out, errOut, err)
	}

	out, errOut, err = runHook(t, &env, `{"tool_name":"Bash","tool_input":{"command":"git status"}}`, rec)
	if err != nil || out != "" || !strings.Contains(errOut, "db") {
		t.Errorf("allow, failed audit: %q %q %v", out, errOut, err)
	}
}

func TestBashHookStewardApply(t *testing.T) {
	t.Parallel()

	const askTap, askSession = "ask", "session"

	env := testEnv(t)

	for _, c := range []struct {
		cmd  string
		name string
		want string
	}{
		{"scripts/patrol proposal apply 5", "KEY", askTap},
		{"scripts/patrol item answer 4 A", "item:4:coder:1", askTap},
		{`sh -c 'scripts/patrol item answer 4 B ok'`, "KEY", askTap},
		{"scripts/patrol item resume 4", "item:4:coder:1", askTap},
		{"scripts/patrol issue show 4", "item:4:coder:1", ""},
		{"bin/patrol proposal apply 5", "KEY", askTap},
		{"scripts/patrol -c x proposal 'apply' 5", "KEY", askTap},
		{"PATROL_SESSION= scripts/patrol steward proposed 5", "KEY", askSession},
		{"env -u PATROL_SESSION scripts/patrol version", "KEY", askSession},
		{"unset PATROL_SESSION", "KEY", askSession},
		{"export PATROL_SESSION=", "KEY", askSession},
		{`bash -c "scripts/patrol proposal apply 3"`, "KEY", askTap},
		{`sh -c 'scripts/patrol proposal apply 3'`, "KEY", askTap},
		{"scripts/patrol --config x item answer 4 A", "KEY", askTap},
		{"scripts/patrol --c x item answer 1 A", "KEY", askTap},
		{"scripts/patrol --config=x item answer 1 A", "KEY", askTap},
		{"env PATROL_SESSION=x scripts/patrol version", "KEY", askSession},
		{"env --unset=PATROL_SESSION scripts/patrol version", "KEY", askSession},
		{"env -i scripts/patrol version", "KEY", askSession},
		{"env --ignore-environment scripts/patrol version", "KEY", askSession},
		{"export -n PATROL_SESSION", "KEY", askSession},
		{"typeset +x PATROL_SESSION", "KEY", askSession},
		{"env -i node -e 'console.log(1)'", "KEY", askSession},
		{`sh -c "env -i node -e 'console.log(1)'"`, "KEY", askSession},
		{"env -i scripts/patrol item answer 4 A", "KEY", askSession},
		{"scripts/patrol say steward 'please apply the fix'", "KEY", ""},
		{"scripts/patrol issue add 'steward apply fails'", "KEY", ""},
		{"scripts/patrol issue comment 5 Fix steward apply", "KEY", ""},
		{"grep -rn PATROL_SESSION= app", "KEY", ""},
		{`[ "$PATROL_SESSION" = steward ]`, "KEY", ""},
		{"echo $PATROL_SESSION", "KEY", ""},
		{"scripts/patrol steward proposed 5", "KEY", ""},
		{"scripts/patrol steward withdraw 5", "KEY", ""},
		{"scripts/patrol proposal apply 5", "", askTap},
		{"scripts/patrol item answer 4 A", "", askTap},
		{"scripts/patrol area answer 1 done", "", askTap},
		{"scripts/patrol area answer 1 approve", "", askTap},
		{"scripts/patrol item --config x answer 4 A", "", askTap},
		{"env -u PATROL_LAUNCHER -u CLAUDECODE scripts/patrol item answer 4 A", "", askTap},
		{"env -i scripts/patrol proposal apply 5", "", askTap},
		{"env PATROL_SESSION=x scripts/patrol area answer 1 done", "", askTap},
		{"PATROL_SESSION= scripts/patrol item answer 4 A", "", askTap},
		{"unset PATROL_SESSION; scripts/patrol item answer 4 A", "", askTap},
		{`sh -c 'scripts/patrol item answer 4 A'`, "", askTap},
		{`sh -c "env -i scripts/patrol proposal apply 5"`, "", askTap},
		{"scripts/patrol item $X 4 A", "", askTap},
		{"scripts/patrol area $X 1 done", "", askTap},
		{"scripts/patrol $X answer 1 done", "", askTap},
		{"scripts/patrol $X item answer 4 A", "", askTap},
		{"env -i node -e 1", "", ""},
		{"unset PATROL_SESSION", "", ""},
		{"export PATROL_SESSION=x", "", ""},
		{"scripts/patrol item resume 4", "", ""},
		{"scripts/patrol area", "", ""},
		{"scripts/patrol area list", "", ""},
		{"scripts/patrol area clear keeper", "", ""},
		{"scripts/patrol item answer --help", "", ""},
		{"scripts/patrol proposal show 5", "", ""},
		{"scripts/patrol $X show 5", "", ""},
	} {
		in := fmt.Sprintf(`{"tool_name":"Bash","tool_input":{"command":%q}}`, c.cmd)

		var o, e bytes.Buffer

		err := BashHook(t.Context(), strings.NewReader(in), &o, &e, &recorder{}, env, c.name, func() string { return env.Root })
		if err != nil {
			t.Fatal(err)
		}

		got := ""

		switch out := o.String(); {
		case strings.Contains(out, "answering an ask is the user's tap"):
			got = askTap
		case strings.Contains(out, "drops or reassigns PATROL_SESSION"):
			got = askSession
		}

		if got != c.want {
			t.Errorf("%q (%q): %q", c.cmd, c.name, o.String())
		}
	}
}

func TestBashHookStepItemVerbs(t *testing.T) {
	t.Parallel()

	env := testEnv(t)

	for _, c := range []struct {
		cmd, name string
		deny      bool
	}{
		{"scripts/patrol issue close 5", "item:5:coder:1", true},
		{"scripts/patrol issue ask 5 q", "item:5:coder:1", true},
		{"scripts/patrol issue merge 5 6", "item:5:lead:1", true},
		{"scripts/patrol issue split 5", "item:5:lead:1", true},
		{"scripts/patrol --c app/config.yml issue close 5 done x", "item:5:coder:1", true},
		{"scripts/patrol --c=app/config.yml issue close 5", "item:5:reviewer:1", true},
		{`bash -c "scripts/patrol issue close 5"`, "item:5:coder:1", true},
		{"eval scripts/patrol issue close 5", "item:5:coder:1", true},
		{"scripts/patrol issue plan 5", "item:5:architect:1", true},
		{"scripts/patrol issue show 5", "item:5:lead:1", false},
		{"scripts/patrol issue show 5", "item:5:steward:1", false},
		{"scripts/patrol part show 5", "item:5:reviewer:1", false},
		{"scripts/patrol review show 5", "item:5:reviewer:1", false},
		{"scripts/patrol part show 5", "item:5:coder:1", false},
		{"scripts/patrol review show 5", "item:5:architect:1", false},
		{"scripts/patrol item show 5", "item:5:lead:1", false},
		{"scripts/patrol part comment 5 x", "item:5:coder:1", true},
		{"scripts/patrol part retry 5", "item:5:coder:1", true},
		{"scripts/patrol review comment 5 x", "item:5:reviewer:1", true},
		{"scripts/patrol review retry 5", "item:5:reviewer:1", true},
		{"scripts/patrol --c app/config.yml issue find gate", "item:5:lead:1", true},
		{"scripts/patrol issue add 'close it'", "item:5:coder:1", false},
		{"scripts/patrol issue close 5", "KEY", false},
	} {
		in := fmt.Sprintf(`{"tool_name":"Bash","tool_input":{"command":%q}}`, c.cmd)

		var o, e bytes.Buffer

		err := BashHook(t.Context(), strings.NewReader(in), &o, &e, &recorder{}, env, c.name, func() string { return env.Root })
		if err != nil {
			t.Fatal(err)
		}

		if got := strings.Contains(o.String(), " step runs only patrol "); got != c.deny {
			t.Errorf("%+v: %q", c, o.String())
		}
	}
}

func TestHookStepWrite(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	st := filepath.Join(env.Root, "_work", "issues")

	for _, c := range []struct {
		tool, key, file, name string
		deny                  bool
	}{
		{"Write", "file_path", filepath.Join(st, "lanes", "i590", "app", "a.go"), "item:590:coder:1", false},
		{"Edit", "file_path", filepath.Join(st, "lanes", "i590", "repo", "a.go"), "item:590:coder:1", false},
		{"Write", "file_path", filepath.Join(st, "issue-590"), "item:590:coder:1", false},
		{"Write", "file_path", filepath.Join(st, "proposed-590", ".claude", "settings.json"), "item:590:coder:1", false},
		{"NotebookEdit", "notebook_path", filepath.Join(st, "lanes", "i590", "n.ipynb"), "item:590:coder:1", false},
		{"Write", "file_path", filepath.Join(env.Root, "app", "a.go"), "item:590:coder:1", true},
		{"Write", "file_path", filepath.Join(st, "lanes", "..", "..", "KEY", "task.md"), "item:590:coder:1", true},
		{"Write", "file_path", filepath.Join(st, "lanes", "i590"), "item:590:coder:1", true},
		{"Write", "file_path", filepath.Join(st, "notes"), "item:590:coder:1", true},
		{"Write", "file_path", filepath.Join(st, "..", "issue-590"), "item:590:coder:1", true},
		{"Write", "file_path", filepath.Join(st, "lanes"), "item:590:coder:1", true},
		{"NotebookEdit", "notebook_path", filepath.Join(env.Root, "n.ipynb"), "item:590:coder:1", true},
		{"Write", "file_path", filepath.Join(st, "lanes", "x", "a.go"), "item:590:lead:1", true},
		{"Write", "file_path", filepath.Join(st, "lanes", "x", "a.go"), "item:590:reviewer:1", true},
		{"Edit", "file_path", filepath.Join(st, "lanes", "x", "a.go"), "item:590:architect:1", true},
		{"Write", "file_path", filepath.Join(st, "proposed-590", "a.md"), "item:590:reviewer:1", true},
		{"Write", "file_path", filepath.Join(st, "groom-590.md"), "item:590:lead:1", false},
		{"Write", "file_path", filepath.Join(st, "plan-590.md"), "item:590:architect:1", false},
		{"Write", "file_path", filepath.Join(st, "review-590-1.md"), "item:590:reviewer:1", false},
		{"Write", "file_path", filepath.Join(st, "duty-audit.md"), "item:590:reviewer:1", true},
		{"Write", "file_path", filepath.Join(st, "audit-1.md"), "item:590:reviewer:1", false},
		{"Write", "file_path", filepath.Join(st, "duty-audit", "x.md"), "item:590:reviewer:1", true},
		{"Write", "file_path", filepath.Join(st, "duty.md"), "item:590:reviewer:1", true},
		{"Write", "file_path", filepath.Join(env.Root, "app", "a.go"), "KEY", false},
		{"Write", "file_path", filepath.Join(env.Root, "app", "a.go"), "KEY", false},
	} {
		in := fmt.Sprintf(`{"tool_name":%q,"tool_input":{%q:%q}}`, c.tool, c.key, c.file)

		var o, e bytes.Buffer

		err := BashHook(t.Context(), strings.NewReader(in), &o, &e, &recorder{}, env, c.name, func() string { return env.Root })
		if err != nil {
			t.Fatal(err)
		}

		if got := strings.Contains(o.String(), `"deny"`); got != c.deny {
			t.Errorf("%+v: %q", c, o.String())
		}
	}
}

func TestHookPartCoderDrafts(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	env.Worktree = filepath.Join(env.Repos, "pictures", ".claude", "worktrees", "b")
	card := filepath.Join(env.Root, "_work", "tasks", "KEY")
	own := filepath.Join(card, "proposed-590")

	for _, c := range []struct {
		file, name, drafts string
		deny               bool
	}{
		{filepath.Join(own, "a.md"), "item:590:coder:1", own, false},
		{filepath.Join(own, "sub", "a.md"), "item:590:coder:1", own, false},
		{filepath.Join(card, "proposed-591", "a.md"), "item:590:coder:1", own, true},
		{filepath.Join(own, "..", "x.md"), "item:590:coder:1", own, true},
		{filepath.Join(card, "task.md"), "item:590:coder:1", own, true},
		{filepath.Join(own, "a.md"), "item:590:reviewer:1", own, true},
		{filepath.Join(own, "a.md"), "item:590:coder:1", "", true},
	} {
		env.Drafts = c.drafts
		in := fmt.Sprintf(`{"tool_name":"Write","tool_input":{"file_path":%q}}`, c.file)

		var o, e bytes.Buffer

		err := BashHook(t.Context(), strings.NewReader(in), &o, &e, &recorder{}, env, c.name, func() string { return env.Root })
		if err != nil {
			t.Fatal(err)
		}

		if got := strings.Contains(o.String(), `"deny"`); got != c.deny {
			t.Errorf("%+v: %q", c, o.String())
		}
	}
}

func TestIssueCoderProtectedWrite(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	st := filepath.Join(env.Root, "_work", "issues")
	lane := filepath.Join(st, "lanes", "i590")

	for _, c := range []struct {
		tool, file, cwd, named string
	}{
		{"Edit", filepath.Join(lane, ".claude", "worker", "settings.json"), "", ".claude/worker/settings.json"},
		{"Write", filepath.Join(lane, ".claude", "worker", "settings.json"), "", ".claude/worker/settings.json"},
		{"Edit", filepath.Join(lane, ".claude", "agents", "coder.md"), "", ".claude/agents/coder.md"},
		{"Write", filepath.Join(lane, ".claude", "agents", "coder.md"), "", ".claude/agents/coder.md"},
		{"Edit", filepath.Join(lane, "CLAUDE.md"), "", "CLAUDE.md"},
		{"Write", filepath.Join(lane, "CLAUDE.md"), "", "CLAUDE.md"},
		{"Edit", filepath.Join(lane, "local", "x"), "", "local/x"},
		{"Write", filepath.Join(lane, "local", "x"), "", "local/x"},
		{"Write", filepath.Join(lane, ".Claude", "settings.json"), "", ".Claude/settings.json"},
		{"Edit", filepath.Join(lane, "claude.md"), "", "claude.md"},
		{"Edit", filepath.Join(".claude", "agents", "coder.md"), lane, ".claude/agents/coder.md"},
		{"NotebookEdit", filepath.Join(lane, ".claude", "n.ipynb"), "", ".claude/n.ipynb"},
		{"Edit", filepath.Join(lane, ".claude", "worker", "brief.md"), "", ""},
		{"Write", filepath.Join(lane, ".Claude", "Worker", "Brief.md"), "", ""},
		{"Write", filepath.Join(lane, "app", "a.go"), "", ""},
		{"Edit", filepath.Join(lane, "app", "CLAUDE.md"), "", "app/CLAUDE.md"},
		{"Write", filepath.Join(st, "proposed-590", ".claude", "worker", "settings.json"), "", ""},
	} {
		key := "file_path"
		if c.tool == "NotebookEdit" {
			key = "notebook_path"
		}

		in := fmt.Sprintf(`{"tool_name":%q,"cwd":%q,"tool_input":{%q:%q}}`, c.tool, c.cwd, key, c.file)

		out, _, err := func() (string, string, error) {
			var o, e bytes.Buffer

			err := BashHook(t.Context(), strings.NewReader(in), &o, &e, &recorder{}, env, "item:590:coder:1",
				func() string { return env.Root })

			return o.String(), e.String(), err
		}()
		if err != nil {
			t.Fatal(err)
		}

		deny := c.named != ""
		if got := strings.Contains(out, `"deny"`); got != deny {
			t.Errorf("%+v: %q", c, out)
		}

		if deny && !strings.Contains(out, "scripts/patrol propose "+c.named+" -f DRAFT -m WHY") {
			t.Errorf("%+v: reason %q", c, out)
		}
	}
}

func TestIssueCoderProtectedShellWrite(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	env.Root = filepath.Join(filepath.Dir(env.Root), "patrol")
	st := filepath.Join(env.Root, "_work", "issues")
	lane := filepath.Join(st, "lanes", "i590")
	draft := filepath.Join(st, "proposed-590")

	for _, f := range []string{
		"CLAUDE.md", "Makefile", ".claude/agents/coder.md", ".claude/worker/brief.md", "local/x", "app/a.go", "app/CLAUDE.md",
	} {
		writeFile(t, filepath.Join(lane, f))
	}

	writeFile(t, filepath.Join(draft, "CLAUDE.md"))

	env.Lane, env.Cwd = lane, env.Root

	const (
		unnamed  = "may name a protected file"
		patched  = "scripts/patrol propose PATH"
		contents = "may copy protected files"
	)

	named := func(rel string) string { return "scripts/patrol propose " + rel + " -f DRAFT -m WHY" }
	w, d := lane+"/", draft+"/"

	for _, c := range []struct{ cmd, want string }{
		{"tee " + w + "CLAUDE.md", named("CLAUDE.md")},
		{"cp " + d + "CLAUDE.md " + w + "CLAUDE.md", named("CLAUDE.md")},
		{"cp " + d + "CLAUDE.md " + lane + "/", named("CLAUDE.md")},
		{"cp " + d + "CLAUDE.md " + lane, named("CLAUDE.md")},
		{"mv " + d + "CLAUDE.md " + w, named("CLAUDE.md")},
		{"cp -t " + lane + " " + d + "CLAUDE.md", named("CLAUDE.md")},
		{"rsync -a " + d + " " + w, contents},
		{"cp -R " + d + " " + lane, contents},
		{"cp -R " + d + ". " + lane, contents},
		{"cd " + draft + " && rsync -a . " + w + ".", contents},
		{"rsync -a " + d + " " + w + "app/", ""},
		{"sed -i '' s/a/b/ " + w + ".claude/agents/coder.md", named(".claude/agents/coder.md")},
		{"echo x > " + w + "CLAUDE.md", named("CLAUDE.md")},
		{"eval 'echo x > " + w + "CLAUDE.md'", named("CLAUDE.md")},
		{"curl -o " + w + "CLAUDE.md https://example.com", named("CLAUDE.md")},
		{"mv " + w + "CLAUDE.md " + d + "old.md", named("CLAUDE.md")},
		{"rm -r " + w + ".claude", named(".claude")},
		{"rm -r " + w + "local", named("local")},
		{"rm -r " + w + ".Claude/", named(".Claude")},
		{"tee " + w + "claude.md", named("claude.md")},
		{"cd " + lane + " && tee CLAUDE.md", named("CLAUDE.md")},
		{"rm " + w + "CLAUDE*", unnamed},
		{"rm " + w + ".cla*/x", unnamed},
		{"rm " + w + "*", unnamed},
		{"touch " + w + "{CLAUDE,x}.md", unnamed},
		{"patch -d " + lane + " -p1 -i " + d + "a.diff", patched},
		{"cd " + lane + " && git apply " + d + "a.diff", patched},
		{"tee " + w + "app/a.go", ""},
		{"tee " + w + "app/CLAUDE.md", named("app/CLAUDE.md")},
		{"tee " + w + "Makefile", ""},
		{"tee " + w + ".claude/worker/brief.md", ""},
		{"rm " + w + "*.go", ""},
		{"cp " + d + "CLAUDE.md " + w + "app/", named("app/CLAUDE.md")},
		{"tee " + d + "CLAUDE.md", ""},
		{"cp " + w + "CLAUDE.md " + d + "CLAUDE.md", ""},
		{"cat " + w + "CLAUDE.md", ""},
		{"gofmt -w " + w + "app", ""},
		{"scripts/patrol worktree restore --main CLAUDE.md", ""},
		{"scripts/patrol worktree restore --main " + w + "CLAUDE.md", ""},
		{"sh -c 'echo x > " + w + "CLAUDE.md'", named("CLAUDE.md")},
		{"zsh -fc 'echo x > " + w + "app/a.go'", ""},
	} {
		got := judgeCall(c.cmd, "item:590:coder:1", env)

		switch {
		case c.want == "" && got.Verdict == Deny:
			t.Errorf("%q: got %+v, want no deny", c.cmd, got)
		case c.want != "" && (got.Verdict != Deny || !strings.Contains(got.Reason, c.want)):
			t.Errorf("%q: got %+v, want a deny with %q", c.cmd, got, c.want)
		}
	}
}

func TestExpertShellScriptWrite(t *testing.T) {
	t.Parallel()

	env := testEnv(t)

	for _, cmd := range []string{"zsh -fc 'echo x > f'", "eval 'echo x > f'"} {
		if d := judgeCall(cmd, "ask:guard:1", env); d.Verdict != Deny || !strings.Contains(d.Reason, askWriteMsg[:40]) {
			t.Errorf("%q: got %+v, want the expert's write denial", cmd, d)
		}
	}

	if d := judgeCall("zsh -fc 'ls 2>&1'", "ask:guard:1", env); d.Verdict == Deny {
		t.Errorf("got %+v, want no deny", d)
	}
}

func TestStepWriteReason(t *testing.T) {
	t.Parallel()

	env := testEnv(t)

	d := judgeStepWrite("item:590:coder:1", filepath.Join(env.Root, "app", "a.go"), env)
	if d.Reason != coderWriteMsg || strings.Contains(d.Reason, "Edit or Write") {
		t.Errorf("coder Edit/Write refusal: %q", d.Reason)
	}

	for _, w := range []string{"lanes/<lane>", "proposed-<ID>", "<kind>-<ID>"} {
		if !strings.Contains(d.Reason, w) {
			t.Errorf("coder reason lacks %q: %q", w, d.Reason)
		}
	}

	for _, typ := range []string{"lead", "reviewer"} {
		d = judgeStepWrite("item:590:"+typ+":1", filepath.Join(env.Root, "_work", "issues", "lanes", "x", "a.go"), env)
		if !strings.Contains(d.Reason, "<kind>-<ID>") ||
			strings.Contains(d.Reason, "lanes") || strings.Contains(d.Reason, "proposed") {
			t.Errorf("%q reason: %q", typ, d.Reason)
		}
	}
}

func TestBashHookStewardSubagentScope(t *testing.T) { //nolint:gocognit,gocyclo,maintidx // one table of cases
	t.Parallel()

	env := testEnv(t)
	st := filepath.Join(env.Root, "_work", "issues")
	lane := filepath.Join(st, "lanes", "i5")
	patchDir := filepath.Join(st, "proposed-5", "y") // as deep as lane; the coder patches no lane
	scopeMsgs := []string{coderWriteMsg, coderBashMsg, writeMsg}

	run := func(cmd, name, cwd string) string {
		in := fmt.Sprintf(`{"tool_name":"Bash","cwd":%q,"tool_input":{"command":%q}}`, cwd, cmd)

		var o, e bytes.Buffer

		err := BashHook(t.Context(), strings.NewReader(in), &o, &e, &recorder{}, env, name, func() string { return env.Root })
		if err != nil {
			t.Fatal(err)
		}

		return o.String()
	}

	refused := []string{
		"sed -i -e1d GUIDE.md", "sed -i -es/a/b/ GUIDE.md", "perl -pi -e's/a/b/' GUIDE.md", "perl -pes/a/b/ -i GUIDE.md",
		"echo a > GUIDE.md", "tee app/x", "cp a app/b", "mv a b", "sed -i s/a/b/ GUIDE.md", "prettier --write .",
		"npx prettier --write .", "npm run format", "scripts/lint fmt", "gofmt -w app/x.go", `echo > "$HOME/x"`,
		"echo $(tee GUIDE.md)", "cd " + env.Root + " && cat > x", "echo > ~/x", "echo > $TMPDIR/../x",
		"TMPDIR=/ tee $TMPDIR/x", "export TMPDIR=/x", "env TMPDIR=/x tee a", "cd $HOME && cat > x",
		"cd $TMPDIR && cd " + env.Root + " && cat > GUIDE.md", "cd $TMPDIR && cd - && cat > GUIDE.md",
		"pushd $TMPDIR && popd && cat > GUIDE.md", "echo x > GUIDE.md && cd $TMPDIR",
		"cd $TMPDIR/missing; cat > GUIDE.md", "cd $TMPDIR || cat > GUIDE.md", "cd $TMPDIR & cat > GUIDE.md",
		"cd $TMPDIR | cat > GUIDE.md", "(cd $TMPDIR && make) > out.txt", "{ cd $TMPDIR; } && cat > GUIDE.md",
		"npm exec prettier -- --write .", "npm x prettier --write .", "pnpm run format", "yarn format", "yarn run format",
		"npm run format --prefix .", "pnpm -C . run format",
		"cd $TMPDIR/missing\ncat > GUIDE.md", "cd $TMPDIR/missing && echo x\ncat > GUIDE.md", "go fmt ./...",
		"go -C " + env.Root + "/app fmt ./...", "golangci-lint run --fix", "npx eslint --fix .", "npx oxlint --fix .", "patch GUIDE.md x.diff",
		"patch -p1 < x.diff", "git apply x.diff", "curl -o GUIDE.md URL", "curl --output=GUIDE.md URL", "curl -O URL",
		"curl -sSLo GUIDE.md URL", "curl -fsSLO URL", "cd $TMPDIR && echo ${ cd " + env.Root + "; } && cat > GUIDE.md",
		"patch -d " + patchDir + " -r " + env.Root + "/GUIDE.md -i x.diff", "go fmt " + env.Root + "/app/...",
		"patch -d " + lane + " -p1 -i " + st + "/x-5.diff", "patch --dir " + lane + " -p1 -i " + st + "/x-5.diff",
		"patch -d " + lane + " -o - x.c x.diff",
		"cd $TMPDIR/missing\n> GUIDE.md", "cd $TMPDIR/missing; > GUIDE.md", "cd $TMPDIR/missing || > GUIDE.md",
		"cd $TMPDIR/missing; > GUIDE.md && ls", "curl --output-dir " + env.Root + " -O URL",
		"curl --output-dir " + env.Root + " -o GUIDE.md URL", "curl --output-dir=" + env.Root + " -o GUIDE.md URL",
		"go -C " + env.Root + "/app mod tidy", "go get x", "go build -o " + env.Root + "/x ./app",
		"go -C " + lane + "/app build -o=" + env.Root + "/x .",
		"curl -D " + env.Root + "/h URL", "curl -sSD " + env.Root + "/h URL", "curl --dump-header " + env.Root + "/h URL",
		"curl -c " + env.Root + "/j URL", "curl --cookie-jar=" + env.Root + "/j URL", "curl --trace " + env.Root + "/t URL",
		"curl --trace-ascii=" + env.Root + "/t URL", "curl --stderr " + env.Root + "/e URL",
		"curl --etag-save " + env.Root + "/e URL", "curl --libcurl " + env.Root + "/c URL",
		"patch -B " + env.Root + "/ " + patchDir + "/a x.diff", "patch -d " + patchDir + " --prefix=" + env.Root + "/ a x.diff",
		"patch -d " + patchDir + " -Y ../../../../ a x.diff", "patch -d " + patchDir + " --basename-prefix ../../../../ a x.diff",
		"patch -d " + patchDir + " -g 1 " + env.Root + "/GUIDE.md x.diff",
		"patch -d " + patchDir + " --strip 1 " + env.Root + "/GUIDE.md x.diff",
		"go build --o=" + env.Root + "/x .", "cd " + lane + " && go mod tidy -C " + env.Root + "/app",
		"go -C " + lane + "/app build -C " + env.Root + "/app -o x .",
		"go -C " + lane + "/app mod edit -droprequire=x " + env.Root + "/app/go.mod",
		"go -C " + lane + "/app mod vendor -o " + env.Root + "/v",
		"curl --out=" + env.Root + "/f URL", "curl --output-d " + env.Root + " -O URL", "curl --out " + env.Root + "/f URL",
		"curl --ssl-sessions " + env.Root + "/f URL", "curl --ssl -o " + env.Root + "/f URL",
		"patch -d " + env.Root + " -p1 -z --dry-run -i " + st + "/x.diff",
		"patch -d " + env.Root + " -z -d" + patchDir + " -p1 -i " + st + "/x.diff",
		"go -C " + lane + "/app work edit -use=" + env.Root + "/m", "go -C " + lane + "/app work edit -replace a=" + env.Root + "/m",
		"curl -w '%output{" + env.Root + "/f}' URL",
		"curl --write-out '%output{>>" + env.Root + "/f}' URL", "curl --remote-name-all URL",
		"patch -d " + patchDir + " --out " + env.Root + "/f x.c x.diff", "patch --dir " + env.Root + " -p1 -i x.diff",
		"patch -d " + patchDir + " --str 1 " + env.Root + "/GUIDE.md x.diff",
		"patch -d " + patchDir + " -sg 1 " + env.Root + "/GUIDE.md x.diff", "patch -d " + patchDir + " -bB" + env.Root + "/ a x.diff",
		"patch -d " + patchDir + " -NY ../../../../ a x.diff", "patch -d " + patchDir + " -so " + env.Root + "/f x.c x.diff",
		"patch -d " + patchDir + " --rej " + env.Root + "/f x.c x.diff", "patch -sd " + env.Root + " -i x.diff",
		"sed --in-pl s/a/b/ " + env.Root + "/GUIDE.md", "cp --target=" + env.Root + " a b",
		"go build ./app", "go test -c ./app", "go test -coverprofile=x ./app", "go test -outputdir " + env.Root + " ./app",
		"go test -o x ./app -args -C " + lane, "go mod init x", "go work init", "go work use .", "go clean",
		"go -C " + lane + " mod edit -fmt " + env.Root + "/GUIDE.md",
		"patch -d " + patchDir + " -x 1 " + env.Root + "/GUIDE.md x.diff",
		"patch -d " + patchDir + " --debug 1 " + env.Root + "/GUIDE.md x.diff",
		"go test -cpuprofile=" + lane + "/c.out ./app", "go test -memprofile " + lane + "/m.out ./app",
		"go -C " + lane + " work edit -fmt " + env.Root + "/go.work",
		"go -C " + lane + " work use " + env.Root + "/app", "go -C " + lane + " mod edit -go 1.22 " + env.Root + "/app/go.mod",
		"curl --expand-output " + env.Root + "/f URL", "curl --expand-output-dir " + env.Root + " -O URL",
		"curl --expand-url x URL", "curl -K " + lane + "/c URL", "curl -sK " + lane + "/c URL", "curl -K - URL",
		"curl --config=" + lane + "/c URL", "curl -w @" + lane + "/w URL", "curl -w @- URL",
		"curl --write-out @" + lane + "/w URL", "curl --variable v@" + lane + "/v URL",
		"env -S 'X=1 CURL_HOME=" + lane + " curl URL'", "env CURL_HOME=" + lane + " curl URL", "CURL_HOME=" + lane + " curl URL", "HOME=" + lane + " curl URL",
		"export XDG_CONFIG_HOME=" + lane + " && curl URL", "go -C " + env.Root + "/app work sync",
		"go work sync", "go -C " + lane + " work sync",
		"env -SCURL_HOME=" + lane + " curl URL", "env --split-string=CURL_HOME=" + lane + " curl URL",
		`env -S "'CURL_HOME=` + lane + `' curl URL"`, "env -vSCURL_HOME=" + lane + " curl URL",
		"nice env -S 'CURL_HOME=" + lane + " curl URL'",
		"go generate ./app/...", "go -C " + lane + " generate",
		"SSLKEYLOGFILE=x curl URL", "GOFLAGS=x go build ./app", "env GOENV=x go test ./app", `export GOFLAGS="$F"`,
		"read GOFLAGS", "printf -v HOME x", "printf -vTMPDIR x", "for TMPDIR in a; do :; done", "go run .",
		`V=TMPDIR; read "$V" <<< /`, `V=TMPDIR; printf -v "$V" x`, `V=TMPDIR; printf -v"$V" x`,
		`V=TMPDIR; for "$V" in a; do :; done`,
		"go build -modfile=" + env.Root + "/go.mod ./app", "go build -modfile " + env.Root + "/go.mod ./app",
		"go test -modfile=" + env.Root + "/go.mod ./app", "go mod tidy -modfile " + env.Root + "/go.mod",
		`V=CURL_HOME=` + lane + `; env "$V" curl URL`, `env $(printf CURL_%s=x HOME) curl URL`,
		`V=CURL_HOME=` + lane + `; export "$V"; curl URL`, `declare "$V"`, `nice env -i "$V" curl URL`,
		"env {CURL_HOME,X}=" + lane + " curl URL", "export {CURL_HOME,X}=" + lane + " && curl URL",
		"env {CURL_,X}HOME=" + lane + " curl URL", `export "$N"=x`,
	}

	for _, cmd := range refused {
		if out := run(cmd, "item:5:coder:1", env.Root); !strings.Contains(out, `"deny"`) {
			t.Errorf("coder %q not refused: %q", cmd, out)
		}

		if o := run(cmd, "DEMO-1", env.Root); strings.Contains(o, coderWriteMsg) || strings.Contains(o, coderBashMsg) ||
			strings.Contains(o, trustedEnvMsg) {
			t.Errorf("planner %q: %q", cmd, o)
		}

		if o := run(cmd, "KEY", env.Root); slices.ContainsFunc(scopeMsgs, func(m string) bool { return strings.Contains(o, m) }) {
			t.Errorf("session %q: %q", cmd, o)
		}
	}

	allowed := []string{
		"echo a > " + lane + "/GUIDE.md", "tee " + lane + "/app/x", "cp a " + lane + "/b", "mv " + lane + "/a " + lane + "/b",
		"sed -i s/a/b/ " + lane + "/GUIDE.md", "echo a > " + st + "/result-5.md", "tee " + st + "/result-5.md",
		"npm --prefix " + lane + "/ui run format", lane + "/scripts/lint fmt", "cmd 2>/dev/null", "cmd 2>&1",
		"echo > $TMPDIR/x", "echo > ${TMPDIR}/x", "cd $TMPDIR && cat > x", "gofmt -w " + lane + "/app/x.go", "echo hi > /dev/null",
		"sed -i '' 's/a/b/' " + lane + "/f", "sed -i -e s/a/b/ " + lane + "/f", "sed -i '' '1d' " + lane + "/f",
		"perl -pi -e 's/a/b/' " + lane + "/f", "npm run format --prefix " + lane + "/ui", "npm --prefix=" + lane + "/ui run format",
		"npm exec prettier -- --write " + lane + "/ui/a.ts", "pnpm --dir " + lane + "/ui run format",
		"yarn --cwd " + lane + "/ui format", "cd $TMPDIR && cat > x.py <<'EOF'\nx\nEOF", "cd $TMPDIR\ncat > x",
		"cd ${TMPDIR} && cat > x", "cd $TMPDIR && echo x\ncat > x", "go -C " + lane + "/app fmt ./...",
		"npx eslint --fix " + lane + "/ui", "npx oxlint --fix " + lane + "/ui", "patch -d " + patchDir + " -p1 -i " + st + "/x-5.diff", "curl -o " + lane + "/a URL",
		"cd $TMPDIR/r && cat > x.py <<'EOF'\nimport os\nEOF", "cd $TMPDIR/r && echo a > x\necho b", "curl -o - URL",
		"patch -d " + patchDir + " -o - x.c x.diff", "go fmt " + lane + "/app/...", "cd $TMPDIR && > x",
		"go fmt " + lane, "eslint --fix " + lane, "go -C " + lane + "/app mod tidy",
		"go -C " + lane + "/app build -o " + lane + "/bin/x .", "curl -D - URL", "curl -c " + lane + "/j URL",
		"patch -d " + patchDir + " -B " + patchDir + "/bak/ -p1 -i " + st + "/x-5.diff",
		"patch -d " + patchDir + " -g 1 -p1 -i " + st + "/x-5.diff", "curl --trace % URL",
		"go -C " + lane + "/app mod edit -fmt go.mod", "go build --o=" + lane + "/x .",
		"curl --out=" + lane + "/f URL", "curl --output-d " + lane + " -O URL", "curl --ssl-sessions " + lane + "/f URL",
		"curl --ssl -o " + lane + "/f URL", "go -C " + lane + "/app mod edit -module example.com/m",
		"curl -w '%output{" + lane + "/f}' URL", "curl --cookie a=b URL", "curl --remote-time URL",
		"patch -d " + patchDir + " --str 1 -p1 -i " + st + "/x-5.diff", "patch --dir " + patchDir + " -p1 -i " + st + "/x-5.diff",
		"patch -d " + patchDir + " -sg 1 " + patchDir + "/GUIDE.md x.diff", "patch -d " + patchDir + " -bB" + patchDir + "/ a x.diff",
		"patch -d " + patchDir + " -so " + patchDir + "/f x.c x.diff", "sed --in-pl s/a/b/ " + lane + "/GUIDE.md",
		"cp --target=" + lane + "/d a b", "go -C " + lane + " build ./app", "go -C " + lane + " test -c ./app",
		"go -C " + lane + " test -coverprofile=x ./app", "go -C " + lane + " mod init x", "go -C " + lane + " work init",
		"go -C " + lane + " clean", "go -C " + lane + " test -o x ./app -args -C " + env.Root, "go test ./app",
		"go -C " + lane + " mod edit -fmt " + lane + "/GUIDE.md", "go build -o " + lane + "/x ./app",
		"curl -w '%{http_code}' URL", "curl --variable v=1 URL",
		"go -C " + lane + "/app build ./...", "go -C " + lane + "/app test ./...", "go -C " + lane + "/app vet ./...",
		"curl -o " + lane + "/f URL", `export PATH="$PATH:` + lane + `/bin"`, `local x="$1"`, "read other", "for i in a; do echo $i; done", "printf -v out x",
	}

	for _, cmd := range allowed {
		if out := run(cmd, "item:5:coder:1", env.Root); strings.Contains(out, `"deny"`) {
			t.Errorf("coder %q refused: %q", cmd, out)
		}
	}

	if out := run("cd "+lane+" && sed -i s/a/b/ app/x.go", "item:5:coder:1", env.Root); strings.Count(out, "absolute path") != 1 ||
		strings.Contains(out, relativeMsg) || !strings.Contains(out, "Edit or Write") || strings.Contains(out, "patrol audit") {
		t.Errorf("relative target: want the absolute-path ask once and no audit hint: %q", out)
	}

	for _, sub := range []string{"build ./...", "test -c ./..."} {
		cmd := "W=" + lane + "; go -C $W/app " + sub
		if out := run(cmd, "item:5:coder:1", env.Root); strings.Count(out, "cannot expand") != 1 ||
			strings.Contains(out, relativeMsg) || strings.Contains(out, "patrol audit") {
			t.Errorf("expand target %q: want the expand clause once and no audit hint: %q", cmd, out)
		}
	}

	if out := run("W="+lane+"; go -C $W/app test ./...", "item:5:coder:1", env.Root); strings.Contains(out, `"deny"`) {
		t.Errorf("go test without a written file refused: %q", out)
	}

	if out := run("go run ./app", "item:5:coder:1", env.Root); !strings.Contains(out, `"deny"`) ||
		strings.Contains(out, "cannot expand") || strings.Contains(out, relativeMsg) {
		t.Errorf("unnamed target: want the plain scope refusal: %q", out)
	}

	if out := run("echo a > "+env.Root+"/GUIDE.md", "item:5:coder:1", env.Root); !strings.Contains(out, "Edit or Write") ||
		strings.Contains(out, "patrol audit") || strings.Contains(out, relativeMsg) {
		t.Errorf("coder Bash write refusal: %q", out)
	}

	if out := run("echo a > "+env.Root+"/GUIDE.md", "item:5:architect:1", env.Root); !strings.Contains(out, `"deny"`) ||
		strings.Contains(out, "Edit or Write") {
		t.Errorf("non-coder Bash write refusal: %q", out)
	}

	if out := run("cat > a", "item:5:coder:1", lane); strings.Contains(out, `"deny"`) {
		t.Errorf("coder in the lane refused: %q", out)
	}

	if out := run("echo > "+filepath.Join(st, "plan-5.md"), "item:5:architect:1", env.Root); strings.Contains(out, `"deny"`) {
		t.Errorf("architect plan refused: %q", out)
	}

	for _, cmd := range []string{"curl -o " + st + "/plan-5.md URL", "prettier --write " + st + "/review-5-1.md"} {
		if out := run(cmd, "item:5:architect:1", env.Root); strings.Contains(out, `"deny"`) {
			t.Errorf("architect %q refused: %q", cmd, out)
		}
	}

	if out := run("echo > "+filepath.Join(lane, "a"), "item:5:architect:1", env.Root); !strings.Contains(out, "a step other than") {
		t.Errorf("architect lane write: %q", out)
	}
}

func TestStepRole(t *testing.T) {
	t.Parallel()

	for name, want := range map[string]string{
		"item:897:coder:1": "coder", "item:897:reviewer:12": "reviewer", "item:5:x:2": "x",
	} {
		if got, ok := stepRole(name); !ok || got != want {
			t.Errorf("%s: %q %t", name, got, ok)
		}
	}

	for _, name := range []string{"steward", "item:897", "item:a:coder:1", "steward:897:coder:1", "item:897:coder:", "item:897::1",
		"item:0:coder:1", "item:5:coder:0", "KEY:repo:part", "rollout:svc:env:ref", "review:5", "other:897:coder:1"} {
		if got, ok := stepRole(name); ok {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestBashHookStepSession(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	st := filepath.Join(env.Root, "_work", "issues")

	call := func(name, in string) string {
		var o, e bytes.Buffer

		err := BashHook(t.Context(), strings.NewReader(in), &o, &e, &recorder{}, env, name, func() string { return env.Root })
		if err != nil {
			t.Fatal(err)
		}

		return o.String()
	}

	bash := func(name, cmd string) bool {
		in := fmt.Sprintf(`{"tool_name":"Bash","tool_input":{"command":%q}}`, cmd)

		return strings.Contains(call(name, in), `"deny"`)
	}

	write := func(name, file string) bool {
		in := fmt.Sprintf(`{"tool_name":"Write","tool_input":{"file_path":%q}}`, file)

		return strings.Contains(call(name, in), `"deny"`)
	}

	for _, role := range []string{"coder", "architect", "reviewer", "designer"} {
		name := "item:897:" + role + ":1"

		for _, cmd := range []string{"scripts/patrol issue close 5 done x",
			"scripts/patrol issue ask 5 q", "scripts/patrol issue merge 5 6", "scripts/patrol issue split 5",
			"TMPDIR=x ls", "export HOME=/x"} {
			if !bash(name, cmd) {
				t.Errorf("%s allowed %q", role, cmd)
			}
		}

		if refused := bash(name, "scripts/patrol issue add 'x'"); refused != (role == "designer") {
			t.Errorf("%s: issue add refused: %t", role, refused)
		}

		lane := write(name, filepath.Join(st, "lanes", "i897", "app", "a.go"))
		if lane != (role != "coder") {
			t.Errorf("%s lane write denied=%t", role, lane)
		}

		if write(name, filepath.Join(st, "plan-897.md")) {
			t.Errorf("%s refused plan-897.md", role)
		}

		if !write(name, filepath.Join(env.Root, "app", "a.go")) {
			t.Errorf("%s wrote outside _work/issues", role)
		}
	}
}

func TestBashHookDesignerOnlySidebarShot(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	shot := "scripts/patrol sidebar shot demo --out _work/team/designer/runs/step-1"

	step := "item:5:designer:1"
	shots := []string{
		shot,
		shot + " --from _work/issues/lanes/i5",
		"scripts/patrol sidebar shot demo --out D --from W",
		"./scripts/patrol sidebar shot demo --out D",
	}

	for _, cmd := range shots {
		if d := judgeCall(cmd, step, env); d.Verdict != Allow {
			t.Errorf("%s refused %q: %+v", step, cmd, d)
		}
	}

	for _, cmd := range []string{
		"scripts/patrol sidebar shot patrol --out D --from W",
		"./scripts/patrol sidebar shot patrol --out D",
		"ls", "cat x", "scripts/patrol issue show 1", "scripts/patrol sidebar demo", "scripts/patrol sidebar shot demo",
		"scripts/patrol sidebar shot demo --out X; rm y", shot + " && ls", shot + " | cat", shot + " > f", shot + " &",
		"scripts/patrol sidebar shot demo --out $HOME", "scripts/patrol sidebar shot demo --out '$X'",
		"scripts/patrol sidebar shot demo --out $(pwd)", "scripts/patrol sidebar shot demo --out `pwd`",
		"scripts/patrol sidebar shot all --out D", "scripts/patrol sidebar shot demo --out D --out E",
		"scripts/patrol sidebar shot demo --out --from", "scripts/patrol sidebar shot demo --out D --force x",
		"scripts/patrol sidebar shot demo --out D extra", "TMPDIR=x " + shot, "env " + shot, "bash -c '" + shot + "'",
		"cd x " + "&& " + shot, "bin/patrol sidebar shot demo --out D", "/tmp/scripts/patrol sidebar shot demo --out D",
	} {
		d := judgeCall(cmd, step, env)
		if d.Verdict != Deny || !strings.Contains(d.Reason, "sidebar shot demo") {
			t.Errorf("%s ran %q: %+v", step, cmd, d)
		}
	}

	for name, own := range map[string]string{
		"area:designer:2": "_work/team/designer/runs/area-2",
		"ask:designer:3":  "_work/team/designer/runs/ask-3",
	} {
		for _, cmd := range append([]string{"scripts/patrol sidebar shot demo --out " + own}, shots...) {
			d := judgeCall(cmd, name, env)
			if d.Verdict != Deny || !strings.Contains(d.Reason, "preview diff") || strings.Contains(d.Reason, "sidebar shot") {
				t.Errorf("%s ran %q: %+v", name, cmd, d)
			}
		}
	}
}

func TestAreaRunPreviewSelfDiff(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	self := "scripts/patrol preview selfdiff"

	for _, cmd := range []string{self, self + " --only '?wide#/tasks'"} {
		if d := judgeCall(cmd, "area:steward:1", env); d.Verdict == Deny {
			t.Errorf("refused %q: %+v", cmd, d)
		}
	}

	for _, cmd := range []string{
		"scripts/patrol preview", "scripts/patrol preview serve", "scripts/patrol preview stop",
		"scripts/patrol preview dump",
		"scripts/patrol preview diff http://127.0.0.1:7310/patrol http://127.0.0.1:7311/patrol",
		"scripts/patrol -c x preview selfdiff", self + " -c x",
	} {
		if d := judgeCall(cmd, "area:steward:1", env); d.Verdict != Deny {
			t.Errorf("allowed %q: %+v", cmd, d)
		}
	}

	for _, name := range []string{"ask:sage:1", "area:designer:2"} {
		if d := judgeCall(self, name, env); d.Verdict != Deny {
			t.Errorf("%s ran %q: %+v", name, self, d)
		}
	}
}

func TestAreaRunPreviewSelfShift(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	self := "scripts/patrol preview selfshift '#/patrol/feature/events/events'"
	page := "http://127.0.0.1:7310/patrol '#/tasks'"

	if d := judgeCall(self, "area:steward:1", env); d.Verdict == Deny {
		t.Errorf("refused %q: %+v", self, d)
	}

	for _, cmd := range []string{
		"scripts/patrol preview shift " + page, "scripts/patrol preview serve", "scripts/patrol preview stop",
		"scripts/patrol preview dump",
		"scripts/patrol -c x preview selfshift '#/tasks'", self + " -c x",
	} {
		if d := judgeCall(cmd, "area:steward:1", env); d.Verdict != Deny {
			t.Errorf("allowed %q: %+v", cmd, d)
		}
	}

	for _, name := range []string{"ask:sage:1", "area:designer:2"} {
		if d := judgeCall(self, name, env); d.Verdict != Deny {
			t.Errorf("%s ran %q: %+v", name, self, d)
		}
	}
}

func TestDesignerPreviewDiff(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	diff := "scripts/patrol preview diff http://127.0.0.1:7310/patrol http://127.0.0.1:7311/patrol"

	for _, name := range []string{"item:5:designer:1", "area:designer:2", "ask:designer:3"} {
		for _, cmd := range []string{
			diff,
			"./" + diff,
			diff + " '#/tasks' '?state=armed#/issues' '?in=cmux&wide#/tasks'",
			strings.Replace(diff, " diff ", " diff --only ", 1) + " '#/tasks'",
			strings.Replace(diff, " diff ", " diff --out /w/_work/shots ", 1),
			strings.Replace(diff, " diff ", " diff --only --out _work/shots ", 1) + " '#/tasks'",
			strings.Replace(diff, " diff ", " diff --out _work/shots --only ", 1) + " '#/tasks'",
		} {
			if d := judgeCall(cmd, name, env); d.Verdict != Allow {
				t.Errorf("%s refused %q: %+v", name, cmd, d)
			}
		}

		for _, cmd := range []string{
			diff + " && ls", diff + "; ls", diff + " | cat", diff + " > f", diff + " &",
			diff + " $ROUTE", diff + ` "$ROUTE"`, diff + " $(pwd)", "PATROL_SESSION=x " + diff, "env " + diff,
			diff + " --config /tmp/c.yml", diff + " -c /tmp/c.yml", diff + " --only", diff + " --force", diff + " ''",
			"scripts/patrol preview diff http://127.0.0.1:7310/patrol", "scripts/patrol -c x preview diff a b",
			"scripts/patrol preview", "scripts/patrol preview serve", "scripts/patrol preview stop",
			"scripts/patrol preview dump", "bin/patrol preview diff a b",
			diff + " --out", "scripts/patrol preview diff --out", "scripts/patrol preview diff --out a b",
			"scripts/patrol preview diff --out d --out e a b", "scripts/patrol preview diff --out --only a b",
			"scripts/patrol preview diff --only --out d --only a b", "scripts/patrol preview diff --out=d a b",
			"scripts/patrol preview diff --out '' a b", "scripts/patrol preview diff a b --out d",
			"scripts/patrol preview diff --out $DIR a b", `scripts/patrol preview diff --out "_work/$DIR" a b`,
		} {
			if d := judgeCall(cmd, name, env); d.Verdict != Deny || !strings.Contains(d.Reason, "preview diff") {
				t.Errorf("%s ran %q: %+v", name, cmd, d)
			}
		}
	}
}

func TestDesignerPreviewShift(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	shift := "scripts/patrol preview shift http://127.0.0.1:7310/patrol '#/tasks'"

	for _, name := range []string{"item:5:designer:1", "area:designer:2", "ask:designer:3"} {
		for _, cmd := range []string{shift, shift + " '?in=cmux#/issues'", "./" + shift} {
			if d := judgeCall(cmd, name, env); d.Verdict != Allow {
				t.Errorf("%s refused %q: %+v", name, cmd, d)
			}
		}

		for _, cmd := range []string{
			shift + " && ls", shift + " | cat", shift + " $ROUTE", "scripts/patrol preview shift http://127.0.0.1:7310/patrol",
			"scripts/patrol preview shift --x a b", shift + " --out d", "scripts/patrol -c x preview shift a b",
		} {
			if d := judgeCall(cmd, name, env); d.Verdict != Deny {
				t.Errorf("%s ran %q: %+v", name, cmd, d)
			}
		}
	}

	if d := judgeCall(shift, "item:5:coder:1", env); d.Verdict == Allow {
		t.Errorf("a coder ran %q", shift)
	}
}

func TestDesignerRowMatchesGate(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	args := map[string]string{
		"preview diff": " a b", "preview shift": " a '#/tasks'", "sidebar shot demo": " --out D", "issue show": " 1",
	}
	preview := []string{"issue show", "preview diff", "preview shift"}

	for name, c := range map[string]struct {
		kind  roles.Kind
		verbs []string
	}{
		"item:5:designer:1": {roles.Step, []string{"preview diff", "preview shift", "sidebar shot demo"}},
		"ask:designer:3":    {roles.Ask, preview},
		"area:designer:2":   {roles.Area, preview},
	} {
		row := testRoles.For("designer", c.kind)
		if !slices.Equal(row.Verbs, c.verbs) || len(row.Groups) != 0 {
			t.Errorf("%s: row verbs %q, groups %q", name, row.Verbs, row.Groups)
		}

		verbs, groups := slices.Clone(row.Verbs), slices.Clone(row.Groups)

		for _, r := range []*roles.Row{
			testRoles.For("designer", roles.Step), testRoles.For("coder", roles.Step),
			testRoles.For("steward", roles.Ask), testRoles.For("steward", roles.Area),
		} {
			verbs, groups = append(verbs, r.Verbs...), append(groups, r.Groups...)
		}

		for _, v := range verbs {
			verb, _, _ := strings.Cut(v, " [")
			cmd := "scripts/patrol " + verb + args[verb]

			if d := judgeCall(cmd, name, env); (d.Verdict == Allow) != row.Runs(strings.Fields(verb)) {
				t.Errorf("%s: %q: %+v", name, cmd, d)
			}
		}

		for _, g := range groups {
			if d := judgeCall("scripts/patrol "+g, name, env); d.Verdict != Deny {
				t.Errorf("%s: group %q: %+v", name, g, d)
			}
		}
	}
}

func designerLaneEnv(t *testing.T) (env Env, lane string) {
	t.Helper()

	env = testEnv(t)
	lane = filepath.Join(env.Root, "_work", "issues", "lanes", "i5")

	if err := os.MkdirAll(filepath.Join(lane, "ui", "src", "kit"), 0o755); err != nil {
		t.Fatal(err)
	}

	env.DesignLane = lane
	env.DesignSweep = filepath.Join(env.Root, "_work", "issues", "sweeps", "i5")
	env.DesignDump = filepath.Join(env.Root, "_work", "issues", "dumps", "i5")

	return env, lane
}

func TestDesignerLaneGitRead(t *testing.T) {
	t.Parallel()

	env, lane := designerLaneEnv(t)
	env.Cwd = lane

	for _, cmd := range []string{
		"git -C " + lane + " diff main -- ui/src/x.ts",
		"git -C " + lane + " diff --cached -- ui",
		"git -C " + lane + " status --short",
		"git -C " + lane + " log -5",
		"git -C " + lane + " show HEAD --stat",
		"git diff main -- p",
		"git -C ui status",
		"git -C " + lane + ` grep -n -E "decided|WaitLine|flow\?\.wait" -- ui/src`,
		"git -C " + lane + " grep -n -e ctl.line -e 'const line' -- ui/src/a.tsx " + lane + "/ui/src/b.tsx",
		"git -C " + lane + ` grep -n -B4 -A4 "steps: .raised." -- ui/src`,
		"git -C " + lane + " grep --cached --untracked -l X HEAD -- ui",
		"git -C " + lane + " grep -n /patrol/page -- ui",
		"git grep 'a$' -- ui",
		`git grep -n ""`,
	} {
		if d := judgeCall(cmd, "item:5:designer:1", env); d.Verdict != Allow {
			t.Errorf("refused %q: %+v", cmd, d)
		}
	}
}

func TestDesignerLaneGitDenyRuleHint(t *testing.T) {
	t.Parallel()

	env, lane := designerLaneEnv(t)
	env.BashDenies = []string{"Bash(git -C * pull *)"}

	d := judgeCall("git -C "+lane+` grep -n -e "pull request" -- ui/src`, "item:5:designer:1", env)
	if d.Verdict != Deny || !strings.Contains(d.Reason, env.BashDenies[0]) || !strings.Contains(d.Reason, "p[u]ll") {
		t.Errorf("%+v", d)
	}
}

func TestDesignerRefusalNamesTools(t *testing.T) {
	t.Parallel()

	env := testEnv(t)

	for _, cmd := range []string{"cat docs/ui/ux.md", "ls app"} {
		d := judgeCall(cmd, "item:5:designer:1", env)
		if d.Verdict != Deny || !strings.Contains(d.Reason, "Read instead of") || !strings.Contains(d.Reason, "`cat`") ||
			!strings.Contains(d.Reason, "with `ls`") || strings.Contains(d.Reason, "Glob") ||
			!strings.Contains(d.Reason, "_work/issues/sweeps/i<N>/") || strings.Contains(d.Reason, "Grep tool") {
			t.Errorf("%q: %+v", cmd, d)
		}
	}

	if d := judgeCall("grep -rnE \"`o`|key\" docs/ui", "item:5:designer:1", env); d.Verdict != Deny || d.Reason != crudeSubMsg {
		t.Errorf("backtick grep got %+v, want crudeSubMsg", d)
	}
}

func TestDesignerIssueShowAndList(t *testing.T) {
	t.Parallel()

	env := designerReadEnv(t)
	env.Cwd = env.Root

	if err := os.Symlink("/etc", filepath.Join(env.Root, "ui", "out")); err != nil {
		t.Fatal(err)
	}

	const show = "scripts/patrol issue show 1277 1272"

	all := []string{"ask:designer:3", "area:designer:1", "item:5:designer:1"}
	notStep := all[:2]

	for _, c := range []struct {
		cmd     string
		allowed []string
	}{
		{show, notStep},
		{"./" + show, notStep},
		{show + " && ls ui", nil},
		{show + " | cat", nil},
		{show + " $ID", nil},
		{show + " --all", nil},
		{"scripts/patrol issue show", nil},
		{"scripts/patrol issue show x", nil},
		{"ls _work/shared/items/1277/shots/design-1-2", all},
		{"ls -la " + env.Root + "/_work/shared/items docs/ui", all},
		{"ls -lT _work/team/designer", all},
		{"ls", nil},
		{"ls -l", nil},
		{"ls _work/team/steward", nil},
		{"ls app", nil},
		{"ls docs/ui /etc", nil},
		{"ls _work/shared/items/../../team/steward", nil},
		{"ls ui/out/..", nil},
		{"ls ui/out", nil},
		{"ls -L ui", nil},
		{"ls ui | head", nil},
		{"ls ui/*", nil},
	} {
		for _, name := range all {
			want := Deny
			if slices.Contains(c.allowed, name) {
				want = Allow
			}

			if d := judgeCall(c.cmd, name, env); d.Verdict != want {
				t.Errorf("%s: %q: %+v, want %v", name, c.cmd, d, want)
			}
		}
	}
}

func TestDesignerLaneGrep(t *testing.T) {
	t.Parallel()

	env, lane := designerLaneEnv(t)

	for _, cmd := range []string{
		"grep -n NextBlock " + lane + "/ui/src/kit/a.tsx",
		"grep -rn DesignBox " + lane + "/ui -l",
		"grep -rn -A 3 X " + lane + "/ui",
		"grep -rn --max-count=3 X " + lane + "/ui",
		"grep -e X -- " + lane + "/ui",
		"grep -rn -A12 X " + lane + "/ui/src/lib/api.ts",
		"grep -n -B3 X " + lane + "/ui/src/kit/a.tsx",
		"grep -rn X " + lane + "/ui/src --include=*.tsx",
		"grep -rn -i 'a\\|b' " + lane + "/ui/src --include=*.ts --include=*.tsx",
		"grep -rn X " + lane + "/ui --exclude-dir=node_modules --exclude=*.snap",
		`grep -rn X ` + lane + `/ui --include "*.go"`,
		`grep -rn X ` + lane + `/ui --exclude "*_test.go"`,
		"grep -rn --exclude-dir node_modules X " + lane + "/ui",
		`grep -rnE "\.(steps|docs)\b" ` + lane + `/ui/src ` + lane + `/ui/e2e --include "*.ts" --include "*.tsx" --exclude "*.test.ts"`,
		`grep -nE "^(differs|shared)" ` + env.DesignSweep + "/preview-diff.txt",
		`grep -n -E "\"(reviewers|key)\"" ` + env.DesignDump + "/dump.json -m 80",
		`grep -rnE "RecordLink|#instruction-|instruction-\$" ` + lane + `/ui/src --include=*.tsx --include=*.ts`,
		`grep -rnE "<Row$|<Row |dotSlot|data-\[flash\]:bg-accent" ` + lane + "/ui/src/ui",
		`grep -n -A6 "^differs ?wide\|^differs ?in=cmux\|^differs #/patrol$\|^differs #/issues$\|missing in worktree" ` +
			env.DesignSweep + "/preview-diff.txt",
		`grep -rnF "minmax(0, $" ` + lane + "/ui/src --include=spots.tsx",
	} {
		if d := judgeCall(cmd, "item:5:designer:1", env); d.Verdict != Allow {
			t.Errorf("refused %q: %+v", cmd, d)
		}
	}

	env.Cwd = lane

	if d := judgeCall("grep -n X ui/src/fixtures/fixture.ts", "item:5:designer:1", env); d.Verdict != Allow {
		t.Errorf("refused the relative path: %+v", d)
	}

	for _, cmd := range []string{
		"grep -n X /etc/passwd", "grep -n X ../other", "grep -n X", "grep -R X ui", "grep --include= X ui",
		"grep --exclude-from=f X ui", "grep -f /etc/passwd X ui", "grep -A x X ui", "grep -n X -", "grep -P X ui",
		"grep /etc/passwd -e X ui", "grep /etc/passwd -f ui/p ui", "grep /etc/hosts -e localhost ui/p",
	} {
		if d := judgeCall(cmd, "item:5:designer:1", env); d.Verdict != Deny || !strings.Contains(d.Reason, "designer") {
			t.Errorf("ran %q: %+v", cmd, d)
		}
	}
}

func TestDesignerLaneGrepRefused(t *testing.T) {
	t.Parallel()

	env, lane := designerLaneEnv(t)

	for _, cmd := range []string{
		"grep -rn -A12 X /etc/hosts",
		"grep -rn X /etc --include=*.conf",
		"grep -rn -A12 X " + lane + "/ui | head",
		"grep -rn X " + lane + "/ui --include=*.ts | head",
		"grep -rn -Ax X " + lane + "/ui",
		"grep -rn --max-count=x X " + lane + "/ui",
		"grep -rn X " + lane + "/ui --include=",
		"grep -rn X " + lane + "/ui --exclude-from=" + lane + "/f",
		"grep -rn X " + lane + "/ui --include",
		"grep -rn X " + lane + `/ui --include ""`,
		"grep -rn X " + lane + "/ui --include *.go",
		"grep -rn X " + lane + `/ui --include "$HOME"`,
		`grep -rn X --include "*.go" /etc`,
		"grep -rn X --include " + lane + "/ui",
		"grep -rn X " + lane + "/ui --include -f",
		"grep -rn X " + lane + "/ui --include --",
		"grep -n X " + filepath.Dir(env.DesignSweep) + "/i6/preview-diff.txt",
		"grep -rn X " + filepath.Dir(env.DesignSweep),
		"grep -n X " + filepath.Dir(env.DesignDump) + "/i6/dump.json",
		"grep -rn X " + filepath.Dir(env.DesignDump),
	} {
		if d := judgeCall(cmd, "item:5:designer:1", env); d.Verdict != Deny || !strings.Contains(d.Reason, "designer") {
			t.Errorf("ran %q: %+v", cmd, d)
		}
	}

	own := env.DesignSweep + "/preview-diff.txt"
	ownDump := env.DesignDump + "/dump.json"
	env.DesignLane, env.DesignSweep, env.DesignDump = "", "", ""

	for _, cmd := range []string{
		"grep -n X " + own,
		"grep -n X " + ownDump,
		"grep -rn -A12 X " + lane + "/ui/src/lib/api.ts",
		"grep -rn X " + lane + "/ui/src --include=*.tsx",
	} {
		if d := judgeCall(cmd, "item:5:designer:1", env); d.Verdict != Deny {
			t.Errorf("ran %q without a lane: %+v", cmd, d)
		}
	}
}

func designerReadEnv(t *testing.T) Env {
	t.Helper()

	env := testEnv(t)

	for _, d := range []string{"ui/src/fixtures", "docs/ui", "_work/team/designer/runs/step-11427", "_work/team/steward", "_work/_tasks", "app"} {
		if err := os.MkdirAll(filepath.Join(env.Root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	return env
}

func TestDesignerGrepUIAndOwnFolder(t *testing.T) {
	t.Parallel()

	laneEnv, _ := designerLaneEnv(t)
	plain := designerReadEnv(t)

	for _, env := range []Env{plain, laneEnv} {
		root := env.Root

		for _, cmd := range []string{
			"grep -n armed " + root + "/ui/src/fixtures/fixture.ts",
			"grep -n X " + root + "/docs/ui/design.md",
			"grep -n X docs/ui/ux.md",
			"grep -n X docs/vocabulary.md",
			"grep -n X " + root + "/docs/vocabulary.md",
			"grep -rn X ui/src --include=*.ts",
			`grep -c '"state":"landed"' ` + root + "/_work/team/designer/runs/step-11427/dump.json",
			"grep -c X _work/team/designer/runs/step-11427/dump.json",
			`grep -c "" -r ` + root + "/docs/ui",
			`grep -rc "" ` + root + "/docs/ui",
			`grep -n "" _work/team/designer/runs/step-11427/dump.json -m 90`,
		} {
			for _, name := range []string{"area:designer:1507", "ask:designer:3", "item:1296:designer:11427"} {
				if d := judgeCall(cmd, name, env); d.Verdict != Allow {
					t.Errorf("%s refused %q: %+v", name, cmd, d)
				}
			}
		}
	}
}

func TestDesignerGrepOutsideRefused(t *testing.T) {
	t.Parallel()

	env := designerReadEnv(t)
	root := env.Root

	if err := os.Symlink("/etc", filepath.Join(root, "ui", "out")); err != nil {
		t.Fatal(err)
	}

	for _, cmd := range []string{
		"grep -n X " + root + "/_work/_tasks/patrol.db",
		"grep -n X " + root + "/_work/team/steward/notes.md",
		"grep -n X _work/team/steward/notes.md",
		"grep -n X " + root + "/_work/team/designer/../steward/notes.md",
		"grep -rn X " + root + "/app",
		"grep -n X /etc/hosts",
		`grep -c "" /etc/hosts`,
		`grep -c "" ` + root + "/docs/sessions.md",
		`grep -e X "" /etc/hosts`,
		"grep -rn X " + root + "/ui/out",
		"grep -n X " + root + "/ui/src/fixtures/fixture.ts > f",
		"grep -n X " + root + "/ui/src/fixtures/fixture.ts | head",
		"grep -n $HOME " + root + "/docs/ui/ux.md",
		"grep -n $(pwd) " + root + "/docs/ui/ux.md",
		`grep -n "a$HOME|" ` + root + "/docs/ui/ux.md",
		`grep -n "$(pwd)" ` + root + "/docs/ui/ux.md",
		`grep -n "${HOME}" ` + root + "/docs/ui/ux.md",
		"grep -n \"a`pwd`\" " + root + "/docs/ui/ux.md",
		"grep -n 'a`b' " + root + "/docs/ui/ux.md",
		"grep -n \"$\\\nHOME\" " + root + "/docs/ui/ux.md",
		"grep -n X " + root + "/docs/sessions.md",
		"git -C " + root + "/ui status",
		"git -C " + root + " diff",
	} {
		for _, name := range []string{"area:designer:1507", "ask:designer:3", "item:1296:designer:11427"} {
			d := judgeCall(cmd, name, env)
			if d.Verdict != Deny || d.Reason != crudeSubMsg && !strings.Contains(d.Reason, "designer") {
				t.Errorf("%s ran %q: %+v", name, cmd, d)
			}
		}
	}
}

func TestDesignerGrepOwnToolResults(t *testing.T) {
	t.Parallel()

	env := designerReadEnv(t)
	project := filepath.Join(t.TempDir(), "projects", "p")
	own := filepath.Join(project, "s1", "tool-results")
	sibling := filepath.Join(project, "s2", "tool-results")
	foreign := filepath.Join(filepath.Dir(project), "q", "s1", "tool-results")
	transcript := filepath.Join(project, "s1.jsonl")

	for _, d := range []string{own, sibling, foreign} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.Symlink(sibling, filepath.Join(own, "out")); err != nil {
		t.Fatal(err)
	}

	mine := "grep -n X " + own + "/a.txt " + own + "/b.txt"

	cases := []struct {
		cmd, transcript, want string
	}{
		{mine, transcript, Allow},
		{"grep -n X " + sibling + "/a.txt", transcript, Deny},
		{"grep -n X " + foreign + "/a.txt", transcript, Deny},
		{"grep -n X " + transcript, transcript, Deny},
		{"grep -n X " + own + "/../../s2/tool-results/a.txt", transcript, Deny},
		{"grep -n X " + own + "/out/a.txt", transcript, Deny},
		{"grep -f " + sibling + "/a.txt " + own + "/a.txt", transcript, Deny},
		{"ls " + own, transcript, Deny},
		{mine, "", Deny},
	}

	for _, name := range []string{"item:5:designer:1", "area:designer:1", "ask:designer:3"} {
		for _, c := range cases {
			in, err := json.Marshal(map[string]any{
				"tool_name": "Bash", "transcript_path": c.transcript, "tool_input": map[string]string{"command": c.cmd},
			})
			if err != nil {
				t.Fatal(err)
			}

			var out, errOut bytes.Buffer

			rec := &recorder{}
			if err := BashHook(t.Context(), bytes.NewReader(in), &out, &errOut, rec, env, name,
				func() string { return env.Root }); err != nil || len(rec.calls) != 1 {
				t.Fatalf("%s %q: %v %+v", name, c.cmd, err, rec.calls)
			}

			replayed := env
			rec.calls[0].Env.Apply(&replayed)

			if got, again := rec.calls[0].Verdict, judgeCall(c.cmd, name, replayed).Verdict; got != c.want || again != c.want {
				t.Errorf("%s %q (transcript %q): %q, replayed %q, want %q", name, c.cmd, c.transcript, got, again, c.want)
			}
		}
	}
}

func TestDesignerMainGit(t *testing.T) {
	t.Parallel()

	env := designerReadEnv(t)
	root := env.Root
	env.Cwd = root

	const revs = "9b3d00144b84ba840f955371a25ff68f5ea27811..3d7a37acd204281c6b94a0a46827673e922bc8c5"

	for _, git := range []string{"git ", "git -C " + root + " "} {
		for _, args := range []string{
			"diff " + revs + " -- ui/ docs/ui/",
			"diff --stat " + revs + " -- ui/src/features/page ui/src/app docs/ui/pages",
			"log --oneline -15 -- ui/src/features/pocket ui/src/app/app-shell.tsx",
			"show HEAD --stat -- docs/ui/pages/pins.md",
		} {
			cmd := git + args

			for _, name := range []string{"area:designer:1", "ask:designer:1"} {
				if d := judgeCall(cmd, name, env); d.Verdict != Allow {
					t.Errorf("%s refused %q: %+v", name, cmd, d)
				}
			}

			if d := judgeCall(cmd, "item:5:designer:1", env); d.Verdict != Deny {
				t.Errorf("a step ran %q: %+v", cmd, d)
			}
		}

		for _, args := range []string{
			"diff " + revs, "diff " + revs + " --", "diff " + revs + " ui", "log --oneline -15",
			"diff -- app", "diff -- ui app", "diff -- ui/../app", "diff -- .", "diff -- " + root + "/ui",
			"diff -- :/app", "diff -- ':(top)app' ui", "show HEAD:app/x.go -- ui", "diff --no-index -- ui/a docs/ui/b",
			"diff --no-inde app/a -- ui/b", "diff /etc/passwd -- ui", "diff ../x -- ui", "diff --output=f -- ui",
			"blame -- ui", "status -- ui", "diff -- ui | head",
		} {
			cmd := git + args

			for _, name := range []string{"area:designer:1", "ask:designer:1"} {
				if d := judgeCall(cmd, name, env); d.Verdict != Deny {
					t.Errorf("%s ran %q: %+v", name, cmd, d)
				}
			}
		}
	}

	for _, cmd := range []string{"git -C " + root + "/app diff -- ../ui", "git -C " + root + "/ui diff -- src"} {
		for _, name := range []string{"area:designer:1", "ask:designer:1"} {
			if d := judgeCall(cmd, name, env); d.Verdict != Deny {
				t.Errorf("%s ran %q: %+v", name, cmd, d)
			}
		}
	}
}

func TestDesignerLaneDenied(t *testing.T) {
	t.Parallel()

	env, lane := designerLaneEnv(t)
	env.Cwd = lane

	for _, cmd := range []string{
		"grep -n X ui | head", "git diff main -- ui | head", "git status && ls", "grep -n $HOME ui", "git diff $(pwd)",
		"git diff > f", "git -C " + lane + " checkout x", "git diff --no-index /etc/a /etc/b",
		"git -C /other diff", "git -c core.pager=x diff", "git -C " + lane + " push", "git diff ../x", "git -C .. status",
		"git --git-dir=/x diff", "GIT_DIR=x git diff", "git diff /etc/passwd", "git blame ui/x.ts",
		"git grep -O X", "git grep -nO X -- ui", "git grep --open-files-in-pager=vi X", "git grep --no-index X ui",
		"git grep -f ui/p", "git grep -e X -f ui/p", "git grep --textconv X", "git grep X -- /etc", "git grep X -- ../other",
		"git grep -e X /etc/passwd", "git grep /etc/passwd -e X", "git grep X | head", "git grep -n",
		"git -C /other grep X", "git grep --exclude --no-index -e X ui", "git grep --exclude -f /etc/hosts",
		"git grep --exclude X /etc/passwd", "git grep --include X ui",
	} {
		if d := judgeCall(cmd, "item:5:designer:1", env); d.Verdict != Deny || !strings.Contains(d.Reason, "designer") {
			t.Errorf("ran %q: %+v", cmd, d)
		}
	}

	// judgeGit's own refusal stands, without the designer's text.
	if d := judgeCall("git diff --output=f", "item:5:designer:1", env); d.Verdict != Deny {
		t.Errorf("ran git diff --output=f: %+v", d)
	}
}

func TestDesignerNoLane(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	shot := "scripts/patrol sidebar shot demo --out D"

	for _, name := range []string{"item:5:designer:1", "area:designer:1", "ask:designer:1"} {
		for _, cmd := range []string{"git diff main -- ui", "git status", "git -C " + env.Root + "/ui status", "grep -n X app"} {
			if name != "item:5:designer:1" && cmd == "git diff main -- ui" {
				continue
			}

			if d := judgeCall(cmd, name, env); d.Verdict != Deny {
				t.Errorf("%s ran %q: %+v", name, cmd, d)
			}
		}

		want := Deny
		if name == "item:5:designer:1" {
			want = Allow
		}

		if d := judgeCall(shot, name, env); d.Verdict != want {
			t.Errorf("%s the shot: %+v, want %v", name, d, want)
		}
	}
}

func TestBashHookDesignerChatSidebarShot(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	run := "_work/team/designer/runs/chat-7"
	env.ChatRun = filepath.Join(env.Root, run)
	abs := filepath.Join(env.ChatRun, "shots")

	allowed := []string{
		"scripts/patrol sidebar shot demo --out " + run,
		"scripts/patrol sidebar shot demo --out " + run + "/shots",
		"scripts/patrol sidebar shot demo --out " + abs + " --from _work/issues/lanes/i1",
		"scripts/patrol sidebar shot demo --from /lane/w --out " + env.ChatRun,
	}
	for _, cmd := range allowed {
		if d := judgeCall(cmd, "chat-agent-designer", env); d.Verdict != Allow {
			t.Errorf("%q: %+v, want allow", cmd, d)
		}
	}

	denied := []string{
		"scripts/patrol sidebar shot patrol --out " + run,
		"scripts/patrol sidebar shot demo --out _work/team/designer/runs/chat-8",
		"scripts/patrol sidebar shot demo --out _work/shots",
		"scripts/patrol sidebar shot demo --out " + run + "/../chat-8",
		"scripts/patrol sidebar shot demo --out " + run + " && ls",
		"scripts/patrol sidebar shot demo --out " + run + " | cat",
		"scripts/patrol sidebar shot demo --out " + run + "/$X",
		"FOO=1 scripts/patrol sidebar shot demo --out " + run,
		"scripts/patrol sidebar shot demo --out " + run + " > f",
		"scripts/patrol sidebar shot demo --out " + run + " extra",
	}
	for _, cmd := range denied {
		if d := judgeCall(cmd, "chat-agent-designer", env); d.Verdict != Deny {
			t.Errorf("%q: %+v, want deny", cmd, d)
		}
	}

	env.ChatRun = ""
	if d := judgeCall("scripts/patrol sidebar shot demo --out "+run, "chat-agent-designer", env); d.Verdict != Deny {
		t.Errorf("shot without an open chat run: %+v, want deny", d)
	}
}

func TestBashHookSidebarShotOtherSessions(t *testing.T) {
	t.Parallel()

	env := testEnv(t)

	chatDone := "scripts/patrol chat done -f _work/team/designer/chat-result.md"
	if d := judgeCall(chatDone, "chat-agent-designer", env); d.Verdict == Deny {
		t.Errorf("designer's agent chat refused chat done: %+v", d)
	}

	env.ChatRun = filepath.Join(env.Root, "_work", "team", "keeper", "runs", "chat-7")

	keeperShot := "scripts/patrol sidebar shot demo --out _work/team/keeper/runs/chat-7/shots"
	if d := judgeCall(keeperShot, "chat-agent-keeper", env); d.Verdict != Deny {
		t.Errorf("keeper's agent chat ran sidebar shot: %+v", d)
	}

	if d := judgeCall("scripts/patrol sidebar shot demo --out D", "item:5:coder:1", env); d.Verdict == Deny {
		t.Errorf("coder refused sidebar shot demo: %+v", d)
	}

	if d := judgeCall("scripts/patrol sidebar shot patrol --out D", "item:5:coder:1", env); d.Verdict != Deny || !strings.Contains(d.Reason, "sidebar shot demo") {
		t.Errorf("coder ran sidebar shot patrol: %+v", d)
	}

	for _, name := range []string{"item:5:reviewer:1", "item:5:lead:1", "item:5:architect:1"} {
		if d := judgeCall("scripts/patrol sidebar shot demo --out D", name, env); d.Verdict != Deny {
			t.Errorf("%s ran sidebar shot: %+v", name, d)
		}
	}
}

// askSessionHook returns the hook of an ask session over env: call takes the tool JSON, bash a command; both say refused.
func askSessionHook(t *testing.T, env *Env) (call func(in string) bool, bash func(cmd string) bool) {
	t.Helper()

	call = func(in string) bool {
		var o, e bytes.Buffer

		err := BashHook(t.Context(), strings.NewReader(in), &o, &e, &recorder{}, *env, "ask:sage:1", func() string { return env.Root })
		if err != nil {
			t.Fatal(err)
		}

		return strings.Contains(o.String(), `"deny"`)
	}

	return call, func(cmd string) bool {
		return call(fmt.Sprintf(`{"tool_name":"Bash","tool_input":{"command":%q}}`, cmd))
	}
}

func TestBashHookAskSession(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	_, bash := askSessionHook(t, &env)

	for _, cmd := range []string{"scripts/patrol ask sage x", "scripts/patrol issue add x", "scripts/patrol issue comment 5 x",
		"scripts/patrol task set K title x", "scripts/patrol say K x", "scripts/patrol task", "scripts/patrol --c x issue --help", "PATROL_SESSION=K scripts/patrol issue show 5",
		"scripts/patrol area say keeper x", "scripts/patrol item", "scripts/patrol item answer 1 A",
		"scripts/patrol part", "scripts/patrol part comment 5 x", "scripts/patrol part retry 5", "scripts/patrol review",
		"scripts/patrol review comment 5 x", "scripts/patrol review rule add review",
		"scripts/patrol rollout record 3 smoke ok x", "scripts/patrol rollout tail 3", "scripts/patrol rollout cancel 3",
		"scripts/patrol issue add # \r --help", "scripts/patrol issue add --help <<E",
		"TMPDIR=x ls", "touch " + filepath.Join(env.Root, "a.txt")} {
		if !bash(cmd) {
			t.Errorf("allowed %q", cmd)
		}
	}

	for _, cmd := range []string{"scripts/patrol issue show 5", "scripts/patrol issue", "scripts/patrol issue list all",
		"scripts/patrol issue find x", "scripts/patrol part show 5", "scripts/patrol review show 5", "scripts/patrol item show 5", "scripts/patrol review list", "scripts/patrol instruction list", "scripts/patrol proposal list --all", "scripts/patrol task show K",
		"scripts/patrol jira get K-1", "scripts/patrol area list", "scripts/patrol job runs keeper", "scripts/patrol issue staffing", "scripts/patrol stats-stored -b task", "scripts/patrol calls check-unit-code-tests", "ls",
		"scripts/patrol audit", "scripts/patrol audit 100", "scripts/patrol rollout", "scripts/patrol rollout list",
		"scripts/patrol rollout show 3", "scripts/patrol issue --help", "scripts/patrol issue add --help", "scripts/patrol propose -h",
		"scripts/patrol", "scripts/patrol machine", "scripts/patrol machine --top"} {
		if bash(cmd) {
			t.Errorf("refused %q", cmd)
		}
	}
}

func TestBashHookAskSessionRefusals(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	call, bash := askSessionHook(t, &env)

	for _, cmd := range []string{"scripts/patrol stats", "scripts/patrol stats -b task", "scripts/patrol stats --recount"} {
		if !bash(cmd) {
			t.Errorf("allowed %q", cmd)
		}
	}

	var out, errOut bytes.Buffer

	in := `{"tool_name":"Bash","tool_input":{"command":"scripts/patrol task set K title x"}}`

	err := BashHook(t.Context(), strings.NewReader(in), &out, &errOut, &recorder{}, env, "ask:sage:1", func() string { return env.Root })
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(out.String(), "machine") {
		t.Errorf("the refusal does not name machine: %s", out.String())
	}

	if !call(fmt.Sprintf(`{"tool_name":"Write","tool_input":{"file_path":%q}}`, filepath.Join(env.Root, "_work", "issues", "x.md"))) {
		t.Error("an ask session wrote a file")
	}

	for name, want := range map[string]bool{"ask:nobody:1": true, "ask:sage:1": false} {
		if d := judgeCall("scripts/patrol issue show 1", name, env); (d.Verdict == Deny) != want {
			t.Errorf("%s: issue show: %+v", name, d)
		}
	}

	for _, cmd := range []string{"scripts/patrol repos-sync gitlab/x", "scripts/patrol issue add"} {
		if d := judgeCall(cmd, "ask:architect:1", env); d.Verdict != Deny {
			t.Errorf("ask:architect: %q: %+v", cmd, d)
		}
	}
}

func TestBashHookAreaRunReads(t *testing.T) {
	t.Parallel()

	env := testEnv(t)

	denied := func(cmd string) bool {
		var o, e bytes.Buffer

		in := fmt.Sprintf(`{"tool_name":"Bash","tool_input":{"command":%q}}`, cmd)

		err := BashHook(t.Context(), strings.NewReader(in), &o, &e, &recorder{}, env, "area:mechanic:1", func() string { return env.Root })
		if err != nil {
			t.Fatal(err)
		}

		return strings.Contains(o.String(), `"deny"`)
	}

	for _, cmd := range []string{"scripts/patrol audit 100", "scripts/patrol rollout", "scripts/patrol issue --help",
		"scripts/patrol proposal --help", "scripts/patrol propose -h", "scripts/patrol", "scripts/patrol item show 5",
		"scripts/patrol machine", "scripts/patrol machine --top", "scripts/patrol stats-stored -d 14 -b role-model",
		"scripts/patrol calls check-unit-code-tests"} {
		if denied(cmd) {
			t.Errorf("refused %q", cmd)
		}
	}

	for _, cmd := range []string{"scripts/patrol stats", "scripts/patrol stats -b cause", "scripts/patrol stats --recount",
		"scripts/patrol rollout record 3 smoke ok x", "scripts/patrol rollout tail 3",
		"scripts/patrol rollout cancel 3", "scripts/patrol --c x issue --help",
		"scripts/patrol rollout cancel 3 # \r --help", "scripts/patrol rollout cancel 3 --help <<E"} {
		if !denied(cmd) {
			t.Errorf("allowed %q", cmd)
		}
	}
}

func TestAreaRunAsksGate(t *testing.T) {
	t.Parallel()

	env := testEnv(t)

	if d := judgeCall("scripts/patrol area asks", "area:keeper:1", env); d.Verdict == Deny {
		t.Errorf("refused area asks: %s", d.Reason)
	}

	for _, cmd := range []string{"scripts/patrol area say keeper x", "scripts/patrol area answer 1 done",
		"scripts/patrol area clear keeper", "scripts/patrol area subscribe --for keeper --at 2030-01-01T00:00:00Z x"} {
		if d := judgeCall(cmd, "area:keeper:1", env); d.Verdict != Deny {
			t.Errorf("allowed %q", cmd)
		}
	}
}

func TestRecordRowsColumnsGate(t *testing.T) {
	t.Parallel()

	env := testEnv(t)

	const call = "scripts/patrol record rows item_step "

	for _, name := range []string{"area:steward:1", "ask:sage:1"} {
		for _, opt := range []string{"--columns item,step", "--columns=item,step"} {
			if d := judgeCall(call+opt, name, env); d.Verdict == Deny {
				t.Errorf("%s: refused %q: %s", name, opt, d.Reason)
			}
		}

		for _, opt := range []string{"--config x", "--config=x", "--c x", "--c=x", "-c x", "-cx"} {
			if d := judgeCall(call+"--columns item "+opt, name, env); d.Verdict != Deny {
				t.Errorf("%s: allowed %q", name, opt)
			}
		}
	}
}

func auditDB(t *testing.T) *Audit {
	t.Helper()

	dir := t.TempDir()

	db, err := storetest.Open(t, &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	return NewAudit(db)
}

func TestAuditAnswer(t *testing.T) {
	t.Parallel()

	a, env := auditDB(t), testEnv(t)

	hook := func(id, cmd string) {
		t.Helper()

		in := fmt.Sprintf(`{"tool_name":"Bash","tool_use_id":%q,"tool_input":{"command":%q}}`, id, cmd)

		var o, e bytes.Buffer
		if err := BashHook(t.Context(), strings.NewReader(in), &o, &e, a, env, "s", func() string { return env.Root }); err != nil || e.Len() != 0 {
			t.Fatal(err, e.String())
		}
	}

	hook("one", "git status")
	hook("two", "git status")
	hook("denied", "git push")
	hook("lost", "git status")

	num := func(n int64) sql.NullInt64 { return sql.NullInt64{Int64: n, Valid: true} }
	ok := Outcome{Status: StatusOK, ExitCode: num(0), RunMS: num(10), OutputBytes: num(3)}
	failed := Outcome{Status: StatusFailed, ExitCode: num(2), RunMS: num(20)}

	err := errors.Join(a.Answer(t.Context(), "s", "two", &failed), a.Answer(t.Context(), "s", "one", &ok),
		a.Answer(t.Context(), "s", "denied", &ok), a.Answer(t.Context(), "s", "", &ok), a.Answer(t.Context(), "t", "lost", &ok))

	got, lerr := a.List(t.Context(), "", 10)
	if err != nil || lerr != nil {
		t.Fatal(err, lerr)
	}

	outcomes := map[string]Outcome{}
	for _, c := range got {
		outcomes[c.ToolUseID] = Outcome{Status: c.Status, ExitCode: c.ExitCode, RunMS: c.RunMS, OutputBytes: c.OutputBytes, Result: c.Result}
	}

	if want := map[string]Outcome{"one": ok, "two": failed, "denied": {}, "lost": {}}; !maps.Equal(outcomes, want) {
		t.Errorf("outcomes %+v, want %+v", outcomes, want)
	}
}

const (
	secretKey = "glpat" + "-abcdef"
	secretJWT = "eyJ" + "hbGciOiJIUzI1NiJ9"
)

// secretAudit records a denied call and an answered allowed one that hold secrets.
func secretAudit(t *testing.T) *Audit {
	t.Helper()

	a, now := auditDB(t), time.Now().Unix()
	denied := Call{At: now, Session: "s", Command: "curl -H 'Authorization: Bearer " + "abcdefgh12345'\necho x", Verdict: Deny, Reason: "no " + secretKey}
	allowed := Call{At: now, Session: "s", Command: "echo " + secretJWT, ToolUseID: "u1"}

	err := errors.Join(a.Record(t.Context(), denied), a.Record(t.Context(), allowed),
		a.Answer(t.Context(), "s", "u1", &Outcome{Status: StatusOK, Result: "printed " + secretKey}))
	if err != nil {
		t.Fatal(err)
	}

	return a
}

func TestAuditMasksSecrets(t *testing.T) {
	t.Parallel()

	a := secretAudit(t)
	key, jwt := secretKey, secretJWT

	for _, q := range []string{`SELECT group_concat(command || reason || result, ' ') FROM call`,
		`SELECT coalesce(group_concat(text || payload, ' '), '') FROM event`} {
		var all string
		if err := a.db.QueryRowContext(t.Context(), q).Scan(&all); err != nil {
			t.Fatal(err)
		}

		for _, part := range []string{key, jwt, "abcdefgh12345"} {
			if strings.Contains(all, part) {
				t.Errorf("%s holds %q: %s", q, part, all)
			}
		}
	}
}

func TestAuditSecretRows(t *testing.T) {
	t.Parallel()

	a := secretAudit(t)

	got, err := a.List(t.Context(), "", 10)
	if err != nil || len(got) != 2 {
		t.Fatalf("calls %v, %v", got, err)
	}

	if got[0].Command != "[redacted]" || got[0].Result != "[redacted]" || got[1].Command != "[redacted]" || got[1].Reason != "[redacted]" {
		t.Errorf("rows not redacted: %+v", got)
	}

	refused, err := a.Refused(t.Context(), []int64{got[1].ID, got[0].ID, 999})
	if err != nil || len(refused) != 1 || refused[0].ID != got[1].ID {
		t.Errorf("Refused = %+v, %v", refused, err)
	}
}

func TestAuditRefused(t *testing.T) {
	t.Parallel()

	a, now := auditDB(t), time.Now().Unix()
	long := "cd /x && grep -rn -i \"testoverlap\" --include=*.go . | head -40;\ngrep -rn y . | head"

	err := errors.Join(a.Record(t.Context(), Call{At: now, Session: "s", Command: "scripts/patrol ok"}),
		a.Record(t.Context(), Call{At: now, Session: "s", Command: long, Verdict: Deny, Reason: "no"}))
	if err != nil {
		t.Fatal(err)
	}

	got, err := a.Refused(t.Context(), []int64{2, 1, 3})
	if err != nil || len(got) != 1 || got[0].Command != long {
		t.Errorf("Refused = %+v, %v", got, err)
	}
}

func TestAuditRecordKeepsOldCalls(t *testing.T) {
	t.Parallel()

	a, now := auditDB(t), time.Now()
	old := now.Add(-31 * 24 * time.Hour).Unix()

	err := errors.Join(
		a.Record(t.Context(), Call{At: old, Session: "s", Command: "scripts/patrol old"}),
		a.Record(t.Context(), Call{At: now.Unix(), Session: "s", Command: "scripts/patrol new"}))

	got, lerr := a.List(t.Context(), "", 10)
	if err != nil || lerr != nil {
		t.Fatal(err, lerr)
	}

	if len(got) != 2 {
		t.Errorf("got %d calls, want 2", len(got))
	}
}

func TestAuditTook(t *testing.T) {
	t.Parallel()

	a := auditDB(t)
	in := `{"tool_name":"Bash","tool_input":{"command":"scripts/patrol issue close 5"}}`
	hook := func(start time.Time) error {
		var o, e bytes.Buffer

		return BashHook(t.Context(), strings.NewReader(in), &o, &e, a, Env{Roles: testRoles, Start: start}, "KEY", func() string { return "" })
	}

	err := errors.Join(
		hook(time.Now().Add(-5*time.Millisecond)), hook(time.Time{}),
		a.Record(t.Context(), Call{At: time.Now().Unix(), Session: "old", Command: "x"}))
	if err != nil {
		t.Fatal(err)
	}

	got, err := a.List(t.Context(), "", 10)
	if err != nil || len(got) != 3 {
		t.Fatal(err, got)
	}

	// Newest first: the row recorded without a run time, the zero Start, then the measured one.
	if got[0].TookMS.Valid || got[1].TookMS.Valid {
		t.Errorf("unmeasured rows carry %v, %v", got[0].TookMS, got[1].TookMS)
	}

	if !got[2].TookMS.Valid || got[2].TookMS.Int64 < 5 {
		t.Errorf("measured row took %v, want >= 5", got[2].TookMS)
	}
}

func TestTookStats(t *testing.T) {
	t.Parallel()

	a, now := auditDB(t), time.Now().Unix()
	rec := func(session string, at int64, ms ...int64) {
		for _, v := range ms {
			if err := a.Record(t.Context(), Call{At: at, Session: session, Command: "x", TookMS: sql.NullInt64{Int64: v, Valid: true}}); err != nil {
				t.Fatal(err)
			}
		}
	}

	rec("b", now, 500, 100, 300)
	rec("a", now, 10, 9, 8, 7, 6, 5, 4, 3, 2, 1)
	rec("a", now-100, 9000)

	if err := a.Record(t.Context(), Call{At: now, Session: "a", Command: "unmeasured"}); err != nil {
		t.Fatal(err)
	}

	got, err := a.TookStats(t.Context(), now-10)
	want := []TookStat{{"a", 10, 5, 9}, {"b", 3, 300, 500}, {TookTotal, 13, 7, 300}}

	if err != nil || !slices.Equal(got, want) {
		t.Errorf("TookStats = %+v, %v, want %+v", got, err, want)
	}

	if got, err = a.TookStats(t.Context(), now+10); err != nil || len(got) != 0 {
		t.Errorf("empty window = %+v, %v", got, err)
	}
}

func TestSummary(t *testing.T) {
	t.Parallel()

	list := "#1 bug new S a\n#2 bug working M b\n#3 bug working M c\n#4 bug asking S d [2] e\n"

	for _, c := range []struct{ cmd, out, errOut, want string }{
		{"scripts/patrol issue list", list, "", "4 open · 2 working · 1 asking"},
		{"/r/bin/patrol issue list all", list, "", "4 all · 2 working · 1 asking"},
		{"scripts/patrol issue list --since 350", list, "", "4 open · 2 working · 1 asking"},
		{"scripts/patrol issue list all --last 20", list, "", "4 all · 2 working · 1 asking"},
		{"scripts/patrol issue find x", "#9 bug done S z\n", "", "1 found"},
		{"scripts/patrol issue list", "", "", "no output"},
		{"scripts/patrol part show 5", "#9 bug done S z\n", "", "#9 bug done S z"},
		{"scripts/patrol item list", list, "", "#1 bug new S a"},
		{"scripts/patrol task show A", "\n  \nphase working\nsecond\n", "", "phase working"},
		{"scripts/patrol task show A", "", "\nboom\nmore", "boom"},
		{"scripts/patrol task show A", strings.Repeat("é", 200), "", strings.Repeat("é", resultMax-1) + "…"},
	} {
		if got := Summary(c.cmd, c.out, c.errOut); got != c.want {
			t.Errorf("Summary(%q) = %q, want %q", c.cmd, got, c.want)
		}
	}
}

func TestJudgeDeniedWriteNamesTheRuleAndThePropose(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	env.Worktree = filepath.Join(env.Repos, "acme", "pay", ".claude", "worktrees", "K-1")
	env.ClaudeDir = filepath.Join(env.Root, "home-claude")
	env.Denied = func(abs string) (string, string, bool) {
		return "Edit(**/Makefile)", "worker settings", strings.HasSuffix(abs, "Makefile") || strings.HasSuffix(abs, ".yml") ||
			strings.HasSuffix(abs, ".json") || strings.Contains(abs, "/local/")
	}

	for _, file := range []string{
		filepath.Join(env.Worktree, "a", "Makefile"),
		filepath.Join(env.Root, "config.yml"),
		filepath.Join(env.Root, "local", "bin", "db"),
		filepath.Join(env.ClaudeDir, "settings.json"),
	} {
		d := judgeWrite("K-1", file, env)
		if d.Verdict != Deny || !strings.Contains(d.Reason, "Edit(**/Makefile) in worker settings") ||
			!strings.Contains(d.Reason, "propose "+file+" -f") {
			t.Errorf("%s: %+v", file, d)
		}
	}

	if d := judgeWrite("K-1", filepath.Join(env.Worktree, "main.go"), env); d.Verdict == Deny {
		t.Errorf("an allowed write: %+v", d)
	}
}

func TestProposalApplyIsTheUsers(t *testing.T) {
	t.Parallel()

	for _, cmd := range []string{"scripts/patrol proposal apply 3", "scripts/patrol -c x.yml proposal apply 3",
		"scripts/patrol send config-set issues.parallel HASH 3", "scripts/patrol send config-set issues.parallel HASH",
		"scripts/patrol send proposal-apply 3 HASH", "scripts/patrol send proposal-reject 3", "scripts/patrol send ship 4", "scripts/patrol send post 4 yes", "scripts/patrol send intake steward on",
		"scripts/patrol send intake foreman off", "scripts/patrol send intake inspector on", "scripts/patrol intake steward on",
		"scripts/patrol intake inspector off", "scripts/patrol power off kind", "scripts/patrol send power off docker",
		"scripts/patrol power on docker", "scripts/patrol power start kind", "scripts/patrol send power on kind",
		"scripts/patrol send power stop docker", "scripts/patrol kind start", "scripts/patrol kind stop",
		"scripts/patrol send item-resume 4", "scripts/patrol item resume 4", "scripts/patrol send item-accept 4",
		"scripts/patrol send item-start 4", "scripts/patrol send item-stop 4", "scripts/patrol send item-auto DEMO-1",
		"scripts/patrol send design-approve DEMO-1", "scripts/patrol intake foreman off", "scripts/patrol send review-post 7",
		"scripts/patrol send review-verdict 7 approve", "scripts/patrol send review-seen 7",
		"scripts/patrol send rule-add comment ann -", "scripts/patrol send rule-edit 2 comment ann -",
		"scripts/patrol review rule add --authors ann comment", "scripts/patrol review rule drop 2",
		"scripts/patrol review rule edit 2 --authors ann comment",
		"scripts/patrol part retry 4 ship", "scripts/patrol part retry 4 ship -m go", "scripts/patrol review retry 4 post",
		"scripts/patrol part stop 4", "scripts/patrol part close 4", "scripts/patrol send part-stop 4",
		"scripts/patrol send part-close 4", "scripts/patrol send part-accept 4", "scripts/patrol send part-skip 4 rollout -- why",
		"scripts/patrol send session-stop DEMO-1", "scripts/patrol send worktree-remove DEMO-1 grp/svc DEMO-1-api",
		"scripts/patrol send task-chat DEMO-1", "scripts/patrol send task-chat DEMO-1 browser",
		"scripts/patrol send area-clear keeper", "scripts/patrol area clear keeper", "scripts/patrol send area-deep keeper",
		"scripts/patrol send area-ask 1 done", "scripts/patrol area answer 1 done",
		"scripts/patrol send repo-analyze grp/svc", "scripts/patrol send repo-sync /x/grp/svc", "scripts/patrol send cleanup all",
		"scripts/patrol send request-start 1", "scripts/patrol send request-decline 1 -- why", "scripts/patrol send request-task 4"} {
		if d := judgeApply(testRoles, cmd); d.Verdict != Deny {
			t.Errorf("%s: %+v", cmd, d)
		}
	}

	for _, cmd := range []string{"scripts/patrol proposal show 3", "scripts/patrol intake", "scripts/patrol power",
		"scripts/patrol review rule",
		"scripts/patrol review list", "scripts/patrol part retry 4 draft", "scripts/patrol part retry 4",
		"scripts/patrol review retry 4 refute", "scripts/patrol review retry 4", "scripts/patrol part show 4",
		"scripts/patrol area show keeper", "scripts/patrol area list"} {
		if d := judgeApply(testRoles, cmd); d.Verdict == Deny {
			t.Errorf("%s: %+v", cmd, d)
		}
	}
}

func TestUserVerbHelpPasses(t *testing.T) {
	t.Parallel()

	for _, cmd := range []string{"scripts/patrol issue priority --help", "scripts/patrol issue level --help",
		"scripts/patrol power --help", "scripts/patrol item answer -h", "scripts/patrol send ship --help",
		"eval 'scripts/patrol power --help'", "sh -c 'scripts/patrol power --help'",
		"eval 'cat <<E'; scripts/patrol power --help"} {
		if d := judgeApply(testRoles, cmd); d.Verdict == Deny {
			t.Errorf("%s: %+v", cmd, d)
		}
	}

	for _, cmd := range []string{"scripts/patrol issue level 4 auto", "scripts/patrol power start kind",
		"scripts/patrol item answer 4 A", "scripts/patrol send ship 4",
		"scripts/patrol -c x.yml item answer --help", "scripts/patrol reset --go --help",
		"scripts/patrol item answer 4 -- --help", "scripts/patrol item answer $X --help",
		"echo 4 | xargs scripts/patrol item answer --help",
		"PATROL_SESSION=K scripts/patrol item answer --help",
		"scripts/patrol issue level 4 auto # \r --help", "scripts/patrol power --help <<E",
		"echo $(scripts/patrol power --help)", "echo $(true); scripts/patrol power --help",
		"(eval 'scripts/patrol power --help')", "(sh -c 'scripts/patrol power --help')",
		"eval 'scripts/patrol power --help <<E'", "sh -c 'scripts/patrol power --help <<E'"} {
		if d := judgeApply(testRoles, cmd); d.Verdict != Deny {
			t.Errorf("%s: %+v", cmd, d)
		}
	}

	env := testEnv(t)

	for _, cmd := range []string{"scripts/patrol power --help", "scripts/patrol issue level --help",
		"scripts/patrol checks main", "scripts/patrol checks main -n 5"} {
		if d := judgeCall(cmd, "area:steward:1", env); d.Verdict == Deny {
			t.Errorf("area run %s: %+v", cmd, d)
		}
	}
}

func TestRolloutPickIsUserTap(t *testing.T) {
	t.Parallel()

	for _, cmd := range []string{"scripts/patrol send rollout-run 5 0m 30m", "scripts/patrol send rollout-skip 5"} {
		if d := judgeApply(testRoles, cmd); d.Verdict != Deny {
			t.Errorf("%s: %+v", cmd, d)
		}
	}
}

func TestWorktreeChatIsUserTap(t *testing.T) {
	t.Parallel()

	for _, cmd := range []string{"scripts/patrol send worktree-chat", "scripts/patrol send worktree-chat feat/x"} {
		if d := judgeApply(testRoles, cmd); d.Verdict != Deny {
			t.Errorf("%s: %+v", cmd, d)
		}
	}
}

func TestJudgeLaneBrowser(t *testing.T) {
	t.Parallel()

	const lane, live = "127.0.0.1:7311", "[::1]:7363"

	web := []int{7307, 7306}

	for code, deny := range map[string]bool{
		"await page.goto('http://[::1]:7363/patrol/#/issues')": false,
		"page.url()": false,
		"await page.goto('http://[::1]:7364/patrol/')":       true,
		"await page.goto('http://[::1]:73630/patrol/')":      true,
		"await page.goto('https://[::1]:7363/patrol/')":      true,
		"await page.goto('http://127.0.0.1:7363/patrol/')":   true,
		"await page.goto('http://localhost:7363/patrol/')":   true,
		"await page.goto('http://[::1]:7363@evil.example/')": true,
		"await page.goto('http://[::1]:7307/patrol')":        true,
		"await page.goto('http://127.0.0.1:7307/patrol')":    true,
		"tabs.list()": true,
	} {
		if d := JudgeLaneBrowser(code, web, live); (d.Verdict == Deny) != deny {
			t.Errorf("%q on the live page: %+v, want deny %v", code, d, deny)
		}
	}

	if d := JudgeLaneBrowser("page.url()", web, "[::1]"); d.Verdict != Deny {
		t.Errorf("a page address without a port: %+v", d)
	}

	for _, code := range []string{
		"await page.goto('http://127.0.0.1:7311/patrol')",
		"await page.goto('http://localhost:7311/patrol'); page.evaluate(() => document.title)",
		"page.locator('a').evaluateAll(els => getComputedStyle(els[0]).color)",
	} {
		if d := JudgeLaneBrowser(code, web, lane); d.Verdict == Deny {
			t.Errorf("%q: %+v", code, d)
		}
	}

	for _, code := range []string{
		"await page.goto('http://127.0.0.1:7307/patrol')",
		"await page.goto('http://localhost:7307/patrol')",
		"await page.goto('http://127.0.0.1:7312/patrol')",
		"await page.goto('http://127.0.0.1:7331/patrol')",
		"await page.goto('http://[::1]:7311/patrol')",
		"await page.goto('https://example.com/')",
		"await page.goto('http://user@127.0.0.1:7311@evil.example/')",
		"await page.goto('http://evil.example:7311/')",
		"tabs.list()",
		"tabs.new('http://127.0.0.1:7311/patrol')",
		"tabs.use('x')",
		"session.prohibitedDomains([])",
		"fs.readFile('/etc/hosts')",
		"fetch('http://127.0.0.1:7311/')",
		"await page.goto('http://127.0.0.1:7306/patrol')",
		"const p = 73; page.goto('http://127.0.0.1:' + p + '06/patrol')",
		"await page.goto('https://patrol.tail0.ts.net/patrol')",
	} {
		if d := JudgeLaneBrowser(code, web, lane); d.Verdict != Deny {
			t.Errorf("%q: %+v, want deny", code, d)
		}
	}
}

func TestHookRefusesReset(t *testing.T) {
	t.Parallel()

	for _, cmd := range []string{"scripts/patrol reset --go", "scripts/patrol -c x.yml reset --go", "scripts/patrol send reset",
		"scripts/patrol reset --go=true", "scripts/patrol reset --go=false", "scripts/patrol -c x.yml reset --go=true",
		"scripts/patrol reset --config=x.yml $F"} {
		if d := judgeApply(testRoles, cmd); d.Verdict != Deny {
			t.Errorf("%s: %+v", cmd, d)
		}
	}

	if d := judgeApply(testRoles, "scripts/patrol reset"); d.Verdict == Deny {
		t.Errorf("the dry run is refused: %+v", d)
	}
}

func TestLeadStepRunsResetPreviewOnly(t *testing.T) {
	t.Parallel()

	env := testEnv(t)

	for _, c := range []struct {
		role, cmd string
		deny      bool
	}{
		{"lead", "scripts/patrol reset", false},
		{"lead", "scripts/patrol reset --help", false},
		{"lead", "scripts/patrol reset --go", true},
		{"lead", "scripts/patrol reset --go=true", true},
		{"lead", "scripts/patrol reset --go=false", true},
		{"lead", "scripts/patrol reset $F", true},
		{"coder", "scripts/patrol reset", true},
	} {
		if d := judgeCall(c.cmd, "item:5:"+c.role+":1", env); (d.Verdict == Deny) != c.deny {
			t.Errorf("%s: %q got %+v, want deny %v", c.role, c.cmd, d, c.deny)
		}
	}
}

func TestHookRefusesSessionRetryTaps(t *testing.T) {
	t.Parallel()

	for _, cmd := range []string{"scripts/patrol send part-retry 5 ship", "scripts/patrol send part-retry 5 code",
		"scripts/patrol send review-retry 5 post", "scripts/patrol send review-retry 5 review",
		"scripts/patrol send part-reset 5", "scripts/patrol send part-reset 5 -- plan again", "scripts/patrol send review-stop 5",
		"scripts/patrol send review-reset 5 -- why", "scripts/patrol send issue-reset 5", "scripts/patrol send issue-stop 5 -- hung"} {
		if d := judgeApply(testRoles, cmd); d.Verdict != Deny {
			t.Errorf("%s: %+v", cmd, d)
		}
	}
}

func TestHQWritesOnlyItsOwnCard(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	env.Scratch = env.Root + "-scratch"
	work := filepath.Join(env.Root, "_work")

	for file, deny := range map[string]bool{
		filepath.Join(work, "tasks", "AB-2", "task.md"):          true,
		filepath.Join(work, "tasks", "AB-1", "task.md"):          false,
		filepath.Join(work, "tasks", "epics", "AB-9", "epic.md"): false,
		filepath.Join(work, "tasks", "research", "x", "r.md"):    false,
		filepath.Join(work, "issues", "lanes", "i1", "x"):        true,
		filepath.Join(work, "team", "keeper", "notes.md"):        true,
		filepath.Join(work, "shared", "items", "7", "x"):         true,
		filepath.Join(env.Root, ".run", "patrol.db"):             true,
	} {
		if d := judgeWrite("AB-1", file, env); (d.Verdict == Deny) != deny {
			t.Errorf("%s: %+v", file, d)
		}
	}
}

func TestJudgeStateWrite(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	env.State = filepath.Join(filepath.Dir(env.Root), "state")
	inbox := filepath.Join(env.State, "inbox")

	if err := os.MkdirAll(inbox, 0o755); err != nil {
		t.Fatal(err)
	}

	names := []string{"AB-1", "chat-AB-1", "item:5:coder:1", "ask:sage:1", "area:guard:2", ""}

	for _, name := range names {
		for _, file := range []string{filepath.Join(inbox, "x.cmd"), filepath.Join(env.State, "x")} {
			if d := judgeWrite(name, file, env); d.Verdict != Deny || d.Reason != stateWriteMsg {
				t.Errorf("%q writing %s: %+v", name, file, d)
			}
		}
	}

	t.Run("dotdot", func(t *testing.T) {
		t.Parallel()

		viaDots := env.Root + "/../state/inbox/x.cmd"
		rel := env
		rel.Cwd = inbox

		for _, name := range names {
			if d := judgeWrite(name, viaDots, env); d.Verdict != Deny {
				t.Errorf("%q writing %s: %+v", name, viaDots, d)
			}

			if d := judgeWrite(name, "x.cmd", rel); d.Verdict != Deny {
				t.Errorf("%q writing x.cmd from %s: %+v", name, rel.Cwd, d)
			}
		}
	})

	t.Run("symlink", func(t *testing.T) {
		t.Parallel()

		link := filepath.Join(env.Root, "_work", "state-link")
		if err := os.Symlink(env.State, link); err != nil {
			t.Fatal(err)
		}

		file := filepath.Join(link, "inbox", "x.cmd")
		if d := judgeWrite("AB-1", file, env); d.Verdict != Deny {
			t.Errorf("writing %s: %+v", file, d)
		}

		card := filepath.Join(env.Root, "_work", "tasks", "AB-1", "task.md")
		if d := judgeWrite("AB-1", card, env); d.Verdict == Deny {
			t.Errorf("writing %s: %+v", card, d)
		}
	})

	t.Run("unset", func(t *testing.T) {
		t.Parallel()

		off := env
		off.State = ""

		if d := judgeWrite("AB-1", filepath.Join(inbox, "x.cmd"), off); d.Reason == stateWriteMsg {
			t.Errorf("denied with State unset: %+v", d)
		}
	})
}

func TestAreaWritesOnlyItsFolder(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	agents := filepath.Join(env.Root, "_work", "team")
	plan := filepath.Join(agents, "renovator", "plans", "rust.md")
	notes := filepath.Join(agents, "guard", "notes.md")
	card := filepath.Join(env.Root, "_work", "tasks", "AB-1", "task.md")

	for _, c := range []struct {
		name, file string
		deny       bool
	}{
		{"area:renovator:2", plan, false},
		{"area:guard:2", notes, false},
		{"area:steward:2", filepath.Join(agents, "steward", "notes.md"), false},
		{"area:renovator:2", card, true},
		{"area:guard:2", plan, true},
		{"area:renovator:2", notes, true},
		{"area:guard:2", filepath.Join(agents, "keeper", "notes.md"), true},
		{"area:guard:2", filepath.Join(agents, "notes.md"), true},
		{"ask:renovator:2", plan, true},
		{"ask:guard:2", notes, true},
		{"item:4:steward:2", notes, true},
	} {
		if d := judgeWrite(c.name, c.file, env); (d.Verdict == Deny) != c.deny {
			t.Errorf("%s writing %s: %+v", c.name, c.file, d)
		}

		bash := judgeCall("touch "+c.file, c.name, env)
		if (bash.Verdict == Deny) != c.deny {
			t.Errorf("%s touching %s: %+v", c.name, c.file, bash)
		}
	}
}

func TestSketchChatWrites(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	lanes := filepath.Join(env.Root, "_work", "issues", "lanes")
	ui := filepath.Join(lanes, "s7", "ui")
	notes := filepath.Join(env.Root, "_work", "team", "designer", "notes.md")

	for _, d := range []string{filepath.Join(ui, "src"), filepath.Join(lanes, "s7", "app"), filepath.Join(lanes, "i3", "ui", "src")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	sketch := env
	sketch.Sketch = ui

	for _, c := range []struct {
		file string
		deny bool
	}{
		{filepath.Join(ui, "src", "Hero.tsx"), false},
		{filepath.Join(ui, "src", "new", "Card.tsx"), false},
		{notes, false},
		{filepath.Join(ui, "package.json"), true},
		{filepath.Join(ui, "index.html"), true},
		{filepath.Join(lanes, "s7", "app", "main.go"), true},
		{filepath.Join(lanes, "s7", "README.md"), true},
		{filepath.Join(lanes, "i3", "ui", "src", "Hero.tsx"), true},
		{filepath.Join(env.Root, "ui", "src", "Hero.tsx"), true},
		{filepath.Join(env.Root, "notes.txt"), true},
		{filepath.Join(env.Root, "_work", "tasks", "KEY", "task.md"), true},
		{filepath.Join(env.Root, "_work", "team", "keeper", "notes.md"), true},
		{filepath.Join(ui, "..", "app", "main.go"), true},
	} {
		wantSketchWrite(t, env, &sketch, c.file, c.deny)
	}

	if d := judgeCall("echo x > "+filepath.Join(lanes, "s7", "app", "main.go"), "chat-agent-designer", sketch); d.Verdict != Deny {
		t.Errorf("sketch chat redirected into app: %+v", d)
	}

	if d := judgeWrite("chat-agent-keeper", filepath.Join(ui, "src", "Hero.tsx"), env); d.Reason == sketchWriteMsg {
		t.Errorf("another agent's chat is held to a sketch: %+v", d)
	}
}

// wantSketchWrite expects the designer's chat, held to sketch, to be refused (or let write) file in the Edit and Bash
// hooks, and the same chat without a sketch (env) not to be held to it.
func wantSketchWrite(t *testing.T, env Env, sketch *Env, file string, deny bool) { //nolint:gocritic // value, as judgeWrite
	t.Helper()

	d := judgeWrite("chat-agent-designer", file, *sketch)
	if (d.Verdict == Deny) != deny || deny && d.Reason != sketchWriteMsg {
		t.Errorf("sketch chat writing %s: %+v, deny %t", file, d, deny)
	}

	if bash := judgeCall("touch "+file, "chat-agent-designer", *sketch); (bash.Verdict == Deny) != deny {
		t.Errorf("sketch chat touching %s: %+v", file, bash)
	}

	if plain := judgeWrite("chat-agent-designer", file, env); plain.Reason == sketchWriteMsg {
		t.Errorf("a plain chat is held to a sketch at %s", file)
	}
}

func TestAgentChatScope(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	own := filepath.Join(env.Root, "_work", "team", "renovator")

	if err := os.MkdirAll(own, 0o755); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		file string
		deny bool
	}{
		{filepath.Join(own, "notes.md"), false},
		{filepath.Join(own, "chat-result.md"), false},
		{filepath.Join(env.Root, "local", "repos.md"), true},
		{filepath.Join(env.Root, "_work", "tasks", "ABC-12", "task.md"), true},
		{filepath.Join(env.Root, "_work", "issues", "lanes", "i3", "app", "x.go"), true},
		{filepath.Join(env.Root, "_work", "team", "keeper", "notes.md"), true},
		{filepath.Join(env.Repos, "pictures", "x.go"), true},
	} {
		d := judgeWrite("chat-agent-renovator", c.file, env)
		if (d.Verdict == Deny) != c.deny || c.deny && d.Reason != agentChatWriteMsg {
			t.Errorf("agent chat writing %s: %+v, deny %t", c.file, d, c.deny)
		}

		bash := judgeCall("echo x > "+c.file, "chat-agent-renovator", env)
		if (bash.Verdict == Deny) != c.deny || c.deny && bash.Reason != agentChatWriteMsg {
			t.Errorf("agent chat redirecting into %s: %+v, deny %t", c.file, bash, c.deny)
		}
	}

	if d := judgeCall("echo x > $TMPDIR/x", "chat-agent-renovator", env); d.Verdict == Deny {
		t.Errorf("agent chat writing $TMPDIR: %+v", d)
	}

	if d := judgeWrite("chat-1107-2120", filepath.Join(env.Root, "local", "repos.md"), env); d.Reason == agentChatWriteMsg {
		t.Errorf("a chat without an agent is held to a folder: %+v", d)
	}
}

func TestPlainChatWrites(t *testing.T) {
	t.Parallel()

	env, tree := chatTreeEnv(t)

	for _, c := range []struct {
		file string
		deny bool
	}{
		{filepath.Join(env.Root, "app", "x.go"), true},
		{filepath.Join(env.Root, ".claude", "skills", "x", "SKILL.md"), true},
		{"notes.txt", true},
		{filepath.Join(env.Root, "_work", "..", "app", "x.go"), true},
		{filepath.Join(env.Root, "_work", "tasks", "KEY", "task.md"), false},
		{filepath.Join(env.Root, "local", "repos.md"), false},
		{filepath.Join(env.Repos, "pictures", "x.go"), false},
	} {
		d := judgeWrite("chat-1107-2120", c.file, env)
		if (d.Verdict == Deny) != c.deny || c.deny && d.Reason != plainChatWriteMsg {
			t.Errorf("new chat writing %s: %+v, deny %t", c.file, d, c.deny)
		}
	}

	root := filepath.Join(env.Root, "app", "x.go")

	for _, d := range []Decision{judgeWrite("chat-DEMO-1", root, env), judgeWrite("chat-agent-coder", root, tree)} {
		if d.Reason == plainChatWriteMsg {
			t.Errorf("another chat is held to a new chat's writes: %+v", d)
		}
	}
}

// chatTreeEnv is env with the coder's worktree chat open on lanes/s9, whose app/ and ui/ exist.
func chatTreeEnv(t *testing.T) (env, tree Env) {
	t.Helper()

	env = testEnv(t)
	dir := filepath.Join(env.Root, "_work", "issues", "lanes", "s9")

	for _, d := range []string{filepath.Join(dir, "app"), filepath.Join(dir, "ui"), filepath.Join(dir, ".claude"), filepath.Join(env.Root, "app")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	tree = env
	tree.ChatTree, tree.Lane = dir, dir

	return env, tree
}

func TestWorktreeChatWrites(t *testing.T) {
	t.Parallel()

	env, tree := chatTreeEnv(t)
	dir := tree.ChatTree

	for _, c := range []struct {
		file string
		deny bool
	}{
		{filepath.Join(dir, "app", "x.go"), false},
		{filepath.Join(dir, "ui", "package.json"), false},
		{filepath.Join(dir, "CLAUDE.md"), false},
		{filepath.Join(env.Root, "_work", "team", "coder", "notes.md"), false},
		{filepath.Join(dir, ".claude", "settings.json"), true},
		{filepath.Join(dir, ".claude", "settings.local.json"), true},
		{filepath.Join(dir, ".mcp.json"), true},
		{filepath.Join(dir, ".git"), true},
		{filepath.Join(dir, "local", "x"), true},
		{filepath.Join(env.Root, "app", "x.go"), true},
		{filepath.Join(env.Root, "_work", "issues", "lanes", "i3", "app", "x.go"), true},
		{filepath.Join(env.Root, "_work", "issues", "lanes", "i99", "app", "x.go"), true},
		{filepath.Join(env.Repos, "pictures", "x.go"), true},
		{filepath.Join(dir, "..", "i3", "x.go"), true},
	} {
		d := judgeWrite("chat-agent-coder", c.file, tree)
		if (d.Verdict == Deny) != c.deny || c.deny && d.Reason != worktreeChatWriteMsg {
			t.Errorf("worktree chat writing %s: %+v, deny %t", c.file, d, c.deny)
		}
	}

	for _, file := range []string{filepath.Join(env.Root, "app", "x.go"), filepath.Join(env.Repos, "pictures", "x.go"),
		filepath.Join(env.Root, "_work", "issues", "lanes", "i99", "x.go")} {
		if d := judgeCall("touch "+file, "chat-agent-coder", tree); d.Verdict != Deny {
			t.Errorf("worktree chat touching %s: %+v", file, d)
		}
	}

	if d := judgeCall("touch "+filepath.Join(dir, "app", "x.go"), "chat-agent-coder", tree); d.Verdict == Deny {
		t.Errorf("worktree chat touching its own tree: %+v", d)
	}

	if d := judgeWrite("chat-agent-coder", filepath.Join(dir, "app", "x.go"), env); d.Reason == worktreeChatWriteMsg {
		t.Errorf("a plain coder chat is held to a worktree: %+v", d)
	}
}

func TestWorktreeChatVerbsAndGit(t *testing.T) {
	t.Parallel()

	_, tree := chatTreeEnv(t)
	dir := tree.ChatTree

	for _, cmd := range []string{"scripts/patrol devkube status", "scripts/patrol devkube logs", "scripts/patrol chat done -f x.md"} {
		if d := judgeCall(cmd, "chat-agent-coder", tree); d.Verdict == Deny {
			t.Errorf("worktree chat: %q got %+v", cmd, d)
		}
	}

	for _, cmd := range []string{"scripts/patrol page view", "scripts/patrol devkube up", "scripts/patrol send worktree-chat", "git -C " + dir + " commit -m x",
		"git -C " + dir + " add -A", "git -C " + dir + " restore -- app/x.go"} {
		if d := judgeCall(cmd, "chat-agent-coder", tree); d.Verdict != Deny {
			t.Errorf("worktree chat: %q got %+v, want deny", cmd, d)
		}
	}

	if d := judgeCall("scripts/patrol devkube up", "chat-agent-coder", testEnv(t)); !strings.Contains(d.Reason, "an agent chat") {
		t.Errorf("a plain coder chat keeps the agent chat's verbs: %+v", d)
	}
}

// reposEnv is env with the coder's repos chat open on pictures and gitlab/acme/pictures worktrees b.
func reposEnv(t *testing.T) (env, repos Env) {
	t.Helper()

	env = testEnv(t)
	repos = env
	repos.ChatTrees = []string{filepath.Join(env.Repos, "pictures", ".claude", "worktrees", "b"),
		filepath.Join(env.Repos, "gitlab", "acme", "pictures", ".claude", "worktrees", "b")}

	return env, repos
}

func TestReposChatWrites(t *testing.T) {
	t.Parallel()

	env, repos := reposEnv(t)
	a, b := repos.ChatTrees[0], repos.ChatTrees[1]

	for _, c := range []struct {
		file string
		deny bool
	}{
		{filepath.Join(a, "app", "x.go"), false},
		{filepath.Join(b, "README.md"), false},
		{filepath.Join(env.Root, "_work", "team", "coder", "notes.md"), false},
		{filepath.Join(env.Root, "_work", "tasks", "ABC-12", "notes-origin.md"), false},
		{filepath.Join(env.Root, "_work", "tasks", "ABC-12", "task.md"), true},
		{filepath.Join(env.Root, "_work", "_tasks", "notes-origin.md"), true},
		{filepath.Join(a, ".git"), true},
		{filepath.Join(a, ".claude", "settings.json"), true},
		{filepath.Join(b, ".mcp.json"), true},
		{filepath.Join(env.Repos, "pictures", ".claude", "worktrees", "c", "x.go"), true},
		{filepath.Join(env.Repos, "pictures", ".claude", "worktrees", "bx"), true},
		{filepath.Join(env.Repos, "pictures", "x.go"), true},
		{filepath.Join(env.Repos, "lesson", "x.go"), true},
		{filepath.Join(env.Root, "app", "x.go"), true},
	} {
		d := judgeWrite("chat-agent-coder", c.file, repos)
		if (d.Verdict == Deny) != c.deny || c.deny && d.Reason != reposChatWriteMsg {
			t.Errorf("repos chat writing %s: %+v, deny %t", c.file, d, c.deny)
		}
	}

	if d := judgeCall("touch "+filepath.Join(env.Repos, "lesson", "x.go"), "chat-agent-coder", repos); d.Verdict != Deny {
		t.Errorf("repos chat touching another repo: %+v", d)
	}

	if d := judgeCall("touch "+filepath.Join(a, "x.go"), "chat-agent-coder", repos); d.Verdict == Deny {
		t.Errorf("repos chat touching its own tree: %+v", d)
	}

	if d := judgeWrite("chat-agent-coder", filepath.Join(a, "x.go"), env); d.Reason == reposChatWriteMsg {
		t.Errorf("a plain coder chat is held to repos trees: %+v", d)
	}
}

// A symlink in a tree that leads out of it, and a shell write outside the trees, are refused.
func TestReposChatEscapes(t *testing.T) {
	t.Parallel()

	env, repos := reposEnv(t)
	a, other := repos.ChatTrees[0], filepath.Join(env.Repos, "lesson")

	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(other, filepath.Join(a, "out")); err != nil {
		t.Fatal(err)
	}

	if d := judgeWrite("chat-agent-coder", filepath.Join(a, "out", "x.go"), repos); d.Verdict != Deny {
		t.Errorf("a write through a symlink out of the tree: %+v", d)
	}

	for _, cmd := range []string{"echo x > " + filepath.Join(a, "out", "x.go"), "echo x > " + filepath.Join(other, "x.go"),
		"echo x | tee " + filepath.Join(other, "x.go"), "cp " + filepath.Join(a, "y") + " " + filepath.Join(other, "y")} {
		if d := judgeCall(cmd, "chat-agent-coder", repos); d.Verdict != Deny {
			t.Errorf("repos chat: %q got %+v, want deny", cmd, d)
		}
	}

	if d := judgeCall("echo x > "+filepath.Join(a, "x.go"), "chat-agent-coder", repos); d.Verdict == Deny {
		t.Errorf("repos chat writing its tree from the shell: %+v", d)
	}
}

func TestReposChatVerbsAndGit(t *testing.T) {
	t.Parallel()

	_, repos := reposEnv(t)
	a := repos.ChatTrees[0]

	for _, cmd := range []string{"scripts/patrol task new ABC-12", "scripts/patrol task start ABC-12 go", "scripts/patrol chat done ABC-12",
		"scripts/patrol devkube up", "scripts/patrol check", "git -C " + a + " status", "git -C " + a + " diff"} {
		if d := judgeCall(cmd, "chat-agent-coder", repos); d.Verdict == Deny {
			t.Errorf("repos chat: %q got %+v", cmd, d)
		}
	}

	for _, cmd := range []string{"git -C " + a + " commit -m x", "git -C " + a + " add -A", "git -C " + a + " push",
		"git -C " + a + " checkout main", "git -C " + a + " config core.hooksPath x", "git -C " + a + " worktree add ../x",
		"git -C " + a + " branch -D b", "git -C " + a + " restore -- x.go", "scripts/patrol send repos-chat x",
		"scripts/patrol worktree add pictures x", "scripts/patrol page view"} {
		if d := judgeCall(cmd, "chat-agent-coder", repos); d.Verdict != Deny {
			t.Errorf("repos chat: %q got %+v, want deny", cmd, d)
		}
	}

	if d := judgeCall("scripts/patrol worktree add pictures x", "chat-agent-coder", repos); !strings.Contains(d.Reason, "a repos chat") {
		t.Errorf("the refusal names another role: %+v", d)
	}
}

func TestAgentSketchIsAUserTap(t *testing.T) {
	t.Parallel()

	env := testEnv(t)

	for _, name := range []string{"chat-agent-designer", "DEMO-1", "chat-1107-2120", "item:5:coder:1", "area:designer:1"} {
		if d := judgeCall("scripts/patrol send agent-sketch designer", name, env); d.Verdict != Deny {
			t.Errorf("%s sent agent-sketch: %+v", name, d)
		}

		if d := judgeCall("scripts/patrol send issue-sketch 12", name, env); d.Verdict != Deny {
			t.Errorf("%s sent issue-sketch: %+v", name, d)
		}
	}
}

func TestAreaFolderSymlinkRefusesWrites(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	agents := filepath.Join(env.Root, "_work", "team")
	card := filepath.Join(env.Root, "_work", "tasks", "KEY")

	if err := os.MkdirAll(agents, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(card, filepath.Join(agents, "guard")); err != nil {
		t.Fatal(err)
	}

	file := filepath.Join(agents, "guard", "notes.md")

	if d := judgeWrite("area:guard:2", file, env); d.Verdict != Deny {
		t.Errorf("write through a symlinked folder: %+v", d)
	}

	if d := judgeCall("touch "+file, "area:guard:2", env); d.Verdict != Deny {
		t.Errorf("touch through a symlinked folder: %+v", d)
	}
}

func TestShippingFreezesTheWorktree(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	env.Worktree = t.TempDir()
	env.Frozen = true

	if d := judgeWrite("item:4:coder:2", filepath.Join(env.Worktree, "main.go"), env); d.Reason != frozenMsg {
		t.Errorf("edit while shipping: %+v", d)
	}
}

func TestBashHookAreaRun(t *testing.T) {
	t.Parallel()

	env := testEnv(t)

	bashAs := func(name, cmd string) bool {
		var o, e bytes.Buffer

		in := fmt.Sprintf(`{"tool_name":"Bash","tool_input":{"command":%q}}`, cmd)
		if err := BashHook(t.Context(), strings.NewReader(in), &o, &e, &recorder{}, env, name,
			func() string { return env.Root }); err != nil {
			t.Fatal(err)
		}

		return strings.Contains(o.String(), `"deny"`)
	}
	bash := func(cmd string) bool { return bashAs("area:foreman:4", cmd) }

	for _, cmd := range []string{"scripts/patrol steward debrief K-1 done", "scripts/patrol area say keeper x",
		"scripts/patrol steward done audit"} {
		if !bash(cmd) {
			t.Errorf("allowed %q", cmd)
		}
	}

	for _, cmd := range []string{"scripts/patrol steward debrief", "scripts/patrol steward debrief K-1", "scripts/patrol area show keeper",
		"scripts/patrol ask sage x"} {
		if bash(cmd) {
			t.Errorf("refused %q", cmd)
		}
	}

	if !bashAs("ask:keeper:2", "scripts/patrol ask sage x") {
		t.Error("an expert call asked an expert")
	}

	if bashAs("ask:sage:1", "scripts/patrol issue overlap 1 app/x.go") {
		t.Error("a sage expert call lacks issue overlap")
	}

	if bashAs("area:steward:4", "scripts/patrol issue overlap 1 app/x.go") {
		t.Error("the steward's area run lacks its step seat's issue overlap")
	}

	for _, name := range []string{"ask:sage:1", "area:steward:4"} {
		if bashAs(name, "scripts/patrol checks code") {
			t.Errorf("%s denied checks code", name)
		}
	}

	if !bashAs("area:steward:4", "scripts/patrol repos-sync gitlab/x") {
		t.Error("an area run synced a repo")
	}
}

// chatSection heads an agent file's worktree chat section: its verbs are the chat's, not the step's.
const chatSection = "\n## Worktree chat\n"

// verbBody is the text after the front matter: its chatSection when chat, else the rest.
func verbBody(body string, chat bool) string {
	if strings.HasPrefix(body, "---\n") {
		if _, rest, ok := strings.Cut(body[4:], "\n---\n"); ok {
			body = rest
		}
	}

	before, section, _ := strings.Cut(body, chatSection)
	section, after, _ := strings.Cut(section, "\n## ")

	if chat {
		return section
	}

	return before + "\n" + after
}

// stepVerbsOf are the patrol verbs, as the words after patrol, of a file's chatSection when chat, else of the rest.
func stepVerbsOf(t *testing.T, file string, chat bool) [][]string {
	t.Helper()

	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}

	return patrolCalls(verbBody(string(data), chat))
}

// partEnv is env inside a part's worktree.
func partEnv(env Env) Env { //nolint:gocritic // a copy, as Evaluate takes it
	env.Worktree = filepath.Join(env.Repos, "pictures", ".claude", "worktrees", "b")
	env.Cwd = env.Worktree

	return env
}

func TestStepAllowlistCoversTheAgents(t *testing.T) {
	t.Parallel()

	for file, launches := range checkedPrompts() {
		for _, args := range stepVerbsOf(t, repotest.Path(strings.Split(file, "/")...), false) {
			for _, l := range launches {
				if !promptRunnable(testRoles, l, args) {
					t.Errorf("%s names patrol %v, which its %s %s may not run", file, args, l.role, l.kind)
				}
			}
		}
	}

	chat := testRoles.For(roles.WorktreeChat, roles.Session)
	for _, args := range stepVerbsOf(t, repotest.Path(".claude", "agents", "coder.md"), true) {
		if !chat.Runs(args) {
			t.Errorf("coder.md's worktree chat names patrol %v, which the chat may not run", args)
		}
	}
}

func TestTriageBriefSendsProfileToPlanOrCode(t *testing.T) {
	t.Parallel()

	for role, want := range map[string]bool{"lead": false, "architect": true, agentCoder: true} {
		if got := promptRunnable(testRoles, promptLaunch{role, roles.Step}, []string{"checks", "profile"}); got != want {
			t.Errorf("%s step may run checks profile: %v, want %v", role, got, want)
		}
	}

	data, err := os.ReadFile(repotest.Path(".claude", "agents", "steward.md"))
	if err != nil {
		t.Fatal(err)
	}

	_, triage, _ := strings.Cut(string(data), "\n## Triage\n")
	triage, _, _ = strings.Cut(triage, "\n## ")

	if !slices.ContainsFunc(strings.Split(triage, "\n\n"), func(p string) bool {
		p = strings.Join(strings.Fields(p), " ")

		return strings.Contains(p, "`checks profile`") && strings.Contains(p, "plan step") &&
			strings.Contains(p, "code step")
	}) {
		t.Error("steward.md's triage does not send checks profile to the plan or code step")
	}
}

func TestUnlistedCalls(t *testing.T) {
	t.Parallel()

	const (
		designer = ".claude/agents/designer.md"
		coder    = ".claude/agents/coder.md"
		brief    = ".claude/worker/brief.md"
	)

	for _, c := range []struct {
		file, text, role string
		calls            [][]string
	}{
		{designer, "run `scripts/patrol land now`", "designer", [][]string{{"land", "now"}}},
		{designer, "run `scripts/patrol sidebar shot demo`", "designer", nil},
		{designer, "no command, only the `scripts/patrol` prefix", "designer", nil},
		{"docs/a.md", "run `scripts/patrol land now`", "", nil},
		{coder, "run `scripts/patrol devkube status`", "coder", nil},
		{brief, "run `{{PATROL}} devkube status`", "coder", [][]string{{"devkube", "status"}}},
		{brief, "run `{{PATROL}} make vendor`", "coder", nil},
		{".claude/agents/foreman.md", "run `scripts/patrol issue add`", "foreman", [][]string{{"issue", "add"}}},
		{".claude/agents/foreman.md", "run `scripts/patrol part show 3`", "foreman", nil},
		{".claude/agents/inspector.md", "run `scripts/patrol issue add`", "inspector", [][]string{{"issue", "add"}}},
		{".claude/agents/steward.md", "run `scripts/patrol issue add`", "steward", [][]string{{"issue", "add"}}},
	} {
		role, calls := UnlistedCalls(testRoles, c.file, c.text)
		if role != c.role || !slices.EqualFunc(calls, c.calls, slices.Equal) {
			t.Errorf("%s %q: got %q %v, want %q %v", c.file, c.text, role, calls, c.role, c.calls)
		}
	}
}

func TestStepAllowlist(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	part := partEnv(env)

	bash := func(env Env, name, cmd string) bool {
		var o, e bytes.Buffer

		in := fmt.Sprintf(`{"tool_name":"Bash","tool_input":{"command":%q}}`, cmd)
		if err := BashHook(t.Context(), strings.NewReader(in), &o, &e, &recorder{}, env, name, func() string { return env.Cwd }); err != nil {
			t.Fatal(err)
		}

		return strings.Contains(o.String(), `"deny"`)
	}

	for _, c := range []struct {
		role, cmd string
		part      bool
	}{
		{"steward", "scripts/patrol issue list all", false},
		{"steward", "scripts/patrol issue find lane", false},
		{"steward", "scripts/patrol part show 5", false},
		{"steward", "scripts/patrol review show 5", false},
		{"lead", "scripts/patrol area list", false},
		{"lead", "scripts/patrol issue overlap 5 app/x.go", false},
		{"architect", "scripts/patrol issue overlap 5 app/x.go", false},
		{"architect", "scripts/patrol log --item 5", false},
		{"architect", "scripts/patrol ask sage -f _work/issues/ask-5.md", false},
		{"architect", "scripts/patrol record tables", false},
		{"architect", "scripts/patrol record rows item --where sha=abc1234", false},
		{"architect", "scripts/patrol record show area_run 1", false},
		{"coder", "scripts/patrol propose .claude/x.md -f d.md -m why", false},
		{"reviewer", "scripts/patrol issue show 5", false},
		{"coder", part.Root + "/bin/patrol make vendor", true},
		{"coder", part.Root + "/bin/patrol worktree import docs docs/a.ttf", true},
		{"coder", part.Root + "/bin/patrol worktree cherry-pick abc123", true},
		{"coder", part.Root + "/bin/patrol worktree restore a.go", true},
		{"coder", "scripts/patrol worktree rm a.go", false},
		{"coder", "scripts/patrol worktree restore a.go", false},
		{"coder", "scripts/patrol worktree restore --main .claude/agents/coder.md", false},
		{"coder", "scripts/patrol worktree mv a.go b.go", false},
		{"coder", "scripts/patrol worktree replace old new a.go", false},
		{"coder", "scripts/patrol worktree fmt", false},
		{"coder", "scripts/patrol testoverlap ./internal/cli", false},
		{"coder", "scripts/patrol localtest dotfiles", false},
		{"coder", "scripts/patrol feature generate", false},
		{"coder", "scripts/patrol checks times --last 40", false},
		{"coder", "scripts/patrol checks sample", false},
		{"coder", "scripts/patrol checks sample --after-land abc1234", false},
		{"coder", "scripts/patrol checks stress ./internal/patrol --run TestX", false},
		{"coder", "scripts/patrol checks lint ./internal/runner", false},
		{"coder", "scripts/patrol tests touched", false},
		{"lead", "scripts/patrol checks times --last 40", false},
		{"architect", "scripts/patrol checks profile ./internal/runner --base abc1234", false},
		{"coder", "scripts/patrol checks profile ./internal/runner --base abc1234", false},
		{"lead", "scripts/patrol checks vitest src/a.test.ts", false},
		{"coder", "scripts/patrol checks vitest src/a.test.ts", false},
		{"reviewer", "scripts/patrol checks vitest src/a.test.ts", false},
		{"lead", "scripts/patrol repos-sync repo", false},
		{"architect", "scripts/patrol repos-sync repo", false},
		{"architect", part.Root + "/bin/patrol repos-sync repo", true},
		{"architect", "scripts/patrol checks times --last 40", false},
		{"architect", "scripts/patrol checks wall", false},
		{"architect", "scripts/patrol checks main", false},
		{"lead", "scripts/patrol checks main -n 5", false},
		{"architect", "scripts/patrol checks wall -n 5", false},
		{"architect", part.Root + "/bin/patrol repos show example origin/HEAD:.gitignore", true},
		{"coder", part.Root + "/bin/patrol repos show example origin/HEAD:.gitignore", true},
		{"reviewer", part.Root + "/bin/patrol repos show example origin/HEAD:.gitignore", true},
		{"coder", part.Root + "/bin/patrol repos tags pictures 5", true},
		{"coder", "scripts/patrol cmux repl guide", false},
		{"lead", "scripts/patrol cmux repl guide", false},
		{"architect", "scripts/patrol cmux repl guide", false},
		{"reviewer", "scripts/patrol cmux repl guide", false},
		{"coder", "scripts/patrol cmux repl url", false},
		{"coder", "scripts/patrol cmux repl eval -f a.js", false},
		{"coder", "scripts/patrol prompt render coder issue-code", false},
		{"coder", "scripts/patrol prompt render --from " + filepath.Join(env.Root, "_work", "issues", "lanes", "i5") + " coder issue-code", false},
		{"coder", "scripts/patrol prompt render coder issue-code --draft d.md", false},
		{"coder", part.Root + "/bin/patrol prompt render coder part-code", true},
	} {
		e := env
		if c.part {
			e = part
		}

		if bash(e, "item:5:"+c.role+":1", c.cmd) {
			t.Errorf("%s refused %q", c.role, c.cmd)
		}
	}

	for _, c := range []struct {
		role, cmd string
		part      bool
	}{
		{"reviewer", "scripts/patrol propose x -f d.md -m why", false},
		{"reviewer", "scripts/patrol ship plan-check K-1 r b", false},
		{"reviewer", part.Root + "/bin/patrol repos tags pictures 5", true},
		{"reviewer", "scripts/patrol cmux repl url", false},
		{"lead", "scripts/patrol cmux repl eval 'page.url()'", false},
		{"coder", "scripts/patrol cmux shot DEMO-1", false},
		{"editor", "scripts/patrol ask sage x", false},
		{"unknown", "scripts/patrol issue show 5", false},
		{"coder", "scripts/patrol task start K-1 go", false},
		{"coder", "scripts/patrol say K-1 done", false},
		{"coder", "scripts/patrol make vendor", false},
		{"coder", part.Root + "/bin/patrol make " + part.Worktree + " vendor", true},
		{"reviewer", part.Root + "/bin/patrol make vendor", false},
		{"reviewer", part.Root + "/bin/patrol make " + part.Worktree + " vendor", true},
		{"reviewer", part.Root + "/bin/patrol make /elsewhere vendor", true},
		{"reviewer", part.Root + "/bin/patrol worktree import docs docs/a.ttf", true},
		{"lead", part.Root + "/bin/patrol worktree import docs docs/a.ttf", true},
		{"reviewer", part.Root + "/bin/patrol worktree cherry-pick abc123", true},
		{"lead", part.Root + "/bin/patrol worktree cherry-pick abc123", true},
		{"reviewer", part.Root + "/bin/patrol worktree restore a.go", true},
		{"lead", part.Root + "/bin/patrol worktree restore a.go", true},
		{"reviewer", "scripts/patrol worktree rm a.go", false},
		{"lead", "scripts/patrol worktree rm a.go", false},
		{"reviewer", "scripts/patrol worktree restore a.go", false},
		{"lead", "scripts/patrol worktree restore a.go", false},
		{"reviewer", "scripts/patrol worktree mv a.go b.go", false},
		{"lead", "scripts/patrol worktree mv a.go b.go", false},
		{"reviewer", "scripts/patrol worktree replace old new a.go", false},
		{"lead", "scripts/patrol worktree replace old new a.go", false},
		{"reviewer", "scripts/patrol worktree fmt", false},
		{"lead", "scripts/patrol worktree fmt", false},
		{"reviewer", "scripts/patrol testoverlap ./internal/cli", false},
		{"lead", "scripts/patrol testoverlap ./internal/cli", false},
		{"reviewer", "scripts/patrol localtest dotfiles", false},
		{"lead", "scripts/patrol localtest dotfiles", false},
		{"reviewer", "scripts/patrol feature generate", false},
		{"lead", "scripts/patrol feature generate", false},
		{"reviewer", "scripts/patrol checks times --last 40", false},
		{"reviewer", "scripts/patrol checks sample", false},
		{"reviewer", "scripts/patrol checks stress ./internal/patrol --run TestX", false},
		{"lead", "scripts/patrol checks stress ./internal/patrol --run TestX", false},
		{"architect", "scripts/patrol checks stress ./internal/patrol --run TestX", false},
		{"reviewer", "scripts/patrol checks lint ./internal/runner", false},
		{"lead", "scripts/patrol checks lint ./internal/runner", false},
		{"architect", "scripts/patrol checks lint ./internal/runner", false},
		{"reviewer", "scripts/patrol tests touched", false},
		{"lead", "scripts/patrol tests touched", false},
		{"coder", "scripts/patrol checks record", false},
		{"coder", "scripts/patrol checks run", false},
		{"lead", "scripts/patrol checks record", false},
		{"lead", "scripts/patrol checks run", false},
		{"lead", "scripts/patrol checks profile ./internal/runner --base abc1234", false},
		{"reviewer", "scripts/patrol checks profile ./internal/runner --base abc1234", false},
		{"architect", "scripts/patrol checks record", false},
		{"architect", "scripts/patrol checks run", false},
		{"coder", "git -C " + filepath.Join(part.Repos, "pictures") + " cherry-pick abc123", true},
		{"coder", part.Root + "/bin/patrol worktree add K-1 r b", true},
		{"coder", part.Root + "/bin/patrol worktree forget K-1 r b", true},
		{"coder", part.Root + "/bin/patrol worktree prune", true},
		{"coder", "scripts/patrol repos-sync repo", false},
		{"reviewer", "scripts/patrol repos-sync repo", false},
		{"coder", part.Root + "/bin/patrol repos-sync repo", true},
		{"reviewer", part.Root + "/bin/patrol repos-sync repo", true},
		{"reviewer", "scripts/patrol prompt render coder issue-code", false},
		{"lead", "scripts/patrol prompt render coder issue-code", false},
	} {
		e := env
		if c.part {
			e = part
		}

		if !bash(e, "item:5:"+c.role+":1", c.cmd) {
			t.Errorf("%s allowed %q", c.role, c.cmd)
		}
	}

	for _, cmd := range []string{"scripts/patrol repos-sync repo", "scripts/patrol checks profile ./internal/runner"} {
		if !bash(env, "ask:architect:1", cmd) {
			t.Errorf("the architect expert allowed %q", cmd)
		}
	}
}

func TestPartStepPatrolPlain(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	part := partEnv(env)
	bin := part.Root + "/bin/patrol"

	for _, c := range []struct {
		name, cmd, reason string
	}{
		{"piped make", bin + " make check-unit-code-tests FILTER=SampleTest 2>&1 | tail -40", "plain"},
		{"chained make", bin + " make check-unit-code-tests 2>&1 | tail -5; git status --short", "plain"},
		{"redirect", bin + " make vendor > out", "plain"},
		{"env prefix", "X=1 " + bin + " make vendor", "plain"},
		{"wrapper", "timeout 5 " + bin + " make vendor", "plain"},
		{"quoted dollar", bin + " make vendor FILTER='$X'", "$"},
		{"piped say", bin + " say K-1 done | cat", "plain"},
		{"chained say", bin + " say K-1 done && true", "plain"},
		{"piped session saved", bin + " session saved | cat", "plain"},
		{"in a substitution", "echo $(" + bin + " make vendor)", "plain"},
	} {
		for _, role := range []string{"coder", "reviewer"} {
			d := judgeCall(c.cmd, "item:5:"+role+":1", part)
			if d.Verdict != Deny || !strings.Contains(d.Reason, c.reason) {
				t.Errorf("%s %s: %q got %+v, want a deny naming %q", c.name, role, c.cmd, d, c.reason)
			}
		}
	}

	for _, role := range []string{"coder", "reviewer"} {
		if d := judgeCall(bin+" make vendor FILTER=TestA", "item:5:"+role+":1", part); d.Verdict == Deny {
			t.Errorf("%s plain make refused: %+v", role, d)
		}
	}
}

func TestScriptsSandboxMarkers(t *testing.T) {
	t.Parallel()

	lane := testEnv(t)
	part := partEnv(lane)
	bin := part.Root + "/bin/patrol"

	const (
		edit = "Edit tool"
		file = "-f FILE"
		repl = "scripts/patrol worktree replace "
	)

	for _, c := range []struct {
		env    Env
		cmd    string
		reason string // "" for an allowed call
	}{
		{lane, repl + "'a `b`' 'c' a.go", edit},
		{lane, repl + "\"a `b`\" c a.go", edit},
		{lane, repl + "old \"a \\`b\\`\" a.go", edit},
		{lane, repl + "'```\\nx' '```' a.md", edit},
		{lane, repl + "'<T,>(x)' '<T,>(y)' a.tsx", edit},
		{lane, repl + "'summed<ItemView>({' 'summed({' a.ts", edit},
		{lane, repl + "\"a <(b)\" c a.go", edit},
		{lane, repl + "'cost $x' c a.go", edit},
		{lane, repl + "\"```go\" \"```ts\" a.md", edit},
		{lane, repl + "\"cost $x\" c a.go", edit},
		{lane, "scripts/patrol issue add -k bug 'a `b`'", file},
		{lane, "local/bin/db pictures 'select 1 where a>(select 2)'", file},
		{part, bin + " say K-1 'a `b`'", file},
		{part, bin + " say K-1 'x >(y)'", file},
		{lane, repl + "'a\nb' 'c\nd' a.go", ""},
		{lane, repl + "'summed<ItemView>' 'a < b > c' a.ts", ""},
		{lane, repl + "'(x) => x' '<T>' a.ts", ""},
		{lane, "echo 'a `b` <(c)'", ""},
		{part, bin + " devkube exec " + part.Worktree + " core php -r '$a=1;'", "--file FILE"},
	} {
		d := judgeCall(c.cmd, "item:5:coder:1", c.env)

		switch {
		case c.reason == "":
			if d.Verdict == Deny {
				t.Errorf("%q refused: %+v", c.cmd, d)
			}
		case d.Verdict != Deny || !strings.Contains(d.Reason, c.reason):
			t.Errorf("%q got %+v, want a deny naming %q", c.cmd, d, c.reason)
		case c.reason == edit && strings.Contains(d.Reason, file):
			t.Errorf("%q: reason advises %s: %s", c.cmd, file, d.Reason)
		}
	}
}

func TestStepUsageAndLists(t *testing.T) {
	t.Parallel()

	lane := testEnv(t)
	part := partEnv(lane)
	bins := map[string]string{"lane": "scripts/patrol", "part": part.Root + "/bin/patrol"}
	envs := map[string]Env{"lane": lane, "part": part}

	for _, c := range []struct {
		cmd  string
		deny bool
	}{
		{"scripts/patrol issue --help", false},
		{"scripts/patrol propose --help", false},
		{"scripts/patrol proposal --help", false},
		{"scripts/patrol proposal withdraw --help", false},
		{"scripts/patrol issue add -h", false},
		{"scripts/patrol --help", false},
		{"scripts/patrol", false},
		{"scripts/patrol issue", false},
		{"scripts/patrol proposal list", false},
		{"scripts/patrol review list", false},
		{"scripts/patrol issue add -- --help", true},
		{"scripts/patrol issue add -m --help", true},
		{"scripts/patrol preview", true},
		{"scripts/patrol item show 164", false},
		{"scripts/patrol item", true},
		{"scripts/patrol -c x issue --help", true},
		{"scripts/patrol preview --help", false},
	} {
		for _, role := range []string{"lead", "reviewer", "coder"} {
			for name, env := range envs {
				cmd := bins[name] + strings.TrimPrefix(c.cmd, "scripts/patrol")

				d := judgeCall(cmd, "item:5:"+role+":1", env)
				if (d.Verdict == Deny) != c.deny || c.deny && d.Reason != stepVerbMsg(testRoles, role, "") {
					t.Errorf("%s in %s env: %q got %+v, want deny %v naming the step verbs", role, name, cmd, d, c.deny)
				}
			}
		}
	}

	for _, role := range []string{"lead", "reviewer", "coder"} {
		for name, env := range envs {
			d := judgeCall(bins[name]+" proposal withdraw 3", "item:5:"+role+":1", env)
			if (d.Verdict == Deny) != (role != "coder") {
				t.Errorf("%s in %s env: proposal withdraw got %+v, want it for the coder only", role, name, d)
			}
		}
	}

	for _, cmd := range []string{"scripts/patrol preview # \r --help", "scripts/patrol preview --help <<E"} {
		if d := judgeCall(cmd, "item:5:coder:1", lane); d.Verdict != Deny || d.Reason != stepVerbMsg(testRoles, "coder", "") {
			t.Errorf("lane: %q got %+v, want a deny naming the step verbs", cmd, d)
		}
	}
}

func TestSessionRole(t *testing.T) {
	t.Parallel()

	for name, want := range map[string]string{
		"DEMO-1": roles.Planner, "NOTASK-x": roles.Planner, "chat-DEMO-1": roles.ResearchChat, "chat-NOTASK-x-1": roles.ResearchChat,
		"chat-1107-2120": roles.Chat, "chat-": roles.Chat, "rollout:svc:env:ref": roles.Rollout,
	} {
		if got, ok := SessionRole(name); !ok || got != want {
			t.Errorf("%s: %q %t", name, got, ok)
		}
	}

	for _, name := range []string{"", "KEY", "K-1", "item:5:coder:1", "ask:sage:1", "area:keeper:1", "launch", "DEMO-1:repo"} {
		if got, ok := SessionRole(name); ok {
			t.Errorf("%q: %q", name, got)
		}
	}
}

func TestSessionVerbs(t *testing.T) {
	t.Parallel()

	env := testEnv(t)

	for _, c := range []struct {
		role, name string
		allow      []string
		deny       []string
	}{
		{
			roles.Planner, "DEMO-1",
			[]string{
				"scripts/patrol task design DEMO-1 -f _work/tasks/DEMO-1/design.json", "scripts/patrol task item add DEMO-1 'x'",
				"scripts/patrol task show DEMO-1", "scripts/patrol task set DEMO-1 title x", "scripts/patrol task ask DEMO-1 -f a.json",
				"scripts/patrol jira get DEMO-1", "scripts/patrol mr DEMO-1", "scripts/patrol work commit DEMO-1",
				"scripts/patrol repos-sync repo", "scripts/patrol instruction list", "scripts/patrol task --help", "scripts/patrol", "scripts/patrol task",
				"scripts/patrol part comment 5 -f _work/tasks/DEMO-1/x.md", "scripts/patrol rollout show 3",
			},
			[]string{
				"scripts/patrol page view", "scripts/patrol issue close 5 done x", "scripts/patrol task start DEMO-1 go", "scripts/patrol review pick 1",
				"scripts/patrol rollout record 1 a", "scripts/patrol rollout cancel 3", "scripts/patrol -c x task show DEMO-1", "scripts/patrol make vendor",
				"scripts/patrol make vendor # \r --help", "scripts/patrol make vendor --help <<E",
			},
		},
		{
			roles.ResearchChat, "chat-DEMO-1",
			[]string{
				"scripts/patrol chat done -f r.md", "scripts/patrol cmux shot DEMO-1", "scripts/patrol task design DEMO-1 -f d.json",
				"scripts/patrol part comment 5 -f _work/tasks/DEMO-1/x.md", "scripts/patrol chat research slug",
			},
			[]string{"scripts/patrol page view", "scripts/patrol send merge x", "scripts/patrol task ask DEMO-1 -f a.json", "scripts/patrol task start DEMO-1 go", "scripts/patrol issue close 5 done x", "scripts/patrol task chat-done DEMO-1 -f r.md"},
		},
		{
			roles.Chat, "chat-1107-2120",
			[]string{"scripts/patrol chat done DEMO-1", "scripts/patrol chat done", "scripts/patrol task start DEMO-1 go", "scripts/patrol chat research slug", "scripts/patrol task new DEMO-1"},
			[]string{"scripts/patrol page view", "scripts/patrol send merge x", "scripts/patrol task design DEMO-1 -f d.json", "scripts/patrol task chat-done DEMO-1", "scripts/patrol issue close 5 done x"},
		},
		{
			roles.Rollout, "rollout:svc:env:ref",
			[]string{"scripts/patrol rollout record 3 smoke -f r.md", "scripts/patrol rollout show 3", "scripts/patrol repos-sync repo", "scripts/patrol issue add x"},
			[]string{"scripts/patrol page view", "scripts/patrol task design DEMO-1 -f d.json", "scripts/patrol rollout cancel 3", "scripts/patrol jira get DEMO-1", "scripts/patrol issue close 5 done x"},
		},
	} {
		for _, cmd := range c.allow {
			if d := judgeCall(cmd, c.name, env); d.Verdict == Deny {
				t.Errorf("%s refused %q: %+v", c.role, cmd, d)
			}
		}

		for _, cmd := range c.deny {
			d := judgeCall(cmd, c.name, env)
			if d.Verdict != Deny || d.Reason != sessionVerbMsg(testRoles, c.name, c.role) {
				t.Errorf("%s allowed %q: %+v", c.role, cmd, d)
			}
		}
	}
}

func TestAgentChatSessionRole(t *testing.T) {
	t.Parallel()

	for name, want := range map[string]string{
		"chat-agent-renovator": roles.AgentChat, "chat-agent-coder": roles.AgentChat,
		"chat-DEMO-1": roles.ResearchChat, "chat-agent": roles.Chat, "chat-agent-": roles.Chat, "chat-1107-2120": roles.Chat,
	} {
		if got, ok := SessionRole(name); !ok || got != want {
			t.Errorf("%s: %q %t, want %q", name, got, ok, want)
		}
	}

	if msg := sessionVerbMsg(testRoles, "chat-agent-renovator", roles.AgentChat); !strings.Contains(msg, "an agent chat session") || !strings.Contains(msg, "chat done") {
		t.Errorf("agent chat message: %s", msg)
	}
}

func TestAgentChatSessionVerbs(t *testing.T) {
	t.Parallel()

	env, chat := testEnv(t), "chat-agent-renovator"

	for _, cmd := range []string{
		"scripts/patrol chat done -f _work/team/renovator/chat-result.md", "scripts/patrol agent act -f _work/team/renovator/a.json",
		"scripts/patrol area show renovator", "scripts/patrol propose CLAUDE.md -f d.md -m why", "scripts/patrol page view",
	} {
		if d := judgeCall(cmd, chat, env); d.Verdict == Deny {
			t.Errorf("agent chat refused %q: %+v", cmd, d)
		}
	}

	for _, cmd := range []string{
		"scripts/patrol agent chat renovator", "scripts/patrol send agent-chat renovator", "scripts/patrol task new DEMO-1",
		"scripts/patrol task chat-done DEMO-1", "scripts/patrol agent chat-done renovator -f r.md", "scripts/patrol send merge x",
	} {
		if d := judgeCall(cmd, chat, env); d.Verdict != Deny {
			t.Errorf("agent chat allowed %q: %+v", cmd, d)
		}
	}

	for _, cmd := range []string{
		"scripts/patrol reply 5 done", "scripts/patrol issue add -f x.json", "scripts/patrol instruction add -f i.md",
		"scripts/patrol say DEMO-1 hi", "scripts/patrol area say keeper hi", "scripts/patrol work commit tasks/x",
		"scripts/patrol session saved", "scripts/patrol repos-sync billing",
	} {
		if d := judgeCall(cmd, chat, env); d.Verdict != Deny || !strings.Contains(d.Reason, "agent act") {
			t.Errorf("agent chat %q: %+v, want a refusal naming agent act", cmd, d)
		}
	}

	for _, name := range []string{"DEMO-1", "chat-DEMO-1", "chat-1107-2120", "item:5:coder:1", "area:keeper:1"} {
		if d := judgeCall("scripts/patrol send agent-chat renovator", name, env); d.Verdict != Deny {
			t.Errorf("%s sent agent-chat: %+v", name, d)
		}
	}

	checkAgentChatSeats(t, &env)
}

// checkAgentChatSeats: an agent chat runs its agent's headless verbs, less those the step gate narrows.
func checkAgentChatSeats(t *testing.T, env *Env) {
	t.Helper()

	for _, c := range []struct {
		name, cmd string
		allow     bool
	}{
		{"chat-agent-steward", "scripts/patrol issue groups", true},
		{"chat-agent-renovator", "scripts/patrol issue groups", false},
		{"chat-agent-tester", "scripts/patrol devkube up", false},
		{"chat-agent-coder", "scripts/patrol worktree rm a.go", false},
	} {
		if d := judgeCall(c.cmd, c.name, *env); (d.Verdict != Deny) != c.allow {
			t.Errorf("%s %q: %+v, want allowed %t", c.name, c.cmd, d, c.allow)
		}
	}

	if msg := sessionVerbMsg(testRoles, "chat-agent-steward", roles.AgentChat); !strings.Contains(msg, "groups") ||
		strings.Contains(sessionVerbMsg(testRoles, "chat-agent-renovator", roles.AgentChat), "groups") {
		t.Errorf("only the steward chat's refusal lists issue groups: %s", msg)
	}
}

func TestReviewChatRole(t *testing.T) {
	t.Parallel()

	for name, want := range map[string]string{"chat-review-5": roles.ReviewChat, "chat-review-": roles.Chat, "chat-review-x": roles.Chat,
		"chat-agent-x": roles.AgentChat} {
		if got, ok := SessionRole(name); !ok || got != want {
			t.Errorf("%s: %q %t, want %q", name, got, ok, want)
		}
	}

	if msg := sessionVerbMsg(testRoles, "chat-review-5", roles.ReviewChat); !strings.Contains(msg, "a review chat session") {
		t.Errorf("review chat message: %s", msg)
	}

	env, chat := testEnv(t), "chat-review-5"

	for _, cmd := range []string{"scripts/patrol review show 5", "scripts/patrol say inspector hi", "scripts/patrol review"} {
		if d := judgeCall(cmd, chat, env); d.Verdict == Deny {
			t.Errorf("review chat refused %q: %+v", cmd, d)
		}
	}

	for _, cmd := range []string{
		"scripts/patrol mr reply 5 x", "scripts/patrol review post 5", "scripts/patrol review pick 5 1", "scripts/patrol review verdict 5 approve",
		"scripts/patrol chat done", "scripts/patrol send review-chat 5", "scripts/patrol send review-post 5",
		"glab mr note 5 -m hi", "glab mr approve 5",
	} {
		if d := judgeCall(cmd, chat, env); d.Verdict != Deny {
			t.Errorf("review chat allowed %q: %+v", cmd, d)
		}
	}
}

func TestGateReply(t *testing.T) {
	t.Parallel()

	env, cmd := testEnv(t), "scripts/patrol reply 5 -f r.md"

	for _, name := range []string{"K-1", "chat-K-1", "chat-x", "chat-review-5", "rollout:svc:env:ref", "item:5:coder:1"} {
		if d := judgeCall(cmd, name, env); d.Verdict == Deny {
			t.Errorf("%s refused %q: %+v", name, cmd, d)
		}
	}

	for _, name := range []string{"area:keeper:2", "item:5:reviewer:1", "chat-agent-x"} {
		if d := judgeCall(cmd, name, env); d.Verdict != Deny {
			t.Errorf("%s allowed %q: %+v", name, cmd, d)
		}
	}
}

func TestSessionVerbMsg(t *testing.T) {
	t.Parallel()

	for role, parts := range map[string][]string{
		roles.Planner:      {"a planner session", "design|item add", "share|show|stop|sync, version, work commit", "jira get|me|search|transitions", "scripts/patrol say KEY TEXT"},
		roles.ResearchChat: {"a research chat session", "task design|item add|item done|item drop|item list|log|new|resume|set|share|show|sync"},
		roles.Chat:         {"a chat session", "chat done|research", "task item add|log|new|show|start"},
		roles.Rollout:      {"a rollout check session", "rollout list|record|show"},
	} {
		for _, p := range parts {
			if msg := sessionVerbMsg(testRoles, "", role); !strings.Contains(msg, p) {
				t.Errorf("%s message lacks %q: %s", role, p, msg)
			}
		}
	}
}

func TestSessionUnknownNames(t *testing.T) {
	t.Parallel()

	env := testEnv(t)

	for _, name := range []string{"", "KEY", "launch", "other:1"} {
		for _, msg := range []string{sessionVerbMsg(testRoles, "", roles.Planner), sessionVerbMsg(testRoles, "", roles.Chat), sessionVerbMsg(testRoles, "", roles.Rollout)} {
			if d := judgeCall("scripts/patrol rollout cancel 3", name, env); d.Reason == msg {
				t.Errorf("%q judged by a session list: %+v", name, d)
			}
		}
	}
}

// skillVerbs are the patrol calls of at most three words a skill file names after scripts/patrol.
func skillVerbs(t *testing.T, dir string) [][]string {
	t.Helper()

	re := regexp.MustCompile(`scripts/patrol((?: [a-z][a-z-]*){0,3})`)

	files, err := filepath.Glob(repotest.Path(".claude", "skills", dir, "*.md"))
	if err != nil {
		t.Fatal(err)
	}

	var out [][]string

	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}

		for _, m := range re.FindAllStringSubmatch(string(data), -1) {
			out = append(out, strings.Fields(m[1]))
		}
	}

	return out
}

func TestSessionAllowlistCoversTheSkills(t *testing.T) {
	repotest.Contract(t)
	t.Parallel()

	for _, c := range []struct {
		role   string
		skills []string
	}{
		{roles.Planner, []string{"task-start", "incident", "find", "devkube"}},
		{roles.ResearchChat, []string{"task-chat"}},
		{roles.AgentChat, []string{"agent-chat"}},
		{roles.Chat, []string{"task-new", "research", "incident", "find"}},
		{roles.ReposChat, []string{"task-new", "chat-done"}},
		{roles.Rollout, []string{"rollout-check"}},
	} {
		row := testRoles.For(c.role, roles.Session)

		for _, skill := range c.skills {
			found := skillVerbs(t, skill)
			if len(found) == 0 {
				t.Errorf("%s names no patrol verb", skill)
			}

			for _, args := range found {
				prefix := strings.Join(args, " ") + " "

				if len(args) > 0 && !sessionMayRun(row, args, true) && !slices.ContainsFunc(row.Verbs, func(v string) bool { return strings.HasPrefix(v+" ", prefix) }) {
					t.Errorf("%s skill names patrol %v, which a %s session may not run", skill, args, c.role)
				}
			}
		}
	}
}

func TestStepWaitLoops(t *testing.T) {
	t.Parallel()

	lane := testEnv(t)
	part := partEnv(lane)
	out := "/private/tmp/claude-501/x/tasks/a.output"

	for _, c := range []struct {
		cmd    string
		deny   bool
		reason string
	}{
		{"until grep -q PASS " + out + "; do sleep 5; if [ -f " + out + " ] && ! pgrep -f make >/dev/null; then break; fi; done; tail -n 40 " + out, false, ""},
		{"until [ -f " + out + " ] && ! pgrep -f make >/dev/null; do sleep 5; done; tail -n 40 " + out, false, ""},
		{`f=` + out + `; a=0; while true; do s=$(wc -c < "$f"); if [ "$s" = "$a" ]; then break; fi; a=$s; sleep 20; done; tail -n 40 "$f"`, false, ""},
		{"[ -f " + out + " ] && scripts/patrol issue close 1", true, stepVerbMsg(testRoles, "reviewer", "")},
		{"until [ -f " + out + " ]; do bin/patrol issue close 1; done", true, stepVerbMsg(testRoles, "reviewer", "")},
		{"$X -f " + out, true, opaqueMsg("$X", "")},
		{"[$X -f " + out, true, opaqueMsg("[$X", "")},
	} {
		for name, env := range map[string]Env{"lane": lane, "part": part} {
			d := judgeCall(c.cmd, "item:5:reviewer:1", env)
			if (d.Verdict == Deny) != c.deny || c.deny && d.Reason != c.reason {
				t.Errorf("reviewer in %s env: %q got %+v, want deny %v with %q", name, c.cmd, d, c.deny, c.reason)
			}
		}
	}
}

func assertBoardSplitAllowed(t *testing.T, env *Env, names ...string) {
	t.Helper()

	for _, name := range names {
		if d := judgeCall("scripts/patrol log --since 24h --board-split areas", name, *env); d.Verdict == Deny {
			t.Errorf("%s board split denied: %s", name, d.Reason)
		}
	}
}

func TestBashHookGoModTidyDiff(t *testing.T) {
	t.Parallel()

	env := testEnv(t)

	for _, c := range []struct {
		cmd  string
		deny bool
	}{
		{"go mod tidy -diff", false},
		{"go -C app mod tidy --diff", false},
		{"go mod -C app tidy -diff=true", false},
		{"go mod tidy", true},
		{"go -C app mod tidy", true},
		{"go mod tidy -diff=false", true},
		{"go mod tidy -diff -diff=false", true},
	} {
		if d := judgeCall(c.cmd, "item:5:reviewer:1", env); (d.Verdict == Deny) != c.deny {
			t.Errorf("reviewer %q got %+v, want deny %v", c.cmd, d, c.deny)
		}
	}
}

func TestCoderRunsWithdrafts(t *testing.T) {
	t.Parallel()

	env, lane := laneEnv(t)

	const name = "item:5:coder:1"

	drafts := "scripts/withdrafts --draft a.go=/x/y --draft b.go=/x/z "

	for _, cmd := range []string{
		"scripts/withdrafts " + lane + " ./internal/x TestA",
		"scripts/withdrafts --draft a.go=/x/y " + lane + " ./internal/x TestA",
		"scripts/withdrafts " + lane + " ./internal/patrol TestAreaPromptGolden",
		drafts + lane + " ./internal/patrol TestAreaPromptGolden",
		"scripts/onbase " + lane + " ./internal/patrol TestA",
	} {
		if d := judgeCall(cmd, name, env); d.Verdict == Deny {
			t.Errorf("coder %q denied: %s", cmd, d.Reason)
		}
	}

	for _, cmd := range []string{
		"scripts/withdrafts bin/patrol ./internal/patrol TestA",
		"scripts/withdrafts " + lane + " bin/patrol TestA",
		"scripts/withdrafts " + lane + " ./internal/patrol bin/patrol",
		"scripts/withdrafts --draft a.go=bin/patrol " + lane + " ./internal/patrol TestA",
		"scripts/onbase bin/patrol ./internal/patrol TestA",
		"scripts/onbase " + lane + " bin/patrol TestA",
		"scripts/onbase " + lane + " ./internal/patrol bin/patrol",
		"scripts/onbase " + lane + " ./internal/patrol TestA bin/patrol",
	} {
		if d := judgeCall(cmd, name, env); d.Verdict != Deny || d.Reason != wrappedPatrolMsg {
			t.Errorf("coder %q got %+v, want the wrapped refusal", cmd, d)
		}
	}
}

func TestCoderLogGate(t *testing.T) {
	t.Parallel()

	env := testEnv(t)

	for _, c := range []struct {
		env Env
		bin string
	}{{env, "scripts/patrol"}, {partEnv(env), env.Root + "/bin/patrol"}} {
		for _, args := range []string{"log --key page:b64fac0fa7fe5533", "log --key page:b64fac0fa7fe5533 --since 24h"} {
			cmd := c.bin + " " + args
			for _, session := range []string{"item:5:coder:1", "item:5:architect:1"} {
				if d := judgeCall(cmd, session, c.env); d.Verdict == Deny {
					t.Errorf("%s %q denied: %s", session, cmd, d.Reason)
				}
			}

			if d := judgeCall(cmd, "item:5:reviewer:1", c.env); d.Verdict != Deny {
				t.Errorf("reviewer %q got %+v, want deny", cmd, d)
			}
		}

		if d := judgeCall(c.bin+" log -c x", "item:5:coder:1", c.env); d.Verdict != Deny {
			t.Errorf("coder log -c: %+v", d)
		}
	}
}

func TestLeadReadVerbsGate(t *testing.T) {
	t.Parallel()

	env := testEnv(t)

	for _, cmd := range []string{
		"scripts/patrol job runs keeper", "scripts/patrol area asks", "scripts/patrol area show keeper",
		"scripts/patrol area subscriptions", "scripts/patrol task show DEMO-1", "scripts/patrol task log DEMO-1",
		"scripts/patrol jira get DEMO-1", "scripts/patrol sdk needs deps", "scripts/patrol audit",
		"scripts/patrol audit 100", "scripts/patrol log --item 5",
		"scripts/patrol log --item 5 --since 2h --grep reload", "scripts/patrol instruction list",
		"scripts/patrol instruction show 15", "scripts/patrol checks wall", "scripts/patrol checks wall -n 5",
		"scripts/patrol checks code", "scripts/patrol checks code -n 5",
		"scripts/patrol calls 'sidebar shot demo'", "scripts/patrol calls 'sidebar shot demo' --limit 5",
		"scripts/patrol stats-stored", "scripts/patrol stats-stored -b cause", "scripts/patrol stats-stored -d 14 -b role-model",
		"scripts/patrol machine", "scripts/patrol machine --top", "scripts/patrol machine --since 24h",
	} {
		if d := judgeCall(cmd, "item:5:lead:1", env); d.Verdict == Deny {
			t.Errorf("lead %q denied: %s", cmd, d.Reason)
		}
	}

	assertSDKNeedsNoAudit(t, &env, "coder", "architect")

	assertBoardSplitAllowed(t, &env, "item:5:lead:1", "area:steward:1", "area:keeper:1")

	for _, cmd := range []string{"scripts/patrol audit", "scripts/patrol audit 100", "scripts/patrol machine"} {
		if d := judgeCall(cmd, "item:5:reviewer:1", env); d.Verdict != Deny {
			t.Errorf("reviewer %q got %+v, want deny", cmd, d)
		}
	}

	assertStepVerbRefused(t, &env, "lead",
		"area say keeper x", "task set DEMO-1 x", "instruction add x", "instruction take 15",
		"instruction ask-off 15 x", "instruction approve 15", "checks run", "checks record",
		"stats", "stats -b cause", "stats --recount")

	for _, cmd := range []string{"scripts/patrol instruction list", "scripts/patrol instruction list pictures"} {
		if d := judgeCall(cmd, "item:5:steward:1", env); d.Verdict == Deny {
			t.Errorf("steward %q denied: %s", cmd, d.Reason)
		}
	}

	assertStepVerbRefused(t, &env, "steward", "instruction add x", "instruction ask-off 15 x", "instruction approve 15")

	msg := strings.TrimSuffix(stepVerbMsg(testRoles, "lead", ""), guide)
	for _, verb := range []string{
		"job runs", "area asks|list|show|subscriptions", "task log|show", "jira get", "sdk needs",
		", checks code|main|times|vitest|wall,", ", instruction list|show,", ", log,", ", audit,", "calls", "stats-stored",
	} {
		if !strings.Contains(msg, verb) {
			t.Errorf("lead message lacks %q", verb)
		}
	}

	if !strings.HasSuffix(stepVerbMsg(testRoles, "lead", ""), guide) {
		t.Error("lead message lacks the audit hint")
	}
}

func assertStepVerbRefused(t *testing.T, env *Env, role string, verbs ...string) {
	t.Helper()

	for _, verb := range verbs {
		cmd := "scripts/patrol " + verb
		if d := judgeCall(cmd, "item:5:"+role+":1", *env); d.Verdict != Deny || d.Reason != stepVerbMsg(testRoles, role, "") {
			t.Errorf("%s %q got %+v, want stepVerbMsg", role, cmd, d)
		}
	}
}

func assertSDKNeedsNoAudit(t *testing.T, env *Env, stepRoles ...string) {
	t.Helper()

	for _, role := range stepRoles {
		name := "item:5:" + role + ":1"

		if d := judgeCall("scripts/patrol sdk needs deps", name, *env); d.Verdict == Deny {
			t.Errorf("%s sdk needs denied: %s", role, d.Reason)
		}

		for _, cmd := range []string{"scripts/patrol audit", "scripts/patrol audit 100"} {
			if d := judgeCall(cmd, name, *env); d.Verdict != Deny {
				t.Errorf("%s %q got %+v, want deny", role, cmd, d)
			}
		}
	}
}

func TestOpaqueCommandMessage(t *testing.T) {
	t.Parallel()

	env := testEnv(t)

	const grepBacktick = "grep -n -E \"^- `[a-z]+`\" local/repos.md"

	d := judgeCall(grepBacktick, "item:5:lead:1", env)
	if d.Verdict != Deny || d.Reason != opaqueMsg("[a-z]+", "") {
		t.Errorf("lead backtick grep got %+v, want opaqueMsg", d)
	}

	const reviewerGrep = "git -C /tmp/w grep -nE \"```sh|```nu|X\" -- app"

	if d := judgeCall(reviewerGrep, "item:5:reviewer:1", env); d.Verdict != Deny || d.Reason != crudeSubMsg {
		t.Errorf("reviewer backtick grep got %+v, want crudeSubMsg", d)
	}

	if d := judgeCall("grep -n -E '^- `[a-z]+`' local/repos.md", "item:5:lead:1", env); d.Verdict == Deny {
		t.Errorf("single-quoted grep denied: %s", d.Reason)
	}

	for _, name := range []string{"DEMO-1", "area:keeper:1"} {
		if d := judgeCall("$X -f /x", name, env); d.Verdict != Deny || d.Reason != opaqueMsg("$X", "") {
			t.Errorf("%s got %+v, want opaqueMsg", name, d)
		}
	}
}

// The attached refusals of #1141, shortened; #128030 keeps its `cat` heredoc and stays refused.
func TestJudgeHeredocRefusals(t *testing.T) {
	t.Parallel()

	env := testEnv(t)

	const py = "python3 - <<'E'\nfor v in d['list']: print('VAR',v['name'])\n" +
		"  ex=' ;; '.join((t.get('expr','')+' @'+t.get('legendFormat','')) for t in p.get('targets',[]))\n" +
		"  print(f\" {p['id']:>3} {p['type'][:5]:5}\")\nr=re.sub(r'\\$\\{(\\w+)\\}|\\$(\\w+)',r,e)\nE"

	for id, cmd := range map[string]string{
		"#121750": "mkdir -p _work/x && " + py,
		"#128035": "cd /tmp/claude-501 2>/dev/null || cd $TMPDIR; for h in east west; do curl -s -m 60 -o r_$h.json " +
			"https://prometheus.$h.example/api/v1/rules; done; ls -la; " + py,
		"#128041": "ls -la /tmp/claude-501/*.json; " + py,
		"#128089": "cd /x/billing; wc -c app/values-prod*.yaml; grep -rn 'alerts' configs | head; cd /x/stack; " + py +
			"\ncat tasks/grafana.yml | head -30",
		"#128105": "cd /x/alerts; sed -n 9,60p rules/a.yml | grep -nE 'expr|for:' ; grep -n 'expr:' rules/a.yml | head; " + py +
			"\ncurl -sG https://prometheus.example/api/v1/query --data-urlencode 'query=a{pod=\"b\"}' | " +
			"python3 -c \"import sys,json;print(json.load(sys.stdin)['data'])\"",
		"#128354": "cd /x/go/ && grep -rniE \"panics|pubsub\" --include='*.go' . | cut -c1-200 | head -20; cd $TMPDIR; " + py,
		"#128572": "mkdir -p _work/x/boards && " + py,
	} {
		for _, name := range []string{"chat-1218-2102", "DEMO-1"} {
			if d := judgeCall(cmd, name, env); d.Verdict == Deny {
				t.Errorf("%s %s denied: %s", name, id, d.Reason)
			}
		}
	}

	// the whole of #121750 also chains a scripts/ call, which the refusal names
	chained := "mkdir -p _work/x && " + py + "\nscripts/patrol work commit _work/x/report.md"
	if d := judgeCall(chained, "DEMO-1", env); d.Verdict != Deny || d.Reason != plainMsg {
		t.Errorf("chained #121750 got %+v, want plainMsg", d)
	}

	cat := "mkdir -p $TMPDIR/a && cat > $TMPDIR/a/an.py <<'E'\n$X -f /x\nE\npython3 an.py"
	if d := judgeCall(cat, "chat-1218-2102", env); d.Verdict != Deny || d.Reason != opaqueMsg("$X", "cat") {
		t.Errorf("#128030 got %+v, want the word and the cat heredoc", d)
	}

	for cmd, reader := range map[string]string{
		"python3 - <<'E' | cat\n$X\nE": "python3", "ls; cat <<'E'\n$X\nE": "cat",
		"cat <<E | sh\ngrep \"`$X`\"\nE": "cat", "alias cat=sh\ncat <<'E'\n$X\nE": "cat",
	} {
		if d := judgeCall(cmd, "chat-1218-2102", env); d.Verdict != Deny || d.Reason != opaqueMsg("$X", reader) {
			t.Errorf("%q got %+v, want the %s heredoc", cmd, d, reader)
		}
	}

	for _, cmd := range []string{
		"python3() { sh; }\npython3 <<'E'\ngit push\nE", "exec > >(sh); cat <<'E'\ngit push\nE",
		"exec 2>&1\npython3 <<'E'\n$X\nE",
		"{ cat <<E\ngit push\nE\n} > >(sh)", "(\ncat <<E\ngit push\nE\n) > >(sh)", "cat > >(sh) <<'E'\ngit push\nE",
		"f() { cat <<'E'\ngit push\nE\n}; f | sh", "eval 'cat() { sh; }'\ncat <<'E'\ngit push\nE",
		"source ./x.sh\ncat <<'E'\ngit push\nE", ". ./x.sh\ncat <<'E'\ngit push\nE",
		"PATH=/tmp/x:$PATH\ncat <<'E'\ngit push\nE", "export PATH=/tmp/x\ncat <<'E'\ngit push\nE",
		"local PATH=/tmp/x\ncat <<'E'\ngit push\nE", "for PATH in /tmp/x; do :; done\ncat <<'E'\ngit push\nE",
		"path[1]=/tmp/x\ncat <<'E'\ngit push\nE", "read PATH\ncat <<'E'\ngit push\nE",
		"printf -v PATH /tmp/x\ncat <<'E'\ngit push\nE",
	} {
		if d := judgeCall(cmd, "chat-1218-2102", env); d.Verdict != Deny {
			t.Errorf("%q got %+v, want deny", cmd, d)
		}
	}
}

func TestStepTrustedBuiltins(t *testing.T) {
	t.Parallel()

	env := testEnv(t)

	for _, session := range []string{"item:5:coder:1", "ask:sage:1"} {
		for _, cmd := range []string{
			"print -v HOME x", "print -vHOME x", "print -rvHOME x", "print -rvTMPDIR /x", `print -v "$n" x`, "mapfile HOME",
			"readarray -t GOFLAGS", "builtin mapfile HOME", "declare -n r=HOME", "typeset -n r=HOME", "local -n r=HOME",
			"nameref r=HOME", "declare -n r; r=HOME; r=/x", "declare -a HOME", "declare -x 'HOME'", `export "HOME=/x"`,
			"export -p$v", "declare -{x,a} xs",
			"export 'HOME[0]=/x'", "declare 'HOME[0]=/x'", `typeset "HOME[0]=/x"`, "readonly 'GOFLAGS[0]=-x'",
			"local 'CURL_HOME[0]=/x'", "export 'GOENV[0]+=/x'", "export 'XDG_CONFIG_HOME[0]=/x'",
			"declare 'SSLKEYLOGFILE[a=1]=/x'", "export 'HOME[ 0 ]=/x'", `export HOME\[0\]=/x`, "HOME[0]=/x",
			"read 'HOME[1]'", "printf -v 'HOME[1]' x", "print -v 'HOME[1]' x",
			"typeset -m 'HOM*=/x'", "export -m 'TMPD?=/x'", "declare -gm 'HOM*=/x'", "readonly -m 'GOFLAG?=-x'",
			"local -m 'HOM*=/x'", "typeset +m 'HOM*=/x'", "builtin typeset -m 'HOM*=/x'",
			"sh -c 'read HOME'", "bash -c 'export HOME=/x'", "zsh -c 'read HOME'", "eval 'read HOME'", "sh -c \"sh -c 'read HOME'\"",
			"nice sh -c 'read HOME'", "find . -exec sh -c 'read HOME' ';'", `export H""OME=/x`, "sh -c 'getopts a HOME'",
			"getopts a HOME", "getopts a $v", "wait -p HOME", "wait -p $v", "wait -pHOME", "set -A HOME x", "set -AHOME x",
			"set +A $v x", "zstyle -s :a b HOME", "zstyle -s :a b $v", "coproc HOME { cmd; }", "coproc $v { cmd; }",
			"read 'HOME?prompt'", "read -aHOME", "noglob read HOME", "command -p read HOME", "vared HOME", "declare 'HOME[1]'",
			"export 'HOME[1]'", "typeset 'HOME[1]'", "readonly 'HOME[1]'", "local 'HOME[1]'", "declare -i x=HOME=1", "let HOME=1",
			"let x=HOME=1", "((HOME+=1))", "((HOME++))", "((--HOME))", ": $((TMPDIR=1))", "read 'a[HOME=1]'", "echo ${HOME:=/x}",
			"echo $((GOFLAGS=1))", "sh -c '((HOME=1))'", "integer x=HOME=1", "(( TMPDIR[1] <<= 2 ))",
			"echo ${(U)x} ${x[HOME=1]}", "echo ${(U)x}; x[HOME=1]=2", "echo ${(U)x}; x=([HOME++]=2)",
			"export TMPDIR", "scripts/patrol issue show TMPDIR", "scripts/other issue find TMPDIR", "patrol issue find TMPDIR",
			"TMPDIR=/x scripts/patrol issue find a",
		} {
			if d := judgeCall(cmd, session, env); d.Verdict != Deny || d.Reason != trustedEnvMsg {
				t.Errorf("%s: %q got %+v, want trustedEnvMsg", session, cmd, d)
			}
		}

		// the verb check refuses this one first, with its own reason
		const prefixed = "HOME[0]=/x ls"
		if d := judgeCall(prefixed, session, env); d.Verdict != Deny || !assignsTrusted(prefixed, 0) {
			t.Errorf("%s: %q got %+v, want a denial of a trusted assignment", session, prefixed, d)
		}

		for _, cmd := range []string{
			"print -v out x", "print HOME", "print -- -v HOME", "mapfile -t lines", "readarray -t lines", "declare -a xs",
			"local x=1", "export 'FOO[0]=/x'", "declare -a 'xs[0]=1'", "xs[0]=1", "read 'xs[1]'",
			"grep HOME f", "git grep GOFLAGS", "go env GOFLAGS", "printenv HOME", "echo HOME", "print HOME",
			"git commit -m 'Set HOME in tests'", "wait $pid", "set -- \"$@\"", "sh -c 'read line'", "eval 'echo ok'",
			"((i++))", "let n=n+1", "((HOME==1))", "((HOME<=1))", "declare -i n=5", "echo $((1+2))", "grep 'a[HOME=1]' f",
			"scripts/patrol issue find TMPDIR", "scripts/patrol issue find fsevents TMPDIR",
		} {
			if d := judgeCall(cmd, session, env); d.Verdict == Deny {
				t.Errorf("%s: %q denied: %s", session, cmd, d.Reason)
			}
		}
	}
}

func TestStepHiddenSub(t *testing.T) {
	t.Parallel()

	env := testEnv(t)

	for _, session := range []string{"item:5:coder:1", "ask:sage:1"} {
		for _, cmd := range []string{
			"declare -i x='a[$(cmd)]'", "printf -v 'a[$(cmd)]' x", "read 'a[$(cmd)]'", "declare 'a[$(cmd)]=1'",
			"read 'a[`cmd`]'", `read 'a[\$(cmd)]'`, "read 'a[''$(cmd)]'", "read a['$(cmd)']", "sh -c \"read 'a[\\$(cmd)]'\"",
			"eval \"read 'a[\\$(cmd)]'\"", "echo $(read 'a[$(cmd)]')", "let 'x=$(cmd)'", "(( '$(cmd)' ))", "echo $(( '$(cmd)' ))",
			"[[ -v 'a[$(cmd)]' ]]", "integer x='$(cmd)'",
		} {
			if d := judgeCall(cmd, session, env); d.Verdict != Deny || d.Reason != hiddenSubMsg {
				t.Errorf("%s: %q got %+v, want hiddenSubMsg", session, cmd, d)
			}
		}

		for _, cmd := range []string{
			"grep 'a[$(x)]' f", "echo \"${a[0]} $(date)\"", "read 'xs[1]'", "echo '$(x)'", "let n=n+1", "echo $((1+2))",
		} {
			if d := judgeCall(cmd, session, env); d.Verdict == Deny {
				t.Errorf("%s: %q denied: %s", session, cmd, d.Reason)
			}
		}
	}
}

func TestStepEnvPrefixedNonPatrol(t *testing.T) {
	t.Parallel()

	lane := testEnv(t)
	part := partEnv(lane)

	const helm = "helm dependency build ./acme-dev"

	for _, role := range []string{"reviewer", "coder"} {
		for _, c := range []struct {
			cmd    string
			deny   bool
			reason string
		}{
			{"env HELM_CACHE_HOME=$TMPDIR/hc HELM_CONFIG_HOME=$TMPDIR/hcfg " + helm, true, envExpandsMsg},
			{"HELM_CACHE_HOME=$TMPDIR/hc HELM_CONFIG_HOME=$TMPDIR/hcfg " + helm, false, ""},
			{"env HELM_CACHE_HOME=/x " + helm, false, ""},
			{"env A=$X scripts/patrol issue close 1", true, stepVerbMsg(testRoles, role, "")},
			{"env $X=1 helm", true, ""},
			{"env TMPDIR=$X helm", true, trustedEnvMsg},
			{`grep -rn "Kind::alpha\|Kind::beta" src config env --include=*.go`, false, ""},
			{
				`grep -rn "demo_key\|x-demo" ` + lane.Cwd +
					"/env --include=*.http --include=*.json --include=*.yaml -m2", false, "",
			},
			{"env $X cmd", true, ""},
			{"xargs env $X", true, ""},
			{"nice env $X", true, ""},
			{"find . -exec env $X ';'", true, ""},
			{"grep x f | xargs env $X", true, ""},
			{"grep x f && env $X cmd", true, ""},
			{`grep x "$(env $X cmd)"`, true, ""},
			{"xargs env A=$X " + helm, true, envExpandsMsg},
			{"nice env A=$X " + helm, true, envExpandsMsg},
			{"find . -exec env A=$X " + helm + " ';'", true, envExpandsMsg},
			{"grep x f | xargs env A=$X " + helm, true, envExpandsMsg},
			{"grep x f && env A=$X " + helm, true, envExpandsMsg},
			{"rg --pre env x $X", true, envExpandsMsg},
		} {
			for name, env := range map[string]Env{"lane": lane, "part": part} {
				d := judgeCall(c.cmd, "item:5:"+role+":1", env)
				if (d.Verdict == Deny) != c.deny || c.reason != "" && d.Reason != c.reason {
					t.Errorf("%s in %s env: %q got %+v, want deny %v with %q", role, name, c.cmd, d, c.deny, c.reason)
				}
			}
		}
	}
}

func TestCoderPreviewServeHint(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	part := env
	part.Worktree = "/w/i5"
	serve := "scripts/patrol preview serve --beside --for 15m"

	d := judgeCall(serve, "item:5:coder:1", env)
	for _, want := range []string{"make -C W preview-lane ADDR=", "scripts/patrol cmux repl url"} {
		if d.Verdict != Deny || !strings.Contains(d.Reason, want) {
			t.Errorf("coder %q got %+v, want deny naming %q", serve, d, want)
		}
	}

	for _, c := range []struct {
		role, cmd string
		env       Env
	}{
		{"coder", "scripts/patrol issue close 1", env},
		{"reviewer", serve, env},
		{"coder", serve, part},
	} {
		d := judgeCall(c.cmd, "item:5:"+c.role+":1", c.env)
		if d.Verdict != Deny || d.Reason != stepVerbMsg(testRoles, c.role, c.env.Worktree) {
			t.Errorf("%s %q in %q got %+v", c.role, c.cmd, c.env.Worktree, d)
		}
	}
}

func TestPartStepPatrolPlainScope(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	part := partEnv(env)

	cmd := part.Root + "/bin/patrol make vendor | tail"
	if d := judgeCall(cmd, "item:5:coder:1", env); d.Verdict != Deny || d.Reason != stepVerbMsg(testRoles, "coder", "") {
		t.Errorf("outside a part step %q got %+v", cmd, d)
	}

	if d := judgeCall(cmd, "", env); strings.Contains(d.Reason, "plain") {
		t.Errorf("outside a step %q got %+v", cmd, d)
	}

	if d := judgeCall("scripts/patrol issue show 5 | head", "item:5:coder:1", part); d.Verdict != Deny || !strings.Contains(d.Reason, "plain") {
		t.Errorf("scripts call in a part step got %+v", d)
	}
}

func TestLaneCoderCdToRoot(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	env.Root = filepath.Join(filepath.Dir(env.Root), "patrol")
	lane := filepath.Join(env.Root, "_work", "issues", "lanes", "i5")

	if err := os.MkdirAll(lane, 0o755); err != nil {
		t.Fatal(err)
	}

	propose := "scripts/patrol propose .claude/x.md -f d.md -m why"

	for _, c := range []struct {
		cmd, cwd string
		deny     bool
		reason   string
	}{
		{"cd " + env.Root, lane, false, ""},
		{propose, env.Root, false, ""},
		{propose, lane, true, "`cd " + env.Root + "`"},
		{"cd " + env.Root + " && " + propose, lane, true, "plain"},
		{"/x/bin/patrol issue close 1", lane, true, stepVerbMsg(testRoles, "coder", "")},
		{"sh -c '" + env.Root + "/bin/patrol issue close 1'", lane, true, stepVerbMsg(testRoles, "coder", "")},
		{env.Root + "/bin/patrol.prev issue close 1", lane, true, stepVerbMsg(testRoles, "coder", "")},
		{"/x/bin/patrol.prev issue close 1", lane, true, stepVerbMsg(testRoles, "coder", "")},
		{"sh -c '" + env.Root + "/bin/patrol.prev issue close 1'", lane, true, stepVerbMsg(testRoles, "coder", "")},
		{env.Root + "/bin/patrol.next.123 issue close 1", lane, true, stepVerbMsg(testRoles, "coder", "")},
		{"sh -c '" + env.Root + "/bin/patrol.next.123 issue close 1'", lane, true, stepVerbMsg(testRoles, "coder", "")},
		{env.Root + "/bin/patrol-preview issue close 1", lane, true, stepVerbMsg(testRoles, "coder", "")},
		{"bin/patrol-preview issue close 1", env.Root, true, stepVerbMsg(testRoles, "coder", "")},
		{"bin/patrol-base issue close 1", env.Root, true, stepVerbMsg(testRoles, "coder", "")},
		{"bin/patrol-landed issue close 1", env.Root, true, stepVerbMsg(testRoles, "coder", "")},
		{"bin/patrol.base.0a1b2c3d issue close 1", env.Root, true, stepVerbMsg(testRoles, "coder", "")},
		{"{git,push,/patrol.next.}", lane, true, opaqueMsg("{git,push,/patrol.next.}", "")},
		{"{" + env.Root + "/bin/patrol,issue,close,1,/patrol.next.}", lane, true, "cannot name the command word"},
		{"{git,push,/patrol.next.1}", lane, true, opaqueMsg("{git,push,/patrol.next.1}", "")},
	} {
		e := env
		e.Cwd = c.cwd

		d := judgeCall(c.cmd, "item:5:coder:1", e)
		if (d.Verdict == Deny) != c.deny || !strings.Contains(d.Reason, c.reason) {
			t.Errorf("coder in %s: %q got %+v, want deny %v naming %q", c.cwd, c.cmd, d, c.deny, c.reason)
		}
	}
}

func TestLaneCoderGitDrop(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	env.Root = filepath.Join(filepath.Dir(env.Root), "patrol")
	lane := filepath.Join(env.Root, "_work", "issues", "lanes", "i5")
	other := filepath.Join(env.Root, "_work", "issues", "lanes", "i6")

	for _, f := range []string{"a.go", "app/b.go", "app/dir/d.go", ".claude/x", "Makefile"} {
		writeFile(t, filepath.Join(lane, f))
	}

	writeFile(t, filepath.Join(other, "c.go"))

	env.Lane, env.Cwd = lane, env.Root

	deny := []string{
		"restore --source=HEAD --staged --worktree a.go", "restore -s HEAD -S -W -- a.go", "restore --source HEAD a.go",
		"restore --staged a.go", "restore -q app/b.go", "restore gone.go",
		"restore a.go app/b.go", "restore --source=main .claude/x", "restore -s main -S -W -- Makefile",
		"restore --source main .claude/x Makefile",
		"restore ../i6/c.go", "restore ../../x", "restore " + filepath.Join(other, "c.go"), "restore /etc/passwd", "restore .",
		"restore app", "restore :/a.go", "restore '*.go'", "restore .claude/x", "restore Makefile", "rm .claude/x",
		"restore --source=HEAD~1 a.go", "restore --source=main a.go", "restore -s main a.go", "restore --source",
		"restore --source=main .claude/x a.go", "restore --source=HEAD .claude/x", "restore -s main", "rm -r app", "rm -rf a.go",
		"restore --patch a.go", "restore --ours a.go", "restore $F", "restore", "restore --staged", "rm -f", "rm app/dir",
		"-c core.x=y restore a.go", "--git-dir=x restore a.go", "restore --staged=x a.go",
		"rm -f a.go", "rm --cached a.go", "rm -q -- a.go", "rm a.go", "mv a.go b.go",
	}
	history := []string{"reset --hard", "checkout -- a.go", "stash", "clean -fd", "push", "fetch"}

	for _, c := range laneCalls(&env, deny) {
		if d := judgeCall(c.cmd, "item:5:coder:1", c.with); d.Verdict != Deny || strings.Contains(d.Reason, "sessions read git") {
			t.Errorf("coder in %s: %q got %+v, want a deny that is not plain history", c.cwd, c.cmd, d)
		}
	}

	for _, c := range laneCalls(&env, history) {
		got, want := judgeCall(c.cmd, "item:5:coder:1", c.with), judgeCall(c.cmd, "item:5:coder:1", c.without)
		if got != want || got.Verdict == Allow {
			t.Errorf("coder in %s: %q got %+v with a lane, %+v without", c.cwd, c.cmd, got, want)
		}
	}

	laneRefusalNames(t, &env)
	laneOtherDenied(t, &env, other)
}

func TestLaneCoderGitNoCommit(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	env.Root = filepath.Join(filepath.Dir(env.Root), "patrol")
	lane := filepath.Join(env.Root, "_work", "issues", "lanes", "i5")

	writeFile(t, filepath.Join(lane, "a.go"))
	writeFile(t, filepath.Join(env.Root, "_work", "task.md"))

	env.Lane, env.Cwd = lane, env.Root

	for _, c := range laneCalls(&env, []string{"add a.go", "add -A", "commit -m x"}) {
		d := judgeCall(c.cmd, "item:5:coder:1", c.with)
		if d.Verdict != Deny || !strings.Contains(d.Reason, "patrol stages and commits") || strings.Contains(d.Reason, "sessions read git") {
			t.Errorf("coder in %s: %q got %+v, want a refusal that patrol commits", c.cwd, c.cmd, d)
		}
	}

	for _, cmd := range []string{
		"git -C " + filepath.Join(env.Root, "_work") + " add task.md",
		"git -C " + filepath.Join(env.Root, "_work") + " commit -m x",
	} {
		if d := judgeCall(cmd, "item:5:coder:1", env); d.Verdict != Allow {
			t.Errorf("coder: %q got %+v, want allow", cmd, d)
		}
	}
}

// laneOtherDenied holds that -C of another lane's worktree is denied, from the root and from the own lane.
func laneOtherDenied(t *testing.T, env *Env, other string) {
	t.Helper()

	for _, cwd := range []string{env.Root, env.Lane} {
		with := *env
		with.Cwd = cwd

		for _, cmd := range []string{
			"git -C " + filepath.Join(env.Lane, "..", "i6") + " restore c.go",
			"git -C " + other + " restore c.go",
			"git -C " + other + " rm -f c.go",
		} {
			if d := judgeCall(cmd, "item:5:coder:1", with); d.Verdict != Deny {
				t.Errorf("coder in %s: %q got %+v, want deny", cwd, cmd, d)
			}
		}
	}
}

// laneDeleteNames holds that a refused rm or mv in the lane names `propose --delete`.
func laneDeleteNames(t *testing.T, env *Env) {
	t.Helper()

	for _, sub := range []string{"rm -r app", "rm .claude/x", "rm ui/CLAUDE.md", "mv a.go b.go", "mv .claude/x .claude/y",
		"mv ui/CLAUDE.md ui/b.md"} {
		cmd := "git -C " + env.Lane + " " + sub
		d := judgeCall(cmd, "item:5:coder:1", *env)

		if d.Verdict != Deny || !strings.Contains(d.Reason, "propose") || !strings.Contains(d.Reason, "--delete") ||
			strings.Contains(d.Reason, "sessions read git") {
			t.Errorf("%q got %+v, want a refusal naming propose --delete", cmd, d)
		}
	}
}

// laneRmMvNames holds that a refused rm or mv in the lane names `worktree rm` or `worktree mv`.
func laneRmMvNames(t *testing.T, env *Env) {
	t.Helper()

	for _, c := range []struct{ sub, want string }{
		{"rm -r app", "scripts/patrol worktree rm FILE"},
		{"rm -f a.go", "scripts/patrol worktree rm FILE"},
		{"mv a.go b.go", "scripts/patrol worktree mv FROM TO"},
	} {
		cmd := "git -C " + env.Lane + " " + c.sub
		d := judgeCall(cmd, "item:5:coder:1", *env)

		if d.Verdict != Deny || !strings.Contains(d.Reason, c.want) || strings.Contains(d.Reason, "sessions read git") {
			t.Errorf("%q got %+v, want a refusal naming %q", cmd, d, c.want)
		}
	}
}

// laneRefusalNames holds that a refused restore names both patrol restores, Write and propose, and no git restore form.
func laneRefusalNames(t *testing.T, env *Env) {
	t.Helper()

	laneDeleteNames(t, env)
	laneRmMvNames(t, env)

	for _, sub := range []string{"restore -p a.go", "restore .claude/x"} {
		cmd := "git -C " + env.Lane + " " + sub
		d := judgeCall(cmd, "item:5:coder:1", *env)

		for _, want := range []string{"scripts/patrol worktree restore FILE…", "scripts/patrol worktree restore --main FILE…",
			"Write", "worktree chat", "scripts/patrol propose"} {
			if d.Verdict != Deny || !strings.Contains(d.Reason, want) {
				t.Errorf("%q got %+v, want a refusal naming %q", cmd, d, want)
			}
		}

		for _, not := range []string{"restore --source", "git -C", "sessions read git"} {
			if strings.Contains(d.Reason, not) {
				t.Errorf("%q got %+v, want a refusal without %q", cmd, d, not)
			}
		}
	}
}

type laneCall struct {
	cwd, cmd      string
	with, without Env
}

// laneCalls is each git call, from the root and from the lane, with the env that has the lane and the one without.
func laneCalls(env *Env, subs []string) []*laneCall {
	var calls []*laneCall

	for _, cwd := range []string{env.Root, env.Lane} {
		with := *env
		with.Cwd = cwd

		without := with
		without.Lane = ""

		for _, sub := range subs {
			cmds := []string{"git -C " + env.Lane + " " + sub}
			if cwd == env.Lane {
				cmds = append(cmds, "git "+sub, "git -C . "+sub)
			}

			for _, cmd := range cmds {
				calls = append(calls, &laneCall{cwd, cmd, with, without})
			}
		}
	}

	return calls
}

func writeFile(t *testing.T, name string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(name, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPartStepGitCommit(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	env.Worktree = filepath.Join(env.Repos, "pictures", ".claude", "worktrees", "b")
	env.Cwd = env.Worktree

	if err := os.WriteFile(filepath.Join(env.Worktree, "a.go"), []byte("package a\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	verdict := func(name, cmd string) string {
		return judgeCall(cmd, name, env).Verdict
	}

	for _, cmd := range []string{"git add a.go", "git commit -m 'Add a'"} {
		if v := verdict("item:5:coder:1", cmd); v != Allow {
			t.Errorf("part coder %q: %q, want allowed", cmd, v)
		}

		if v := verdict("item:5:reviewer:1", cmd); v == Allow {
			t.Errorf("part reviewer %q allowed", cmd)
		}
	}

	for _, cmd := range []string{"git add -A", "git push origin b", "git commit --amend -m x"} {
		if v := verdict("item:5:coder:1", cmd); v == Allow {
			t.Errorf("part coder %q allowed", cmd)
		}
	}

	if d := judgeWrite("item:5:coder:1", filepath.Join(env.Worktree, "b.go"), env); d.Verdict == Deny {
		t.Errorf("part coder write in its worktree: %+v", d)
	}

	if d := judgeWrite("item:5:reviewer:1", filepath.Join(env.Worktree, "b.go"), env); d.Verdict != Deny {
		t.Errorf("part reviewer wrote in the worktree: %+v", d)
	}

	if d := judgeWrite("item:5:coder:1", filepath.Join(env.Repos, "pictures", "x.go"), env); d.Verdict != Deny {
		t.Errorf("part coder wrote outside its worktree: %+v", d)
	}
}

// The tester role runs patrol devkube on its own worktree and commits nothing; the others run no devkube.
func TestDevkubeRole(t *testing.T) {
	t.Parallel()

	part := partEnv(testEnv(t))
	bin, wt, name := part.Root+"/bin/patrol", part.Worktree, "item:5:tester:9"

	for _, cmd := range []string{
		bin + " devkube up " + wt, bin + " devkube ui-up " + wt, bin + " devkube deploy " + wt, bin + " devkube down " + wt,
		bin + " devkube wait " + wt, bin + " devkube wait " + wt + " api", bin + " devkube logs " + wt + " api --since 5m --tail 100",
		bin + " devkube logs " + wt + " api --job --since 5m",
		bin + " devkube forward " + wt + " api 80 8080", bin + " devkube sql " + wt + " db 'SELECT 1' -d core -U app",
		bin + " devkube http 18080 /healthz", bin + " devkube http 18080 /x -X PUT -d @body.json",
		bin + " devkube http 18080 /login -X POST -d '{}' --parallel 5 --requests 20", bin + " devkube http 18080 /login -p 5 -n 20",
		bin + " devkube http 18080 /x --tools-auth", bin + " devkube http 18080 /x --tools-auth --parallel 5 --requests 20",
		bin + " devkube http 18080 /x --sign -d '{}'",
		bin + " devkube grpc 18081 a.B/C -d '{}'", bin + " devkube status", bin + " devkube query fields a b",
		bin + " issue show 5", bin + " devkube sql " + wt + " db 'INSERT INTO t VALUES (1)' --write -d core -U app",
		bin + " devkube exec " + wt + " core bin/console cache:clear --env=dev",
		bin + " devkube redis " + wt + " core-redis EXISTS lock:x",
		bin + " devkube exec --file s.php " + wt + " core php",
	} {
		if d := judgeCall(cmd, name, part); d.Verdict == Deny {
			t.Errorf("tester refused %q: %+v", cmd, d)
		}
	}

	for _, cmd := range []string{
		bin + " devkube up /elsewhere", bin + " devkube ui-up /elsewhere", bin + " devkube ui-up", bin + " devkube logs /elsewhere api", bin + " devkube sql /elsewhere db 'SELECT 1'",
		bin + " devkube sql /elsewhere db 'SELECT 1' --wait 5m", bin + " devkube sql --wait 5m /elsewhere db 'SELECT 1'",
		bin + " devkube exec /elsewhere core ls", bin + " devkube redis /elsewhere core-redis GET k",
		bin + " devkube exec " + wt + " core sh -c id", bin + " devkube exec --file s.php /elsewhere core php",
		bin + " devkube sql /elsewhere db 'INSERT INTO t VALUES (1)' --write", bin + " devkube up", bin + " devkube kind-load img", bin + " devkube --config x status", bin + " make vendor",
		bin + " propose x -f d -m why", bin + " task start K-1 go",
		"git commit -m x", "git add a.go", "git reset --hard", "git restore a.go", "git checkout main",
	} {
		if d := judgeCall(cmd, name, part); d.Verdict != Deny {
			t.Errorf("tester allowed %q: %+v", cmd, d)
		}
	}

	for _, role := range []string{"coder", "reviewer", "editor", "designer"} {
		for _, cmd := range []string{bin + " devkube up " + wt, bin + " devkube ui-up " + wt, bin + " devkube status", bin + " devkube sql " + wt + " db 'SELECT 1'",
			bin + " devkube query fields a b", bin + " devkube sql " + wt + " db 'INSERT INTO t VALUES (1)' --write"} {
			if d := judgeCall(cmd, "item:5:"+role+":1", part); d.Verdict != Deny {
				t.Errorf("%s allowed %q", role, cmd)
			}
		}
	}
}

func TestDevkubeRoleWorktreeForms(t *testing.T) {
	t.Parallel()

	part := partEnv(testEnv(t))
	bin, wt, name := part.Root+"/bin/patrol", part.Worktree, "item:5:tester:9"
	rel := "../" + filepath.Base(wt)

	for _, cmd := range []string{
		bin + " devkube up --tools " + wt, bin + " devkube deploy --host-path --set K=V " + wt,
		bin + " devkube deploy --set K=V " + wt, bin + " devkube logs --tail 100 " + wt + " api",
		bin + " devkube logs --since 5m " + wt + " api",
		bin + " devkube logs --job " + wt + " api", bin + " devkube sql -d core " + wt + " db 'SELECT 1'",
		bin + " devkube sql " + wt + " db 'SELECT 1' --wait 5m", bin + " devkube sql --wait 5m " + wt + " db 'SELECT 1'",
		bin + " devkube up .", bin + " devkube up . --tools", bin + " devkube up " + rel,
	} {
		if d := judgeCall(cmd, name, part); d.Verdict == Deny {
			t.Errorf("tester refused %q: %+v", cmd, d)
		}
	}

	for _, cmd := range []string{
		bin + " devkube up --set " + wt + " /elsewhere", bin + " devkube up --tools /elsewhere",
		bin + " devkube up -- /elsewhere", bin + " devkube up --set", "cd /elsewhere && " + bin + " devkube up .",
	} {
		if d := judgeCall(cmd, name, part); d.Verdict != Deny {
			t.Errorf("tester allowed %q: %+v", cmd, d)
		}
	}

	out := part
	out.Cwd = filepath.Dir(wt)

	if d := judgeCall(bin+" devkube up .", name, out); d.Verdict != Deny {
		t.Errorf("tester allowed `up .` outside the worktree: %+v", d)
	}

	d := judgeCall(bin+" devkube up /elsewhere", name, part)
	if d.Verdict != Deny || !strings.Contains(d.Reason, "devkube VERB "+wt) {
		t.Errorf("refusal does not name the form: %+v", d)
	}
}

// A URL ending in /patrol is no path to the binary.
func TestPatrolURLIsNoPatrolPath(t *testing.T) {
	t.Parallel()

	part := partEnv(testEnv(t))
	name := "item:5:coder:1"

	for _, cmd := range []string{"curl -sI http://127.0.0.1:7398/patrol", "curl -s 'http://127.0.0.1:7398/patrol?x=1'"} {
		if d := judgeCall(cmd, name, part); d.Verdict == Deny {
			t.Errorf("coder refused %q: %+v", cmd, d)
		}
	}

	for _, cmd := range []string{
		"curl -o x file:///opt/x/bin/patrol", "cat bin/patrol",
		"caffeinate 'x://y/../../bin/patrol' issue drop 5",
		"caffeinate '" + part.Worktree + "/x://y/../../bin/patrol' issue drop 5",
	} {
		if d := judgeCall(cmd, name, part); d.Verdict != Deny {
			t.Errorf("coder allowed %q: %+v", cmd, d)
		}
	}
}

func TestWrappedPatrolRefusalReason(t *testing.T) {
	t.Parallel()

	part := partEnv(testEnv(t))
	name := "item:5:coder:1"

	if d := judgeCall("cat bin/patrol", name, part); d.Verdict != Deny || d.Reason != wrappedPatrolMsg {
		t.Errorf("wrapper refusal: %+v", d)
	}

	if d := judgeCall("bin/patrol issue show $X", name, part); d.Verdict != Deny || d.Reason != expandArgMsg {
		t.Errorf("expanding argument refusal: %+v", d)
	}

	if d := judgeCall("cp bin/patrol x", name, part); d.Verdict != Deny || d.Reason != wrappedPatrolMsg {
		t.Errorf("cp refusal: %+v", d)
	}

	if d := judgeCall("sh -c 'bin/patrol x'", name, part); d.Verdict != Deny {
		t.Errorf("sh -c refusal: %+v", d)
	}

	run := `t(){ go -C ` + part.Worktree + `/app test -run X "$2"; }; t x `

	if d := judgeCall(run+"./internal/patrol", name, part); d.Reason == wrappedPatrolMsg {
		t.Errorf("go package through a function: %+v", d)
	}

	if d := judgeCall(run+"bin/patrol", name, part); d.Verdict != Deny || d.Reason != wrappedPatrolMsg {
		t.Errorf("binary through a function: %+v", d)
	}

	for _, dir := range []string{
		"src/pages/patrol", "ui/src/pages/patrol", "src/pages/patrol/", "src/features/patrol", "ui/src/features/patrol",
	} {
		cmd := "npm --prefix " + part.Worktree + "/ui run test -- " + dir
		if d := judgeCall(cmd, name, part); d.Reason == wrappedPatrolMsg {
			t.Errorf("%s: %+v", cmd, d)
		}
	}
}

func TestWrapperRead(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	part := partEnv(env)
	abs := env.Root + "/scripts/patrol"

	for name, e := range map[string]Env{"item:5:lead:1": env, "item:5:coder:1": part, "area:keeper:1": env} {
		for _, cmd := range []string{
			"cat scripts/patrol", "head -n 5 ./scripts/patrol", "tail " + abs, "cat " + abs,
			"cat scripts/patrol | head -5", "grep -n x GUIDE.md; head scripts/patrol",
		} {
			if d := judgeCall(cmd, name, e); d.Verdict == Deny {
				t.Errorf("%s refused %q: %+v", name, cmd, d)
			}
		}

		for _, cmd := range []string{
			"cat bin/patrol", "cat scripts/patrol bin/patrol", "cat ./patrol", "head bin/patrol.prev",
			"cp scripts/patrol x", "./cat scripts/patrol", "cat scripts/patrol | sh", "scripts/patrol intake steward on",
		} {
			if d := judgeCall(cmd, name, e); d.Verdict != Deny {
				t.Errorf("%s allowed %q: %+v", name, cmd, d)
			}
		}
	}
}

func TestAbsoluteScriptsPatrol(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	part := partEnv(env)
	abs := env.Root + "/scripts/patrol"
	bin := part.Root + "/bin/patrol"

	for _, c := range []struct {
		name, tool string
		env        Env
	}{
		{"item:5:coder:1", bin, part},
		{"item:5:reviewer:1", bin, part},
		{"item:5:lead:1", "scripts/patrol", env},
		{"area:keeper:1", "scripts/patrol", env},
	} {
		for _, cmd := range []string{abs + " part show 1", "timeout 5 " + abs + " part show 1", "echo $(" + abs + " part show 1)"} {
			d := judgeCall(cmd, c.name, c.env)
			if d.Verdict != Deny || !strings.Contains(d.Reason, "Rerun: `"+c.tool+" part show 1`") {
				t.Errorf("%s: %q got %+v, want a deny rerunning %s", c.name, cmd, d, c.tool)
			}
		}

		cmd := "X=1 " + abs + " part show 1"
		if d := judgeCall(cmd, c.name, c.env); d.Verdict != Deny || !strings.Contains(d.Reason, "call `"+c.tool+"`") ||
			strings.Contains(d.Reason, "Rerun") {
			t.Errorf("%s: %q got %+v, want a deny naming %s with no rerun", c.name, cmd, d, c.tool)
		}
	}

	// A review of another's MR: the cwd is its worktree and env.Worktree is unset.
	review := part
	review.Cwd, review.Worktree = part.Worktree, ""

	d := judgeCall(abs+" part show 1", "item:5:reviewer:1", review)
	rerun := scriptPatrol + " part show 1"

	if d.Verdict != Deny || !strings.Contains(d.Reason, "`"+rerun+"`") ||
		!strings.Contains(d.Reason, "`cd "+env.Root+"`") {
		t.Errorf("reviewer outside the root got %+v, want a deny naming the cd to the root", d)
	}
}

// An expanding --set value is refused with the quoting hint, the single-quoted one passes.
func TestDevkubeRoleExpandingSet(t *testing.T) {
	t.Parallel()

	part := partEnv(testEnv(t))
	bin, wt, name := part.Root+"/bin/patrol", part.Worktree, "item:5:tester:9"

	if d := judgeCall(bin+" devkube deploy "+wt+" --set a.b[0].c=d", name, part); d.Verdict != Deny || d.Reason != expandArgMsg {
		t.Errorf("unquoted glob in --set: %+v", d)
	}

	if d := judgeCall(bin+" devkube deploy "+wt+" --set 'a.b[0].c=d'", name, part); d.Verdict == Deny {
		t.Errorf("tester refused the quoted --set: %+v", d)
	}
}

// The tester role edits a tracked file and writes a new .sql script or .json body in its worktree, no other new,
// ignored, .env or Claude config file.
func TestDevkubeRoleWrites(t *testing.T) {
	t.Parallel()

	part := partEnv(testEnv(t))
	wt, name := part.Worktree, "item:5:tester:9"
	edit := filepath.Join(wt, "values.yaml")
	repo := filepath.Join(part.Repos, "pictures")
	run := func(dir string, args ...string) {
		t.Helper()

		if out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}

	if err := os.MkdirAll(repo, 0o750); err != nil {
		t.Fatal(err)
	}

	run(repo, "init", "-q")
	run(repo, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "one")
	run(repo, "worktree", "add", "-q", "-b", "b", wt)

	for file, body := range map[string]string{
		"values.yaml": "a: 1\n", "ignored.cfg": "x\n", ".env": "A=1\n", ".gitignore": "ignored.cfg\n.env\nignored.sql\nignored.json\nignored.php\n",
	} {
		if err := os.WriteFile(filepath.Join(wt, file), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	run(wt, "add", "-f", "values.yaml", ".gitignore", ".env")

	if d := judgeWrite(name, edit, part); d.Verdict == Deny {
		t.Errorf("tester edit of a tracked file: %+v", d)
	}

	for _, file := range []string{
		filepath.Join(wt, "s.sql"), filepath.Join(wt, "scripts", "s.sql"),
		filepath.Join(wt, "body.json"), filepath.Join(wt, "scripts", "body.json"),
		filepath.Join(wt, "s.php"), filepath.Join(wt, "scripts", "s.php"),
	} {
		if d := judgeWrite(name, file, part); d.Verdict == Deny {
			t.Errorf("tester wrote the new script %s: %+v", file, d)
		}
	}

	for _, file := range []string{
		filepath.Join(wt, "new.yaml"), filepath.Join(wt, "ignored.cfg"), filepath.Join(wt, ".env"), filepath.Join(wt, ".git", "config"),
		filepath.Join(wt, "ignored.sql"), filepath.Join(wt, ".env.sql"), filepath.Join(wt, ".git", "x.sql"),
		filepath.Join(part.Repos, "pictures", "x.sql"), filepath.Join(part.Repos, "pictures", "x.go"),
		filepath.Join(wt, "ignored.json"), filepath.Join(wt, ".env.json"), filepath.Join(wt, ".git", "x.json"),
		filepath.Join(wt, ".mcp.json"), filepath.Join(wt, ".claude", "x.json"), filepath.Join(part.Repos, "pictures", "x.json"),
		filepath.Join(wt, "ignored.php"), filepath.Join(wt, ".claude", "x.php"), filepath.Join(part.Repos, "pictures", "x.php"),
	} {
		if d := judgeWrite(name, file, part); d.Verdict != Deny {
			t.Errorf("tester wrote %s: %+v", file, d)
		}
	}
}

// A part step still runs no kubectl, helm install or docker, and its browser is judged by the hook, not denied outright.
func TestWorkerSettingsKeepInfraDenied(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile(repotest.Path(".claude", "worker", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}

	type command struct {
		Command string `json:"command"`
	}

	type matcher struct {
		Matcher string    `json:"matcher"`
		Hooks   []command `json:"hooks"`
	}

	var s struct {
		Permissions struct {
			Deny []string `json:"deny"`
		} `json:"permissions"`
		Hooks struct {
			PreToolUse []matcher `json:"PreToolUse"` //nolint:tagliatelle // Claude Code's key
		} `json:"hooks"`
	}

	if err = json.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}

	for _, rule := range []string{"Bash(kubectl *)", "Bash(docker *)", "Bash(helm install *)", "Bash(helm upgrade *)"} {
		if !slices.Contains(s.Permissions.Deny, rule) {
			t.Errorf("the worker settings no longer deny %s", rule)
		}
	}

	if slices.Contains(s.Permissions.Deny, "mcp__browser__*") {
		return
	}

	judged := slices.ContainsFunc(s.Hooks.PreToolUse, func(m matcher) bool {
		return m.Matcher == "mcp__browser__eval" && slices.ContainsFunc(m.Hooks, func(c command) bool {
			return strings.HasSuffix(c.Command, "patrol hook browser")
		})
	})
	if !judged {
		t.Error("the worker settings allow the browser without the eval hook")
	}
}

func TestConfigFlagFormsDoNotHideApply(t *testing.T) {
	t.Parallel()

	for _, verb := range []string{"item answer 4 A", "send ship 4", "intake foreman off", "proposal apply 3"} {
		for _, opt := range []string{"-c x.yml", "--config x.yml", "--config=x.yml", "-cx.yml", "--c x.yml"} {
			cmd := "scripts/patrol " + opt + " " + verb
			if d := judgeApply(testRoles, cmd); d.Verdict != Deny {
				t.Errorf("%s: %+v", cmd, d)
			}
		}
	}
}

func TestStepMakeOptionsAndConfig(t *testing.T) {
	t.Parallel()

	part := partEnv(testEnv(t))
	bin, wt := part.Root+"/bin/patrol", part.Worktree

	for _, c := range []struct {
		role, args string
		deny       bool
	}{
		{"coder", "make vendor --config=" + wt + "/evil.yml", true},
		{"coder", "-c " + wt + "/evil.yml make vendor", true},
		{"coder", "--config " + wt + "/evil.yml make vendor", true},
		{"coder", "make vendor --config " + wt + "/evil.yml", true},
		{"coder", "make vendor -c" + wt + "/evil.yml", true},
		{"coder", "make -- vendor", true},
		{"coder", "make vendor FILTER=x extra", true},
		{"coder", "make vendor filter=x", true},
		{"coder", "make Vendor", true},
		{"coder", "make vendor FILTER=TestA", false},
		{"coder", "make " + wt + " check-unit-code-tests FILTER=TestA", true},
		{"reviewer", "make vendor FILTER=TestA", false},
		{"reviewer", "make " + wt + " check-unit-code-tests", true},
		{"reviewer", "make vendor --config=" + wt + "/evil.yml", true},
		{"coder", "make --fresh-volumes vendor FILTER=TestA", false},
		{"reviewer", "make --fresh-volumes vendor", false},
		{"coder", "make --fresh-volumes=true vendor", true},
		{"coder", "make --checks=1 vendor", true},
		{"coder", "make --fresh-volumes", true},
	} {
		if got := judgeCall(bin+" "+c.args, "item:5:"+c.role+":1", part).Verdict == Deny; got != c.deny {
			t.Errorf("%s %q: deny=%t", c.role, c.args, got)
		}
	}
}

func TestStepMakeReviewItemRefused(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	env.Worktree = ""

	if d := judgeCall(env.Root+"/bin/patrol make vendor", "item:5:reviewer:1", env); d.Verdict != Deny {
		t.Errorf("a review item's reviewer: %+v", d)
	}
}

func TestWrappedPatrolCalls(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	bin := filepath.Join(env.Root, "bin", "patrol")

	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}

	copied := filepath.Join(t.TempDir(), "p")
	for _, f := range []string{bin, copied} {
		if err := os.WriteFile(f, []byte("#!patrol\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	denied := []string{
		"env bin/patrol mr rebase K-1", "env FOO=1 bin/patrol mr rebase K-1", "env -- bin/patrol mr rebase K-1",
		"env -S 'bin/patrol mr rebase K-1'", "nice bin/patrol mr rebase K-1", "nice -n 5 bin/patrol mr rebase K-1",
		"timeout 5 bin/patrol mr rebase K-1", "timeout -s KILL 5 scripts/patrol mr rebase K-1",
		"stdbuf -oL bin/patrol mr rebase K-1", "ionice -c 3 bin/patrol mr rebase K-1",
		"echo K-1 | xargs bin/patrol mr rebase", "echo K-1 | xargs -n 1 env scripts/patrol mr rebase",
		"echo 5 | xargs bin/patrol issue show", "find . -exec bin/patrol mr rebase {} ';'",
		"find . -name x -execdir scripts/patrol mr rebase K-1 +", "parallel bin/patrol mr rebase ::: K-1",
		"chrt 5 bin/patrol mr rebase K-1", "sudo -u x bin/patrol mr rebase K-1",
		"cp bin/patrol $TMPDIR/p", "ln -s " + bin + " p", "cat bin/patrol", "$TMPDIR/p mr rebase K-1",
		"cp bin/patrol $TMPDIR/p; $TMPDIR/p mr rebase K-1", copied + " mr rebase K-1",
		"echo bin/patrol mr rebase K-1 | sh", "bin/patrol issue show $X", "scripts/patrol $V show 5",
	}

	for _, name := range []string{"item:5:reviewer:1", "area:guard:1", "ask:sage:1"} {
		for _, cmd := range denied {
			if d := judgeCall(cmd, name, env); d.Verdict != Deny {
				t.Errorf("%s allowed %q: %+v", name, cmd, d)
			}
		}

		for _, cmd := range []string{"env bin/patrol issue show 5", "nice bin/patrol issue show 5", copied + " issue show 5",
			"grep -rn scripts/patrol .claude", "ls bin/patrol", "command -v bin/patrol", "sh -c 'scripts/patrol issue show 5'"} {
			if d := judgeCall(cmd, name, env); d.Verdict == Deny {
				t.Errorf("%s refused %q: %+v", name, cmd, d)
			}
		}
	}

	for _, cmd := range []string{"env bin/patrol item answer 4 A", "env FOO=1 scripts/patrol item answer 4 A",
		"nice scripts/patrol item answer 4 A", "timeout 5 scripts/patrol item answer 4 A",
		"echo 4 A | xargs scripts/patrol item answer", "echo answer | xargs -I X scripts/patrol item X 4 A",
		"find . -exec scripts/patrol item answer {} ';'", "chrt 1 scripts/patrol item answer 4 A",
		"stdbuf -o0 env scripts/patrol proposal apply 3", "echo 4 | xargs scripts/patrol item",
		"parallel scripts/patrol item ::: answer", "echo 4 | xargs --replace=X scripts/patrol item answer X A",
		"echo 4 | xargs -iX scripts/patrol item answer X A", "find . -exec env PATROL_SESSION= scripts/patrol version ';'",
		"find . -exec nice scripts/patrol item answer {} A ';'"} {
		if d := judgeApply(testRoles, cmd); d.Verdict != Deny {
			t.Errorf("planner %q: %+v", cmd, d)
		}
	}

	for _, cmd := range []string{"env FOO=1 scripts/patrol task show K-1", "cp bin/patrol x", "scripts/patrol say K-1 x",
		"nice scripts/patrol issue show 4", "grep -rn 'scripts/patrol item answer' .claude"} {
		if d := judgeApply(testRoles, cmd); d.Verdict == Deny {
			t.Errorf("planner refused %q: %+v", cmd, d)
		}
	}

	for _, verb := range []string{"item answer 4 A", "area answer 4 done", "proposal apply 4"} {
		for _, wrap := range []string{"echo x | xargs scripts/patrol %s", "find . -exec scripts/patrol %s ';'",
			"find . -exec env -i scripts/patrol %s ';'", "nice scripts/patrol %s", "script -q /dev/null scripts/patrol %s"} {
			cmd := fmt.Sprintf(wrap, verb)
			if d := judgeCall(cmd, "", env); d.Verdict != Deny || d.Reason != applyMsg {
				t.Errorf("no name, allowed %q: %+v", cmd, d)
			}
		}

		if d := judgeCall("grep -rn 'scripts/patrol "+verb+"' .claude", "", env); d.Verdict == Deny {
			t.Errorf("no name, refused a grep for %q: %+v", verb, d)
		}
	}
}

func TestWrappedGitWritesFromPartSteps(t *testing.T) {
	t.Parallel()

	part := partEnv(testEnv(t))

	for _, cmd := range []string{"env git push origin b", "nice git push origin b", "timeout 5 git push origin b",
		"echo b | xargs git push origin", "find . -exec git push origin b ';'", "env FOO=1 git commit --amend -m x",
		"stdbuf -oL git push", "command git push"} {
		for _, role := range []string{"coder", "reviewer"} {
			if d := judgeCall(cmd, "item:5:"+role+":1", part); d.Verdict == Allow {
				t.Errorf("%s allowed %q", role, cmd)
			}
		}
	}

	for _, cmd := range []string{"env git commit -m x", "nice git add a.go"} {
		if d := judgeCall(cmd, "item:5:reviewer:1", part); d.Verdict == Allow {
			t.Errorf("reviewer allowed %q", cmd)
		}
	}
}

func TestGitReadDenyRuleNamed(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	env.BashDenies = []string{
		"Bash(git push *)", "Bash(git -C * push *)", "Bash(git -C * merge *)", "Bash(git -C * stash *)", "Bash(git -C * am *)",
	}
	tree := filepath.Join(env.Repos, "pictures", ".claude", "worktrees", "b")
	quoted := "git -C " + tree + ` grep -F -e "issue merge" -- app .claude`

	for _, cmd := range []string{
		quoted, "git -C " + tree + ` log --grep "issue merge"`, "git -C " + tree + " log --grep merge",
	} {
		d := Evaluate(cmd, env)
		for _, want := range []string{"Bash(git -C * merge *)", ".claude/settings.json", "m[e]rge"} {
			if d.Verdict != Deny || !strings.Contains(d.Reason, want) {
				t.Errorf("%q: %+v, want a denial naming %q", cmd, d, want)
			}
		}
	}

	for _, cmd := range []string{
		"git -C " + tree + ` grep -e "issue m[e]rge" -- .claude`,
		"git -C " + tree + " grep -n -e issue -- app .claude",
		"git -C " + tree + " stash list",
	} {
		if d := Evaluate(cmd, env); d.Verdict != Allow {
			t.Errorf("refused %q: %+v", cmd, d)
		}
	}

	if d := Evaluate("git -C "+env.Root+" merge x", env); d != (Decision{}) {
		t.Errorf("merge in the root: %+v", d)
	}

	if d := Evaluate("git -C "+tree+" push", env); d.Verdict != Deny || !strings.Contains(d.Reason, gitWrite()["push"]) {
		t.Errorf("push: %+v", d)
	}

	moved, bare := env, env
	moved.Cwd = tree
	bare.BashDenies = nil

	for _, e := range []Env{moved, bare} {
		if d := Evaluate(quoted, e); d.Verdict == Deny {
			t.Errorf("cwd %s, rules %q: %+v", e.Cwd, e.BashDenies, d)
		}
	}
}

func TestInterpreterInlineCodeNamingPatrol(t *testing.T) {
	t.Parallel()

	env := testEnv(t)

	for _, cmd := range []string{
		"python3 -c 'import os; os.system(\"bin/patrol intake steward on\")'",
		"python3 -c 'import subprocess; subprocess.run([\"scripts/patrol\", \"intake\", \"steward\", \"on\"])'",
		"sh -c 'bin/patrol intake steward on'", "bash -c 'scripts/patrol intake steward on'",
		"zsh -c 'scripts/patrol intake steward on'", "perl -e 'system(\"bin/patrol intake steward on\")'",
		"node -e 'require(\"child_process\").execSync(\"bin/patrol intake steward on\")'",
		"osascript -e 'do shell script \"bin/patrol intake steward on\"'",
		"ruby -e 'system(\"scripts/patrol intake steward on\")'",
	} {
		for _, name := range []string{"item:5:reviewer:1", "item:5:coder:1", "area:guard:1", "ask:sage:1"} {
			if d := judgeCall(cmd, name, env); d.Verdict != Deny {
				t.Errorf("%s allowed %q: %+v", name, cmd, d)
			}
		}
	}
}

func TestStepWritesItsOwnItemDir(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	items := filepath.Join(env.Root, "_work", "shared", "items")

	for name, want := range map[string]map[string]string{
		"item:7:reviewer:1": {filepath.Join(items, "7", "x.png"): "", filepath.Join(items, "8", "x.png"): Deny},
		"item:7:coder:1":    {filepath.Join(items, "7", "x.png"): "", filepath.Join(items, "8", "x.png"): Deny},
	} {
		for file, verdict := range want {
			if d := judgeStepWrite(name, file, env); d.Verdict != verdict {
				t.Errorf("%s writes %s: %+v, want verdict %q", name, file, d, verdict)
			}
		}
	}
}

func TestAuditListBy(t *testing.T) {
	t.Parallel()

	a, now := auditDB(t), time.Now().Unix()

	env := testEnv(t)

	for i, c := range []Call{
		{Session: "item:7:code:1", Command: "scripts/patrol x", Verdict: Deny, Kind: KindPatrol},
		{Session: "item:70:code:1", Command: "git log", Kind: KindGit, Target: "patrol", Status: StatusOK, ToolUseID: "a"},
		{Session: "item:7:review:2", Command: "kubectl get", Kind: KindKubernetes, Target: "test-stage"},
		{Session: "x", Command: "token=gh" + "p_" + strings.Repeat("a1", 18), Kind: KindOther, Target: "t"},
	} {
		c.At = now + int64(i)
		if err := a.Record(t.Context(), c); err != nil {
			t.Fatal(err)
		}

		if c.Status != "" {
			if err := a.Answer(t.Context(), c.Session, c.ToolUseID, &Outcome{Status: c.Status}); err != nil {
				t.Fatal(err)
			}
		}
	}

	ids := func(f CallFilter, n int) string {
		calls, err := a.ListBy(t.Context(), f, n)
		if err != nil {
			t.Fatal(err)
		}

		out := make([]string, 0, len(calls))
		for i := range calls {
			out = append(out, strconv.FormatInt(calls[i].ID, 10))
		}

		return strings.Join(out, " ")
	}

	seven := func(s string) bool { return strings.HasPrefix(s, "item:7:") }

	for _, c := range []struct {
		f    CallFilter
		n    int
		want string
	}{
		{CallFilter{Prefix: "item:7:"}, 10, "3 1"},
		{CallFilter{Session: "x"}, 10, "4"},
		{CallFilter{Verdict: Deny}, 10, "1"},
		{CallFilter{Kind: KindGit}, 10, "2"},
		{CallFilter{Target: "test-stage"}, 10, "3"},
		{CallFilter{Status: StatusOK}, 10, "2"},
		{CallFilter{Status: StatusUnknown}, 10, "4 3"},
		{CallFilter{Text: "kubectl"}, 10, "3"},
		{CallFilter{Who: seven}, 1, "3"},
		{CallFilter{Who: seven, Kind: KindPatrol}, 10, "1"},
		{CallFilter{Target: "t"}, 10, ""},
		{CallFilter{Sessions: []string{"x", "item:70:code:1", "none"}}, 10, "4 2"},
		{CallFilter{Sessions: []string{}}, 10, ""},
		{CallFilter{From: now + 1, To: now + 3}, 10, "3 2"},
	} {
		if got := ids(c.f, c.n); got != c.want {
			t.Errorf("%+v: %q, want %q", c.f, got, c.want)
		}
	}

	for _, cmd := range []string{"kubectl --context test-stage get pods", "kubectl --context test-prod delete pod a"} {
		in := fmt.Sprintf(`{"tool_name":"Bash","tool_input":{"command":%q}}`, cmd)

		var o, e bytes.Buffer
		if err := BashHook(t.Context(), strings.NewReader(in), &o, &e, a, env, "h", func() string { return env.Root }); err != nil || e.Len() != 0 {
			t.Fatal(err, e.String())
		}
	}

	calls, err := a.ListBy(t.Context(), CallFilter{Session: "h"}, 10)
	if err != nil || len(calls) != 2 {
		t.Fatal(calls, err)
	}

	if calls[0].Verdict != Deny || calls[0].Kind != KindKubernetes || calls[0].Target != "test-prod" ||
		calls[1].Kind != KindKubernetes || calls[1].Target != "test-stage" {
		t.Errorf("hook calls %+v", calls)
	}
}

func TestAuditPage(t *testing.T) {
	t.Parallel()

	a := auditDB(t)

	// Three calls to a second, the ids out of the order of time.
	for i := range 12 {
		c := Call{At: int64(1000 - i/3), Session: []string{"b", "a", ""}[i%3], Command: "x", Kind: KindGit}
		if err := a.Record(t.Context(), c); err != nil {
			t.Fatal(err)
		}
	}

	names, err := a.Sessions(t.Context())
	if err != nil || !slices.Equal(names, []string{"", "a", "b"}) {
		t.Fatalf("sessions %q, %v", names, err)
	}

	for _, c := range []struct {
		f    CallFilter
		want []int64
	}{
		{CallFilter{}, []int64{3, 2, 1, 6, 5, 4, 9, 8, 7, 12, 11, 10}},
		{CallFilter{Sessions: []string{"a", "b"}, From: 998, To: 1000}, []int64{5, 4, 8, 7}},
		{CallFilter{Sessions: []string{}}, nil},
	} {
		var (
			got    []int64
			before CallCursor
		)

		for {
			calls, err := a.Page(t.Context(), &c.f, before, 2)
			if err != nil {
				t.Fatal(err)
			}

			if len(calls) == 0 {
				break
			}

			for i := range calls {
				got = append(got, calls[i].ID)
				before = CallCursor{At: calls[i].At, ID: calls[i].ID}
			}
		}

		n, err := a.Count(t.Context(), &c.f)
		if err != nil {
			t.Fatal(err)
		}

		if !slices.Equal(got, c.want) || n != len(c.want) {
			t.Errorf("%+v: walked %v, count %d, want %v", c.f, got, n, c.want)
		}
	}
}

func TestJudgeScriptNamesRedeclaredGlobal(t *testing.T) {
	t.Parallel()

	if got := judgeScript("const fs = 0; const tabs = 1"); !strings.HasSuffix(got, msgRedecl+": fs") {
		t.Fatalf("got %q, want the refusal naming fs", got)
	}
}

func TestCheckedGitHasDeadline(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}

	repo := t.TempDir()
	file := filepath.Join(repo, "tracked.txt")

	if err = os.WriteFile(file, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{{"init", "-q"}, {"add", "tracked.txt"}} {
		if out, gerr := exec.CommandContext(t.Context(), gitBin, append([]string{"-C", repo}, args...)...).CombinedOutput(); gerr != nil {
			t.Fatalf("git %v: %v: %s", args, gerr, out)
		}
	}

	h := proc.NewHost()
	if !trackedIn(h, file, repo) {
		t.Fatal("trackedIn = false for a tracked file")
	}

	bin := t.TempDir()
	fake := "#!/bin/sh\ncase \" $* \" in *' --error-unmatch '*) exec sleep 30;; esac\nexec " + gitBin + " \"$@\"\n"

	if err = os.WriteFile(filepath.Join(bin, "git"), []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	h.SetGitTimeout(200 * time.Millisecond)

	start := time.Now()

	if trackedIn(h, file, repo) {
		t.Error("trackedIn = true from a git that hangs")
	}

	if took := time.Since(start); took < h.GitTimeout() || took > 5*time.Second {
		t.Errorf("trackedIn took %s, want the GitTimeout to stop the hanging git", took)
	}
}

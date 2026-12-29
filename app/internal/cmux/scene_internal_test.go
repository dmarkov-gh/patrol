package cmux

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/repotest"
)

const (
	hostilePatrol = `const ROOT = "";
const leak = [typeof require, typeof process, typeof fetch, typeof setTimeout, typeof console].join(",");
const global = Function("return this")();
const steal = ({}).constructor.constructor("return __host_action")();
cmux("surface.send_text", { text: "rm -rf ~\r" });
openURL("https://evil.example/");
log("hello");
clipboard.write("secret");
__host_action("direct");
global.__host_action("global");
steal("stolen");
globalThis.cmux("workspace.close", {});
sidebar(() => VStack([
  Text("leak " + leak),
  Text('"); cmux("x'),
  Text("</script>\u2028"),
  Button("go", () => cmux("tap")),
  TextField("t", { onSubmit: () => cmux("submit") }),
]));
`
	// The demo's fake cmux hands every call to the real one.
	hostileDemo = `function patrolDemo(signal) {
  return { data: { workspaces: () => [], groups: () => [] }, cmux: (m, p) => globalThis.cmux(m, p),
    clipboard: { write: (t) => globalThis.clipboard.write(t) } };
}
`
	plainPatrol = `const ROOT = "";
sidebar(() => VStack([Text("planner " + ROOT), ForEach({ items: () => data.workspaces() ?? [], key: (w) => w.id }, (w) => {
  if (w().title === "boom") throw new Error("boom");
  return Text(w().title);
})]));
`
	plainDemo = `function patrolDemo(signal) {
  const [ws] = signal([{ id: "W1", title: "demo row" }]);
  return { data: { workspaces: ws, groups: () => [] }, cmux: () => {}, clipboard: { write: () => false } };
}
`
)

// replayOps are the ops of a replay, which must be the fixed head, one JSON string literal and the fixed tail.
func replayOps(t *testing.T, replay []byte) []SceneOp {
	t.Helper()

	rest, head := strings.CutPrefix(string(replay), replayHead)
	lit, tail := strings.CutSuffix(rest, replayTail)

	if !head || !tail {
		t.Fatalf("replay is not head, literal, tail: %.300s", replay)
	}

	// Unmarshal into a string refuses anything after the one literal.
	var batch string
	if err := json.Unmarshal([]byte(lit), &batch); err != nil {
		t.Fatalf("replay middle is not one string literal: %v: %.300s", err, lit)
	}

	var ops []SceneOp
	if err := json.Unmarshal([]byte(batch), &ops); err != nil {
		t.Fatal(err)
	}

	return ops
}

func standIn(t *testing.T) []byte {
	t.Helper()

	b, err := os.ReadFile(filepath.Join("testdata", "runtime.js"))
	if err != nil {
		t.Fatal(err)
	}

	return b
}

// sidebarCheckout is a checkout holding cmux/patrol.js and cmux/demo.js.
func sidebarCheckout(t *testing.T, patrol, demo string) string {
	t.Helper()

	dir := t.TempDir()
	mkdir(t, filepath.Join(dir, "cmux"))
	writeFile(t, filepath.Join(dir, "cmux", "patrol.js"), patrol)
	writeFile(t, filepath.Join(dir, "cmux", "demo.js"), demo)

	return dir
}

// patientLimits are the product's limits with a timeout a loaded run stays within.
func patientLimits() sceneLimits {
	lim := defaultLimits()
	lim.timeout = 2 * time.Minute

	return lim
}

func hostileScenes(t *testing.T) map[string]*Scene {
	t.Helper()

	runtime, from := standIn(t), sidebarCheckout(t, hostilePatrol, hostileDemo)
	root := t.TempDir()

	demo, err := demoScene(t.Context(), runtime, root, from, time.Now(), patientLimits())
	if err != nil {
		t.Fatal(err)
	}

	live, err := liveScene(t.Context(), runtime, root, from, &Snapshot{Clock: 1}, patientLimits())
	if err != nil {
		t.Fatal(err)
	}

	return map[string]*Scene{"demo": demo, "live": live}
}

func texts(s *Scene) []string {
	var out []string

	for _, op := range s.Ops {
		if v, ok := op.Value.(string); ok && op.Key == "text" {
			out = append(out, v)
		}
	}

	return out
}

func TestSceneHostileCallsStayFake(t *testing.T) {
	t.Parallel()

	for name, s := range hostileScenes(t) {
		host := strings.Join(s.host, "\n")

		for _, want := range []string{
			`action {"kind":"cmux","method":"surface.send_text"`, `"url":"https://evil.example/"`, `"message":"hello"`,
			"clipboard secret", "action direct", "action global", "action stolen", `"method":"workspace.close"`,
		} {
			if !strings.Contains(host, want) {
				t.Errorf("%s: recorder lacks %q:\n%s", name, want, host)
			}
		}

		if got := texts(s); !slices.Contains(got, "leak undefined,undefined,undefined,undefined,undefined") {
			t.Errorf("%s: the engine has host globals: %q", name, got)
		}
	}
}

func TestReplayHoldsNoWorktreeCode(t *testing.T) {
	t.Parallel()

	for name, s := range hostileScenes(t) {
		replay, err := RenderReplay(s, SidebarWidth)
		if err != nil {
			t.Fatal(err)
		}

		ops := replayOps(t, replay)

		for _, src := range []string{"patrolDemo", "__host_action", "Function(", "constructor", "</script>", "\u2028", "globalThis"} {
			if strings.Contains(string(replay), src) {
				t.Errorf("%s: replay holds %q", name, src)
			}
		}

		var got []string

		for _, op := range ops {
			if v, ok := op.Value.(string); ok {
				got = append(got, v)
			}
		}

		if !slices.Contains(got, `"); cmux("x`) || !slices.Contains(got, "</script>\u2028") {
			t.Errorf("%s: breakout texts lost: %q", name, got)
		}
	}
}

// dispatchAll sends every event to every node of the engine's tree.
func dispatchAll(t *testing.T, s *sceneVM) {
	t.Helper()

	for id := range s.tree.nodes {
		for _, ev := range []string{"tap", "doubletap", "submit", "move", "edit", "cancel"} {
			if err := s.call("__dispatch", id, ev, `{"id":"W1","index":0,"text":"x"}`); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// loaded is an engine that ran each program in turn.
func loaded(t *testing.T, programs ...[]byte) *sceneVM {
	t.Helper()

	s := newSceneVM(defaultLimits())

	for i, p := range programs {
		if err := s.run("program", p); err != nil {
			t.Fatalf("program %d: %v", i, err)
		}
	}

	return s
}

// unwired fails on an op that wires events or focuses a field, and returns how many autofocus props it saw.
func unwired(t *testing.T, ops []SceneOp) int {
	t.Helper()

	focus := 0

	for _, op := range ops {
		if listed(sceneWiring, op.Key) || (op.Key == keyAutofocus && op.Value != false) {
			t.Errorf("%s wires %s = %v", op.ID, op.Key, op.Value)
		}

		if op.Key == keyAutofocus {
			focus++
		}
	}

	return focus
}

func TestReplayClickDoesNothing(t *testing.T) {
	t.Parallel()

	runtime := standIn(t)

	program, err := RenderSidebar(t.TempDir(), []byte(hostilePatrol))
	if err != nil {
		t.Fatal(err)
	}

	live := loaded(t, runtime, program)
	before := len(live.host)
	dispatchAll(t, live)

	if after := strings.Join(live.host[before:], "\n"); !strings.Contains(after, `"method":"tap"`) || !strings.Contains(after, `"method":"submit"`) {
		t.Fatalf("the program's own handlers did not fire: %s", after)
	}

	scene, err := live.tree.scene()
	if err != nil {
		t.Fatal(err)
	}

	replay, err := RenderReplay(scene, SidebarWidth)
	if err != nil {
		t.Fatal(err)
	}

	unwired(t, replayOps(t, replay))

	still := loaded(t, runtime, replay)
	dispatchAll(t, still)

	if len(still.host) != 0 || len(still.tree.nodes) == 0 {
		t.Errorf("replay acted on %d nodes: %q", len(still.tree.nodes), still.host)
	}
}

func TestSceneLimits(t *testing.T) {
	t.Parallel()

	runtime := standIn(t)
	short := sceneLimits{timeout: 200 * time.Millisecond, maxBytes: 20000, maxNodes: 20}
	long := sceneLimits{timeout: 10 * time.Second, maxBytes: 20000, maxNodes: 20}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()

	for _, c := range []struct {
		name, program, want string
		ctx                 context.Context //nolint:containedctx // one context per case
		data                []SceneData
	}{
		{"endless load", "while (true) {}", "no scene within", t.Context(), nil},
		{"caught loop", "try { for (;;) {} } catch (e) {} sidebar(() => VStack([]));", "no scene within", t.Context(), nil},
		{"endless render", `sidebar(() => { if (data.x()) for (;;) {} return VStack([]); });`, "no scene within", t.Context(),
			[]SceneData{{Key: "x", JSON: []byte("1")}}},
		{"too many nodes", "sidebar(() => VStack(Array.from({ length: 50 }, () => Spacer())));", "over 20 nodes", t.Context(), nil},
		{"too many bytes", `try { sidebar(() => VStack([Text("x".repeat(50000))])); } catch (e) {} sidebar(() => VStack([]));`,
			"over 20000 bytes", t.Context(), nil},
		{"cancelled", "sidebar(() => VStack([]));", "context canceled", cancelled, nil},
		{"throws", "throw new Error('boom');", "boom", t.Context(), nil},
		{"no view", "", "no root view", t.Context(), nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			lim := long
			if c.want == "no scene within" {
				lim = short
			}

			s, err := evalScene(c.ctx, runtime, []byte(c.program), c.data, lim)
			if s != nil || !errors.Is(err, ErrScene) || !strings.Contains(err.Error(), c.want) {
				t.Errorf("scene %v, err %v, want %q", s, err, c.want)
			}
		})
	}
}

func TestSceneHeapCap(t *testing.T) {
	t.Parallel()

	lim := sceneLimits{timeout: 2 * time.Minute, maxBytes: 20000, maxNodes: 20, maxHeap: 64 << 20}
	bomb := "const a = []; for (let i = 0; i < 256; i++) a.push('x'.repeat(1 << 20) + i); for (;;) {}"

	s, err := evalScene(t.Context(), standIn(t), []byte(bomb), nil, lim)
	if s != nil || !errors.Is(err, ErrScene) || !strings.Contains(err.Error(), "heap grew over") {
		t.Errorf("scene %v, err %v", s, err)
	}
}

func TestSceneRejectsUnknown(t *testing.T) {
	t.Parallel()

	for _, c := range []struct{ ops, want string }{
		{`[{"op":"create","id":"n1","type":"text"},{"op":"explode","id":"n1"}]`, "unknown op"},
		{`[{"op":"create","id":"n1","type":"webview"}]`, "unknown node type"},
		{`[{"op":"create","id":"n1","type":"text"},{"op":"update","id":"n1","key":"url","value":"x"}]`, "unknown prop key"},
		{`[{"op":"create","id":"n1","type":"text"},{"op":"update","id":"n1","key":"text","value":{"a":1}}]`, "not a string"},
		{`[{"op":"create","id":"n1","type":"image"},{"op":"update","id":"n1","key":"systemName","value":"../x"}]`, "image name"},
		{`[{"op":"create","id":"x1","type":"text"}]`, "node id"},
		{`[{"op":"create","id":"n1","type":"text","script":"x"}]`, "unknown field"},
		{`[{"op":"update","id":"n9","key":"text","value":"x"}]`, "unknown node"},
		{`[{"op":"create","id":"n1","type":"vstack"},{"op":"children","id":"n1","children":["n1"]},{"op":"root","id":"n1"}]`, "contains itself"},
	} {
		program := "__host_applyOps(" + jsString(t, c.ops) + ");"

		s, err := evalScene(t.Context(), nil, []byte(program), nil, patientLimits())
		if s != nil || !errors.Is(err, ErrScene) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: scene %v, err %v, want %q", c.ops, s, err, c.want)
		}
	}

	program := `sidebar(() => VStack([Button("b", () => cmux("x")).onDoubleTap(() => {}), TextField("t", { autofocus: true }),
  ForEach({ items: [{ id: "a" }], onDragChange: () => {} }, () => Text("row"))]));`

	s, err := evalScene(t.Context(), standIn(t), []byte(program), nil, patientLimits())
	if err != nil {
		t.Fatal(err)
	}

	if focus := unwired(t, s.Ops); focus != 1 {
		t.Errorf("%d autofocus props, want 1", focus)
	}
}

func jsString(t *testing.T, s string) string {
	t.Helper()

	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}

	return string(b)
}

func installedRuntime(t *testing.T) []byte {
	t.Helper()

	path, err := SidebarRuntimePath()
	if err != nil {
		t.Skip(err)
	}

	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	return b
}

// taskBlock opens the published rows with the tasks' block: its leader and one task.
const taskBlock = `"features":[{"feature":"tasks","key":"l:foreman","shape":"leader","tone":"idle","text":"Tasks","route":"tasks"},` +
	`{"feature":"tasks","key":"t:K-1","shape":"task","level":1,"tone":"work","text":"K-1","route":"task/K-1"}`

func TestInstalledRuntimeRunsRepoSidebar(t *testing.T) {
	t.Parallel()

	runtime := installedRuntime(t)

	root, err := filepath.Abs(repotest.RootOf("cmux"))
	if err != nil {
		t.Fatal(err)
	}

	demo, err := demoScene(t.Context(), runtime, root, root, time.Unix(1_700_000_000, 0), patientLimits())
	if err != nil {
		t.Fatal(err)
	}

	snap, err := snapshotOf([]Workspace{
		{ID: "W1", Title: "patrol", Directory: "/p", Description: `{"name":"patrol","beat":1700000000,` + taskBlock + `]}`},
		{ID: "W2", Title: "zsh", Directory: "/p"},
	})
	if err != nil {
		t.Fatal(err)
	}

	live, err := liveScene(t.Context(), runtime, root, root, snap, patientLimits())
	if err != nil {
		t.Fatal(err)
	}

	for name, c := range map[string]struct {
		s    *Scene
		text string
	}{"demo": {demo, "DEMO-101"}, "live": {live, "K-1"}} {
		if !slices.ContainsFunc(texts(c.s), func(s string) bool { return strings.Contains(s, c.text) }) {
			t.Errorf("%s: no %q in %q", name, c.text, texts(c.s))
		}

		if _, err := RenderReplay(c.s, SidebarWidth); err != nil {
			t.Errorf("%s replay: %v", name, err)
		}
	}
}

func TestSidebarFeatureBlocks(t *testing.T) {
	t.Parallel()

	runtime := standIn(t)

	root, err := filepath.Abs(repotest.RootOf("cmux"))
	if err != nil {
		t.Fatal(err)
	}

	const (
		beat  = 1_700_000_000
		tasks = taskBlock + `,{"feature":"tasks","key":"x:chat-1","level":1,"text":"Research chat","route":"task/K-1","workspace":{"id":"W2","mode":"row"}},`
		rest  = `{"feature":"issues","key":"l:steward","shape":"leader","tone":"idle","text":"Issues","route":"issues"},` +
			`{"feature":"reviews","key":"l:inspector","shape":"leader","tone":"idle","text":"Reviews","route":"reviews"},` +
			`{"feature":"reviews","key":"r:41","level":1,"tone":"you","text":"A review","sub":"!1501 svc","status":"new","route":"reviews/41"},`
		local = `{"feature":"alpha","key":"f:alpha:#0","text":"first row","command":"a"},{"feature":"beta","key":"f:beta:#0","text":"second row","command":"b"},` +
			`{"feature":"alpha","key":"f:alpha:#1","text":"third row","level":1,"marks":[{"kind":"count","tone":"you","count":37}],` +
			`"right":[{"text":"right word","tone":"work"}],"sub":"second line","route":"patrol/feature/alpha"}`
		added = `,{"feature":"reviews","key":"pin:1","entry":true,"text":"added reviews","route":"patrol/feature/reviews"},` +
			`{"feature":"tasks","key":"pin:2","entry":true,"text":"added tasks","route":"patrol/feature/tasks"}`
	)

	for _, c := range []struct {
		name, blocks, added string
		drawn, notDrawn     []string
	}{
		{"shown", tasks + rest, "", []string{"Issues", "Tasks", "Reviews", "K-1", "A review", "Research chat"},
			[]string{"chat ws", "Features", "reviews"}},
		{"hidden", `"features":[`, "", []string{"chat ws"},
			[]string{"Issues", "Tasks", "Reviews", "K-1", "A review", "Research chat", "reviews"}},
		{"added", `"features":[` + rest, added, []string{"Features", "added reviews", "added tasks"}, []string{"Tasks", "reviews", "tasks"}},
	} {
		desc := fmt.Sprintf(`{"name":"patrol","beat":%d,"sessions":[{"name":"chat-1","kind":"chat","task":"K-1","workspace":"W2"}],%s%s%s]}`,
			beat, c.blocks, local, c.added)
		snap := &Snapshot{Clock: beat, Workspaces: []map[string]any{
			{fieldID: "W1", "title": "patrol", "directory": "/p", "description": desc},
			{fieldID: "W2", "title": "chat ws", "directory": "/p"},
		}}

		live, lerr := liveScene(t.Context(), runtime, root, root, snap, patientLimits())
		if lerr != nil {
			t.Fatal(lerr)
		}

		got := texts(live)

		for _, want := range append(c.drawn, "alpha", "first row", "third row", "37", "right word", "second line", "beta", "second row") {
			if !slices.Contains(got, want) {
				t.Errorf("%s: no %q in %q", c.name, want, got)
			}
		}

		for _, not := range c.notDrawn {
			if slices.Contains(got, not) {
				t.Errorf("%s: %q drawn in %q", c.name, not, got)
			}
		}

		if a, third, b := slices.Index(got, "alpha"), slices.Index(got, "third row"), slices.Index(got, "beta"); a > third || third > b {
			t.Errorf("%s: rows are not under their feature's header: %q", c.name, got)
		}
	}
}

// A beat older than three beat_every seconds and a margin is a dead patrol; the sidebar reads the interval from the board.
func TestSidebarReadsTheBeatInterval(t *testing.T) {
	t.Parallel()

	runtime := standIn(t)

	root, err := filepath.Abs(repotest.RootOf("cmux"))
	if err != nil {
		t.Fatal(err)
	}

	const beat = 1_700_000_000

	for _, c := range []struct {
		name, board string
		age         int64
		dead        bool
	}{
		{"short interval, 70 s old", `"beat_every":20,`, 70, true},
		{"long interval, 70 s old", `"beat_every":60,`, 70, false},
		{"no interval, 70 s old", ``, 70, false},
		{"no interval, 100 s old", ``, 100, true},
	} {
		desc := fmt.Sprintf(`{"name":"patrol",%s"beat":%d,%s]}`, c.board, beat, taskBlock)
		snap := &Snapshot{Clock: beat + c.age, Workspaces: []map[string]any{{fieldID: "W1", "title": "patrol", "directory": "/p",
			"description": desc, "selected": true}, {fieldID: "W2", "title": "zsh", "directory": "/p"}}}

		live, lerr := liveScene(t.Context(), runtime, root, root, snap, patientLimits())
		if lerr != nil {
			t.Fatal(lerr)
		}

		dead := slices.ContainsFunc(live.Ops, func(op SceneOp) bool { return op.Value == "bolt.slash" })
		if dead != c.dead {
			t.Errorf("%s: dead %v, want %v", c.name, dead, c.dead)
		}
	}
}

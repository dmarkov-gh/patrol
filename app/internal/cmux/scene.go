package cmux

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime/metrics"
	"slices"
	"strings"
	"time"

	"github.com/dop251/goja"
)

// ErrScene matches a sidebar program the isolated engine could not reduce to a still scene.
var ErrScene = errors.New("sidebar scene")

const (
	sceneTimeout   = 5 * time.Second
	sceneMaxBytes  = 4 << 20
	sceneMaxNodes  = 20000
	sceneMaxString = 64 << 10
	sceneMaxStack  = 2000
	sceneMaxCalls  = 200
	sceneMaxHeap   = 256 << 20
	heapPoll       = 20 * time.Millisecond

	opCreate   = "create"
	opUpdate   = "update"
	opChildren = "children"
	opAppend   = "append"
	opRemove   = "remove"
	opRoot     = "root"

	fieldID      = "id"
	keyAutofocus = "autofocus"
	keySystem    = "systemName"
	keyEpoch     = "epoch"
	dataClock    = "clock"

	sceneTypes = "vstack hstack zstack lazyVStack group text image spacer divider circle capsule rectangle roundedRectangle " +
		"progress menu button textfield contextMenu reorderable"
	// sceneKeys are the runtime's chainableProps, the builders' own keys and the layout options patrol.js passes.
	sceneKeys = "font color padding background cornerRadius opacity bold italic monospaced lineLimit spacing size " +
		"width height minWidth maxWidth minHeight maxHeight alignment fill stroke strokeWidth systemName value " +
		"help truncation weight secondary borderColor borderWidth hoverBackground paddingHorizontal paddingVertical " +
		"destructive paddingLeading paddingTrailing paddingTop paddingBottom fixed block layoutPriority marginLeading " +
		"showOnHover hideOnHover dragBackground dragSet rotation fade marquee fixedSize cursor " +
		"text placeholder itemKeys surface autofocus minLength"
	// sceneWiring are the keys that make cmux deliver events; a replay never carries them.
	sceneWiring = "tappable doubleTappable reportsDrag"

	runtimeFromBin = "../CmuxSwiftRenderUI_CmuxSwiftRenderUI.bundle/Contents/Resources/SidebarRuntime.js"
	replayHead     = "\"use strict\";\n__host_applyOps("
	replayTail     = ");\n"
)

var (
	nodeID     = regexp.MustCompile(`^n\d{1,9}$`)
	systemName = regexp.MustCompile(`^[a-z0-9.]{1,100}$`)
)

// SceneOp is one scene op as cmux's runtime hands it to __host_applyOps.
type SceneOp struct {
	Op       string   `json:"op"`
	ID       string   `json:"id"`
	Type     string   `json:"type"`
	Key      string   `json:"key"`
	Child    string   `json:"child"`
	Value    any      `json:"value"`
	Children []string `json:"children"`
}

// Scene is a sidebar's final view tree as checked ops, children before their parents; Root is the top node.
type Scene struct {
	Ops  []SceneOp
	Root string
	host []string
}

// SceneData is one key cmux sets with __setData, its value as JSON.
type SceneData struct {
	Key  string
	JSON []byte
}

type sceneLimits struct {
	timeout            time.Duration
	maxBytes, maxNodes int
	maxHeap            uint64 // heap growth in bytes the run may cause; 0 is no cap
}

func defaultLimits() sceneLimits {
	return sceneLimits{timeout: sceneTimeout, maxBytes: sceneMaxBytes, maxNodes: sceneMaxNodes, maxHeap: sceneMaxHeap}
}

func listed(list, word string) bool {
	return slices.Contains(strings.Fields(list), word)
}

// SidebarRuntimePath is the SidebarRuntime.js of the cmux app the cmux binary on PATH belongs to.
func SidebarRuntimePath() (string, error) {
	bin, err := exec.LookPath("cmux")
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrScene, err)
	}

	if resolved, rerr := filepath.EvalSymlinks(bin); rerr == nil {
		bin = resolved
	}

	path := filepath.Join(filepath.Dir(bin), runtimeFromBin)
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("%w: cmux's sidebar runtime: %w", ErrScene, err)
	}

	return path, nil
}

// DemoScene is the scene of from's cmux/patrol.js on its cmux/demo.js fixture, with the checkout root, at now.
func DemoScene(ctx context.Context, runtime []byte, root, from string, now time.Time) (*Scene, error) {
	return demoScene(ctx, runtime, root, from, now, defaultLimits())
}

func demoScene(ctx context.Context, runtime []byte, root, from string, now time.Time, lim sceneLimits) (*Scene, error) {
	src, err := readCheckout(from, "patrol.js")
	if err != nil {
		return nil, err
	}

	demo, err := readCheckout(from, "demo.js")
	if err != nil {
		return nil, err
	}

	program, err := RenderDemo(root, src, demo)
	if err != nil {
		return nil, err
	}

	clock, err := json.Marshal(map[string]float64{keyEpoch: float64(now.UnixMilli()) / 1000}) //nolint:mnd // ms per s
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrScene, err)
	}

	return evalScene(ctx, runtime, program, []SceneData{{Key: dataClock, JSON: clock}}, lim)
}

// LiveScene is the scene of from's cmux/patrol.js, with the checkout root, on the snapshot's data.
func LiveScene(ctx context.Context, runtime []byte, root, from string, snap *Snapshot) (*Scene, error) {
	return liveScene(ctx, runtime, root, from, snap, defaultLimits())
}

func liveScene(ctx context.Context, runtime []byte, root, from string, snap *Snapshot, lim sceneLimits) (*Scene, error) {
	src, err := readCheckout(from, "patrol.js")
	if err != nil {
		return nil, err
	}

	program, err := RenderSidebar(root, src)
	if err != nil {
		return nil, err
	}

	data := make([]SceneData, 0, 3) //nolint:mnd // clock, groups, workspaces

	for _, d := range []struct {
		key string
		v   any
	}{
		{dataClock, map[string]int64{keyEpoch: snap.Clock}},
		{"groups", []any{}},
		{"workspaces", append([]map[string]any{}, snap.Workspaces...)},
	} {
		b, err := json.Marshal(d.v)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrScene, err)
		}

		data = append(data, SceneData{Key: d.key, JSON: b})
	}

	return evalScene(ctx, runtime, program, data, lim)
}

func readCheckout(from, name string) ([]byte, error) {
	b, err := os.ReadFile(filepath.Join(from, "cmux", name))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrSidebar, err)
	}

	return b, nil
}

// RenderReplay is a sidebar program of patrol's own code that hands cmux the checked scene as one JSON string; a
// width above 0 frames its root at that width.
func RenderReplay(s *Scene, width float64) ([]byte, error) {
	ops := slices.Clone(s.Ops)
	ops = append(ops, SceneOp{Op: opRoot, ID: s.Root})

	if width > 0 {
		ops = append(ops,
			SceneOp{Op: opUpdate, ID: s.Root, Key: "width", Value: width},
			SceneOp{Op: opUpdate, ID: s.Root, Key: "maxWidth", Value: "infinity"},
			SceneOp{Op: opUpdate, ID: s.Root, Key: "alignment", Value: "leading"})
	}

	t := newSceneTree(defaultLimits())
	for i := range ops {
		if err := t.apply(&ops[i]); err != nil {
			return nil, err
		}
	}

	checked, err := t.scene()
	if err != nil {
		return nil, err
	}

	out := make([]map[string]any, 0, len(checked.Ops)+1)
	for i := range checked.Ops {
		out = append(out, opJSON(&checked.Ops[i]))
	}

	out = append(out, opJSON(&SceneOp{Op: opRoot, ID: checked.Root}))

	batch, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrScene, err)
	}

	lit, err := json.Marshal(string(batch))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrScene, err)
	}

	return []byte(replayHead + string(lit) + replayTail), nil
}

// opJSON is the op with only the fields its kind carries, a null value included.
func opJSON(o *SceneOp) map[string]any {
	m := map[string]any{"op": o.Op, fieldID: o.ID}

	switch o.Op {
	case opCreate:
		m["type"] = o.Type
	case opUpdate:
		m["key"], m["value"] = o.Key, o.Value
	case opChildren:
		m["children"] = append([]string{}, o.Children...)
	case opAppend:
		m["child"] = o.Child
	}

	return m
}

// evalScene runs runtime, then program, then sets each data key, in a JS engine with only the language built-ins and
// bridge stubs that record calls, and returns the view tree the program built.
func evalScene(ctx context.Context, runtime, program []byte, data []SceneData, lim sceneLimits) (*Scene, error) {
	s := newSceneVM(lim)

	timer := time.AfterFunc(lim.timeout, func() {
		s.vm.Interrupt(fmt.Errorf("%w: no scene within %s", ErrScene, lim.timeout))
	})
	defer timer.Stop()

	defer watchHeap(s.vm, lim.maxHeap)()

	stop := context.AfterFunc(ctx, func() { s.vm.Interrupt(fmt.Errorf("%w: %w", ErrScene, ctx.Err())) })
	defer stop()

	if err := s.load(runtime, program, data); err != nil {
		return nil, err
	}

	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrScene, err)
	}

	scene, err := s.tree.scene()
	if err != nil {
		return nil, err
	}

	scene.host = s.host

	return scene, nil
}

// watchHeap interrupts vm once the process heap has grown by max bytes since the call; the returned func stops it.
func watchHeap(vm *goja.Runtime, limit uint64) (stop func()) {
	if limit == 0 {
		return func() {}
	}

	sample := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	heap := func() uint64 {
		metrics.Read(sample)

		return sample[0].Value.Uint64()
	}

	base, done := heap(), make(chan struct{})

	go func() {
		tick := time.NewTicker(heapPoll)
		defer tick.Stop()

		for {
			select {
			case <-done:
				return
			case <-tick.C:
				if h := heap(); h > base && h-base > limit {
					vm.Interrupt(fmt.Errorf("%w: heap grew over %d bytes", ErrScene, limit))

					return
				}
			}
		}
	}()

	return func() { close(done) }
}

type sceneVM struct {
	vm    *goja.Runtime
	tree  *sceneTree
	err   error
	host  []string
	bytes int
	max   int
}

func newSceneVM(lim sceneLimits) *sceneVM {
	s := &sceneVM{vm: goja.New(), tree: newSceneTree(lim), max: lim.maxBytes}
	s.vm.SetMaxCallStackSize(sceneMaxStack)

	s.set("__host_applyOps", func(c goja.FunctionCall) goja.Value {
		s.applyOps(c.Argument(0))

		return goja.Undefined()
	})

	for name, kind := range map[string]string{"__host_action": "action", "__host_log": "log", "__host_clipboardWrite": "clipboard"} {
		s.set(name, func(c goja.FunctionCall) goja.Value {
			s.record(kind, c.Argument(0))

			return s.vm.ToValue(false)
		})
	}

	return s
}

func (s *sceneVM) set(name string, fn func(goja.FunctionCall) goja.Value) {
	if err := s.vm.Set(name, fn); err != nil {
		s.fail(fmt.Errorf("%w: %w", ErrScene, err))
	}
}

func (s *sceneVM) applyOps(arg goja.Value) {
	batch, ok := arg.Export().(string)
	if !ok {
		s.fail(fmt.Errorf("%w: an op batch that is not a string", ErrScene))

		return
	}

	s.bytes += len(batch)
	if s.bytes > s.max {
		s.fail(fmt.Errorf("%w: scene over %d bytes", ErrScene, s.max))

		return
	}

	if err := s.tree.batch([]byte(batch)); err != nil {
		s.fail(err)
	}
}

// record keeps the first sceneMaxCalls bridge calls, each clipped.
func (s *sceneVM) record(kind string, arg goja.Value) {
	if len(s.host) >= sceneMaxCalls {
		return
	}

	text, _ := arg.Export().(string)
	s.host = append(s.host, kind+" "+replyText([]byte(text)))
}

// fail keeps the first error and stops the program, which JS cannot catch.
func (s *sceneVM) fail(err error) {
	if s.err == nil {
		s.err = err
	}

	s.vm.Interrupt(err)
}

// load runs the runtime and the program and sets the data, stopping at the first error.
func (s *sceneVM) load(runtime, program []byte, data []SceneData) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%w: engine panic: %v", ErrScene, r)
		}
	}()

	steps := make([]func() error, 0, 2+len(data)) //nolint:mnd // the runtime and the program
	steps = append(steps,
		func() error { return s.run("SidebarRuntime.js", runtime) },
		func() error { return s.run("sidebar.js", program) })

	for _, d := range data {
		steps = append(steps, func() error { return s.call("__setData", d.Key, string(d.JSON)) })
	}

	for _, step := range steps {
		if serr := step(); serr != nil {
			return serr
		}
	}

	return s.err
}

func (s *sceneVM) run(name string, src []byte) error {
	_, err := s.vm.RunScript(name, string(src))

	return s.cause(name, err)
}

func (s *sceneVM) call(name string, args ...string) error {
	fn, ok := goja.AssertFunction(s.vm.Get(name))
	if !ok {
		return fmt.Errorf("%w: %s is not a function", ErrScene, name)
	}

	vals := make([]goja.Value, len(args))
	for i, a := range args {
		vals[i] = s.vm.ToValue(a)
	}

	_, err := fn(goja.Undefined(), vals...)

	return s.cause(name, err)
}

func (s *sceneVM) cause(name string, err error) error {
	if s.err != nil {
		return s.err
	}

	if err == nil {
		return nil
	}

	if ie, ok := errors.AsType[*goja.InterruptedError](err); ok {
		if e, ok := ie.Value().(error); ok {
			return e
		}
	}

	return fmt.Errorf("%w: %s: %s", ErrScene, name, replyText([]byte(err.Error())))
}

type sceneNode struct {
	typ      string
	props    map[string]any
	children []string
	listed   bool
	appended []string
}

type sceneTree struct {
	nodes   map[string]*sceneNode
	root    string
	created int
	max     int
}

func newSceneTree(lim sceneLimits) *sceneTree {
	return &sceneTree{nodes: map[string]*sceneNode{}, max: lim.maxNodes}
}

type rawOp struct {
	Op       string          `json:"op"`
	ID       string          `json:"id"`
	Type     string          `json:"type"`
	Key      string          `json:"key"`
	Value    json.RawMessage `json:"value"`
	Child    string          `json:"child"`
	Children []string        `json:"children"`
}

func (t *sceneTree) batch(b []byte) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()

	var raw []rawOp
	if err := dec.Decode(&raw); err != nil {
		return fmt.Errorf("%w: op batch: %w", ErrScene, err)
	}

	for i := range raw {
		r := &raw[i]

		var v any
		if len(r.Value) > 0 {
			if err := json.Unmarshal(r.Value, &v); err != nil {
				return fmt.Errorf("%w: value of %s: %w", ErrScene, r.ID, err)
			}
		}

		op := SceneOp{Op: r.Op, ID: r.ID, Type: r.Type, Key: r.Key, Child: r.Child, Children: r.Children, Value: v}
		if err := t.apply(&op); err != nil {
			return err
		}
	}

	return nil
}

func checkIDs(ids ...string) error {
	for _, id := range ids {
		if !nodeID.MatchString(id) {
			return fmt.Errorf("%w: node id %q", ErrScene, replyText([]byte(id)))
		}
	}

	return nil
}

func (t *sceneTree) apply(op *SceneOp) error {
	if err := checkIDs(op.ID); err != nil {
		return err
	}

	if op.Op == opCreate {
		return t.create(op)
	}

	n := t.nodes[op.ID]
	if n == nil {
		return fmt.Errorf("%w: %s on unknown node %s", ErrScene, replyText([]byte(op.Op)), op.ID)
	}

	return t.change(n, op)
}

func (t *sceneTree) change(n *sceneNode, op *SceneOp) error {
	switch op.Op {
	case opUpdate:
		return t.update(n, op)
	case opChildren:
		if err := checkIDs(op.Children...); err != nil {
			return err
		}

		n.children, n.listed = slices.Clone(op.Children), true
	case opAppend:
		if err := checkIDs(op.Child); err != nil {
			return err
		}

		n.appended = append(n.appended, op.Child)
	case opRemove:
		delete(t.nodes, op.ID)
	case opRoot:
		t.root = op.ID
	default:
		return fmt.Errorf("%w: unknown op %q", ErrScene, replyText([]byte(op.Op)))
	}

	return nil
}

func (t *sceneTree) create(op *SceneOp) error {
	if !listed(sceneTypes, op.Type) {
		return fmt.Errorf("%w: unknown node type %q", ErrScene, replyText([]byte(op.Type)))
	}

	if t.nodes[op.ID] != nil {
		return fmt.Errorf("%w: node %s created twice", ErrScene, op.ID)
	}

	t.created++
	if t.created > t.max {
		return fmt.Errorf("%w: over %d nodes", ErrScene, t.max)
	}

	n := &sceneNode{typ: op.Type, props: map[string]any{}}
	if op.Type == "textfield" {
		n.props[keyAutofocus] = false
	}

	t.nodes[op.ID] = n

	return nil
}

func (t *sceneTree) update(n *sceneNode, op *SceneOp) error {
	if listed(sceneWiring, op.Key) {
		return nil
	}

	if !listed(sceneKeys, op.Key) {
		return fmt.Errorf("%w: unknown prop key %q", ErrScene, replyText([]byte(op.Key)))
	}

	if op.Key == keyAutofocus {
		n.props[op.Key] = false

		return nil
	}

	switch v := op.Value.(type) {
	case nil, bool, float64:
	case string:
		if len(v) > sceneMaxString {
			return fmt.Errorf("%w: %s of %s over %d bytes", ErrScene, op.Key, op.ID, sceneMaxString)
		}

		if op.Key == keySystem && !systemName.MatchString(v) {
			return fmt.Errorf("%w: image name %q", ErrScene, replyText([]byte(v)))
		}
	default:
		return fmt.Errorf("%w: %s of %s is not a string, bool, number or null", ErrScene, op.Key, op.ID)
	}

	n.props[op.Key] = op.Value

	return nil
}

// scene is the tree under the root as ops, each node once, children first; a removed child is left out.
func (t *sceneTree) scene() (*Scene, error) {
	if t.nodes[t.root] == nil {
		return nil, fmt.Errorf("%w: no root view", ErrScene)
	}

	w := &sceneWalk{tree: t, state: map[string]int{}}
	if err := w.visit(t.root); err != nil {
		return nil, err
	}

	return &Scene{Ops: w.ops, Root: t.root}, nil
}

const (
	walkVisiting = 1 + iota
	walkDone
)

type sceneWalk struct {
	tree  *sceneTree
	state map[string]int
	ops   []SceneOp
}

func (w *sceneWalk) visit(id string) error {
	switch w.state[id] {
	case walkVisiting:
		return fmt.Errorf("%w: node %s contains itself", ErrScene, id)
	case walkDone:
		return fmt.Errorf("%w: node %s has two parents", ErrScene, id)
	}

	w.state[id] = walkVisiting
	n := w.tree.nodes[id]
	kids, extra := w.tree.present(n.children), w.tree.present(n.appended)

	for _, c := range slices.Concat(kids, extra) {
		if err := w.visit(c); err != nil {
			return err
		}
	}

	w.ops = append(w.ops, SceneOp{Op: opCreate, ID: id, Type: n.typ})

	for _, k := range slices.Sorted(maps.Keys(n.props)) {
		w.ops = append(w.ops, SceneOp{Op: opUpdate, ID: id, Key: k, Value: n.props[k]})
	}

	if n.listed {
		w.ops = append(w.ops, SceneOp{Op: opChildren, ID: id, Children: kids})
	}

	for _, c := range extra {
		w.ops = append(w.ops, SceneOp{Op: opAppend, ID: id, Child: c})
	}

	w.state[id] = walkDone

	return nil
}

func (t *sceneTree) present(ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if t.nodes[id] != nil {
			out = append(out, id)
		}
	}

	return out
}

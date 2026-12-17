// Package supervise owns patrol's background goroutines: a tree of nodes whose named tasks a reload lists and drains.
package supervise

import (
	"context"
	"runtime/pprof"
	"slices"
	"strings"
	"sync"
	"time"
)

// Class says what a reload does with a task.
type Class uint8

const (
	// Drain is work a reload waits for, up to its deadline.
	Drain Class = iota
	// Cut is work a reload execs over: it reruns, or the next process adopts it.
	Cut
	// Loop runs until its ctx ends.
	Loop
)

func (c Class) String() string {
	switch c {
	case Drain:
		return "drain"
	case Cut:
		return "cut"
	case Loop:
		return "loop"
	}

	return "?"
}

// Task is a running goroutine of a node; Name holds the path of child nodes below the one listing it.
type Task struct {
	Name  string
	Class Class
	Since time.Time
}

// Node starts and counts named goroutines; the zero value is a root.
type Node struct {
	mu       sync.Mutex
	parent   *Node
	name     string // the name n was adopted under
	tasks    map[uint64]Task
	last     uint64
	names    []string
	children map[string]*Node
	changed  chan struct{} // closed at the next change in the subtree, nil until watched
}

// Go starts fn as a task named name; a nil node starts it untracked, for CLI processes only.
func (n *Node) Go(name string, class Class, fn func()) {
	if n == nil {
		go fn()

		return
	}

	n.mu.Lock()
	if n.tasks == nil {
		n.tasks = map[uint64]Task{}
	}

	n.last++
	id := n.last
	n.tasks[id] = Task{Name: name, Class: class, Since: time.Now()}
	n.mu.Unlock()

	n.notify()

	label, task := setTask, n.path(name)

	go func() {
		defer n.end(id)

		label(task)
		fn()
	}()
}

// setTask labels the calling goroutine and the ones it starts with the pprof label task.
func setTask(task string) {
	pprof.SetGoroutineLabels(pprof.WithLabels(context.Background(), pprof.Labels("task", task)))
}

// Child creates or returns the child node named name.
func (n *Node) Child(name string) *Node {
	n.mu.Lock()
	if c := n.children[name]; c != nil {
		n.mu.Unlock()

		return c
	}
	n.mu.Unlock()

	c := new(Node)
	n.Adopt(name, c)

	return c
}

// Adopt makes child the node named name below n, in place of one adopted before under that name.
func (n *Node) Adopt(name string, child *Node) {
	if n == nil || child == nil {
		return
	}

	child.mu.Lock()
	child.parent = n
	child.name = name
	child.mu.Unlock()

	n.mu.Lock()
	if n.children == nil {
		n.children = map[string]*Node{}
	}

	if n.children[name] == nil {
		n.names = append(n.names, name)
	}

	n.children[name] = child
	n.mu.Unlock()

	n.notify()
}

// Wait waits for the node's own tasks to end.
func (n *Node) Wait() { _ = n.WaitCtx(context.Background()) }

// WaitCtx is Wait bounded by ctx, whose error it returns when a task still runs.
func (n *Node) WaitCtx(ctx context.Context) error {
	for {
		changed := n.watch()

		n.mu.Lock()
		idle := len(n.tasks) == 0
		n.mu.Unlock()

		if idle {
			return nil
		}

		select {
		case <-ctx.Done():
			return ctx.Err() //nolint:wrapcheck // the caller's own ctx
		case <-changed:
		}
	}
}

// Running lists the subtree's tasks, the oldest first.
func (n *Node) Running() []Task {
	if n == nil {
		return nil
	}

	var out []Task

	n.collect("", &out)

	slices.SortStableFunc(out, func(a, b Task) int { return a.Since.Compare(b.Since) })

	return out
}

// Draining names the subtree's Drain tasks and returns a channel closed at the next change in it.
func (n *Node) Draining() (names []string, changed <-chan struct{}) {
	changed = n.watch()

	for _, t := range n.Running() {
		if t.Class == Drain {
			names = append(names, t.Name)
		}
	}

	return names, changed
}

// path joins the names of the nodes from the root down to n with name.
func (n *Node) path(name string) string {
	parts := []string{name}

	for at := n; at != nil; {
		at.mu.Lock()
		own, next := at.name, at.parent
		at.mu.Unlock()

		if own != "" {
			parts = append(parts, own)
		}

		at = next
	}

	slices.Reverse(parts)

	return strings.Join(parts, "/")
}

func (n *Node) end(id uint64) {
	n.mu.Lock()
	delete(n.tasks, id)
	n.mu.Unlock()

	n.notify()
}

// notify closes the watch channels of n and its ancestors.
func (n *Node) notify() {
	for at := n; at != nil; {
		at.mu.Lock()
		if at.changed != nil {
			close(at.changed)
			at.changed = nil
		}

		next := at.parent
		at.mu.Unlock()

		at = next
	}
}

// watch is the channel closed at the next change in the subtree.
func (n *Node) watch() <-chan struct{} {
	n.mu.Lock()
	defer n.mu.Unlock()

	if n.changed == nil {
		n.changed = make(chan struct{})
	}

	return n.changed
}

func (n *Node) collect(prefix string, out *[]Task) {
	n.mu.Lock()

	ids := make([]uint64, 0, len(n.tasks))
	for id := range n.tasks {
		ids = append(ids, id)
	}

	slices.Sort(ids)

	for _, id := range ids {
		t := n.tasks[id]
		t.Name = prefix + t.Name
		*out = append(*out, t)
	}

	names := slices.Clone(n.names)
	children := make([]*Node, len(names))

	for k, name := range names {
		children[k] = n.children[name]
	}
	n.mu.Unlock()

	for k, c := range children {
		c.collect(prefix+names[k]+"/", out)
	}
}

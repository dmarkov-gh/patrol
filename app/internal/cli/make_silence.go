package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"patrol/internal/containers"
	"patrol/internal/gate"
	"patrol/internal/proc"
)

const (
	makeQuietTail  = 4096
	makeQuietLines = 20
	makeQuietWidth = 300
)

var (
	errMakeSilent  = errors.New("stopped for silence")
	errMakeTimeout = errors.New("stopped at its limit")
	errMakeHalted  = errors.New("stopped")
)

var (
	makeURLUserRe = regexp.MustCompile(`://[^/\s"']+@`)
	makeSecretRe  = regexp.MustCompile(`(?i)([\w-]*(?:token|password|secret)[\w-]*=)("[^"]*"|'[^']*'|[^\s"']+)`)
)

// makeQuiet stops a run of target silent for limit, or a long one's stops; run labels the containers rt lists and kills.
type makeQuiet struct {
	target, run string
	limit       time.Duration // how long the run may print nothing
	stopWait    time.Duration // how long stopping it may take
	rt          containers.Runtime
	long        *longRun
	opened      func(path string) // told each new log of runLogged
}

// makeActivity is the time of a run's last output and the end of that output.
type makeActivity struct {
	mu   sync.Mutex
	last time.Time
	tail []byte
}

func (a *makeActivity) note(p []byte) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.last = time.Now()
	a.tail = append(a.tail, p...)
	a.tail = a.tail[max(len(a.tail)-makeQuietTail, 0):]
}

func (a *makeActivity) idle() time.Duration {
	a.mu.Lock()
	defer a.mu.Unlock()

	return time.Since(a.last)
}

func (a *makeActivity) lastLine() string {
	a.mu.Lock()
	defer a.mu.Unlock()

	lines := strings.FieldsFunc(string(a.tail), func(r rune) bool { return r == '\n' || r == '\r' })
	for _, l := range slices.Backward(lines) {
		if s := strings.TrimSpace(l); s != "" {
			return s
		}
	}

	return ""
}

type activityWriter struct {
	to  io.Writer
	act *makeActivity
}

func (w *activityWriter) Write(p []byte) (int, error) {
	w.act.note(p)

	return w.to.Write(p) //nolint:wrapcheck // a pass-through
}

// attached runs argv with env added; a run silent for the limit returns errMakeSilent. Its containers are killed however
// it ends.
func (q *makeQuiet) attached(ctx context.Context, stdout, stderr io.Writer, env, argv []string) error {
	act := &makeActivity{last: time.Now()}

	out := &activityWriter{stdout, act}
	errOut := out

	// One writer for both keeps exec on one pipe, so the log is never written concurrently.
	if stderr != stdout {
		errOut = &activityWriter{stderr, act}
	}

	done := make(chan struct{})
	silent := make(chan error, 1)

	var watch sync.WaitGroup

	err := proc.AttachedWatched(ctx, out, errOut, env, func(pid int) {
		watch.Go(func() { q.watch(ctx, pid, act, done, silent) })
	}, argv[0], argv[1:]...)

	close(done)
	watch.Wait()

	select {
	case serr := <-silent:
		return serr
	default:
		q.reap(ctx, stderr)

		return err
	}
}

// reap kills the containers the ended run left, naming each on w; a failed list is left to the docker feature's sweep.
func (q *makeQuiet) reap(parent context.Context, w io.Writer) {
	ctx, cancel := q.stopContext(parent)
	defer cancel()

	left, err := q.containers(ctx)
	if err != nil {
		return
	}

	for _, c := range left {
		if kerr := q.kill(ctx, c.id); kerr != nil {
			fmt.Fprintf(w, "patrol make: kill container %s: %v\n", c.name, kerr)

			continue
		}

		fmt.Fprintf(w, "patrol make: killed container %s\n", c.name)
	}
}

// stopContext outlives a cancelled run for the time stopping it may take.
func (q *makeQuiet) stopContext(parent context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(parent), cmp.Or(q.stopWait, gate.DefaultMakeStopTimeout))
}

func (q *makeQuiet) watch(ctx context.Context, pid int, act *makeActivity, done <-chan struct{}, silent chan<- error) {
	for {
		if cause := q.stopCause(act); cause != nil {
			silent <- q.stop(ctx, pid, act.lastLine(), cause)

			return
		}

		wait := q.limit - act.idle()
		if q.long != nil {
			wait = min(wait, time.Until(q.long.until), cmp.Or(q.long.every, makeLongBeat))
		}

		select {
		case <-done:
			return
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// stopCause is why the run stops now: its limit passed, halt names a reason or it was silent too long; nil: it goes on.
func (q *makeQuiet) stopCause(act *makeActivity) error {
	if q.long != nil {
		if err := q.long.stopCause(q.target); err != nil {
			return err
		}
	}

	if act.idle() >= q.limit {
		return fmt.Errorf("%w: no output for %s", errMakeSilent, q.limit)
	}

	return nil
}

// stop reports what runs under pid and in the run's containers, then kills both, the host first.
func (q *makeQuiet) stop(parent context.Context, pid int, last string, cause error) error {
	ctx, cancel := q.stopContext(parent)
	defer cancel()

	var failed []string

	note := func(what string, err error) {
		if err != nil {
			failed = append(failed, what+": "+err.Error())
		}
	}

	host, err := proc.CommandLines(ctx, append([]int{pid}, proc.Descendants(pid)...))
	note("list the host processes", err)

	var inside []string

	list, err := q.containers(ctx)
	note("list the containers", err)

	for _, c := range list {
		lines, terr := q.top(ctx, c.id)
		note("read the processes of container "+c.id, terr)

		inside = append(inside, lines...)
	}

	for _, p := range append([]int{pid}, proc.Descendants(pid)...) {
		if kerr := syscall.Kill(p, syscall.SIGKILL); !errors.Is(kerr, syscall.ESRCH) {
			note(fmt.Sprintf("kill process %d", p), kerr)
		}
	}

	list, err = q.containers(ctx)
	note("list the containers to kill", err)

	for _, c := range list {
		note("kill container "+c.id, q.kill(ctx, c.id))
	}

	report := fmt.Sprintf("last output line: %s\nin the containers:%s\non the host:%s",
		quietLine(last), quietList(inside), quietList(host))
	if len(failed) > 0 {
		report += "\nfailed:" + quietList(failed)
	}

	return fmt.Errorf("make %s: %w\n%s", q.target, cause, report)
}

var errNoRuntime = errors.New("no container runtime")

type makeContainer struct{ id, name string }

// containers are the run's running ones.
func (q *makeQuiet) containers(ctx context.Context) ([]makeContainer, error) {
	if q.rt == nil {
		return nil, errNoRuntime
	}

	argv := q.rt.MakeListArgv(q.run)

	out, err := proc.Output(ctx, argv[0], argv[1:]...)
	if err != nil {
		return nil, fmt.Errorf("list: %w", err)
	}

	var list []makeContainer

	for line := range strings.Lines(string(out)) {
		if f := strings.Fields(line); len(f) > 1 {
			list = append(list, makeContainer{id: f[0], name: f[1]})
		}
	}

	return list, nil
}

// top is the process lines of container id, without the header.
func (q *makeQuiet) top(ctx context.Context, id string) ([]string, error) {
	argv := q.rt.TopArgv(id)

	out, err := proc.Output(ctx, argv[0], argv[1:]...)
	if err != nil {
		return nil, fmt.Errorf("top: %w", err)
	}

	lines := strings.Split(strings.TrimSpace(string(out)), "\n")

	return lines[1:], nil
}

func (q *makeQuiet) kill(ctx context.Context, id string) error {
	argv := q.rt.KillArgv(id)

	if _, err := proc.Output(ctx, argv[0], argv[1:]...); err != nil {
		return fmt.Errorf("kill: %w", err)
	}

	return nil
}

// quietLine is s with URL credentials and secret values masked, on one line, cut to makeQuietWidth.
func quietLine(s string) string {
	s = makeURLUserRe.ReplaceAllString(s, "://***@")
	s = makeSecretRe.ReplaceAllString(s, "${1}***")
	s = strings.ReplaceAll(strings.TrimSpace(s), "\n", " ")

	if r := []rune(s); len(r) > makeQuietWidth {
		return string(r[:makeQuietWidth]) + "…"
	}

	return s
}

// quietList is lines as an indented block of at most makeQuietLines masked lines.
func quietList(lines []string) string {
	if len(lines) == 0 {
		return " none listed"
	}

	var b strings.Builder

	for _, l := range lines[:min(len(lines), makeQuietLines)] {
		b.WriteString("\n  " + quietLine(l))
	}

	if more := len(lines) - makeQuietLines; more > 0 {
		fmt.Fprintf(&b, "\n  … and %d more", more)
	}

	return b.String()
}

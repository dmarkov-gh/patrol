package repotest

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	testlogFlag = "test.testlogfile"
	// childWait is how long the child's output may stay open after its exit, held by a process a test left behind.
	childWait = time.Minute
)

var testFunc = regexp.MustCompile(`(?m)^func (Test\w*)\(\w+ \*testing\.T\)`)

// InTwo wraps a TestMain's setup and m.Run: on a run of the whole package a child process of the same binary runs every
// second test and this one the rest. Any flag that narrows, repeats or measures the tests keeps one process.
func InTwo(run func() int) int {
	flag.Parse()

	if !wholeRun() {
		return run()
	}

	// Read before m.Run starts the testlog, so the sources are no cache inputs.
	names, err := testNames()
	if err != nil {
		return failed("list the tests", err)
	}

	if len(names) < 2 { //nolint:mnd // one test for each process
		return run()
	}

	c, err := startChild(everySecond(names))
	if err != nil {
		return failed("start the second half", err)
	}

	defer c.close()

	if err = flag.Set("test.skip", c.pattern); err != nil {
		return failed("skip the second half", err)
	}

	code := run()

	childCode, err := c.wait()
	if err != nil {
		childCode = failed("the second half", err)
	}

	if code != 0 {
		return code
	}

	return childCode
}

func failed(what string, err error) int {
	fmt.Fprintln(os.Stderr, what+":", err)

	return 1
}

// wholeRun is whether the flags are only those go test sets for one parallel run of every test.
func wholeRun() bool {
	whole := flag.NArg() == 0

	flag.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "test.v", "test.timeout", "test.parallel", "test.paniconexit0", testlogFlag:
		case "test.count":
			whole = whole && f.Value.String() == "1"
		default:
			whole = false
		}
	})

	parallel, err := strconv.Atoi(flagValue("test.parallel"))

	return whole && err == nil && parallel > 1
}

func flagValue(name string) string {
	if f := flag.Lookup(name); f != nil {
		return f.Value.String()
	}

	return ""
}

// testNames are the top-level tests of the package in the working dir.
func testNames() ([]string, error) {
	files, err := filepath.Glob("*_test.go")
	if err != nil {
		return nil, fmt.Errorf("glob: %w", err)
	}

	var names []string

	for _, file := range files {
		src, err := os.ReadFile(file)
		if err != nil {
			return nil, fmt.Errorf("read: %w", err)
		}

		for _, m := range testFunc.FindAllSubmatch(src, -1) {
			names = append(names, string(m[1]))
		}
	}

	return names, nil
}

func everySecond(names []string) []string {
	var out []string

	for k, name := range names {
		if k%2 == 1 {
			out = append(out, name)
		}
	}

	return out
}

// child is the process that runs the tests of pattern; testlog is empty when go test asked for none.
type child struct {
	cmd     *exec.Cmd
	out     *heldOutput
	pattern string
	dir     string
	testlog string
}

func startChild(names []string) (*child, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("executable: %w", err)
	}

	dir, err := os.Getwd()
	if err != nil {
		return nil, fmt.Errorf("working dir: %w", err)
	}

	c := &child{out: &heldOutput{out: os.Stdout}, pattern: "^(" + strings.Join(names, "|") + ")$", dir: dir}
	args := slices.Concat(os.Args[1:], []string{"-test.run=" + c.pattern})

	if flagValue(testlogFlag) != "" {
		f, err := os.CreateTemp("", "testlog-")
		if err != nil {
			return nil, fmt.Errorf("testlog: %w", err)
		}

		_ = f.Close()

		c.testlog = f.Name()
		args = append(args, "-"+testlogFlag+"="+c.testlog)
	}

	c.cmd = exec.Command(exe, args...) //nolint:forbidigo,noctx,gosec // this same binary; TestMain has no ctx or proc.Host
	c.cmd.Stdout, c.cmd.Stderr = c.out, c.out
	c.cmd.WaitDelay = childWait

	if err := c.cmd.Start(); err != nil {
		c.close()

		return nil, fmt.Errorf("start: %w", err)
	}

	return c, nil
}

func (c *child) close() {
	if c.testlog != "" {
		_ = os.Remove(c.testlog)
	}
}

// wait prints the child's output, returns its exit code and hands its testlog to go test.
func (c *child) wait() (int, error) {
	// The checks step sends SIGQUIT to every silent test binary: this one lives on to pass the child's stacks through.
	signal.Ignore(syscall.SIGQUIT)

	if err := c.out.release(); err != nil {
		return 0, err
	}

	err := c.cmd.Wait()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() > 0 {
		return exit.ExitCode(), nil
	}

	if err != nil {
		return 0, fmt.Errorf("run: %w", err)
	}

	if c.testlog == "" {
		return 0, nil
	}

	return 0, c.mergeTestlog(flagValue(testlogFlag))
}

// mergeTestlog appends the child's testlog to the one at path: without it go test would cache a pass over changed
// inputs of the child's tests.
func (c *child) mergeTestlog(path string) error {
	log, err := os.ReadFile(c.testlog)
	if err != nil {
		return fmt.Errorf("read the testlog: %w", err)
	}

	_, lines, ok := bytes.Cut(log, []byte("# test log\n"))
	if !ok {
		return errors.New("the testlog has no header")
	}

	own, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read the testlog: %w", err)
	}

	// The child's relative names resolve against the package dir, where go test starts reading too.
	if bytes.Contains(own, []byte("\n"+opChdir+" ")) {
		lines = append([]byte(opChdir+" "+c.dir+"\n"), lines...)
	}

	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return fmt.Errorf("open the testlog: %w", err)
	}

	_, err = f.Write(lines)
	if err = errors.Join(err, f.Close()); err != nil {
		return fmt.Errorf("write the testlog: %w", err)
	}

	return nil
}

// heldOutput buffers what is written until release, then passes it through: test2json cannot read two processes' lines
// mixed.
type heldOutput struct {
	mu   sync.Mutex
	buf  bytes.Buffer
	out  io.Writer
	open bool
}

func (h *heldOutput) Write(p []byte) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	w := h.out
	if !h.open {
		w = &h.buf
	}

	return w.Write(p) //nolint:wrapcheck // the writer it stands for
}

func (h *heldOutput) release() error {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.open = true

	if _, err := h.buf.WriteTo(h.out); err != nil {
		return fmt.Errorf("print the held output: %w", err)
	}

	return nil
}

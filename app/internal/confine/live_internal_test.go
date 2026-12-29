package confine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"patrol/internal/confine/confinetest"
)

const (
	probeEnv = "CONFINE_PROBE"

	opRead    = "read"
	opList    = "list"
	opWrite   = "write"
	opLink    = "link"
	opSymlink = "symlink"
	opListen  = "listen"
	opDial    = "dial"
	opResolve = "resolve"
	opSignal  = "signal"
	opArgs    = "args"

	isOK     = "ok"
	isDenied = "denied"
)

// session.Env is out of reach: session imports confine.
var inSession = os.Getenv("PATROL_SESSION") != ""

// probeOp is one thing a confined probe tries; Want is isOK, isDenied or, for any other failure or none, empty.
type probeOp struct {
	Op   string `json:"op"`
	A    string `json:"a"`
	B    string `json:"b"`
	Want string `json:"want"`
}

// probe tries each op of the JSON list ops and prints what came of them, one per line.
func probe(ops string) int {
	var list []probeOp
	if err := json.Unmarshal([]byte(ops), &list); err != nil {
		fmt.Fprintln(os.Stdout, err)

		return 1
	}

	for _, o := range list {
		err := o.try()

		switch {
		case err == nil:
			fmt.Fprintln(os.Stdout, isOK)
		case errors.Is(err, fs.ErrPermission):
			fmt.Fprintln(os.Stdout, isDenied)
		default:
			fmt.Fprintln(os.Stdout, strings.ReplaceAll(err.Error(), "\n", " "))
		}
	}

	return 0
}

func (o *probeOp) try() error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	switch o.Op {
	case opRead:
		_, err := os.ReadFile(o.A)

		return err
	case opList:
		_, err := os.ReadDir(o.A)

		return err
	case opWrite:
		return os.WriteFile(o.A, []byte("x"), 0o600)
	case opLink:
		return os.Link(o.A, o.B)
	case opSymlink:
		return os.Symlink(o.A, o.B)
	case opListen:
		ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp4", o.A)
		if err == nil {
			err = ln.Close()
		}

		return err
	case opDial:
		c, err := (&net.Dialer{}).DialContext(ctx, o.B, o.A)
		if err == nil {
			err = c.Close()
		}

		return err
	case opResolve:
		_, err := net.DefaultResolver.LookupHost(ctx, o.A)

		return err
	}

	pid, err := strconv.Atoi(o.A)
	if err != nil {
		return err
	}

	if o.Op == opSignal {
		return syscall.Kill(pid, 0)
	}

	_, err = unix.SysctlRaw("kern.procargs2", pid)

	return err
}

// tryConfined runs ops in this test binary confined by b and r and compares what came of each.
func tryConfined(t *testing.T, b *Box, r *Run, ops []probeOp) {
	t.Helper()

	data, err := json.Marshal(ops)
	noErr(t, err)

	self, err := os.Executable()
	noErr(t, err)

	cmd := exec.CommandContext(t.Context(), self)

	cmd.Env = append(os.Environ(), probeEnv+"="+string(data))
	r.Env = append(r.Env, probeEnv)
	noErr(t, b.Wrap(cmd, r))

	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the probe: %v: %s", err, out)
	}

	got := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(got) != len(ops) {
		t.Fatalf("%d answers to %d ops: %s", len(got), len(ops), out)
	}

	for i, o := range ops {
		if o.Want == "" && got[i] == isDenied || o.Want != "" && got[i] != o.Want {
			t.Errorf("%s %s %s: %s, want %s", o.Op, o.A, o.B, got[i], o.Want)
		}
	}
}

func TestLiveFiles(t *testing.T) {
	t.Parallel()
	confinetest.Need(t, inSession)

	dir := realTemp(t)
	at := func(elem ...string) string { return filepath.Join(append([]string{dir}, elem...)...) }

	for _, f := range []string{at("secret", "key"), at("secret", "leaf.pem"), at("rules", "a.env"), at("rules", "a.txt"),
		at("tree", "out", "locked"), at("tree", "beside"), at("tree", "out", "lock", "x"), at("go-build", "x"), at("cache", "x")} {
		write(t, f, "text")
	}

	noErr(t, os.Symlink(at("secret", "key"), at("link")))

	box := &Box{Deny: []string{at("secret")}, DenyExpr: []string{"^" + dir + `/rules/[^/]*\.env(/.*)?$`}}
	run := &Run{Tree: at("tree"), Write: []string{at("tree", "out")}, Lock: []string{at("tree", "out", "lock"), at("tree", "out", "locked")},
		Read: []string{at("secret", "leaf.pem")}, Cache: at("cache"), Tmp: at("tmp")}

	tryConfined(t, box, run, []probeOp{
		{opRead, at("secret", "key"), "", isDenied},
		{opRead, at("link"), "", isDenied},
		{opRead, "/System/Volumes/Data" + at("secret", "key"), "", isDenied},
		{opLink, at("secret", "key"), at("tree", "out", "hard"), isDenied},
		{opList, at("secret"), "", isDenied},
		{opRead, at("secret", "leaf.pem"), "", isOK},
		{opRead, at("rules", "a.env"), "", isDenied},
		{opRead, at("rules", "a.txt"), "", isOK},
		{opWrite, at("tree", "out", "new"), "", isOK},
		{opWrite, at("tmp", "new"), "", isOK},
		{opWrite, at("cache", "new"), "", isOK},
		{opWrite, at("tree", "beside"), "", isDenied},
		{opWrite, at("tree", "new"), "", isDenied},
		{opWrite, at("tree", "out", "locked"), "", isDenied},
		{opWrite, at("tree", "out", "lock", "new"), "", isDenied},
		{opWrite, at("go-build", "x"), "", isDenied},
		{opSymlink, at("tree", "beside"), at("tree", "out", "escape"), isOK},
		{opWrite, at("tree", "out", "escape"), "", isDenied},
	})
}

func TestLiveNetwork(t *testing.T) {
	t.Parallel()
	confinetest.Need(t, inSession)

	serve := func(network, addr string) string {
		t.Helper()

		ln, err := (&net.ListenConfig{}).Listen(t.Context(), network, addr)
		noErr(t, err)
		t.Cleanup(func() { _ = ln.Close() })

		return ln.Addr().String()
	}
	port := func(addr string) int {
		_, p, err := net.SplitHostPort(addr)
		noErr(t, err)

		n, err := strconv.Atoi(p)
		noErr(t, err)

		return n
	}

	short, err := os.MkdirTemp("", "cf") //nolint:usetesting // t.TempDir's path is too long for a socket
	noErr(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(short) })

	preview, page := serve("tcp4", "127.0.0.1:0"), serve("tcp4", "127.0.0.1:0")
	sock := serve("unix", filepath.Join(short, "s"))

	free, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp4", "127.0.0.1:0")
	noErr(t, err)

	own := free.Addr().String()
	noErr(t, free.Close())

	const (
		far      = "192.0.2.1"
		registry = "registry.npmjs.org"
	)

	tmp := filepath.Join(realTemp(t), "tmp")

	tryConfined(t, &Box{}, &Run{Tmp: tmp, Listen: []int{port(own)}, Dial: []int{port(preview)}}, []probeOp{
		{opListen, own, "", isOK},
		{opListen, "127.0.0.1:0", "", isDenied},
		// The localhost of a bind rule covers the wildcard address of its port, and of no other.
		{opListen, "0.0.0.0:" + strconv.Itoa(port(own)), "", isOK},
		{opListen, "0.0.0.0:0", "", isDenied},
		{opDial, preview, "tcp", isOK},
		{opDial, page, "tcp", isDenied},
		{opDial, sock, "unix", isDenied},
		{opDial, far + ":443", "tcp", isDenied},
		{opDial, far + ":80", "tcp", isDenied},
	})

	ops := []probeOp{
		{opListen, own, "", isDenied},
		{opDial, page, "tcp", isDenied},
		{opDial, sock, "unix", isDenied},
		{opDial, far + ":80", "tcp", isDenied},
		// No host answers there: the connect is let out and fails on its own.
		{opDial, far + ":443", "tcp", ""},
	}

	if _, lerr := net.DefaultResolver.LookupHost(t.Context(), registry); lerr == nil {
		ops = append(ops, probeOp{opResolve, registry, "", isOK})
	}

	tryConfined(t, &Box{}, &Run{Tmp: tmp, Registry: true}, ops)
}

func TestLiveNoEscape(t *testing.T) {
	t.Parallel()
	confinetest.Need(t, inSession)

	dir := realTemp(t)
	mark := filepath.Join(dir, "mark")
	app := filepath.Join(dir, "Probe.app")
	label := "patrol.confine.test." + strconv.Itoa(os.Getpid())
	run := &Run{Tmp: filepath.Join(dir, "tmp")}

	write(t, filepath.Join(app, "Contents", "Info.plist"), `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>CFBundleExecutable</key><string>probe</string>
<key>CFBundleIdentifier</key><string>`+label+`</string></dict></plist>
`)
	write(t, filepath.Join(app, "Contents", "MacOS", "probe"), "#!/bin/sh\ntouch '"+mark+"'\n")
	noErr(t, os.Chmod(filepath.Join(app, "Contents", "MacOS", "probe"), 0o700))

	for _, argv := range [][]string{
		{"/usr/bin/open", "-g", app},
		{"/usr/bin/osascript", "-e", `tell application "System Events" to do shell script "touch '` + mark + `'"`},
		{"/bin/launchctl", "submit", "-l", label, "--", "/usr/bin/touch", mark},
	} {
		cmd := exec.CommandContext(t.Context(), argv[0], argv[1:]...)
		noErr(t, (&Box{}).Wrap(cmd, run))

		if out, err := cmd.CombinedOutput(); err == nil && argv[1] != "submit" {
			t.Errorf("%s succeeded: %s", argv[0], out)
		}
	}

	if out, err := exec.CommandContext(t.Context(), "/bin/launchctl", "list", label).CombinedOutput(); err == nil {
		_ = exec.CommandContext(t.Context(), "/bin/launchctl", "remove", label).Run()

		t.Errorf("launchd took the job: %s", out)
	}

	other := exec.CommandContext(t.Context(), "/bin/sleep", "60")
	noErr(t, other.Start())

	t.Cleanup(func() {
		_ = other.Process.Kill()
		_ = other.Wait()
	})

	if _, err := unix.SysctlRaw("kern.procargs2", other.Process.Pid); err != nil {
		t.Fatalf("the argv does not read outside the sandbox either: %v", err)
	}

	pid := strconv.Itoa(other.Process.Pid)
	tryConfined(t, &Box{}, run, []probeOp{{opSignal, pid, "", isDenied}, {opArgs, pid, "", isDenied}})

	if _, err := os.Stat(mark); err == nil {
		t.Error("a program ran outside the sandbox")
	}
}

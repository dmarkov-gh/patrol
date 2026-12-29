package preview

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"patrol/internal/confine"
	"patrol/internal/confine/confinetest"
	"patrol/internal/proc"
	"patrol/internal/repotest"
	"patrol/internal/sandboxset"
	"patrol/internal/session"
	"patrol/internal/testkit"
)

// inSession is read before a test changes the env.
var inSession = os.Getenv(session.Env) != ""

func freePort(t *testing.T) int {
	t.Helper()

	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	noErr(t, err)

	defer ln.Close()

	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("address %v", ln.Addr())
	}

	return addr.Port
}

func put(t *testing.T, path, text string) {
	t.Helper()

	noErr(t, os.MkdirAll(filepath.Dir(path), 0o755))
	noErr(t, os.WriteFile(path, []byte(text), 0o600))
}

// laneHost is a host with the worktrees of an issue and a sketch and wrap as their sandbox, the real one when nil.
func laneHost(t *testing.T, wrap func(*exec.Cmd, *confine.Run) error) *Host {
	t.Helper()

	// npm refuses the lock of a dir it reaches through a link, as macOS's temp dir is.
	root, err := filepath.EvalSymlinks(t.TempDir())
	noErr(t, err)

	s := newHost(t, root)
	addLaneWorktree(t, s.paths.Work, "i1", "s7")
	s.SetPages("127.0.0.1", "127.0.0.1:"+strconv.Itoa(freePort(t)), func(addr string, n int) string { return addr + ":" + strconv.Itoa(n) })
	s.compile = func(context.Context, string, string) error { return nil }
	s.wrap = wrap

	return s
}

// errOf is the error of f alone.
func errOf[T any](f func() (T, error)) error {
	_, err := f()

	return err
}

// wantRights compares got with want, whose Write is relative to tree, and checks that every lock of tree is in got.
func wantRights(t *testing.T, name, tree string, got, want *confine.Run) {
	t.Helper()

	for i, w := range want.Write {
		want.Write[i] = filepath.Join(tree, w)
	}

	if got.Tree != tree || !slices.Equal(got.Write, want.Write) || !slices.Equal(got.Listen, want.Listen) ||
		!slices.Equal(got.Dial, want.Dial) || !slices.Equal(got.Read, want.Read) ||
		got.Registry != want.Registry || got.Watch != want.Watch || (got.Cache != "") != want.Registry {
		t.Errorf("%s: rights %+v, want %+v", name, got, want)
	}

	locks := sandboxset.UILockFiles(filepath.Join(tree, "ui"))
	for _, f := range sandboxset.TreeLocks() {
		locks = append(locks, filepath.Join(tree, f))
	}

	for _, f := range locks {
		if !slices.Contains(got.Lock, f) {
			t.Errorf("%s: %s is not locked", name, f)
		}
	}
}

// Each command that runs a lane's code asks for its rights and nothing starts once they are refused.
func TestLaneRights(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	refusal := errors.New("no sandbox")

	var (
		got    *confine.Run
		args   []string
		refuse string
	)

	s := laneHost(t, func(cmd *exec.Cmd, run *confine.Run) error {
		if refuse != "" && confine.Name(cmd) != refuse {
			return nil
		}

		got, args = run, cmd.Args

		return refusal
	})
	ctx := testkit.FakeBin(t.Context(), t, "npm", "#!/bin/sh\nexit 0\n")
	devPort, err := portOf(s.devAddr)
	noErr(t, err)

	modules, dist := "ui/node_modules", distDir

	for _, lane := range []string{"i1", "s7"} {
		tree := s.Worktree(lane)
		ui := filepath.Join(tree, "ui")
		put(t, filepath.Join(ui, "node_modules", ".bin", "vite"), "")

		page, err := lanePage(s, lane)
		noErr(t, err)

		dump, err := lanePageAt(s, lane, DumpPreviewPort)
		noErr(t, err)

		live, binary, err := s.LivePageAddr(lane)
		noErr(t, err)
		noErr(t, os.MkdirAll(filepath.Join(tree, "bin"), 0o755))

		part := func(start func(context.Context, string, string, string, *os.File) (*liveChild, error)) func() error {
			return func() error {
				put(t, filepath.Join(tree, "bin", liveBinName+".new"), "")

				return errOf(func() (*liveChild, error) { return start(ctx, tree, binary, live, nil) })
			}
		}

		port := func(addr string) []int {
			n, perr := portOf(addr)
			noErr(t, perr)

			return []int{n}
		}

		for _, c := range []struct {
			name, refuse, log string
			start             func() error
			want              confine.Run
		}{
			{
				name: "npm ci", start: func() error { return errOf(func() (*exec.Cmd, error) { return s.InstallCmd(ctx, ui) }) },
				want: confine.Run{Write: []string{modules}, Registry: true},
			},
			{
				name: "bundle", start: func() error { return errOf(func() (string, error) { return s.npmBundle(ctx, ui, nil) }) },
				want: confine.Run{Write: []string{modules, dist}},
			},
			{
				name: "vite", refuse: "npm", start: func() error { return s.Preview(ctx, lane, true) },
				want: confine.Run{Write: []string{modules}, Listen: []int{devPort}, Dial: port(page), Watch: true},
			},
			{
				name: "preview", log: laneLog(s.paths.Work, lane),
				start: func() error { return errOf(func() (string, error) { return s.StartStepPreview(ctx, lane) }) },
				want:  confine.Run{Listen: port(page), Read: []string{previewEpoch(s.paths.Work)}},
			},
			{
				name: "dump preview", log: dumpLog(s.paths.Work, lane),
				start: func() error {
					return errOf(func() (string, error) { return s.StartDumpPreview(ctx, lane, "/d/dump.json") })
				},
				want: confine.Run{Listen: port(dump), Read: []string{previewEpoch(s.paths.Work)}},
			},
			{
				name: "live vite", start: part(s.startVite),
				want: confine.Run{Write: []string{modules}, Listen: port(live), Dial: port(binary), Watch: true},
			},
			{
				name: "live binary", start: part(s.startBinary),
				want: confine.Run{Listen: port(binary), Read: []string{previewEpoch(s.paths.Work)}},
			},
		} {
			got, refuse = nil, c.refuse

			if err := c.start(); !errors.Is(err, refusal) {
				t.Errorf("%s %s: %v, want the refusal", lane, c.name, err)
			}

			if got == nil {
				t.Errorf("%s %s: not confined", lane, c.name)

				continue
			}

			if c.log != "" && !strings.Contains(readFile(c.log), refusal.Error()) {
				t.Errorf("%s %s: the log %q lacks the refusal", lane, c.name, readFile(c.log))
			}

			wantRights(t, lane+" "+c.name, tree, got, &c.want)

			if c.want.Registry && (!slices.Contains(args, "--allow-git=none") || !slices.Contains(args, "--git=/usr/bin/false")) {
				t.Errorf("%s %s: %q lets the lane's .npmrc name a git to run", lane, c.name, args)
			}
		}
	}

	got, refuse = nil, ""

	for _, ui := range []string{filepath.Join(s.paths.Root, "ui"), filepath.Join(s.paths.Work, "issues", "build", "ui")} {
		_, err := s.InstallCmd(ctx, ui)
		noErr(t, err)

		_, err = s.npmBundle(ctx, ui, nil)
		noErr(t, err)
	}

	// The base page is a build of main; this one exits at once.
	if _, err := s.StartBasePreview(ctx, "i1", "abc", "/usr/bin/false"); err == nil {
		t.Error("false served a page")
	}

	if got != nil {
		t.Errorf("main's code is confined: %+v", got)
	}
}

func TestBuildPreviewRefusesLinkedBin(t *testing.T) {
	t.Parallel()

	for _, link := range []string{"bin", filepath.Join("bin", "patrol"), distDir} {
		s := laneHost(t, nil)
		compiled := false
		s.compile = func(context.Context, string, string) error {
			compiled = true

			return nil
		}

		path := filepath.Join(s.Worktree("i1"), link)
		noErr(t, os.MkdirAll(filepath.Dir(path), 0o755))
		noErr(t, os.Symlink(t.TempDir(), path))

		if err := s.BuildPreview(t.Context(), "i1"); !errors.Is(err, ErrLane) || compiled {
			t.Errorf("%s: %v, compiled %t; want it refused before the build", link, err, compiled)
		}
	}
}

// A small vite page is installed, bundled and served inside the real sandbox.
func TestLiveConfinedPage(t *testing.T) {
	confinetest.Need(t, inSession)

	modules := repotest.Path("ui", "node_modules")
	if _, err := os.Stat(filepath.Join(modules, ".bin", "vite")); err != nil {
		t.Skip("ui/node_modules is not installed")
	}

	t.Setenv("HOME", t.TempDir())

	ctx := t.Context()
	s := laneHost(t, nil)
	tree := s.Worktree("i1")
	ui := filepath.Join(tree, "ui")

	put(t, filepath.Join(ui, "package.json"),
		`{"name":"page","version":"1.0.0","private":true,"type":"module","scripts":{"dev":"vite","bundle":"vite build"}}`)
	put(t, filepath.Join(ui, "package-lock.json"),
		`{"name":"page","version":"1.0.0","lockfileVersion":3,"requires":true,"packages":{"":{"name":"page","version":"1.0.0"}}}`)
	put(t, filepath.Join(ui, "vite.config.js"), `export default {
  base: '/patrol/',
  build: { outDir: '../`+distDir+`', emptyOutDir: true },
  server: { proxy: { '/patrol/api': process.env.PATROL_URL } },
}
`)
	put(t, filepath.Join(ui, "index.html"), `<html><body><script type="module" src="/src/main.js"></script></body></html>`)
	put(t, filepath.Join(ui, "src", "main.js"), "document.title = 'first'\n")
	// A worktree has the parent of dist, which the bundle may not make.
	noErr(t, os.MkdirAll(filepath.Dir(filepath.Join(tree, distDir)), 0o755))

	noErr(t, s.npmCI(ctx, ui))
	noErr(t, os.RemoveAll(filepath.Join(ui, "node_modules")))

	if _, err := proc.Output(ctx, "cp", "-Rc", modules, filepath.Join(ui, "node_modules")); err != nil {
		t.Fatal(err)
	}

	if out, err := s.npmBundle(ctx, ui, nil); err != nil {
		t.Fatalf("bundle: %v: %s", err, out)
	}

	if !exists(filepath.Join(tree, distDir, "index.html")) {
		t.Error("the bundle wrote no page")
	}

	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "from the preview") }))
	t.Cleanup(api.Close)

	addr := api.Listener.Addr().String()
	page := "[::1]:" + strconv.Itoa(freePort(t))
	vite := previewCmds(ctx, "/usr/bin/true", tree, nil, true, 0, addr, page, "")[1]
	noErr(t, s.confineVite(vite, tree, page, addr))

	log := filepath.Join(t.TempDir(), "vite.log")
	noErr(t, startDetached(vite, log))

	exited := make(chan struct{})

	go func() {
		_ = vite.Wait()

		close(exited)
	}()

	t.Cleanup(func() { _ = syscall.Kill(-vite.Process.Pid, syscall.SIGKILL); <-exited })

	serves := func(path, want string, each func()) {
		t.Helper()

		limit := time.Now().Add(testkit.Bound(30 * time.Second))

		testkit.Eventually(t, path+" serves "+want, func() bool {
			select {
			case <-exited:
				t.Fatalf("vite exited: %s", readFile(log))
			default:
			}

			each()

			if time.Now().After(limit) {
				t.Fatalf("%s never had %q: %s", path, want, readFile(log))
			}

			return strings.Contains(get(ctx, "http://"+page+path), want)
		})
	}

	same := func() {}

	serves("/patrol/", "main.js", same)
	serves("/patrol/api/x", "from the preview", same)
	serves("/patrol/src/main.js", "first", same)

	if got := get(ctx, "http://"+strings.Replace(page, "[::1]", "127.0.0.1", 1)+"/patrol/"); got != "" {
		t.Errorf("vite answers on 127.0.0.1 too: %q; want [::1] alone", got)
	}

	// The watcher starts after the page serves and misses an edit before that.
	serves("/patrol/src/main.js", "second", func() { put(t, filepath.Join(ui, "src", "main.js"), "document.title = 'second'\n") })
}

// get is the body at url, empty while nothing answers.
func get(ctx context.Context, url string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return ""
	}

	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return ""
	}

	defer res.Body.Close()

	var b bytes.Buffer

	_, _ = b.ReadFrom(res.Body)

	return b.String()
}

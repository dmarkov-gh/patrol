package preview

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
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
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/testkit"
)

// The test binary plays the processes of a live page: the supervisor, npm with vite and the fixture binary.
const (
	liveRoleEnv = "PATROL_TEST_LIVE_ROLE"
	liveBaseEnv = "PATROL_TEST_LIVE_BASE"
	liveSaysEnv = "PATROL_TEST_LIVE_SAYS"
)

func playLive(role string) int {
	switch role {
	case "supervisor":
		root, _ := os.Getwd()
		base, _ := strconv.Atoi(os.Getenv(liveBaseEnv))
		s := liveHost(root, base)

		lane := "i1"
		if slices.Contains(os.Args, "i2") {
			lane = "i2"
		}

		if err := s.ServeLive(context.Background(), lane); err != nil {
			fmt.Fprintln(os.Stderr, "patrol: "+err.Error())

			return 1
		}

		return 0
	case "vite":
		host, port := os.Args[slices.Index(os.Args, "--host")+1], os.Args[slices.Index(os.Args, "--port")+1]

		return answer(net.JoinHostPort(host, port), strings.Join([]string{"vite", strconv.Itoa(os.Getpid()),
			os.Getenv(urlEnv), os.Getenv(devOriginEnv)}, " "))
	default:
		return answer(os.Args[len(os.Args)-1], "binary "+os.Getenv(liveSaysEnv)+" "+strconv.FormatBool(slices.Contains(os.Args, "--dump")))
	}
}

func answer(addr, text string) int {
	srv := &http.Server{Addr: addr, ReadHeaderTimeout: time.Minute, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, html.EscapeString(text))
	})}
	fmt.Fprintln(os.Stderr, srv.ListenAndServe())

	return 1
}

// liveHost is a host whose sandbox is off and whose builds write a script that answers with the text of app/main.go.
func liveHost(root string, base int) *Host {
	s := New(&paths.Paths{Root: root, Work: filepath.Join(root, "_work")}, nil, nil)
	s.SetPages("127.0.0.1", "127.0.0.1:1", func(addr string, n int) string { return addr + ":" + strconv.Itoa(base+n) })
	s.wrap = func(*exec.Cmd, *confine.Run) error { return nil }
	s.livePoll = 100 * time.Millisecond
	s.compile = func(_ context.Context, wt, bin string) error {
		says := strings.TrimSpace(readFile(filepath.Join(wt, "app", "main.go")))
		if says == "broken" {
			return errors.New("does not compile")
		}

		return os.WriteFile(bin, []byte(playScript("binary", liveSaysEnv+"="+says)), 0o700)
	}
	s.group = func(_ context.Context, pgid int) ([]proc.GroupProc, error) {
		return []proc.GroupProc{{PID: pgid, Command: "npm --prefix " + root + "/_work/issues/lanes/i1/ui"},
			{PID: pgid, Command: "npm --prefix " + root + "/_work/issues/lanes/i2/ui"}}, nil
	}

	return s
}

func playScript(role string, env ...string) string {
	self, _ := os.Executable()

	return "#!/bin/sh\nexec env " + liveRoleEnv + "=" + role + " " + strings.Join(env, " ") + " " + self + " \"$@\"\n"
}

// liveFixture is a liveHost with the worktrees of i1 and i2, its live pages run by copies of the test binary. Tests
// that run at once take different slots, 0 to 3, else their ports overlap.
func liveFixture(t *testing.T, slot int) *Host {
	t.Helper()

	root := t.TempDir()
	base := 2000 + os.Getpid()%200*160 + slot*40
	s := liveHost(root, base)

	for _, lane := range []string{"i1", "i2"} {
		addLaneWorktree(t, s.paths.Work, lane)
		put(t, filepath.Join(s.Worktree(lane), "ui", "node_modules", ".bin", "vite"), "")
		put(t, filepath.Join(s.Worktree(lane), "app", "main.go"), "first")
		noErr(t, os.MkdirAll(filepath.Join(s.Worktree(lane), "bin"), 0o755))
	}

	bin := t.TempDir()
	noErr(t, os.WriteFile(filepath.Join(bin, "npm"), []byte(playScript("vite")), 0o700))

	s.exe = filepath.Join(bin, "patrol")
	noErr(t, os.WriteFile(s.exe, []byte(playScript("supervisor", `PATH="`+bin+`:$PATH"`,
		liveBaseEnv+"="+strconv.Itoa(base))), 0o700))

	t.Cleanup(func() {
		for _, lane := range []string{"i1", "i2"} {
			if err := s.StopLivePage(context.WithoutCancel(t.Context()), lane); err != nil {
				t.Errorf("stop the live page of %s: %v", lane, err)
			}
		}
	})

	return s
}

func startLivePage(t *testing.T, s *Host, lane string) string {
	t.Helper()

	url, err := s.StartLivePage(t.Context(), lane)
	if err != nil {
		t.Fatalf("live page of %s: %v; log: %s", lane, err, readFile(liveLog(s.paths.Work, lane)))
	}

	return url
}

func TestLivePageLifecycle(t *testing.T) {
	t.Parallel()

	s := liveFixture(t, 0)
	ctx, work := t.Context(), s.paths.Work

	if got := s.LivePage("i1"); got != "" {
		t.Errorf("before the start: %q", got)
	}

	one, two := startLivePage(t, s, "i1"), startLivePage(t, s, "i2")
	if one == two || !strings.HasPrefix(one, "http://[::1]:") || !strings.HasSuffix(one, "/patrol/") {
		t.Errorf("pages at %q and %q, want one on [::1] each", one, two)
	}

	said := get(ctx, one)

	noErr(t, s.StopLane(ctx, "i1", io.Discard))
	noErr(t, LaneHost{Work: work}.EndPreview(ctx, "i1"))

	base, err := strconv.Atoi(strings.TrimPrefix(s.at("", 0), ":"))
	noErr(t, err)

	reloaded := liveHost(s.paths.Root, base)
	reloaded.exe = "/usr/bin/false"

	if got := startLivePage(t, reloaded, "i1"); got != one || said == "" || get(ctx, one) != said {
		t.Errorf("after a reload the page is %q, saying %q; want the same vite at %q", got, get(ctx, one), one)
	}

	if got, err := reloaded.StartDevPreview(ctx, "i1"); err != nil || got != one {
		t.Errorf("a sketch's page is %q, %v; want the live one", got, err)
	}

	if len(LivePreviews(work)) != 2 {
		t.Errorf("held previews %v, want both live pages", LivePreviews(work))
	}

	if err := (LaneHost{Work: work, group: s.group}).DropPreview(ctx, "i1"); err != nil {
		t.Fatal(err)
	}

	if s.LivePage("i1") != "" || get(ctx, one) != "" || exists(liveLog(work, "i1")) || exists(liveLock(work, "i1")) {
		t.Error("the live page or its files outlived the lane")
	}

	if got := readFile(lanePorts(work)); got != "i2 1\n" {
		t.Errorf("ports file %q, want only i2's line", got)
	}
}

func TestLivePageSwapsBinary(t *testing.T) {
	t.Parallel()

	s := liveFixture(t, 1)
	ctx, main := t.Context(), filepath.Join(s.Worktree("i1"), "app", "main.go")
	page := startLivePage(t, s, "i1")

	_, binary, err := s.LivePageAddr("i1")
	noErr(t, err)

	vite := get(ctx, page)
	serves := func(want string) {
		t.Helper()

		testkit.Eventually(t, "the binary says "+want, func() bool { return get(ctx, "http://"+binary+"/x") == "binary "+want+" false" })
	}

	serves("first")
	put(t, main, "second")
	serves("second")
	put(t, main, "broken")
	testkit.Eventually(t, "the log names the failed build", func() bool {
		return strings.Contains(readFile(liveLog(s.paths.Work, "i1")), "does not compile")
	})
	serves("second")
	put(t, main, "third")
	serves("third")

	if got := get(ctx, page); got != vite || s.LivePage("i1") != page {
		t.Errorf("vite answers %q at %q, want the process that said %q", got, s.LivePage("i1"), vite)
	}
}

func TestLivePageStopsAfterKilledSupervisor(t *testing.T) {
	t.Parallel()

	s := liveFixture(t, 2)
	ctx := t.Context()
	page := startLivePage(t, s, "i1")

	_, binary, err := s.LivePageAddr("i1")
	noErr(t, err)

	path := liveLock(s.paths.Work, "i1")
	_, pid := readHolder(path)
	noErr(t, syscall.Kill(pid, syscall.SIGKILL))
	testkit.Eventually(t, "a page without its supervisor counts as down", func() bool { return s.LivePage("i1") == "" })

	if !previewHeld(path) || get(ctx, page) == "" {
		t.Fatal("vite ended with its supervisor; the test checks nothing")
	}

	noErr(t, s.StopLivePage(ctx, "i1"))

	if previewHeld(path) || get(ctx, page) != "" || get(ctx, "http://"+binary+"/") != "" {
		t.Error("vite, the binary or the lock stayed")
	}
}

func TestLivePageAddresses(t *testing.T) {
	t.Parallel()

	taken := map[int]string{0: "page", 2: "dev", PageViewPort: "view", BasePreviewPort - 1: "main dump",
		LandedPreviewPort: "landed", LandedPreviewPort + 1: "landed"}
	for n := range LanePreviewPorts {
		taken[LanePreviewPort+n], taken[DumpPreviewPort+n], taken[BasePreviewPort+n] = "lane", "dump", "base"
	}

	work := t.TempDir()
	s := New(&paths.Paths{Root: work, Work: work}, nil, nil)

	for n := range LanePreviewPorts {
		lane := "i" + strconv.Itoa(n)
		addLaneWorktree(t, work, lane)

		for _, host := range []string{"127.0.0.1", "localhost", "0.0.0.0", ""} {
			s.SetPages(host, "", func(addr string, n int) string { return addr + ":" + strconv.Itoa(n) })

			page, binary, err := s.LivePageAddr(lane)
			noErr(t, err)

			if page != fmt.Sprintf("[::1]:%d", LivePagePort+n) || binary != fmt.Sprintf("127.0.0.1:%d", LiveBinaryPort+n) {
				t.Errorf("page host %q: live page at %s over %s", host, page, binary)
			}
		}

		for _, port := range []int{LivePagePort + n, LiveBinaryPort + n} {
			if taken[port] != "" {
				t.Errorf("live port %d is the %s port", port, taken[port])
			}

			taken[port] = "live"
		}
	}

	live := liveFixture(t, 3)

	page, binary, err := live.LivePageAddr("i1")
	noErr(t, err)

	for _, addrs := range [][2]string{{"0.0.0.0:1", binary}, {page, "[::]:1"}, {page, ":1"}, {page, "192.0.2.1:1"}} {
		if err := live.serveLive(t.Context(), "i1", addrs[0], addrs[1]); !errors.Is(err, errLiveHost) || exists(liveLock(live.paths.Work, "i1")) {
			t.Errorf("%v: %v, want it refused before the start", addrs, err)
		}
	}

	got := strings.Fields(get(t.Context(), startLivePage(t, live, "i1")))
	if len(got) != 4 || got[2] != "http://"+binary || got[3] != "http://"+page {
		t.Errorf("vite has %v, want PATROL_URL %s and PATROL_DEV_ORIGIN %s", got, binary, page)
	}
}

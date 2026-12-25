package preview

import (
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"patrol/internal/testkit"
)

func TestLandedPagesKeepTheirSlots(t *testing.T) {
	t.Parallel()

	s, ctx := newHost(t, t.TempDir()), t.Context()
	work := s.paths.Work
	s.SetPreviewTimes(time.Minute, testkit.Bound(time.Minute))
	s.SetPages("127.0.0.1", "", func(addr string, n int) string { return addr + ":" + strconv.Itoa(n) })

	self, err := os.Executable()
	noErr(t, err)

	s.ps = fakePs(self, "patrol preview --for 1m0s")

	bin := filepath.Join(t.TempDir(), "patrol-base")
	noErr(t, os.WriteFile(bin, []byte("#!/bin/sh\nfor a; do :; done\necho \"http://$a/patrol\"\nexec sleep 60\n"), 0o700))

	t.Cleanup(func() {
		for pid := range LivePreviews(work) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})

	ports := map[int]bool{}

	for _, slot := range landedSlots() {
		url, serr := s.StartLandedPage(ctx, slot, bin, time.Minute)
		noErr(t, serr)

		port, perr := strconv.Atoi(strings.TrimSuffix(url[strings.LastIndex(url, ":")+1:], "/patrol"))
		noErr(t, perr)

		if port < BasePreviewPort+LanePreviewPorts || port >= PageViewPort || ports[port] {
			t.Errorf("%s serves on port offset %d, want one of its own between the base pages and the page view", slot, port)
		}

		ports[port] = true
	}

	noErr(t, StopBeside(ctx, work, io.Discard))
	noErr(t, StopBesideDump(ctx, work, io.Discard))
	noErr(t, s.StopLane(ctx, "i1", io.Discard))

	_, err = SweepLaneFiles(ctx, work)
	noErr(t, err)

	if live := LivePreviews(work); len(live) != 2 {
		t.Fatalf("live pages %v, want both landed ones", live)
	}

	noErr(t, s.StopLandedPages(ctx))

	if live := LivePreviews(work); len(live) != 0 {
		t.Errorf("live pages %v after the stop", live)
	}
}

package patrol

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"patrol/internal/preview"
	"patrol/internal/testkit"
)

// baseStub stands for patrol's preview: it prints the URL of its last argument and serves until killed.
const baseStub = "package main\n\nimport (\n\t\"fmt\"\n\t\"os\"\n\t\"time\"\n)\n\nfunc main() {\n" +
	"\t_ = root\n\tfmt.Println(\"http://\" + os.Args[len(os.Args)-1] + \"/patrol\")\n\ttime.Sleep(time.Hour)\n}\n"

func TestPagesServeMainFromTheLaneBase(t *testing.T) {
	t.Parallel()

	p, old := treePatrol(t)
	ctx, root := t.Context(), p.paths.Root
	p.buildRev = old
	p.previews.SetPreviewTimes(time.Minute, testkit.Bound(time.Minute))
	p.previews.SetPages("127.0.0.1", "", func(addr string, n int) string { return addr + ":" + strconv.Itoa(n) })

	putFile(t, filepath.Join(root, "app", "cmd", "patrol", "main.go"), baseStub)
	treeGit(t, root, "commit", "-q", "-am", "ahead")
	base := treeGit(t, root, "rev-parse", "HEAD")

	wt := p.previews.Worktree("i1")
	treeGit(t, root, "worktree", "add", "-q", "-b", "i1", wt)

	// The sandbox denies the ps a stop checks the pid with, so the test kills its pages itself.
	kill := func() {
		for pid := range preview.LivePreviews(p.paths.Work) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}
	t.Cleanup(kill)

	bin := preview.BaseBin(root)
	url, err := p.basePage(ctx, "i1")
	noErr(t, err)

	if rev, tags := buildSetting(t, bin, "vcs.revision"), buildSetting(t, bin, "-tags"); rev != base || tags != "preview" {
		t.Fatalf("built %q with tags %q, want the lane's base %s with preview", rev, tags, base)
	}

	pids := preview.LivePreviews(p.paths.Work)

	again, err := p.basePage(ctx, "i1")
	noErr(t, err)

	if again != url || !maps.Equal(pids, preview.LivePreviews(p.paths.Work)) {
		t.Errorf("a current page restarted: %q then %q", url, again)
	}

	mockup, err := p.preview(ctx, "i1", true)
	noErr(t, err)

	if mockup != previewLines("", url, true) || !maps.Equal(pids, preview.LivePreviews(p.paths.Work)) {
		t.Errorf("the mockup got %q, want the base page %q and no second one", mockup, url)
	}

	treeGit(t, root, "commit", "-q", "--allow-empty", "-m", "newer")
	newer := treeGit(t, root, "rev-parse", "HEAD")
	treeGit(t, wt, "merge", "-q", "--ff-only", "main")
	kill()

	_, err = p.basePage(ctx, "i1")
	noErr(t, err)

	if rev := buildSetting(t, bin, "vcs.revision"); rev != newer {
		t.Errorf("built %q after the base moved, want %s", rev, newer)
	}

	now := preview.LivePreviews(p.paths.Work)
	if len(now) != 1 || maps.Equal(pids, now) {
		t.Errorf("pages %v after the base moved from %v, want one new page", now, pids)
	}

	if _, serr := os.Stat(preview.FixtureBin(root)); serr == nil {
		t.Error("the base page built the running build's binary")
	}
}

func TestPreviewBinaryFollowsTheRunningBuild(t *testing.T) {
	t.Parallel()

	p, head := treePatrol(t)

	if _, err := p.previewBinary(t.Context()); !errors.Is(err, errNoBuildRev) {
		t.Fatalf("without a commit: %v", err)
	}

	p.buildRev = head
	treeGit(t, p.paths.Root, "commit", "-q", "--allow-empty", "-m", "ahead")

	bin, err := p.previewBinary(t.Context())
	noErr(t, err)

	if bin != preview.FixtureBin(p.paths.Root) {
		t.Errorf("binary %s", bin)
	}

	if rev, tags := buildSetting(t, bin, "vcs.revision"), buildSetting(t, bin, "-tags"); rev != head || tags != "preview" {
		t.Errorf("built %q with tags %q, want %s with preview", rev, tags, head)
	}

	built, err := os.Stat(bin)
	noErr(t, err)

	_, err = p.previewBinary(t.Context())
	noErr(t, err)

	if again, serr := os.Stat(bin); serr != nil || !os.SameFile(built, again) {
		t.Errorf("a current binary was rebuilt: %v", serr)
	}
}

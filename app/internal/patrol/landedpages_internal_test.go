package patrol

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"patrol/internal/expert"
	"patrol/internal/issueflow"
	"patrol/internal/preview"
	"patrol/internal/supervise"
	"patrol/internal/testkit"
	"patrol/internal/tracker"
)

// landedPair is what a stubbed start of the landed pages replies.
var landedPair = LandedReply{After: "http://after/patrol", AfterRev: "aaaaaaa1", Before: "http://before/patrol", BeforeRev: "bbbbbbb1"}

// pipeLanded is one end of a connection whose other end p serves.
func pipeLanded(ctx context.Context, p *Patrol) net.Conn {
	caller, served := net.Pipe()

	p.sup.Go("landed pages", supervise.Cut, func() { p.serveLanded(ctx, served) })

	return caller
}

func askLanded(t *testing.T, conn net.Conn, id int64) LandedReply {
	t.Helper()

	var r LandedReply

	noErr(t, json.NewEncoder(conn).Encode(LandedRequest{Issue: id}))
	noErr(t, json.NewDecoder(conn).Decode(&r))

	return r
}

func TestServeLandedPages(t *testing.T) {
	t.Parallel()

	p, ctx := askingPatrol(t), t.Context()
	id := landedIssue(t, p, "Move the pins", time.Now())
	stopped := make(chan struct{}, 9)
	serving := func(context.Context, *tracker.Item) (LandedReply, func(), error) {
		return landedPair, func() { stopped <- struct{}{} }, nil
	}
	p.landedStart = serving

	first := pipeLanded(ctx, p)
	if r := askLanded(t, first, id); r != landedPair {
		t.Fatalf("first call got %+v", r)
	}

	second := pipeLanded(ctx, p)
	if r := askLanded(t, second, id); r != (LandedReply{Why: errLandedBusy.Error()}) {
		t.Errorf("second call got %+v, want the pages held", r)
	}

	noErr(t, second.Close())

	if len(stopped) != 0 {
		t.Error("the second call stopped the first one's pages")
	}

	noErr(t, first.Close())
	testkit.Await(t, "a hang-up stops the pages", stopped)
	p.sup.Wait()

	starting, cut := make(chan struct{}), make(chan struct{})
	p.landedStart = func(ctx context.Context, _ *tracker.Item) (LandedReply, func(), error) {
		close(starting)
		<-ctx.Done()
		close(cut)

		return LandedReply{}, nil, ctx.Err()
	}

	third := pipeLanded(ctx, p)
	noErr(t, json.NewEncoder(third).Encode(LandedRequest{Issue: id}))
	testkit.Await(t, "the start begins", starting)
	noErr(t, third.Close())
	testkit.Await(t, "a hang-up cuts the start", cut)
	p.sup.Wait()

	p.landedStart = serving

	fourth := pipeLanded(ctx, p)
	if r := askLanded(t, fourth, id); r != landedPair {
		t.Errorf("the call after a hang-up got %+v", r)
	}

	noErr(t, fourth.Close())
	p.sup.Wait()
}

// rootedStub is baseStub that needs config.yml two levels above its executable, where patrol takes its root.
const rootedStub = "package main\n\nimport (\n\t\"fmt\"\n\t\"os\"\n\t\"path/filepath\"\n\t\"time\"\n)\n\n" +
	"func main() {\n\t_ = root\n\texe, err := os.Executable()\n\tif err != nil {\n\t\tos.Exit(1)\n\t}\n" +
	"\tif _, err := os.Stat(filepath.Join(filepath.Dir(filepath.Dir(exe)), \"config.yml\")); err != nil {\n" +
	"\t\tfmt.Fprintln(os.Stderr, err)\n\t\tos.Exit(1)\n\t}\n" +
	"\tfmt.Println(\"http://\" + os.Args[len(os.Args)-1] + \"/patrol\")\n\ttime.Sleep(time.Hour)\n}\n"

func TestLandedPagesBuildTheParent(t *testing.T) {
	t.Parallel()

	p, _ := treePatrol(t)
	ctx, root := t.Context(), p.paths.Root
	p.cfg.Experts = expert.Config{Timeout: time.Hour}
	p.previews.SetPreviewTimes(time.Minute, testkit.Bound(time.Minute))
	p.previews.SetPages("127.0.0.1", "", func(addr string, n int) string { return addr + ":" + strconv.Itoa(n) })

	putFile(t, filepath.Join(root, "config.yml"), "")
	putFile(t, filepath.Join(root, "app", "cmd", "patrol", "main.go"), rootedStub)
	treeGit(t, root, "commit", "-q", "-am", "before")
	before := treeGit(t, root, "rev-parse", "HEAD")
	treeGit(t, root, "commit", "-q", "--allow-empty", "-m", "land")
	land := treeGit(t, root, "rev-parse", "HEAD")

	// The sandbox denies the ps a stop checks the pid with, so the test kills its pages itself.
	t.Cleanup(func() {
		for pid := range preview.LivePreviews(p.paths.Work) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})

	for _, tc := range []struct {
		name, running, sha string
		want               error
	}{
		{"a build before the land", before, land, errLandedAhead},
		{"a local land", land, issueflow.LocalSHAPrefix + land, errLandedLocal},
		{"no commit", land, "", errNotLanded},
	} {
		p.buildRev = tc.running
		i := tracker.Item{ID: 1, Kind: tracker.KindIssue, State: tracker.StateLanded, SHA: tc.sha}

		if _, _, err := p.startLanded(ctx, &i); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, err, tc.want)
		}
	}

	if live := preview.LivePreviews(p.paths.Work); len(live) != 0 {
		t.Fatalf("a refused start serves %v", live)
	}

	p.buildRev = land
	i := tracker.Item{ID: 1, Kind: tracker.KindIssue, State: tracker.StateDone, SHA: land}

	r, _, err := p.startLanded(ctx, &i)
	noErr(t, err)

	if r.AfterRev != land || r.BeforeRev != before || r.After == "" || r.Before == "" || r.After == r.Before {
		t.Errorf("pages %+v, want %s and its parent %s", r, land, before)
	}

	if rev := buildSetting(t, preview.LandedBaseBin(root), "vcs.revision"); rev != before {
		t.Errorf("the page before the land runs %s, want %s", rev, before)
	}

	if _, serr := os.Stat(preview.BaseBin(root)); serr == nil {
		t.Error("the lanes' base binary was written")
	}

	if live := preview.LivePreviews(p.paths.Work); len(live) != 2 {
		t.Errorf("live pages %v, want two", live)
	}
}

package patrol

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/proc"
	"patrol/internal/proposal"
	"patrol/internal/settingrows"
	"patrol/internal/settingrows/settingrowstest"
	"patrol/internal/web"
)

func buildReads(defaults map[string]string) settingrows.SettingReads {
	return settingrows.SettingReads(settingrowstest.Reads(defaults))
}

func changedRows(c *web.ProposalChanges) []string { return settingrowstest.ChangedRows(c) }

// An applied proposal keeps the rows its apply wrote whatever the file gets later, and is on the board, its key marked,
// while the key waits for a reload.
func TestAppliedConfigKeepsItsRows(t *testing.T) {
	t.Parallel()

	w, _ := newConfigWatch(t)
	p, ctx := w.p, t.Context()
	p.cfg = &Config{Tuning: *DefaultTuning()}
	reads := buildReads(map[string]string{"parallel": "0", "stuck": "1h"})

	p.SetSettingReads(reads)
	p.SetProposals(proposal.New(p.db), func(*proposal.Proposal) proposal.Hooks { return proposal.Hooks{Record: p.RecordSettings} })
	p.diskView = func() (*web.ConfigView, error) {
		data, err := os.ReadFile(w.path)
		noErr(t, err)

		return reads.View(data)
	}

	w.edit("issues:\n  parallel: 2\n", time.Now())

	pr, err := p.proposals.Add(ctx, &proposal.Draft{Author: "coder", Issue: 7, Target: proposal.Plain, Root: p.paths.Root,
		Path: proposal.ConfigFile, Why: "slots", Data: []byte("issues:\n  parallel: 3\n")})
	noErr(t, err)
	noErr(t, p.proposals.Landed(ctx, 7, "abc"))

	_, err = p.proposals.Apply(ctx, pr.ID, pr.Base, p.proposalHooks(pr))
	noErr(t, err)

	board := func() []web.Proposal {
		t.Helper()

		var d web.Dashboard

		noErr(t, p.proposalBoard(ctx, &d))

		return d.Proposals
	}

	w.edit("issues:\n  parallel: 3\n  stuck: 2h\n", time.Now())
	p.board.SetConfigPending([]string{"issues.parallel", "issues.stuck"})

	rows, patch, err := p.issueProposals(ctx, 7)
	if err != nil || patch != "" || len(rows) != 1 || strings.Contains(rows[0].Patch, "stuck") ||
		!strings.Contains(rows[0].Patch, "+  parallel: 3") {
		t.Fatalf("rows %+v, joined %q, %v; want the row with the patch it wrote", rows, patch, err)
	}

	if got := changedRows(rows[0].Changes); !slices.Equal(got, []string{"parallel 2>3 waits"}) || rows[0].Changes.Other {
		t.Errorf("settings %q, other %t", got, rows[0].Changes.Other)
	}

	if got := board(); len(got) != 1 || got[0].ID != pr.ID || got[0].State != string(proposal.Applied) {
		t.Errorf("board %+v; want the applied proposal", got)
	}

	w.edit("issues:\n  parallel: 4\n", time.Now())

	if got := board(); len(got) != 0 {
		t.Errorf("board %+v; the file holds another value", got)
	}

	p.board.SetConfigPending(nil)

	if rows, _, err = p.issueProposals(ctx, 7); err != nil || !slices.Equal(changedRows(rows[0].Changes), []string{"parallel 2>3"}) {
		t.Errorf("after the reload %+v, %v", rows, err)
	}
}

// The state of an issue's worktree moves with a file no commit has, its index stays, and an unmerged file refuses it.
func TestIssueTreeStateMovesWithTheFiles(t *testing.T) {
	t.Parallel()

	p, _ := laneIssue(t)

	dir, before, err := p.issueTree(t.Context(), 5)
	if err != nil || dir != p.runner.Worktree(5) {
		t.Fatalf("tree %q %q, %v", dir, before, err)
	}

	git := func(args ...string) string {
		out, gerr := proc.Git(t.Context(), dir, args...)
		if gerr != nil {
			t.Fatal(gerr)
		}

		return strings.TrimSpace(out)
	}

	writeConfig(t, filepath.Join(dir, "new.go"), "package x\n")

	index := git("ls-files", "--stage")

	if _, after, aerr := p.issueTree(t.Context(), 5); aerr != nil || after == before {
		t.Errorf("state %q, then %q, %v; want it moved", before, after, aerr)
	}

	if now := git("ls-files", "--stage"); now != index {
		t.Errorf("index %q, then %q", index, now)
	}

	treeWith := func(text string) string {
		writeConfig(t, filepath.Join(dir, "CLAUDE.md"), text)
		git("add", "-A")

		return git("write-tree")
	}

	theirs, ours := treeWith("theirs\n"), treeWith("ours\n")
	git("read-tree", "-m", "HEAD", ours, theirs)

	if _, state, uerr := p.issueTree(t.Context(), 5); !errors.Is(uerr, settingrows.ErrTreeBusy) {
		t.Errorf("unmerged: state %q, %v; want errTreeBusy", state, uerr)
	}
}

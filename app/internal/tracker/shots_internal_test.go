package tracker

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestPruneShots(t *testing.T) {
	t.Parallel()

	s, ctx, work := newStore(t), t.Context(), t.TempDir()

	done := func(id int64) int64 {
		noErr(t, s.SetState(ctx, id, RolePatrol, StateDone, Waiting{}))

		return id
	}

	old, open := done(working(t, s)), working(t, s)
	landed, dep, asked := working(t, s), done(working(t, s)), working(t, s)
	noErr(t, s.SetState(ctx, landed, RolePatrol, StateLanded, Waiting{}))
	depOf(t, s, dep)

	_, err := s.AskUser(ctx, &Ask{Item: asked, Question: "look?", Options: []Option{
		{Key: "A", Label: "yes", Action: ActReply}, {Key: "B", Label: "no", Action: ActReply},
	}})
	noErr(t, err)
	// An ask outlives the close of its item only outside SetState.
	_, err = s.db.ExecContext(ctx, `UPDATE item SET state = 'done', closed = ? WHERE id = ?`, s.now().Unix(), asked)
	noErr(t, err)

	merged := file(t, s, "dup")
	noErr(t, s.Merge(ctx, merged, open, "lead"))

	all := []int64{old, open, landed, dep, asked, merged}
	for _, id := range all {
		dir := filepath.Join(ItemDir(work, id), "shots", "code-1-1")
		noErr(t, os.MkdirAll(dir, 0o750))

		for _, p := range []string{filepath.Join(dir, "a.png"), filepath.Join(ItemDir(work, id), "upload.png")} {
			noErr(t, os.WriteFile(p, []byte("x"), 0o600))
			_, err = s.AddArtifact(ctx, &Artifact{Item: id, Kind: ArtMockup, Path: p})
			noErr(t, err)
		}
	}

	if ids, serr := s.ShotDirs(ctx, work, s.now().Unix()-100); serr != nil || len(ids) != 0 {
		t.Fatalf("shot dirs %v %v before the cutoff, want none", ids, serr)
	}

	ids, err := s.PruneShots(ctx, work, s.now().Unix()+10)
	if err != nil || !slices.Equal(ids, []int64{old}) {
		t.Fatalf("pruned %v %v, want only #%d", ids, err, old)
	}

	for _, id := range all {
		arts, aerr := s.Artifacts(ctx, id)
		noErr(t, aerr)

		_, serr := os.Stat(filepath.Join(ItemDir(work, id), "shots"))
		if want := map[bool]int{true: 1, false: 2}[id == old]; len(arts) != want || (serr == nil) == (id == old) {
			t.Errorf("#%d: %d artifacts, shots %v", id, len(arts), serr)
		}
	}
}

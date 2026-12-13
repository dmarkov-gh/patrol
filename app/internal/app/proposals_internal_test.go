package app

import (
	"errors"
	"testing"

	"patrol/internal/proposal"
	"patrol/internal/repocfg"
)

func TestCheckLocalRepositories(t *testing.T) {
	t.Parallel()

	a := &App{}
	repos := &proposal.Proposal{Target: proposal.Local, Path: repocfg.EntriesFile, SHA: "x"}

	err := a.checkLocal(t.Context(), repos, []byte("grp/a:\n  worktree:\n    copy: [.env]\n"))
	if !errors.Is(err, repocfg.ErrConfig) {
		t.Errorf("unknown key: err = %v, want ErrConfig", err)
	}

	if err = a.checkLocal(t.Context(), repos, []byte("grp/a:\n  kind: work\n")); err != nil {
		t.Errorf("valid file: %v", err)
	}

	js := &proposal.Proposal{Target: proposal.Local, Path: "claude/x.json", SHA: "x"}
	if err = a.checkLocal(t.Context(), js, []byte("{")); err == nil {
		t.Error("broken JSON passed")
	}
}

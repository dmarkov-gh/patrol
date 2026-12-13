package patrol

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/instruction"
	"patrol/internal/tracker"
)

// instructionPatrol is a steward patrol with its instructions.
func instructionPatrol(t *testing.T) *Patrol {
	t.Helper()

	p := stewardPatrol(t)
	p.instructions = instruction.New(p.paths, p.db, nil)

	return p
}

func TestStepInstructWiring(t *testing.T) {
	t.Parallel()

	p, ctx := instructionPatrol(t), t.Context()
	p.paths.Repos = t.TempDir()
	noErr(t, os.MkdirAll(filepath.Join(p.paths.Repos, "a", ".git"), 0o750))

	const leader = tracker.RoleForeman

	noErr(t, p.stepInstruct(ctx, leader, "a", "stub the client", "x.go:1"))
	noErr(t, p.stepInstruct(ctx, leader, "a", "stub the client", "x.go:1"))

	all, err := p.instructions.ListAll(ctx)
	noErr(t, err)

	if len(all) != 1 || all[0].State != instruction.StateProposed || all[0].Target != "repo:a" ||
		all[0].Source != leader || all[0].Asker != leader || all[0].Detail != "x.go:1" {
		t.Fatalf("instructions %+v, want one the foreman proposed for repo:a with its detail", all)
	}

	if err = p.stepInstruct(ctx, leader, "nope", "x", ""); !errors.Is(err, instruction.ErrTarget) {
		t.Errorf("an unknown repo: %v, want refused", err)
	}

	if err = p.stepInstruct(ctx, leader, "a", strings.Repeat("x", instruction.MaxText+1), ""); !errors.Is(err, instruction.ErrLong) {
		t.Errorf("a long text: %v, want refused", err)
	}
}

// addFlagged files the user's instruction that agents may ask off.
func addFlagged(t *testing.T, p *Patrol, text, target string) int64 {
	t.Helper()

	id, err := p.instructions.Add(t.Context(), text, "", target, "user", true)
	if err != nil {
		t.Fatal(err)
	}

	return id
}

// wantState fails unless the instruction is in state, and returns it.
func wantState(t *testing.T, p *Patrol, id int64, state string) instruction.Instruction {
	t.Helper()

	x, err := p.instructions.Get(t.Context(), id)
	noErr(t, err)

	if x.State != state {
		t.Errorf("instruction %+v, want state %s", x, state)
	}

	return x
}

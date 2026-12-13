package proposal

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"patrol/internal/store"
)

// View is a proposal against its file as it is now: Current the file's hash ("" when missing), Stale when the file
// holds neither the base nor the proposed bytes, Patch from the file to the proposal.
type View struct {
	*Proposal

	Current string `json:"current"`
	Stale   bool   `json:"stale,omitempty"`
	Held    bool   `json:"held,omitempty"`
	Patch   string `json:"patch,omitempty"`
}

func (s *Store) View(ctx context.Context, p *Proposal) (*View, error) {
	if _, err := os.Stat(p.Root); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrGone, p.Root)
	}

	data, err := s.Content(ctx, p)
	if err != nil {
		return nil, err
	}

	old, cur, err := Current(p.Root, p.Path)
	if err != nil {
		return nil, err
	}

	v := &View{Proposal: p, Current: cur, Stale: p.stale(cur), Held: cur == p.SHA}
	if v.Held {
		return v, nil
	}

	v.Patch, err = patchOf(ctx, p, old, cur != "", data)

	return v, err
}

// patchOf is the diff from the file as it is to the proposal, which for a deletion is no file.
func patchOf(ctx context.Context, p *Proposal, old []byte, existed bool, data []byte) (string, error) {
	if p.Deletes() {
		return DeletePatch(ctx, p.Display(), old)
	}

	return Patch(ctx, p.Display(), old, existed, data, p.Exec)
}

// Hooks are what a target adds to the write: Check refuses bytes its reader would refuse, Commit records the written
// file in its repo. Either may be nil.
type Hooks struct {
	Check  func(ctx context.Context, p *Proposal, data []byte) error
	Commit func(ctx context.Context, p *Proposal) (note string, err error)
}

// Apply writes an open proposal over the file the user saw, whose hash is seen ("" for a missing one); a non-git
// target keeps the old file as .bak. A file already holding the bytes settles it with nothing written.
func (s *Store) Apply(ctx context.Context, id int64, seen string, h Hooks) (*Proposal, error) {
	p, err := s.openOne(ctx, id)
	if err != nil {
		return nil, err
	}

	data, err := s.Content(ctx, p)
	if err != nil {
		return nil, err
	}

	old, cur, err := Current(p.Root, p.Path)

	switch {
	case err != nil:
		return nil, err
	case cur == p.SHA:
		return s.held(ctx, p, h)
	case cur != seen:
		return nil, fmt.Errorf("%w: %s", ErrMoved, p.Display())
	}

	if cerr := check(ctx, p, data, cur, h.Check); cerr != nil {
		return nil, cerr
	}

	var patch string

	if !p.Target.Git() {
		if patch, err = patchOf(ctx, p, old, cur != "", data); err != nil {
			return nil, err
		}
	}

	note, err := writeAndCommit(ctx, p, data, old, cur != "", h.Commit)
	if err != nil {
		return nil, err
	}

	err = store.Tx(ctx, s.db, func(ctx context.Context, tx *sql.Tx) error {
		return s.settle(ctx, tx, p, Applied, "user", note, patch, Open)
	})

	return p, err
}

// check runs the target's check, then makes sure the file still has the hash cur it had before.
func check(ctx context.Context, p *Proposal, data []byte, cur string, fn func(context.Context, *Proposal, []byte) error) error {
	if fn != nil {
		if err := fn(ctx, p, data); err != nil {
			return fmt.Errorf("%s refused: %w", p.Display(), err)
		}
	}

	if _, now, err := Current(p.Root, p.Path); err != nil || now != cur {
		return fmt.Errorf("%w: %s", ErrMoved, p.Display())
	}

	return nil
}

// held settles a proposal whose bytes the file already holds; a git target still gets its commit.
func (s *Store) held(ctx context.Context, p *Proposal, h Hooks) (*Proposal, error) {
	note := "the file already held it"

	if h.Commit != nil {
		n, err := h.Commit(ctx, p)
		if err != nil {
			return nil, err
		}

		note += "; " + n
	}

	return p, s.decide(ctx, p, Applied, "user", note, Open)
}

func (s *Store) openOne(ctx context.Context, id int64) (*Proposal, error) {
	p, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}

	if p.State == Waiting {
		return nil, fmt.Errorf("%w: proposal %d", ErrWaiting, id)
	}

	if p.State != Open {
		return nil, fmt.Errorf("%w: proposal %d is %s", ErrDecided, id, p.State)
	}

	return p, nil
}

// writeAndCommit writes the file (removes it for a deletion) and has commit record it; a failed commit puts the old file back.
func writeAndCommit(ctx context.Context, p *Proposal, data, old []byte, existed bool,
	commit func(context.Context, *Proposal) (string, error),
) (string, error) {
	var (
		mode os.FileMode
		err  error
	)

	if existed {
		if mode, err = modeOf(p.Root, p.Path); err != nil {
			return "", err
		}
	}

	if p.Deletes() {
		err = remove(p.Root, p.Path, !p.Target.Git())
	} else {
		err = write(p.Root, p.Path, data, p.Exec, !p.Target.Git())
	}

	if err != nil {
		return "", err
	}

	if commit == nil {
		if existed && !p.Target.Git() {
			return "the old file is " + p.Path + Bak, nil
		}

		return "", nil
	}

	note, err := commit(ctx, p)
	if err == nil {
		return note, nil
	}

	if rerr := restore(p.Root, p.Path, old, existed, mode); rerr != nil {
		return "", fmt.Errorf("%w; restore: %w", err, rerr)
	}

	return "", err
}

// CheckJSON refuses a .json file that does not parse.
func CheckJSON(_ context.Context, p *Proposal, data []byte) error {
	if p.Deletes() || !strings.HasSuffix(p.Path, ".json") || json.Valid(data) {
		return nil
	}

	var v any

	return fmt.Errorf("invalid JSON: %w", json.Unmarshal(data, &v))
}

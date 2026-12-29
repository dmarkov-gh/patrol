package proposal

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"patrol/internal/config"
	"patrol/internal/proc"
	"patrol/internal/store"
)

const cardBase = "app:\n  a: 1\n  b: 2\n  c: 3\nissues:\n  parallel: 2\n  rounds: 3\n"

// landedCard is the open values card of issue 7 after its land, and the file it was made against.
func landedCard(t *testing.T, s *Store, root, data string) *Proposal {
	t.Helper()

	ctx := t.Context()
	put(t, root, ConfigFile, cardBase)

	d := draft(root, "file", ConfigFile, data)
	d.Task, d.Issue = "", 7

	p, err := s.Add(ctx, d)
	if err != nil {
		t.Fatal(err)
	}

	if !p.Based || p.Card {
		t.Fatalf("added %+v, want its base kept and no card yet", p)
	}

	if err = errors.Join(s.SetCheck(ctx, p.ID, "tree", Sum([]byte(cardBase)), true), s.Landed(ctx, 7, "abc")); err != nil {
		t.Fatal(err)
	}

	if p, err = s.Get(ctx, p.ID); err != nil || !p.Card || p.State != Open || !p.CheckedFor("tree", Sum([]byte(cardBase))) {
		t.Fatalf("after the land %+v, %v, want an open card", p, err)
	}

	return p
}

func TestCardMergesOntoTheFile(t *testing.T) {
	t.Parallel()

	const set = cardBase + "  budget: 5\n"

	for name, tc := range map[string]struct{ now, want string }{
		"the same file":         {cardBase, set},
		"another key changed":   {strings.Replace(cardBase, "a: 1", "a: 9", 1), strings.Replace(set, "a: 1", "a: 9", 1)},
		"the change is there":   {set, set},
		"the same key by hand":  {cardBase + "  budget: 8\n", ""},
		"its section went away": {"app:\n  a: 1\n  b: 2\n  c: 3\n", ""},
		"no file reads as yaml": {strings.Replace(cardBase, "a: 1", "a: [1", 1), ""},
		"its section was moved": {"issues: {parallel: 2, rounds: 3}\napp:\n  a: 1\n  b: 2\n  c: 3\n", ""},
		// git merges this one: the added line lands under remote.
		"its line under another block": {strings.Replace(cardBase, "  rounds", "remote:\n  rounds", 1), ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s, root := newStore(t)
			ctx := t.Context()
			p := landedCard(t, s, root, set)
			put(t, root, ConfigFile, tc.now)

			v, err := s.View(ctx, p)
			if err != nil || v.Conflict != (tc.want == "") || v.Stale {
				t.Fatalf("view %+v, %v", v, err)
			}

			if v.Conflict && (v.Reason == "" || !strings.Contains(v.Patch, "budget: 5") || string(v.Old) != cardBase) {
				t.Errorf("conflict shows %q, patch %q, want its own change", v.Reason, v.Patch)
			}

			got, err := s.Apply(ctx, p.ID, v.Current, Hooks{})
			if tc.want == "" {
				if !errors.Is(err, ErrConflict) || read(t, root, ConfigFile) != tc.now {
					t.Fatalf("apply of a conflict: %v, file %q", err, read(t, root, ConfigFile))
				}

				return
			}

			if err != nil || got.State != Applied || read(t, root, ConfigFile) != tc.want {
				t.Fatalf("applied %+v, %v, file %q, want %q", got, err, read(t, root, ConfigFile), tc.want)
			}
		})
	}
}

// refusedBy is the hooks of an installed build that answers err.
func refusedBy(err error) Hooks {
	return Hooks{Running: func(context.Context, *Proposal, []byte) error { return err }}
}

func TestConsentOnlyFromARefusedApply(t *testing.T) {
	t.Parallel()

	const secret = "s3cret"

	data := strings.Replace(cardBase, "parallel: 2", "parallel: "+secret, 1)
	refused := fmt.Errorf("%w: issues.parallel: %s", config.ErrRefused, secret)

	s, root := newStore(t)
	ctx := t.Context()
	p := landedCard(t, s, root, data)
	seen := Sum([]byte(cardBase))

	for _, down := range []error{context.DeadlineExceeded, proc.ErrStopped, errors.New(secret)} {
		_, err := s.Apply(ctx, p.ID, seen, refusedBy(down))
		if got, gerr := s.Get(ctx, p.ID); err == nil || strings.Contains(err.Error(), secret) || gerr != nil || got.AgreedAt != 0 {
			t.Fatalf("apply with a build that said %v: %v, %+v, %v", down, err, got, gerr)
		}
	}

	_, err := s.Apply(ctx, p.ID, seen, Hooks{Check: func(context.Context, *Proposal, []byte) error { return refused }})
	if got, _ := s.Get(ctx, p.ID); !errors.Is(err, config.ErrRefused) || strings.Contains(err.Error(), secret) || got.AgreedAt != 0 {
		t.Fatalf("apply the new build refuses: %v, %+v", err, got)
	}

	got, err := s.Apply(ctx, p.ID, seen, refusedBy(refused))
	if err != nil || got.State != Open || got.AgreedAt == 0 || read(t, root, ConfigFile) != cardBase {
		t.Fatalf("apply before the reload: %+v, %v, file %q", got, err, read(t, root, ConfigFile))
	}

	wantDeliveries(t, s, p.ID, `proposal:answered:[]:0`, `reply:read:["agreed"]:1`)
	noSecretStored(ctx, t, s.db, secret)
}

func TestConsentEnds(t *testing.T) {
	t.Parallel()

	s, root := newStore(t)
	ctx := t.Context()
	data := cardBase + "new: 1\n"
	p := landedCard(t, s, root, data)
	agree := func(id int64) error {
		_, err := s.Apply(ctx, id, Sum([]byte(cardBase)), refusedBy(config.ErrRefused))

		return err
	}

	if err := errors.Join(agree(p.ID), s.DropConsent(ctx, p.ID, "not written")); err != nil {
		t.Fatal(err)
	}

	if got, err := s.Get(ctx, p.ID); err != nil || got.AgreedAt != 0 || got.Note != "not written" {
		t.Fatalf("consent taken back: %+v, %v", got, err)
	}

	if err := agree(p.ID); err != nil {
		t.Fatal(err)
	}

	if held, herr := HeldItems(ctx, s.db); herr != nil || !slices.Equal(held, []int64{7}) {
		t.Fatalf("held %v, %v", held, herr)
	}

	d := draft(root, "file", ConfigFile, data+"# more\n")
	d.Task, d.Issue = "", 7

	next, err := s.Add(ctx, d)
	if err != nil || next.AgreedAt != 0 || next.Card {
		t.Fatalf("new proposal %+v, %v, want no consent", next, err)
	}

	next = landedCard(t, s, root, data)

	if err = agree(next.ID); err != nil {
		t.Fatal(err)
	}

	if _, err = s.Reject(ctx, next.ID, "no"); err != nil {
		t.Fatal(err)
	}

	if got, gerr := s.Get(ctx, next.ID); gerr != nil || got.State != Rejected || got.Consented() {
		t.Fatalf("rejected %+v, %v, want no consent", got, gerr)
	}

	if again := landedCard(t, s, root, data); again.AgreedAt != 0 {
		t.Errorf("proposed again after the reject: %+v, want no consent", again)
	}
}

func noSecretStored(ctx context.Context, t *testing.T, db *sql.DB, secret string) {
	t.Helper()

	for _, q := range []string{`SELECT count(*) FROM event WHERE instr(text || payload, ?)`, `SELECT count(*) FROM delivery WHERE instr(body, ?)`,
		`SELECT count(*) FROM proposal WHERE instr(note, ?)`} {
		n, err := store.One(ctx, db, func(sc store.Scanner) (int, error) {
			var n int

			err := sc.Scan(&n)

			return n, err
		}, q, secret)
		if err != nil || n != 0 {
			t.Errorf("%s: %d rows, %v, want no value stored", q, n, err)
		}
	}
}

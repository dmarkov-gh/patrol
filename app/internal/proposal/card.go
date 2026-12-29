package proposal

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"reflect"

	"go.yaml.in/yaml/v3"

	"patrol/internal/config"
	"patrol/internal/proc"
	"patrol/internal/store"
)

// KindAgreed is the journal kind of the user's Apply that waits for a reload.
const KindAgreed = "proposal.agreed"

// agreed is the reply key of a delivery the user answered with such an Apply.
const agreed State = "agreed"

const maxConflicts = 127 // the most conflicts `git merge-file` exits with; a higher code is a failure

var (
	// ErrConflict is a values card whose change does not fit the file as it is now.
	ErrConflict = errors.New("the part of the file this change edits is different now")

	errCardCheck = errors.New("the check of the file did not finish")
)

const (
	cardColumns = `card, length(base_content) > 0, check_tree, check_file, agreed_at`
	noCard      = `0, 0, '', '', 0`
)

// Unmigrated is the store on a database that may lack the columns of a values card: there it knows no card and no
// consent, and stores neither.
func Unmigrated(ctx context.Context, db *sql.DB) (*Store, error) {
	s := New(db)

	n, err := store.One(ctx, db, func(sc store.Scanner) (int, error) {
		var n int

		err := sc.Scan(&n)

		return n, err
	}, `SELECT count(*) FROM pragma_table_info('proposal') WHERE name = 'agreed_at'`)
	if err != nil {
		return nil, fmt.Errorf("columns of the proposals: %w", err)
	}

	s.cardless = n == 0

	return s, nil
}

func (s *Store) columns() string {
	if s.cardless {
		return columns + `, ` + noCard
	}

	return columns + `, ` + cardColumns
}

// keepsBase says the proposal keeps the file it was made against: a changed ConfigFile that exists, no recommendation.
func (p *Proposal) keepsBase() bool {
	return p.Target == Plain && p.Path == ConfigFile && p.Setting == "" && !p.Deletes() && p.Base != ""
}

// CheckedFor says the stored answer of the worktree's build is about tree and the file with the hash file.
func (p *Proposal) CheckedFor(tree, file string) bool {
	return tree != "" && p.CheckTree == tree && p.CheckFile == file
}

// Consented says the user applied the open proposal and a reload has not written it yet.
func (p *Proposal) Consented() bool { return p.AgreedAt != 0 && p.State == Open }

// SetCheck stores whether the build of the worktree's tree accepts the file with the hash file; an accepted waiting
// proposal is a values card, which its issue's land leaves to the user.
func (s *Store) SetCheck(ctx context.Context, id int64, tree, file string, accepted bool) error {
	_, err := store.Exec(ctx, s.db, `UPDATE proposal SET card = ?, check_tree = ?, check_file = ? WHERE id = ? AND state = ?`,
		accepted, tree, file, id, Waiting)
	if err != nil {
		return fmt.Errorf("check of proposal %d: %w", id, err)
	}

	return nil
}

// agree stores the user's Apply of an open proposal the installed build refuses: a reload writes it.
func (s *Store) agree(ctx context.Context, p *Proposal) error {
	at := s.now().Unix()

	return store.Tx(ctx, s.db, func(ctx context.Context, tx *sql.Tx) error {
		res, err := store.Exec(ctx, tx, `UPDATE proposal SET agreed_at = ?, note = '' WHERE id = ? AND state = 'open'`, at, p.ID)
		if err != nil {
			return fmt.Errorf("proposal %d: %w", p.ID, err)
		}

		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("%w: proposal %d", ErrDecided, p.ID)
		}

		p.AgreedAt, p.Note = at, ""

		if err := s.closeAsk(ctx, tx, p, agreed, "user", ""); err != nil {
			return err
		}

		return s.record(ctx, tx, p, KindAgreed, "user", p.Display()+": waits for the reload")
	})
}

// DropConsent takes back the consent of an open proposal, keeps note and asks the user again; without one it does
// nothing.
func (s *Store) DropConsent(ctx context.Context, id int64, note string) error {
	p, err := s.Get(ctx, id)
	if err != nil {
		return err
	}

	return store.Tx(ctx, s.db, func(ctx context.Context, tx *sql.Tx) error {
		res, err := store.Exec(ctx, tx, `UPDATE proposal SET agreed_at = 0, note = ? WHERE id = ? AND state = 'open' AND agreed_at != 0`,
			note, id)
		if err != nil {
			return fmt.Errorf("proposal %d: %w", id, err)
		}

		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}

		return s.openAsk(ctx, tx, p)
	})
}

// HeldItems are the issues with a values card the user has not decided or no reload has written yet.
func HeldItems(ctx context.Context, q store.Querier) ([]int64, error) {
	ids, err := store.All(ctx, q, func(sc store.Scanner) (int64, error) {
		var id int64

		err := sc.Scan(&id)

		return id, err
	}, `SELECT DISTINCT item FROM proposal WHERE card = 1 AND state = 'open' AND item != 0`)
	if err != nil {
		return nil, fmt.Errorf("issues with a values card: %w", err)
	}

	return ids, nil
}

// SettledCards are the newest applied or rejected values card of each landed issue that has no open one.
func (s *Store) SettledCards(ctx context.Context) ([]*Proposal, error) {
	return store.All(ctx, s.db, scan, `SELECT `+s.columns()+` FROM proposal WHERE id IN (
			SELECT max(id) FROM proposal WHERE card = 1 AND state IN ('applied', 'rejected') GROUP BY item)
		AND item IN (SELECT id FROM item WHERE state = 'landed')
		AND item NOT IN (SELECT item FROM proposal WHERE card = 1 AND state = 'open') ORDER BY id`)
}

// Render is what applying p over the document old would write; existed false is a missing file.
func (s *Store) Render(ctx context.Context, p *Proposal, old []byte, existed bool) ([]byte, error) {
	data, _, err := s.render(ctx, p, old, existed)

	return data, err
}

// baseOf is the file the proposal was made against.
func (s *Store) baseOf(ctx context.Context, p *Proposal) ([]byte, error) {
	data, err := store.One(ctx, s.db, func(sc store.Scanner) ([]byte, error) {
		var b []byte

		err := sc.Scan(&b)

		return b, err
	}, `SELECT base_content FROM proposal WHERE id = ?`, p.ID)
	if err != nil {
		return nil, fmt.Errorf("base of proposal %d: %w", p.ID, err)
	}

	return data, nil
}

// renderCard is the change of the values card p carried onto the file now.
func (s *Store) renderCard(ctx context.Context, p *Proposal, now []byte, existed bool) ([]byte, error) {
	data, err := s.Content(ctx, p)
	if err != nil {
		return nil, err
	}

	base, err := s.baseOf(ctx, p)
	if err != nil {
		return nil, err
	}

	if !existed {
		return nil, ErrConflict
	}

	return merge(ctx, base, now, data)
}

// conflictView is the view of a card that does not fit the file: its own change, from its base to the proposal.
func (s *Store) conflictView(ctx context.Context, p *Proposal, cur string) (*View, error) {
	base, err := s.baseOf(ctx, p)
	if err != nil {
		return nil, err
	}

	data, err := s.Content(ctx, p)
	if err != nil {
		return nil, err
	}

	v := &View{Proposal: p, Current: cur, Conflict: true, Reason: ErrConflict.Error(), Old: base, Data: data}
	v.Patch, err = patchOf(ctx, p, base, true, data)

	return v, err
}

// cardRefusal is the failed check of a values card without the check's text, which may quote the file.
func cardRefusal(p *Proposal, err error) error {
	for _, known := range []error{config.ErrRefused, proc.ErrStopped} {
		if errors.Is(err, known) {
			return fmt.Errorf("%s: %w", p.Display(), known)
		}
	}

	return fmt.Errorf("%s: %w", p.Display(), errCardCheck)
}

// merge is the change from base to data made to now. A text conflict, and a merged document whose keys are not now's
// with that change, is ErrConflict.
func merge(ctx context.Context, base, now, data []byte) ([]byte, error) {
	if bytes.Equal(now, base) || bytes.Equal(now, data) {
		return data, nil
	}

	out, err := mergeText(ctx, base, now, data)
	if err != nil {
		return nil, err
	}

	var docs [4]slot

	for i, doc := range [][]byte{base, now, data, out} {
		if yaml.Unmarshal(doc, &docs[i].v) != nil {
			return nil, ErrConflict
		}

		docs[i].ok = true
	}

	want, fits := carry(docs[0], docs[1], docs[2])
	if !fits || !reflect.DeepEqual(want, docs[3]) {
		return nil, ErrConflict
	}

	return out, nil
}

// mergeText is git's three-way merge of the documents by line.
func mergeText(ctx context.Context, base, now, data []byte) ([]byte, error) {
	tmp, err := os.MkdirTemp("", "proposal-merge-")
	if err != nil {
		return nil, fmt.Errorf("merge: %w", err)
	}

	defer func() { _ = os.RemoveAll(tmp) }()

	for name, doc := range map[string][]byte{"base": base, "now": now, "data": data} {
		if werr := tempFile(tmp, name, doc, false); werr != nil {
			return nil, werr
		}
	}

	ctx, cancel := context.WithTimeout(ctx, diffWait)
	defer cancel()

	cmd, cancelCmd := proc.GitCmd(ctx, tmp, nil, "merge-file", "-p", "--quiet", "now", "base", "data")
	defer cancelCmd()

	out, err := cmd.Output()
	if ee, ok := errors.AsType[*exec.ExitError](err); ok && ee.ExitCode() > 0 && ee.ExitCode() <= maxConflicts {
		return nil, ErrConflict
	}

	if err != nil {
		return nil, fmt.Errorf("merge: %w", err)
	}

	return out, nil
}

// slot is a value of a document; ok false is an absent key.
type slot struct {
	v  any
	ok bool
}

// carry is now with the change from base to data, key by key; false when now changed the same value otherwise.
func carry(base, now, data slot) (slot, bool) {
	b, bok := base.v.(map[string]any)
	n, nok := now.v.(map[string]any)
	d, dok := data.v.(map[string]any)

	if !bok || !nok || !dok {
		switch {
		case reflect.DeepEqual(base, data):
			return now, true
		case reflect.DeepEqual(now, base), reflect.DeepEqual(now, data):
			return data, true
		}

		return slot{}, false
	}

	out := map[string]any{}

	for _, m := range []map[string]any{b, n, d} {
		for key := range m {
			got, fits := carry(at(b, key), at(n, key), at(d, key))
			if !fits {
				return slot{}, false
			}

			if got.ok {
				out[key] = got.v
			}
		}
	}

	return slot{v: out, ok: true}, true
}

func at(m map[string]any, key string) slot {
	v, ok := m[key]

	return slot{v, ok}
}

package proposal

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"patrol/internal/config"
	"patrol/internal/store"
)

var (
	// ErrOtherSetting is a setting whose change would also change another one in effect.
	ErrOtherSetting = errors.New("would also change")
	// ErrNotDefault is a setting whose removal would not bring its default back.
	ErrNotDefault = errors.New("not back to default")
)

// View is a proposal against its file as it is now: Current the file's hash ("" when missing), Stale when the file
// holds neither the base nor the proposed bytes, Patch from the file to the proposal.
type View struct {
	*Proposal

	Current string `json:"current"`
	Stale   bool   `json:"stale,omitempty"`
	Held    bool   `json:"held,omitempty"`
	Patch   string `json:"patch,omitempty"`
	// Conflict is a values card that does not fit the file, Reason why; Patch, Old and Data are then its own change.
	Conflict bool   `json:"conflict,omitempty"`
	Reason   string `json:"reason,omitempty"`
	// Old and Data are the file and what the proposal writes, of a config.yml outside git only.
	Old  []byte `json:"-"`
	Data []byte `json:"-"`
}

func (s *Store) View(ctx context.Context, p *Proposal) (*View, error) {
	if p.IsSwitch() {
		return &View{Proposal: p}, nil
	}

	if _, err := os.Stat(p.Root); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrGone, p.Root)
	}

	old, cur, err := Current(p.Root, p.Path)
	if err != nil {
		return nil, err
	}

	data, sum, err := s.render(ctx, p, old, cur != "")
	if errors.Is(err, ErrConflict) {
		return s.conflictView(ctx, p, cur)
	}

	if err != nil {
		return nil, err
	}

	v := &View{Proposal: p, Current: cur, Stale: !p.Card && cur != p.Base && cur != sum, Held: cur == sum}
	if p.Target == Plain && p.Path == ConfigFile {
		v.Old, v.Data = old, data
	}

	if v.Held {
		return v, nil
	}

	v.Patch, err = patchOf(ctx, p, old, cur != "", data)

	return v, err
}

// render is what applying p over the file old would write, and its hash: a proposed file's own bytes, the file with a
// values card's change, or with a recommendation's one key set.
func (s *Store) render(ctx context.Context, p *Proposal, old []byte, existed bool) (data []byte, sum string, err error) {
	if p.Card {
		if data, err = s.renderCard(ctx, p, old, existed); err != nil {
			return nil, "", err
		}

		return data, Sum(data), nil
	}

	if p.Setting == "" {
		data, err = s.Content(ctx, p)

		return data, p.SHA, err
	}

	if !existed || p.Recommendation == nil {
		return nil, "", fmt.Errorf("%w: %s", ErrGone, p.Display())
	}

	data, err = config.SetEntry(old, p.Setting, p.Recommendation.Value, p.Recommendation.Entry)
	if err != nil {
		return nil, "", err
	}

	return data, Sum(data), nil
}

// patchOf is the diff from the file as it is to the proposal, which for a deletion is no file.
func patchOf(ctx context.Context, p *Proposal, old []byte, existed bool, data []byte) (string, error) {
	if p.Deletes() {
		return DeletePatch(ctx, p.Display(), old)
	}

	return Patch(ctx, p.Display(), old, existed, data, p.Exec)
}

// Hooks are what a target adds to the write: Check refuses bytes its reader would refuse, Commit records the written
// file in its repo. Any hook may be nil.
type Hooks struct {
	Check func(ctx context.Context, p *Proposal, data []byte) error
	// Running asks the installed build after Check: its config.ErrRefused leaves the write to a reload.
	Running func(ctx context.Context, p *Proposal, data []byte) error
	Commit  func(ctx context.Context, p *Proposal) (note string, err error)
	// Effective are a config file's values in effect by `section.key`.
	Effective func(data []byte) (map[string]string, error)
	// Applied runs in the settling transaction of a recommendation, old the value the file held.
	Applied func(ctx context.Context, tx *sql.Tx, p *Proposal, old string) error
	// Record is what the apply keeps of the change from old to data, read before the write; its error keeps nothing.
	Record func(ctx context.Context, old, data []byte) (string, error)
}

// ValueIn is key's value in effect in data, "" without Effective.
func (h Hooks) ValueIn(data []byte, key string) (string, error) {
	if h.Effective == nil {
		return "", nil
	}

	values, err := h.Effective(data)
	if err != nil {
		return "", fmt.Errorf("settings in effect: %w", err)
	}

	return values[key], nil
}

// Set is data with key set and the value in effect before; entry is SetEntry's. A change of another setting is
// refused: a step named in config.yml replaces its whole default entry.
func (h Hooks) Set(data []byte, key, value string, entry map[string]string) (out []byte, was string, err error) {
	if out, err = config.SetEntry(data, key, value, entry); err != nil || h.Effective == nil {
		return out, "", err
	}

	before, err := h.Effective(data)
	if err != nil {
		return nil, "", fmt.Errorf("settings in effect: %w", err)
	}

	was = before[key]

	if _, err = h.effectiveAlone(before, out, key, "setting"); err != nil {
		return nil, was, err
	}

	return out, was, nil
}

// Unset is data without key, back to its default; entry is SetEntry's. A change of another setting and a value left
// other than the default are refused.
func (h Hooks) Unset(data []byte, key string, entry map[string]string) (out []byte, err error) {
	if out, err = config.Unset(data, key, entry); err != nil || h.Effective == nil {
		return out, err
	}

	before, err := h.Effective(data)
	if err != nil {
		return nil, fmt.Errorf("settings in effect: %w", err)
	}

	after, err := h.effectiveAlone(before, out, key, "removing")
	if err != nil {
		return nil, err
	}

	want, err := h.ValueIn(nil, key)
	if err != nil {
		return nil, err
	}

	if got := after[key]; got != want {
		return nil, fmt.Errorf("%w: without %s it is %s, not %s, as the file keeps other values beside it",
			ErrNotDefault, key, cmp.Or(got, unset), cmp.Or(want, unset))
	}

	return out, nil
}

// effectiveAlone are the values in effect in out; act on key must change no other of before.
func (h Hooks) effectiveAlone(before map[string]string, out []byte, key, act string) (map[string]string, error) {
	after, err := h.Effective(out)
	if err != nil {
		return nil, fmt.Errorf("settings in effect: %w", err)
	}

	names := maps.Clone(before)
	maps.Copy(names, after)

	for _, k := range slices.Sorted(maps.Keys(names)) {
		// A parent's own row, such as an empty `steps`, goes once it has the key.
		if k != key && !strings.HasPrefix(key, k+".") && before[k] != after[k] {
			return nil, fmt.Errorf("%s %s %w %s", act, key, ErrOtherSetting, k)
		}
	}

	return after, nil
}

// unset names a setting with no value.
const unset = "unset"

// Edit is one key of config.yml the user sets on the page; an empty Value takes it back to its default. Entry is
// SetEntry's.
type Edit struct {
	Key, Value string
	Entry      map[string]string
}

// EditSetting writes e into root's config.yml, whose hash the page showed is seen, by the same check and write as
// Apply.
func EditSetting(ctx context.Context, root, seen string, e Edit, h Hooks) error {
	p := &Proposal{Target: Plain, Root: root, Path: ConfigFile, Setting: e.Key}

	old, cur, err := Current(p.Root, p.Path)
	if err != nil {
		return err
	}

	if cur == "" || cur != seen {
		return fmt.Errorf("%w: %s", ErrMoved, p.Display())
	}

	var data []byte
	if e.Value == "" {
		data, err = h.Unset(old, e.Key, e.Entry)
	} else {
		data, _, err = h.Set(old, e.Key, e.Value, e.Entry)
	}

	if errors.Is(err, config.ErrEdit) {
		return fmt.Errorf("%w; %s", err, config.ByHand(e.Key, e.Value))
	}

	if err != nil || bytes.Equal(data, old) {
		return err
	}

	// A proposal without a SHA is a deletion.
	p.Base, p.SHA = cur, Sum(data)

	own := Hooks{Check: h.Check}
	if _, err = own.check(ctx, p, data, cur); err != nil {
		return err
	}

	_, err = writeAndCommit(ctx, p, data, old, true, h.Commit)

	return err
}

// Apply writes an open proposal over the file the user saw, whose hash is seen ("" for a missing one); a non-git
// target keeps the old file as .bak. A file already holding the bytes settles it with nothing written. One the installed
// build refuses stays open with AgreedAt set, for a reload to write. SettleSwitch, not Apply, settles a switch.
func (s *Store) Apply(ctx context.Context, id int64, seen string, h Hooks) (*Proposal, error) {
	p, err := s.openOne(ctx, id)
	if err != nil {
		return nil, err
	}

	if p.IsSwitch() {
		return nil, refuseSwitch(p)
	}

	old, cur, err := Current(p.Root, p.Path)
	if err != nil {
		return nil, err
	}

	// A recommendation renders over the file, so only the one the page showed will do.
	if p.Setting != "" && cur != seen {
		return nil, fmt.Errorf("%w: %s", ErrMoved, p.Display())
	}

	data, sum, err := s.render(ctx, p, old, cur != "")

	switch {
	case err != nil:
		return nil, err
	case cur == sum:
		return s.held(ctx, p, h)
	case cur != seen:
		return nil, fmt.Errorf("%w: %s", ErrMoved, p.Display())
	}

	was := ""

	if p.Setting != "" {
		if _, was, err = h.Set(old, p.Setting, p.Recommendation.Value, p.Recommendation.Entry); err != nil {
			return nil, err
		}
	}

	waits, err := h.check(ctx, p, data, cur)
	if err != nil {
		return nil, err
	}

	if waits {
		return p, s.agree(ctx, p)
	}

	var patch string

	if !p.Target.Git() {
		if patch, err = patchOf(ctx, p, old, cur != "", data); err != nil {
			return nil, err
		}
	}

	settings := h.settings(ctx, old, data)

	note, err := writeAndCommit(ctx, p, data, old, cur != "", h.Commit)
	if err != nil {
		return nil, err
	}

	err = store.Tx(ctx, s.db, func(ctx context.Context, tx *sql.Tx) error {
		if serr := s.settle(ctx, tx, p, Applied, "user", p.appliedNote(was, note), patch, Open); serr != nil {
			return serr
		}

		if serr := s.keepSettings(ctx, tx, p.ID, settings); serr != nil {
			return serr
		}

		if p.Setting == "" || h.Applied == nil {
			return nil
		}

		return h.Applied(ctx, tx, p, was)
	})

	return p, err
}

// appliedNote is the commit's note, after a recommendation's key and its values.
func (p *Proposal) appliedNote(was, note string) string {
	if p.Setting == "" {
		return note
	}

	return strings.TrimSuffix(fmt.Sprintf("%s: %s → %s; %s", p.Setting, cmp.Or(was, unset), p.Recommendation.Value, note), "; ")
}

// settings are what Record says of the write, "" when it cannot: an apply never fails on them.
func (h Hooks) settings(ctx context.Context, old, data []byte) string {
	if h.Record == nil {
		return ""
	}

	text, err := h.Record(ctx, old, data)
	if err != nil {
		return ""
	}

	return text
}

// AppliedPatch is the diff a non-git proposal's apply wrote, "" for any other.
func (s *Store) AppliedPatch(ctx context.Context, id int64) (string, error) {
	patch, err := store.One(ctx, s.db, func(sc store.Scanner) (string, error) {
		var t string

		err := sc.Scan(&t)

		return t, err
	}, `SELECT applied_patch FROM proposal WHERE id = ?`, id)
	if err != nil {
		return "", fmt.Errorf("applied patch of proposal %d: %w", id, err)
	}

	return patch, nil
}

// AppliedSettings are the settings a config.yml proposal's apply wrote, as Hooks.Record gave them, "" for none.
func (s *Store) AppliedSettings(ctx context.Context, id int64) (string, error) {
	text, err := store.One(ctx, s.db, func(sc store.Scanner) (string, error) {
		var t string

		err := sc.Scan(&t)

		return t, err
	}, `SELECT applied_settings FROM proposal WHERE id = ?`, id)
	if err != nil {
		return "", fmt.Errorf("applied settings of proposal %d: %w", id, err)
	}

	return text, nil
}

// keepSettings names the column only when there is text: a start applies before the migration that adds it.
func (s *Store) keepSettings(ctx context.Context, tx *sql.Tx, id int64, text string) error {
	if text == "" {
		return nil
	}

	if _, err := store.Exec(ctx, tx, `UPDATE proposal SET applied_settings = ? WHERE id = ?`, text, id); err != nil {
		return fmt.Errorf("settings of proposal %d: %w", id, err)
	}

	return nil
}

// check runs Check and Running, then makes sure the file still has the hash cur it had before; waits says the installed
// build refuses data.
func (h Hooks) check(ctx context.Context, p *Proposal, data []byte, cur string) (waits bool, err error) {
	refusal := func(err error) error {
		if p.Card {
			return cardRefusal(p, err)
		}

		return fmt.Errorf("%s refused: %w", p.Display(), err)
	}

	if h.Check != nil {
		if err = h.Check(ctx, p, data); err != nil {
			return false, refusal(err)
		}
	}

	if h.Running != nil {
		err = h.Running(ctx, p, data)
		if waits = errors.Is(err, config.ErrRefused); err != nil && !waits {
			return false, refusal(err)
		}
	}

	if _, now, cerr := Current(p.Root, p.Path); cerr != nil || now != cur {
		return false, fmt.Errorf("%w: %s", ErrMoved, p.Display())
	}

	return waits, nil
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

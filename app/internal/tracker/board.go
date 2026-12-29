package tracker

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"patrol/internal/bus"
	"patrol/internal/journal"
)

// ItemView is an item with everything the page shows of it.
type ItemView struct {
	ItemSummary `tstype:",extends"`

	Docs  map[string]json.RawMessage `json:"docs,omitempty"` // the latest version of each kind
	Steps []Step                     `json:"steps,omitempty"`
	Asks  []Ask                      `json:"asks,omitempty"`
}

// Decided is the runner's last decision on an item: the step it leads to, why it starts no work ("" when it does) and
// when that step or reason was first decided.
type Decided struct {
	Step   string `json:"step,omitempty"`
	Reason string `json:"reason,omitempty"`
	At     int64  `json:"at"`
}

// eventsPerItem bounds a card's events to the newest.
const eventsPerItem = 100

// cardEvents are the feed kinds a card shows; steps, comments, asks and files have their own rows.
const cardEvents = `'item.state', 'item.retried', 'item.accepted', 'item.groomed', 'item.doc', 'item.problem', 'item.mr', 'item.review',
	'patrol.error', 'deputy.verdict', 'deputy.told'`

// Board is the open issues, full, and those settled since, lean.
// A card, open or settled, is kept between builds and read again only when its row, journal, deliveries or an unended step moved.
func (s *Store) Board(ctx context.Context, since int64) ([]ItemView, error) {
	items, revs, err := s.boardItems(ctx, since)
	if err != nil {
		return nil, err
	}

	ids := make([]int64, len(items))
	for k := range items {
		ids[k] = items[k].ID
	}

	stamps, err := s.cardStamps(ctx, ids)
	if err != nil {
		return nil, err
	}

	views := make([]ItemView, len(items))
	hit := s.cachedCards(views, revs, stamps)

	var miss []Item

	for k := range items {
		if !hit[k] {
			miss = append(miss, items[k])
		}
	}

	fresh, err := s.fillMissed(ctx, miss)
	if err != nil {
		return nil, err
	}

	for k, n := 0, 0; k < len(views); k++ {
		if !hit[k] {
			views[k] = fresh[n]
			n++
		}
	}

	s.remember(items, revs, views, hit, stamps)

	dropLean(views)

	return views, errors.Join(s.withDecisions(ctx, views), s.withExpects(ctx, views))
}

// itemRev is the rev and created of an issue row; the rev moves on every write to the row.
type itemRev struct{ id, rev, created int64 }

// boardItems are the issues of Board's window by id with the rev each was seen at; a full row is read only for an id
// whose rev or created differs from the cached one, and the cache forgets the ids that left the window.
func (s *Store) boardItems(ctx context.Context, since int64) ([]Item, []itemRev, error) {
	revs, err := s.windowRevs(ctx, `kind = 'issue' AND (state NOT IN ('done', 'wontfix', 'merged') OR closed >= ?)`, []any{since})
	if err != nil {
		return nil, nil, err
	}

	s.boardMu.Lock()
	defer s.boardMu.Unlock()

	var stale []int64

	for _, r := range revs {
		if c, ok := s.itemCache[r.id]; !ok || !c.at(r) {
			stale = append(stale, r.id)
		}
	}

	fresh, err := s.readItems(ctx, stale)
	if err != nil {
		return nil, nil, err
	}

	items, seen := s.cacheItems(revs, fresh)

	return items, seen, nil
}

func (c *cachedItem) at(r itemRev) bool { return c.rev == r.rev && c.created == r.created }

// cacheItems stores the fresh rows, forgets the cached ids outside revs and returns the rows of revs, left out one deleted meanwhile.
// With nothing fresh and revs as in the last build it returns that build's slices, which no caller writes. The caller holds boardMu.
func (s *Store) cacheItems(revs []itemRev, fresh map[int64]Item) ([]Item, []itemRev) {
	if len(fresh) == 0 && slices.Equal(revs, s.lastRevs) {
		return s.lastItems, s.lastSeen
	}

	items, seen, window := make([]Item, 0, len(revs)), make([]itemRev, 0, len(revs)), make(map[int64]bool, len(revs))

	for _, r := range revs {
		if it, ok := fresh[r.id]; ok {
			s.itemCache[r.id] = cachedItem{item: it, rev: r.rev, created: r.created}
		}

		if c, ok := s.itemCache[r.id]; ok && c.at(r) {
			items, seen, window[r.id] = append(items, c.item), append(seen, r), true
		}
	}

	for id := range s.itemCache {
		if !window[id] {
			delete(s.itemCache, id)
		}
	}

	s.lastRevs, s.lastItems, s.lastSeen = revs, items, seen

	return items, seen
}

// windowRevs are the rev and created of the items the where clause selects, by id.
func (s *Store) windowRevs(ctx context.Context, where string, args []any) ([]itemRev, error) {
	var revs []itemRev

	err := s.eachRow(ctx, `SELECT id, rev, created FROM item WHERE `+where+` ORDER BY id`, args,
		func(scan func(...any) error) error {
			var r itemRev

			if serr := scan(&r.id, &r.rev, &r.created); serr != nil {
				return serr
			}

			revs = append(revs, r)

			return nil
		})

	return revs, err
}

// readItems reads the full rows of the ids; one deleted meanwhile has no entry.
func (s *Store) readItems(ctx context.Context, ids []int64) (map[int64]Item, error) {
	out := make(map[int64]Item, len(ids))
	if len(ids) == 0 {
		return out, nil
	}

	raw, err := json.Marshal(ids)
	if err != nil {
		return nil, fmt.Errorf("board: %w", err)
	}

	rows, err := s.items(ctx, `WHERE id IN (SELECT value FROM json_each(?))`, string(raw))
	if err != nil {
		return nil, fmt.Errorf("board: %w", err)
	}

	for k := range rows {
		out[rows[k].ID] = rows[k]
	}

	return out, nil
}

// dropLean leaves the steps, trail, body and files out of the settled views; the cache keeps them.
func dropLean(views []ItemView) {
	for k := range views {
		if settled(views[k].State) {
			views[k].Steps, views[k].Trail, views[k].Body, views[k].Files = nil, nil, "", nil
		}
	}
}

// cachedCards puts into views the cards whose item row, stamp and steps are as cached, without an unended step; hit marks them.
func (s *Store) cachedCards(views []ItemView, revs []itemRev, stamps map[int64]cardStamp) (hit []bool) {
	hit = make([]bool, len(revs))

	s.cardMu.Lock()
	defer s.cardMu.Unlock()

	for k, r := range revs {
		e, ok := s.cardCache[r.id]
		if ok && e.stamp == stamps[r.id] && e.rev == r.rev && e.created == r.created && !unended(e.view.Steps) {
			views[k], hit[k] = e.view, true
		}
	}

	return hit
}

// remember keeps the freshly read cards and forgets those no longer on the board.
func (s *Store) remember(items []Item, revs []itemRev, views []ItemView, hit []bool, stamps map[int64]cardStamp) {
	s.cardMu.Lock()
	defer s.cardMu.Unlock()

	for k := range items {
		if !hit[k] {
			id := items[k].ID
			s.cardCache[id] = cachedCard{view: views[k], rev: revs[k].rev, created: revs[k].created, stamp: stamps[id]}
		}
	}

	if len(s.cardCache) == len(items) {
		return
	}

	keep := make(map[int64]bool, len(items))
	for k := range items {
		keep[items[k].ID] = true
	}

	for id := range s.cardCache {
		if !keep[id] {
			delete(s.cardCache, id)
		}
	}
}

func unended(steps []Step) bool {
	return slices.ContainsFunc(steps, func(st Step) bool { return st.Ended == 0 })
}

// fillMissed fills the items by their ids, lean as Board shows them: the settled ones are not in the full set.
func (s *Store) fillMissed(ctx context.Context, items []Item) ([]ItemView, error) {
	if len(items) == 0 {
		s.boardMu.Lock()
		clear(s.stepCache)
		s.boardMu.Unlock()

		return nil, nil
	}

	ids, live := make([]int64, len(items)), []int64{}

	for k := range items {
		ids[k] = items[k].ID

		if !settled(items[k].State) {
			live = append(live, items[k].ID)
		}
	}

	raw, err := json.Marshal(ids)
	if err != nil {
		return nil, fmt.Errorf("board: %w", err)
	}

	rawLive, err := json.Marshal(live)
	if err != nil {
		return nil, fmt.Errorf("board: %w", err)
	}

	const ofIDs = `(SELECT value FROM json_each(?))`

	sets := &idSets{open: idSet{sql: ofIDs, args: []any{string(raw)}}, full: idSet{sql: ofIDs, args: []any{string(rawLive)}}, issues: true}

	return s.fillIDs(ctx, items, sets, true)
}

// cardStamp is what a card was read at: its newest journal seq, newest delivery and the deliveries' states summed as ranks.
type cardStamp struct{ seq, talk, moved int64 }

// cardStamps is the stamp of each item, zero for one with no event or delivery.
func (s *Store) cardStamps(ctx context.Context, ids []int64) (map[int64]cardStamp, error) {
	out := make(map[int64]cardStamp, len(ids))
	if len(ids) == 0 {
		return out, nil
	}

	raw, err := json.Marshal(ids)
	if err != nil {
		return nil, fmt.Errorf("board stamps: %w", err)
	}

	err = s.eachRow(ctx, `SELECT i.value, coalesce((SELECT max(seq) FROM event WHERE item = i.value), 0),
			coalesce(t.talk, 0), coalesce(t.moved, 0)
		FROM json_each(?) i LEFT JOIN `+bus.ItemTalkStamps()+` t ON t.item = i.value`, []any{string(raw)},
		func(scan func(...any) error) error {
			var (
				id int64
				st cardStamp
			)

			if serr := scan(&id, &st.seq, &st.talk, &st.moved); serr != nil {
				return serr
			}

			out[id] = st

			return nil
		})

	return out, err
}

// Cards are the open items of kind full, those settled since and the unseen ones lean, each kept until it moves.
func (s *Store) Cards(ctx context.Context, kind Kind, since int64) ([]ItemView, error) {
	revs, err := s.windowRevs(ctx, `kind = ? AND (state NOT IN ('done', 'wontfix', 'merged') OR closed >= ? OR unseen = 1)`,
		[]any{string(kind), since})
	if err != nil {
		return nil, err
	}

	ids := make([]int64, len(revs))
	for k := range revs {
		ids[k] = revs[k].id
	}

	stamps, err := s.cardStamps(ctx, ids)
	if err != nil {
		return nil, err
	}

	views, hit, miss := s.cachedKind(kind, revs, stamps)

	fresh, err := s.fillKind(ctx, miss)
	if err != nil {
		return nil, err
	}

	views = s.rememberKind(kind, revs, stamps, views, hit, fresh)

	return views, s.withDecisions(ctx, views)
}

// cachedKind puts into views the cards of kind as cached for the revs and stamps; hit marks them, miss lists the other ids.
func (s *Store) cachedKind(kind Kind, revs []itemRev, stamps map[int64]cardStamp) (views []ItemView, hit []bool, miss []int64) {
	views, hit, miss = make([]ItemView, len(revs)), make([]bool, len(revs)), []int64{}

	s.kindMu.Lock()
	defer s.kindMu.Unlock()

	for k, r := range revs {
		e, ok := s.kindCache[kind][r.id]
		if ok && e.stamp == stamps[r.id] && e.rev == r.rev && e.created == r.created && !unended(e.view.Steps) {
			views[k], hit[k] = e.view, true
		} else {
			miss = append(miss, r.id)
		}
	}

	return views, hit, miss
}

// rememberKind keeps the fresh cards, forgets the ids of kind outside revs and returns the window's cards, new slice.
func (s *Store) rememberKind(kind Kind, revs []itemRev, stamps map[int64]cardStamp, views []ItemView, hit []bool,
	fresh map[int64]ItemView) []ItemView {
	out := make([]ItemView, 0, len(revs))
	window := make(map[int64]bool, len(revs))

	s.kindMu.Lock()
	defer s.kindMu.Unlock()

	cache := s.kindCache[kind]
	if cache == nil {
		cache = map[int64]cachedCard{}
		s.kindCache[kind] = cache
	}

	for k, r := range revs {
		v := views[k]

		if !hit[k] {
			f, ok := fresh[r.id]
			if !ok {
				continue
			}

			v = f
			cache[r.id] = cachedCard{view: v, rev: r.rev, created: r.created, stamp: stamps[r.id]}
		}

		out, window[r.id] = append(out, v), true
	}

	for id := range cache {
		if !window[id] {
			delete(cache, id)
		}
	}

	return out
}

// fillKind fills the items of the ids lean, the open ones full; one deleted meanwhile has no entry.
func (s *Store) fillKind(ctx context.Context, ids []int64) (map[int64]ItemView, error) {
	rows, err := s.readItems(ctx, ids)
	if err != nil {
		return nil, err
	}

	items, live := make([]Item, 0, len(rows)), []int64{}

	for _, id := range ids {
		if it, ok := rows[id]; ok {
			items = append(items, it)

			if !settled(it.State) {
				live = append(live, id)
			}
		}
	}

	out := make(map[int64]ItemView, len(items))
	if len(items) == 0 {
		return out, nil
	}

	raw, err := json.Marshal(ids)
	if err != nil {
		return nil, fmt.Errorf("board: %w", err)
	}

	rawLive, err := json.Marshal(live)
	if err != nil {
		return nil, fmt.Errorf("board: %w", err)
	}

	const ofIDs = `(SELECT value FROM json_each(?))`

	sets := &idSets{open: idSet{sql: ofIDs, args: []any{string(raw)}}, full: idSet{sql: ofIDs, args: []any{string(rawLive)}}}

	cards, err := s.fillIDs(ctx, items, sets, true)
	if err != nil {
		return nil, err
	}

	for k := range cards {
		out[cards[k].ID] = cards[k]
	}

	return out, nil
}

// Issue is the item of any kind with everything the page shows of it, settled or not; ErrNoItem when there is none.
func (s *Store) Issue(ctx context.Context, id int64) (ItemView, error) {
	it, err := s.Get(ctx, id)
	if err != nil {
		return ItemView{}, err
	}

	one := oneItem(id)

	cards, err := s.fillIDs(ctx, []Item{it}, &idSets{open: one, full: one}, false)
	if err != nil {
		return ItemView{}, err
	}

	err = errors.Join(s.withDecisions(ctx, cards), s.withExpects(ctx, cards))

	return cards[0], err
}

// IssueFeed is Issue with every feed event, not the newest eventsPerItem; the banter page reads it.
func (s *Store) IssueFeed(ctx context.Context, id int64) (ItemView, error) {
	it, err := s.Get(ctx, id)
	if err != nil {
		return ItemView{}, err
	}

	one := oneItem(id)

	cards, err := s.fillIDs(ctx, []Item{it}, &idSets{open: one, full: one, uncapped: true}, false)
	if err != nil {
		return ItemView{}, err
	}

	err = errors.Join(s.withDecisions(ctx, cards), s.withExpects(ctx, cards))

	return cards[0], err
}

// openOf is the subquery of the ids the where clause selects.
func openOf(where string) string { return `(SELECT id FROM item ` + where + `)` }

// cards reads the items the clause selects as full cards; open selects their ids.
func (s *Store) cards(ctx context.Context, clause string, args []any, open string, openArgs []any) ([]ItemView, error) {
	items, err := s.items(ctx, clause, args...)
	if err != nil {
		return nil, fmt.Errorf("board: %w", err)
	}

	return s.fill(ctx, items, open, openArgs, open, openArgs, false)
}

// fill gives the items their rows; open selects their ids, full those of them read whole.
func (s *Store) fill(ctx context.Context, items []Item, open string, openArgs []any, full string, fullArgs []any,
	lean bool) ([]ItemView, error) {
	return s.fillIDs(ctx, items, &idSets{open: idSet{sql: open, args: openArgs}, full: idSet{sql: full, args: fullArgs}}, lean)
}

// fillIDs is fill with the id sets made.
func (s *Store) fillIDs(ctx context.Context, items []Item, ids *idSets, lean bool) ([]ItemView, error) {
	cards := make([]ItemView, 0, len(items))
	for k := range items {
		cards = append(cards, ItemView{Item: items[k], Docs: map[string]json.RawMessage{}})
	}

	byID := make(map[int64]*ItemView, len(cards))
	for k := range cards {
		byID[cards[k].ID] = &cards[k]
	}

	if ferr := s.fillCards(ctx, byID, ids, lean); ferr != nil {
		return nil, ferr
	}

	for k := range cards {
		c := &cards[k]
		c.Column, c.Route = ColumnOf(c), RouteOf(c.Kind, &c.Shape, c.State, c.Steps, c.Asks)
		c.Banter = BanterRows(c)
	}

	if lean {
		if err := s.leanCards(ctx, cards, ids); err != nil {
			return nil, err
		}
	}

	for k := range cards {
		Summarize(&cards[k])
	}

	return cards, nil
}

// idSet is a subquery selecting item ids, with its args.
type idSet struct {
	sql  string
	args []any
	one  bool // selects a single item
}

// oneItem is the set of item id alone.
func oneItem(id int64) idSet { return idSet{sql: openOf(`WHERE id = ?`), args: []any{id}, one: true} }

// kindColumn is event's kind column in a query filtered by the set. For one item the + keeps SQLite off event_kind,
// which it picks over event_item on a database without statistics.
func (s idSet) kindColumn() string {
	if s.one {
		return "+kind"
	}

	return "kind"
}

// idSets are the items a fill reads: open the whole fill, full those among them read whole; issues: Board's, with kept step outputs.
type idSets struct {
	open, full idSet
	issues     bool
	uncapped   bool // every event, not the newest eventsPerItem
}

// AnsweredAsk tells an ask the user answered; a closed one is no answer.
func AnsweredAsk(a *Ask) bool { return a.AnswerKey != "" && a.AnswerKey != AnswerClosed }

// ShownStep tells a step the banter draws: every one but a groom still running.
func ShownStep(s *Step) bool { return s.Step != StepGroom || s.Ended != 0 }

// SettledUserAction tells a settled action asked of the user, which the banter draws as an ask and its answer.
func SettledUserAction(a *Action) bool { return a.State != openAction && a.Agent == "" }

// askTalk counts each ask's question and, once the user answered it, its answer.
func askTalk(asks []Ask) (n int) {
	for k := range asks {
		n++

		if AnsweredAsk(&asks[k]) {
			n++
		}
	}

	return n
}

// shownSteps counts the steps the banter draws.
func shownSteps(steps []Step) (n int) {
	for k := range steps {
		if ShownStep(&steps[k]) {
			n++
		}
	}

	return n
}

// BanterRows counts the comment rows a card's banter draws: the filing, comments, asks and answers, two per user
// action, steps and calls.
func BanterRows(c *ItemView) int {
	n := 1 + len(c.Comments) + askTalk(c.Asks) + shownSteps(c.Steps) + len(c.Calls)

	for k := range c.Actions {
		if SettledUserAction(&c.Actions[k]) {
			n += 2
		}
	}

	return n
}

// leanCards cuts each settled card's asks once its stats are counted, and its Talk counts what the cut leaves out;
// its Banter adds the comments and calls a lean card does not hold.
func (s *Store) leanCards(ctx context.Context, cards []ItemView, ids *idSets) error {
	byID := map[int64]*ItemView{}

	for k := range cards {
		c := &cards[k]
		if !settled(c.State) {
			continue
		}

		byID[c.ID] = c
		c.Lean = true
		c.Talk += askTalk(c.Asks) + shownSteps(c.Steps)
		c.Asks = nil
	}

	if len(byID) == 0 {
		return nil
	}

	cut := `item IN ` + ids.open.sql + ` AND item NOT IN ` + ids.full.sql
	args := slices.Concat(ids.open.args, ids.full.args)

	return s.eachRow(ctx, `SELECT item, count(*) FROM (
		`+bus.CommentItems(cut)+`
		UNION ALL SELECT item FROM event WHERE kind = '`+EventExpert+`' AND `+cut+`) GROUP BY item`, slices.Concat(args, args),
		func(scan func(...any) error) error {
			var id, n int

			if err := scan(&id, &n); err != nil {
				return err
			}

			if c := byID[int64(id)]; c != nil {
				c.Talk += n
				c.Banter += n
			}

			return nil
		})
}

// unheld leaves out the items another item was merged into or split from.
const unheld = `id NOT IN (SELECT merged_into FROM item WHERE merged_into IS NOT NULL)
	AND id NOT IN (SELECT parent FROM item WHERE parent IS NOT NULL)`

// notDep leaves out the items named in the deps of the latest groom of an unsettled item, whose briefs read their shots.
const notDep = `id NOT IN (SELECT j.value FROM item o
		JOIN item_doc d ON d.item = o.id AND d.kind = 'groom'
			AND d.version = (SELECT max(version) FROM item_doc WHERE item = o.id AND kind = 'groom'),
		json_each(d.body, '$.deps') j
		WHERE o.state NOT IN ('done', 'wontfix', 'merged'))`

// orphanEvents are the events of items with no row, which no open subscription still waits on.
const orphanEvents = `FROM event WHERE item != 0 AND item NOT IN (SELECT id FROM item) AND ` + bus.Unpassed

// OrphanEvents counts the events Prune drops for items that are gone.
func (s *Store) OrphanEvents(ctx context.Context) (int, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) `+orphanEvents).Scan(&n); err != nil {
		return 0, fmt.Errorf("count orphan events: %w", err)
	}

	return n, nil
}

// Settled lists the ids of the items of the kind settled before cutoff that Prune deletes: the seen ones, and the unseen
// ones when unseen is set.
func (s *Store) Settled(ctx context.Context, kind Kind, cutoff int64, unseen bool) ([]int64, error) {
	old, err := s.items(ctx, `WHERE kind = ? AND state IN ('done', 'wontfix', 'merged') AND closed < ?
		AND (unseen = 0 OR ?) AND `+unheld+` AND `+notDep, kind, cutoff, unseen)
	if err != nil {
		return nil, fmt.Errorf("settled: %w", err)
	}

	ids := make([]int64, 0, len(old))
	for k := range old {
		ids = append(ids, old[k].ID)
	}

	return ids, nil
}

// Prune deletes the items Settled lists with their rows and files; it returns their ids.
func (s *Store) Prune(ctx context.Context, work string, kind Kind, cutoff int64, unseen bool) ([]int64, error) {
	ids, err := s.Settled(ctx, kind, cutoff, unseen)
	if err != nil {
		return nil, fmt.Errorf("prune: %w", err)
	}

	err = s.change(ctx, func(t *txn) error {
		for _, id := range ids {
			if derr := t.deleteItem(ctx, id); derr != nil {
				return derr
			}
		}

		_, derr := t.ExecContext(ctx, `DELETE `+orphanEvents)
		if derr != nil {
			return fmt.Errorf("prune orphan events: %w", derr)
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	for _, id := range ids {
		_ = os.RemoveAll(ItemDir(work, id))
	}

	return ids, nil
}

// Delete removes one settled item with its rows and files, unless another item was merged into it.
func (s *Store) Delete(ctx context.Context, work string, id int64) error {
	gone, err := s.items(ctx, `WHERE id = ? AND state IN ('done', 'wontfix', 'merged') AND `+unheld, id)
	if err != nil {
		return fmt.Errorf("delete: %w", err)
	}

	if len(gone) == 0 {
		return fmt.Errorf("%w: #%d is open, holds a merged item or is another's parent", ErrInvalid, id)
	}

	if cerr := s.change(ctx, func(t *txn) error { return t.deleteItem(ctx, id) }); cerr != nil {
		return cerr
	}

	if rerr := os.RemoveAll(ItemDir(work, id)); rerr != nil {
		return fmt.Errorf("delete #%d files: %w", id, rerr)
	}

	return nil
}

// SweepDirs removes the numeric dirs under work/shared/items whose item has no row; it returns their ids.
// The dirs are listed before the ids are read, so the dir of an item filed in between stays.
func (s *Store) SweepDirs(ctx context.Context, work string) ([]int64, error) {
	orphans, err := s.OrphanDirs(ctx, work)
	if err != nil {
		return nil, err
	}

	var gone []int64

	for _, id := range orphans {
		if rerr := os.RemoveAll(ItemDir(work, id)); rerr != nil {
			return gone, fmt.Errorf("sweep items: %w", rerr)
		}

		gone = append(gone, id)
	}

	return gone, nil
}

// OrphanDirs lists the numeric dirs under work/shared/items whose item has no row, removing nothing.
// The dirs are listed before the ids are read, so the dir of an item filed in between is not listed.
func (s *Store) OrphanDirs(ctx context.Context, work string) ([]int64, error) {
	entries, err := os.ReadDir(filepath.Join(work, "shared", "items"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("sweep items: %w", err)
	}

	live, err := s.liveIDs(ctx)
	if err != nil {
		return nil, err
	}

	var orphans []int64

	for _, e := range entries {
		id, perr := strconv.ParseInt(e.Name(), 10, 64)
		if perr != nil || !e.IsDir() || live[id] || strconv.FormatInt(id, 10) != e.Name() {
			continue
		}

		orphans = append(orphans, id)
	}

	return orphans, nil
}

func (s *Store) liveIDs(ctx context.Context) (map[int64]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM item`)
	if err != nil {
		return nil, fmt.Errorf("sweep items: %w", err)
	}
	defer func() { _ = rows.Close() }()

	live := map[int64]bool{}

	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("sweep items: %w", err)
		}

		live[id] = true
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("sweep items: %w", err)
	}

	return live, nil
}

func (t *txn) deleteItem(ctx context.Context, id int64) error {
	for _, table := range []string{"item_artifact", "item_finding", "item_early", "item_step", "item_doc"} {
		if _, err := t.ExecContext(ctx, `DELETE FROM `+table+` WHERE item = ?`, id); err != nil {
			return fmt.Errorf("prune %s: %w", table, err)
		}
	}

	if err := t.closeSettled(ctx, id, bus.ReasonItemDeleted); err != nil {
		return err
	}

	if _, err := bus.CancelAbout(ctx, t, bus.Topic{Item: id}, bus.ReasonItemDeleted, t.at); err != nil {
		return fmt.Errorf("cancel subscriptions of item %d: %w", id, err)
	}

	if err := bus.DeleteOfItem(ctx, t, id); err != nil {
		return err
	}

	if _, err := t.ExecContext(ctx, `DELETE FROM event WHERE item = ? AND `+bus.Unpassed, id); err != nil {
		return fmt.Errorf("prune events: %w", err)
	}

	if _, err := t.ExecContext(ctx, `DELETE FROM item WHERE id = ?`, id); err != nil {
		return fmt.Errorf("prune: %w", err)
	}

	return nil
}

func (s *Store) fillCards(ctx context.Context, byID map[int64]*ItemView, ids *idSets, lean bool) error {
	err := s.eachRow(ctx, `SELECT item, kind, body FROM item_doc d
		WHERE (item IN `+ids.full.sql+` OR (kind = 'result' AND item IN `+ids.open.sql+`))
		AND version = (SELECT max(version) FROM item_doc WHERE item = d.item AND kind = d.kind)`, slices.Concat(ids.full.args, ids.open.args),
		func(scan func(...any) error) error {
			var (
				id         int64
				kind, body string
			)

			if err := scan(&id, &kind, &body); err != nil {
				return err
			}

			if c := byID[id]; c != nil {
				c.Docs[kind] = json.RawMessage(body)
			}

			return nil
		})
	if err != nil {
		return err
	}

	if err := s.fillWork(ctx, byID, ids, lean); err != nil {
		return err
	}

	keep := eventsPerItem
	if ids.uncapped {
		keep = math.MaxInt32
	}

	return s.eachRow(ctx, cardEventsQuery(ids.full, keep), ids.full.args,
		func(scan func(...any) error) error {
			var (
				e   journal.Event
				raw string
			)

			if err := scan(&e.Seq, &e.At, &e.Kind, &e.Actor, &e.Text, &e.Item, &e.Step, &raw); err != nil {
				return err
			}

			if c := byID[e.Item]; c != nil {
				e.Payload = json.RawMessage(raw)
				c.Events = append(c.Events, e)
			}

			return nil
		})
}

// cardEventsQuery reads the newest keep card events of each item of full.
func cardEventsQuery(full idSet, keep int) string {
	return `SELECT seq, at, kind, actor, text, item, step, payload FROM (
		SELECT seq, at, kind, actor, text, item, step, payload, row_number() OVER (PARTITION BY item ORDER BY seq DESC) AS n FROM event
		WHERE ` + full.kindColumn() + ` IN (` + cardEvents + `) AND item IN ` + full.sql + `) WHERE n <= ` + strconv.Itoa(keep) + ` ORDER BY seq`
}

// callsQuery reads the expert call events of the items of full.
func callsQuery(full idSet) string {
	return `SELECT seq, at, kind, actor, text, item, step, session, payload FROM event
		WHERE ` + full.kindColumn() + ` = '` + EventExpert + `' AND item IN ` + full.sql + ` ORDER BY seq`
}

// fillWork adds each card's steps, conversation and files, then the stats those steps and asks add up to.
func (s *Store) fillWork(ctx context.Context, byID map[int64]*ItemView, ids *idSets, lean bool) error {
	read := s.stepList

	switch {
	case ids.issues:
		read = s.issueSteps
	case lean:
		read = s.boardSteps
	}

	steps, err := read(ctx, `item IN `+ids.open.sql, ids.open.args...)
	if err != nil {
		return err
	}

	for k := range steps {
		if c := byID[steps[k].Item]; c != nil {
			c.Steps = append(c.Steps, steps[k])
		}
	}

	if err := s.fillTalk(ctx, byID, ids); err != nil {
		return err
	}

	if err := s.fillCalls(ctx, byID, ids.full); err != nil {
		return err
	}

	return s.fillStats(ctx, byID, ids.open)
}

// ExpertAnswered says agent answered an expert call made on the item.
func (s *Store) ExpertAnswered(ctx context.Context, id int64, agent string) (bool, error) {
	var (
		inline     bool
		deliveries []int64
	)

	err := s.eachRow(ctx, `SELECT coalesce(payload ->> 'delivery', 0), payload -> 'answer' IS NOT NULL FROM event
		WHERE kind = ? AND item = ? AND payload ->> 'agent' = ?`, []any{EventExpert, id, agent}, func(scan func(...any) error) error {
		var (
			delivery int64
			answered bool
		)

		if err := scan(&delivery, &answered); err != nil {
			return err
		}

		if delivery > 0 {
			deliveries = append(deliveries, delivery)
		} else if answered {
			inline = true
		}

		return nil
	})
	if err != nil {
		return false, fmt.Errorf("expert calls of #%d: %w", id, err)
	}

	if inline || len(deliveries) == 0 {
		return inline, nil
	}

	calls, err := bus.Calls(ctx, s.db, deliveries)
	if err != nil {
		return false, fmt.Errorf("expert calls of #%d: %w", id, err)
	}

	for _, c := range calls {
		if c.Conversation == bus.ConversationAnswered {
			return true, nil
		}
	}

	return false, nil
}

func (s *Store) fillCalls(ctx context.Context, byID map[int64]*ItemView, full idSet) error {
	var calls []journal.Event

	err := s.eachRow(ctx, callsQuery(full), full.args,
		func(scan func(...any) error) error {
			var (
				e   journal.Event
				raw string
			)

			if err := scan(&e.Seq, &e.At, &e.Kind, &e.Actor, &e.Text, &e.Item, &e.Step, &e.Session, &raw); err != nil {
				return err
			}

			e.Payload = json.RawMessage(raw)
			calls = append(calls, e)

			return nil
		})
	if err != nil {
		return err
	}

	rows, err := s.callRows(ctx, calls)
	if err != nil {
		return err
	}

	if err := s.callVerdicts(ctx, calls); err != nil {
		return err
	}

	for i := range calls {
		if c := byID[calls[i].Item]; c != nil {
			calls[i].Payload = withCallRow(calls[i].Payload, rows)
			c.Calls = append(c.Calls, calls[i])
		}
	}

	return nil
}

// callRows are the question rows the expert events name in their payloads.
func (s *Store) callRows(ctx context.Context, events []journal.Event) (map[int64]bus.CallRow, error) {
	var ids []int64

	for i := range events {
		if id := deliveryOf(events[i].Payload); id > 0 {
			ids = append(ids, id)
		}
	}

	rows, err := bus.Calls(ctx, s.db, ids)
	if err != nil {
		return nil, fmt.Errorf("expert calls: %w", err)
	}

	return rows, nil
}

func deliveryOf(payload json.RawMessage) int64 {
	var p struct {
		Delivery int64 `json:"delivery"`
	}

	_ = json.Unmarshal(payload, &p)

	return p.Delivery
}

// withCallRow puts the question and the answer of the payload's delivery back into it; a payload with none stays as it is.
func withCallRow(payload json.RawMessage, rows map[int64]bus.CallRow) json.RawMessage {
	row, ok := rows[deliveryOf(payload)]
	if !ok {
		return payload
	}

	var m map[string]json.RawMessage
	if json.Unmarshal(payload, &m) != nil {
		return payload
	}

	m["question"], _ = json.Marshal(row.Question) //nolint:errchkjson // a string

	if row.Reply != "" {
		m["answer"] = json.RawMessage(row.Reply)
	}

	out, err := json.Marshal(m)
	if err != nil {
		return payload
	}

	return out
}

// fillStats gives each card its stats, with the state and the ask still open stopped at their start.
func (s *Store) fillStats(ctx context.Context, byID map[int64]*ItemView, open idSet) error {
	rows, err := s.statRows(ctx, 0, open)
	if err != nil {
		return err
	}

	for id, c := range byID {
		st := tally(&c.Item, c.Steps, c.Asks, rows[id], 0)
		c.Stats = &st
	}

	return nil
}

// fillTalk gives each card its questions, actions and, when read whole, its comments, from one read of its deliveries.
func (s *Store) fillTalk(ctx context.Context, byID map[int64]*ItemView, ids *idSets) error {
	full := map[int64]bool{}

	err := s.eachRow(ctx, `SELECT id FROM item WHERE id IN `+ids.full.sql, ids.full.args, func(scan func(...any) error) error {
		var id int64

		if serr := scan(&id); serr != nil {
			return serr
		}

		full[id] = true

		return nil
	})
	if err != nil {
		return err
	}

	open := make([]int64, 0, len(byID))
	for id := range byID {
		open = append(open, id)
	}

	threads, err := bus.About(ctx, s.db, bus.Subject{Items: open})
	if err != nil {
		return fmt.Errorf("board: %w", err)
	}

	for i := range threads {
		if err = fillThread(byID[threads[i].Item], &threads[i], full[threads[i].Item]); err != nil {
			return fmt.Errorf("board: %w", err)
		}
	}

	return s.eachRow(ctx, `SELECT id, item, coalesce(step, 0), coalesce(comment, 0), coalesce(ask, 0), kind, path, label, at
		FROM item_artifact WHERE item IN `+ids.full.sql+` ORDER BY id`, ids.full.args, func(scan func(...any) error) error {
		var a Artifact
		if err := scan(&a.ID, &a.Item, &a.Step, &a.Comment, &a.Ask, &a.Kind, &a.Path, &a.Label, &a.At); err != nil {
			return err
		}

		if card := byID[a.Item]; card != nil {
			card.Artifacts = append(card.Artifacts, a)
		}

		return nil
	})
}

// fillThread puts a delivery on its card by kind: a question to Asks, an action to Actions, an item message to Comments
// when the card is read whole.
func fillThread(card *ItemView, th *bus.Thread, whole bool) error {
	if card == nil {
		return nil
	}

	switch {
	case th.Channel == bus.ChannelItem:
		if !whole {
			return nil
		}

		c, err := commentOf(th)
		if err != nil {
			return err
		}

		card.Comments = append(card.Comments, c)
	case th.Kind == bus.KindQuestion:
		a, err := askOf(th)
		if err != nil {
			return err
		}

		card.Asks = append(card.Asks, a)
	case th.Kind == bus.KindAction:
		a, err := actionOf(th)
		if err != nil {
			return err
		}

		card.Actions = append(card.Actions, a)
	}

	return nil
}

func (s *Store) eachRow(ctx context.Context, q string, args []any, fn func(scan func(...any) error) error) error {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return fmt.Errorf("board: %w", err)
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		if err = fn(rows.Scan); err != nil {
			return fmt.Errorf("board: %w", err)
		}
	}

	if err = rows.Err(); err != nil {
		return fmt.Errorf("board: %w", err)
	}

	return nil
}

// PartChips are the task's parts with their steps, column and route only, for a board chip.
func (s *Store) PartChips(ctx context.Context, task string) ([]ItemView, error) {
	byTask, err := s.PartChipsOf(ctx, []string{task})
	if err != nil {
		return nil, err
	}

	return byTask[task], nil
}

// chipStamp is what a part's chip depends on: row, newest step, unended steps, newest spec, launch usage of ended steps with none.
type chipStamp struct {
	id                                       int64
	task                                     string
	rev, created, step, unended, spec, usage int64
}

// cachedChip is a part's chip with the stamp it was built at.
type cachedChip struct {
	view                                     ItemView
	rev, created, step, unended, spec, usage int64
}

func (c *cachedChip) at(st *chipStamp) bool {
	return c.rev == st.rev && c.created == st.created && c.step == st.step && c.unended == st.unended &&
		c.spec == st.spec && c.usage == st.usage
}

// chipStamps are the stamps of the tasks' parts by id.
func (s *Store) chipStamps(ctx context.Context, tasks []string) ([]chipStamp, error) {
	args := make([]any, 1, 1+len(tasks))
	args[0] = DocSpec

	for _, t := range tasks {
		args = append(args, t)
	}

	var out []chipStamp

	err := s.eachRow(ctx, `SELECT i.id, i.task, i.rev, i.created,
		COALESCE((SELECT max(id) FROM item_step WHERE item = i.id), 0),
		(SELECT count(*) FROM item_step WHERE item = i.id AND ended = 0),
		COALESCE((SELECT max(version) FROM item_doc WHERE item = i.id AND kind = ?), 0),
		COALESCE((SELECT sum(l.tokens + l.minutes) FROM launch l WHERE l.session IN (SELECT session FROM item_step
			WHERE item = i.id AND ended != 0 AND tokens = 0 AND minutes = 0 AND session != '')), 0)
		FROM item i WHERE i.kind = 'part' AND i.task IN (`+marks(len(tasks))+`) ORDER BY i.id`, args,
		func(scan func(...any) error) error {
			var st chipStamp
			if err := scan(&st.id, &st.task, &st.rev, &st.created, &st.step, &st.unended, &st.spec, &st.usage); err != nil {
				return err
			}

			out = append(out, st)

			return nil
		})
	if err != nil {
		return nil, err
	}

	return out, nil
}

func dropOutputs(steps []Step) {
	for k := range steps {
		steps[k].Output = Output{}
	}
}

// PartChipsOf is PartChips of several tasks, by task, its steps without output; a cached part re-reads only its unended steps.
func (s *Store) PartChipsOf(ctx context.Context, tasks []string) (map[string][]ItemView, error) {
	out := map[string][]ItemView{}
	if len(tasks) == 0 {
		return out, nil
	}

	stamps, err := s.chipStamps(ctx, tasks)
	if err != nil {
		return nil, err
	}

	views, miss := s.cachedChips(stamps)

	stale, err := s.refreshOpen(ctx, stamps, views)
	if err != nil {
		return nil, err
	}

	miss = append(miss, stale...)

	fresh, err := s.readChips(ctx, miss, views)
	if err != nil {
		return nil, err
	}

	s.storeChips(stamps, fresh)

	for k := range stamps {
		v, ok := views[stamps[k].id]
		if !ok {
			if v, ok = fresh[stamps[k].id]; !ok {
				continue
			}
		}

		v.Steps, v.After = slices.Clone(v.Steps), slices.Clone(v.After)
		dropOutputs(v.Steps)
		out[v.Task] = append(out[v.Task], v)
	}

	for _, views := range out {
		if err := s.withDecisions(ctx, views); err != nil {
			return nil, err
		}
	}

	return out, nil
}

// cachedChips are the chips the cache holds at their stamps, and the ids of the other parts.
func (s *Store) cachedChips(stamps []chipStamp) (views map[int64]ItemView, miss []int64) {
	s.chipMu.Lock()
	defer s.chipMu.Unlock()

	views = make(map[int64]ItemView, len(stamps))

	for k := range stamps {
		if c, ok := s.chipCache[stamps[k].id]; ok && c.at(&stamps[k]) {
			views[stamps[k].id] = c.view
		} else {
			miss = append(miss, stamps[k].id)
		}
	}

	return views, miss
}

// refreshOpen refreshes the cached parts of stamps with an unended step, dropping the stale ones from views.
func (s *Store) refreshOpen(ctx context.Context, stamps []chipStamp, views map[int64]ItemView) ([]int64, error) {
	var open []int64

	for k := range stamps {
		if _, ok := views[stamps[k].id]; ok && stamps[k].unended > 0 {
			open = append(open, stamps[k].id)
		}
	}

	stale, err := s.refreshUnended(ctx, open, views)
	if err != nil {
		return nil, err
	}

	for _, id := range stale {
		delete(views, id)
	}

	return stale, nil
}

// refreshUnended swaps the re-read unended steps into clones of the hits' views; stale are hits to read whole.
func (s *Store) refreshUnended(ctx context.Context, hits []int64, views map[int64]ItemView) (stale []int64, err error) {
	if len(hits) == 0 {
		return nil, nil
	}

	raw, err := json.Marshal(hits)
	if err != nil {
		return nil, fmt.Errorf("chips: %w", err)
	}

	rows, err := s.boardSteps(ctx, `item IN (SELECT value FROM json_each(?)) AND ended = 0`, string(raw))
	if err != nil {
		return nil, err
	}

	byItem := stepsByItem(rows)

	for _, id := range hits {
		c := views[id]
		c.Steps = slices.Clone(c.Steps)
		fit := len(byItem[id]) > 0

		for k := range byItem[id] {
			at := slices.IndexFunc(c.Steps, func(st Step) bool { return st.ID == byItem[id][k].ID })
			if at < 0 {
				fit = false

				break
			}

			c.Steps[at] = byItem[id][k]
		}

		if !fit {
			stale = append(stale, id)

			continue
		}

		c.Column, c.Route = ColumnOf(&c), RouteOf(c.Kind, &c.Shape, c.State, c.Steps, nil)
		Summarize(&c)
		views[id] = c
	}

	return stale, nil
}

// storeChips caches the fresh chips and forgets the ids outside stamps.
func (s *Store) storeChips(stamps []chipStamp, fresh map[int64]ItemView) {
	s.chipMu.Lock()
	defer s.chipMu.Unlock()

	live := make(map[int64]bool, len(stamps))

	for k := range stamps {
		st := &stamps[k]
		live[st.id] = true

		if v, ok := fresh[st.id]; ok {
			s.chipCache[st.id] = cachedChip{view: v, rev: st.rev, created: st.created, step: st.step, unended: st.unended,
				spec: st.spec, usage: st.usage}
		}
	}

	for id := range s.chipCache {
		if !live[id] {
			delete(s.chipCache, id)
		}
	}
}

func stepsByItem(steps []Step) map[int64][]Step {
	counts := map[int64]int{}
	for k := range steps {
		counts[steps[k].Item]++
	}

	out := make(map[int64][]Step, len(counts))
	for k := range steps {
		if out[steps[k].Item] == nil {
			out[steps[k].Item] = make([]Step, 0, counts[steps[k].Item])
		}

		out[steps[k].Item] = append(out[steps[k].Item], steps[k])
	}

	return out
}

// readChips builds the chips of the parts in miss; known are the other parts' chips, which `after` names resolve against.
func (s *Store) readChips(ctx context.Context, miss []int64, known map[int64]ItemView) (map[int64]ItemView, error) {
	out := make(map[int64]ItemView, len(miss))
	if len(miss) == 0 {
		return out, nil
	}

	raw, err := json.Marshal(miss)
	if err != nil {
		return nil, fmt.Errorf("chips: %w", err)
	}

	const of = `(SELECT value FROM json_each(?))`

	arg := string(raw)

	parts, err := s.items(ctx, `WHERE id IN `+of+` ORDER BY id`, arg)
	if err != nil {
		return nil, err
	}

	steps, err := s.boardSteps(ctx, `item IN `+of, arg)
	if err != nil {
		return nil, err
	}

	byItem := stepsByItem(steps)

	after, err := s.partAfter(ctx, of, []any{arg})
	if err != nil {
		return nil, err
	}

	ids := map[string]int64{}
	for id := range known {
		ids[known[id].Task+"\x00"+known[id].Name] = id
	}

	for k := range parts {
		ids[parts[k].Task+"\x00"+parts[k].Name] = parts[k].ID
	}

	asks, err := s.openAsksOf(ctx, parts)
	if err != nil {
		return nil, err
	}

	for k := range parts {
		c := ItemView{Item: parts[k], After: afterIDs(&parts[k], after[parts[k].ID], ids), Steps: byItem[parts[k].ID]}
		c.Column, c.Route = ColumnOf(&c), RouteOf(c.Kind, &c.Shape, c.State, c.Steps, asks[c.ID])
		Summarize(&c)
		out[c.ID] = c
	}

	return out, nil
}

// AskedSteps is the route step each asking part's open ask waits on, by item id; a part whose ask names none is left out.
func (s *Store) AskedSteps(ctx context.Context, parts []Item) (map[int64]string, error) {
	asks, err := s.openAsksOf(ctx, parts)
	if err != nil {
		return nil, err
	}

	out := map[int64]string{}

	for k := range parts {
		x := &parts[k]
		if step := askedStepOf(x.Kind, x.State, asks[x.ID]); step != "" {
			out[x.ID] = step
		}
	}

	return out, nil
}

// openAsksOf is the asks of the asking parts, by item id.
func (s *Store) openAsksOf(ctx context.Context, parts []Item) (map[int64][]Ask, error) {
	var asking []int64

	for k := range parts {
		if parts[k].State == StateAsking {
			asking = append(asking, parts[k].ID)
		}
	}

	out := map[int64][]Ask{}
	if len(asking) == 0 {
		return out, nil
	}

	threads, err := bus.About(ctx, s.db, bus.Subject{Items: asking, Kinds: []string{bus.KindQuestion}})
	if err != nil {
		return nil, fmt.Errorf("chips: %w", err)
	}

	for k := range threads {
		a, aerr := askOf(&threads[k])
		if aerr != nil {
			return nil, fmt.Errorf("chips: %w", aerr)
		}

		out[a.Item] = append(out[a.Item], a)
	}

	return out, nil
}

// afterIDs resolves the part names a spec waits for to the ids of the task's parts; ids is keyed by task and name.
func afterIDs(part *Item, names []string, ids map[string]int64) []int64 {
	var out []int64

	for _, name := range names {
		if id, ok := ids[part.Task+"\x00"+name]; ok {
			out = append(out, id)
		}
	}

	return out
}

// partAfter is the `after` part names of each item's newest spec, by item id.
func (s *Store) partAfter(ctx context.Context, open string, args []any) (map[int64][]string, error) {
	out := map[int64][]string{}

	err := s.eachRow(ctx, `SELECT d.item, json_extract(d.body, '$.after') FROM item_doc d
		WHERE d.kind = ? AND d.item IN `+open+` AND d.version = (
			SELECT MAX(version) FROM item_doc WHERE item = d.item AND kind = d.kind)`,
		append([]any{DocSpec}, args...), func(scan func(...any) error) error {
			var (
				id  int64
				raw sql.NullString
			)

			if err := scan(&id, &raw); err != nil || !raw.Valid {
				return err
			}

			var names []string
			if err := json.Unmarshal([]byte(raw.String), &names); err != nil {
				return fmt.Errorf("spec of #%d: %w", id, err)
			}

			out[id] = names

			return nil
		})
	if err != nil {
		return nil, err
	}

	return out, nil
}

// TaskParts are the task's parts as full cards, the settled ones included.
func (s *Store) TaskParts(ctx context.Context, task string) ([]ItemView, error) {
	where := `WHERE kind = 'part' AND task = ?`

	views, err := s.cards(ctx, where+` ORDER BY id`, []any{task}, openOf(where), []any{task})
	if err != nil {
		return nil, err
	}

	return views, s.withDecisions(ctx, views)
}

package tracker

import (
	"cmp"
	"context"
	"fmt"
	"path"
	"slices"
	"strings"
)

// groupMax is the most issues one may hold after merges, itself and every one merged into it counted.
const groupMax = 4

// GroupLevels is what grouping reads of the queue's levels: Rank is lower for a higher level, an Alone level never groups.
type GroupLevels struct {
	Rank  func(level string) int
	Alone func(level string) bool
}

// Group is groomed issues one lane could take; Members[0] is the target.
type Group struct {
	Members []GroupMember
}

// GroupMember is one issue of a group; Shared is the files or directory it shares with the target, none for the target.
type GroupMember struct {
	ID     int64
	Title  string
	Shared []string
}

type candidate struct {
	item   Item
	paths  []string
	weight int
}

// grouping is the open unlanded issues with their paths.
type grouping struct {
	levels GroupLevels
	items  []Item
	paths  map[int64][]string
}

func (s *Store) grouping(ctx context.Context, l GroupLevels) (*grouping, error) {
	states := slices.DeleteFunc(OpenStates(), func(st State) bool { return st == StateLanded })

	items, err := s.List(ctx, Filter{Kinds: []Kind{KindIssue}, States: states})
	if err != nil {
		return nil, err
	}

	g := &grouping{levels: l, items: items, paths: map[int64][]string{}}

	for k := range items {
		steps, serr := s.Steps(ctx, items[k].ID, 0)
		if serr != nil {
			return nil, serr
		}

		g.paths[items[k].ID] = PlannedPaths(steps, items[k].Files)
	}

	return g, nil
}

// common says more than overlapCommon+1 of the issues hold p.
func (g *grouping) common(p string) bool {
	n := 0

	for _, paths := range g.paths {
		if slices.ContainsFunc(paths, func(y string) bool {
			return y == p || strings.HasSuffix(y, "/") && strings.HasPrefix(p, y)
		}) {
			n++
		}
	}

	return n > overlapCommon+1
}

// shared is what links the two path lists: the shared paths that are not common, else the one directory below the root
// that every path of both that is not common lies in; nil when nothing links them.
func (g *grouping) shared(a, b []string) []string {
	if out := slices.DeleteFunc(sharedPaths(a, b), g.common); len(out) > 0 {
		return out
	}

	dir := g.dir(a)
	if dir == "" || dir != g.dir(b) {
		return nil
	}

	return []string{dir + "/"}
}

// dir is the one directory below the root of every path that is not common, else "".
func (g *grouping) dir(paths []string) string {
	dir := ""

	for _, p := range paths {
		if g.common(p) {
			continue
		}

		d := path.Dir(p)
		if d == "." || dir != "" && d != dir {
			return ""
		}

		dir = d
	}

	return dir
}

const needsMockup = "needs a mockup"

// ineligible says why the issue joins no group, "" when it may.
func (s *Store) ineligible(ctx context.Context, g *grouping, i *Item) (string, error) {
	if why := cmp.Or(untakenWhy(i), g.itemWhy(i)); why != "" {
		return why, nil
	}

	return s.cardWhy(ctx, i.ID)
}

// eligible is ineligible as an ErrState refusal.
func (s *Store) eligible(ctx context.Context, g *grouping, i *Item) error {
	why, err := s.ineligible(ctx, g, i)
	if err != nil || why == "" {
		return err
	}

	return fmt.Errorf("%w: #%d %s", ErrState, i.ID, why)
}

func untakenWhy(i *Item) string {
	switch {
	case i.Kind != KindIssue:
		return "is no issue"
	case i.State != StateGroomed:
		return "is " + string(i.State)
	case i.Attempt != 0:
		return "is taken"
	case i.Run == RunStop:
		return "is stopped"
	}

	return ""
}

func (g *grouping) itemWhy(i *Item) string {
	switch {
	case i.Size != SizeS:
		return "is not size S"
	case g.levels.Alone(i.Level):
		return "has a level that holds the others"
	case len(i.Approvals) > 0:
		return "carries approvals"
	case i.Shape.Design == DesignMockup:
		return needsMockup
	case len(g.paths[i.ID]) == 0:
		return "names no file"
	}

	return ""
}

func (s *Store) cardWhy(ctx context.Context, id int64) (string, error) {
	var (
		card    Groom
		groomed bool
	)

	err := s.change(ctx, func(t *txn) error {
		var err error

		card, groomed, err = t.groomInForce(ctx, id)

		return err
	})

	switch {
	case err != nil:
		return "", err
	case !groomed:
		return "has no groom in force", nil
	case len(card.StepAsks) > 0 || len(card.Asks) > 0:
		return "has asks to the user", nil
	case card.UIMajor || card.MockupOnly:
		return needsMockup, nil
	}

	return "", nil
}

// userPinned is why the user's level or Start keeps i from merging away, "" when nothing does.
func userPinned(i *Item) string {
	switch {
	case i.LevelBy == AuthorUser:
		return "has a level the user set"
	case i.Run == RunStart:
		return "is started by the user"
	}

	return ""
}

// KeptFrom is why the priority of source keeps it from merging into target, "" when it does not.
func (l GroupLevels) KeptFrom(source, target *Item) string {
	if l.Rank(source.Level) < l.Rank(target.Level) {
		return "has a higher level"
	}

	return userPinned(source)
}

// weight is the issue and every one merged into it, directly or through another.
func (s *Store) weight(ctx context.Context, id int64) (int, error) {
	var n int

	err := s.db.QueryRowContext(ctx, `WITH RECURSIVE held(id) AS (SELECT ? UNION
		SELECT i.id FROM item i JOIN held h ON i.merged_into = h.id) SELECT count(*) FROM held`, id).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("merged into #%d: %w", id, err)
	}

	return n, nil
}

// Groups is the disjoint groups of eligible issues linked to their target, none above groupMax issues in all; one the
// user pinned is only ever a target.
func (s *Store) Groups(ctx context.Context, l GroupLevels) ([]Group, error) {
	g, err := s.grouping(ctx, l)
	if err != nil {
		return nil, err
	}

	var found []candidate

	for k := range g.items {
		i := &g.items[k]

		why, werr := s.ineligible(ctx, g, i)
		if werr != nil {
			return nil, werr
		}

		if why != "" {
			continue
		}

		weight, werr := s.weight(ctx, i.ID)
		if werr != nil {
			return nil, werr
		}

		if weight < groupMax {
			found = append(found, candidate{item: *i, paths: g.paths[i.ID], weight: weight})
		}
	}

	slices.SortStableFunc(found, func(a, b candidate) int {
		return cmp.Or(cmp.Compare(l.Rank(a.item.Level), l.Rank(b.item.Level)),
			cmp.Compare(pinOrder(&a.item), pinOrder(&b.item)), cmp.Compare(a.item.ID, b.item.ID))
	})

	return g.pick(found), nil
}

// pinOrder sorts a pinned issue first.
func pinOrder(i *Item) int {
	if userPinned(i) != "" {
		return 0
	}

	return 1
}

// pick gives each unused candidate, in order, the unused unpinned ones linked to it that still fit.
func (g *grouping) pick(found []candidate) []Group {
	var out []Group

	used := map[int64]bool{}

	for k := range found {
		seed := &found[k]
		if used[seed.item.ID] {
			continue
		}

		group := Group{Members: []GroupMember{{ID: seed.item.ID, Title: seed.item.Title}}}
		sum := seed.weight

		for j := k + 1; j < len(found); j++ {
			c := &found[j]
			if used[c.item.ID] || userPinned(&c.item) != "" || sum+c.weight > groupMax {
				continue
			}

			if shared := g.shared(seed.paths, c.paths); shared != nil {
				group.Members = append(group.Members, GroupMember{ID: c.item.ID, Title: c.item.Title, Shared: shared})
				used[c.item.ID] = true
				sum += c.weight
			}
		}

		if len(group.Members) > 1 {
			out = append(out, group)
		}
	}

	return out
}

// CanGroup refuses, with ErrState and the reason, a merge of id into `into` that no group could hold, or one of an id
// that ranks above `into` or that the user pinned.
func (s *Store) CanGroup(ctx context.Context, id, into int64, l GroupLevels) error {
	if id == into {
		return invalid("an item cannot merge into itself")
	}

	g, err := s.grouping(ctx, l)
	if err != nil {
		return err
	}

	sum := 0

	var pair [2]Item

	for k, n := range []int64{id, into} {
		i, gerr := s.Get(ctx, n)
		if gerr != nil {
			return gerr
		}

		pair[k] = i

		if werr := s.eligible(ctx, g, &i); werr != nil {
			return werr
		}

		weight, werr := s.weight(ctx, n)
		if werr != nil {
			return werr
		}

		sum += weight
	}

	if why := g.levels.KeptFrom(&pair[0], &pair[1]); why != "" {
		return fmt.Errorf("%w: #%d %s, it cannot merge into #%d", ErrState, id, why, into)
	}

	switch {
	case g.shared(g.paths[into], g.paths[id]) == nil:
		return fmt.Errorf("%w: #%d and #%d share no file or directory", ErrState, id, into)
	case sum > groupMax:
		return fmt.Errorf("%w: #%d would hold %d issues, the most is %d", ErrState, into, sum, groupMax)
	}

	return nil
}

// GroupsText is a line per target and an indented one per issue to merge into it; "" for no group.
func GroupsText(groups []Group) string {
	var b strings.Builder

	for _, g := range groups {
		for k, m := range g.Members {
			if k == 0 {
				fmt.Fprintf(&b, "- #%d %s\n", m.ID, m.Title)

				continue
			}

			fmt.Fprintf(&b, "  - #%d %s: %s\n", m.ID, m.Title, strings.Join(m.Shared, ", "))
		}
	}

	return strings.TrimRight(b.String(), "\n")
}

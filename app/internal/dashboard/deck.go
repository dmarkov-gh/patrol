package dashboard

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"patrol/internal/agents"
	"patrol/internal/bus"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

const (
	// breakMinutes is the active chat minutes in a day that earn the user a break line.
	breakMinutes = 90
	deckTTL      = time.Minute
	// streakFrom is the fewest whole days without a failed land that the streak line states.
	streakFrom = 2

	daysPerWeek = 7
	kiloTokens  = 1000
	megaTokens  = 1_000_000
	day         = 24 * time.Hour
	chatPrefix  = "chat-"
	landFailure = "land:"
)

// DeckCache builds the decks at most once per deckTTL and hands the stored ones out between.
type DeckCache struct {
	mu    sync.Mutex
	at    time.Time
	decks map[string][]web.DeckLine
}

// Get is the stored decks while they are younger than deckTTL, else Decks, stored; an error is not stored.
func (c *DeckCache) Get(ctx context.Context, db *sql.DB, now time.Time, tips []string) (map[string][]web.DeckLine, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.decks != nil && now.Sub(c.at) < deckTTL {
		return c.decks, nil
	}

	decks, err := Decks(ctx, db, now, tips)
	if err != nil {
		return nil, err
	}

	c.at, c.decks = now, decks

	return decks, nil
}

// Decks are the lines each member says when idle or away, by member name, built from the store with no agent call.
// A fact with nothing to say is left out, and a member with no line is absent.
func Decks(ctx context.Context, db *sql.DB, now time.Time, tips []string) (map[string][]web.DeckLine, error) {
	d := deck{now: now, midnight: time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()),
		members: map[string]bool{}, lines: map[string][]web.DeckLine{}}

	all := agents.All()
	for i := range all {
		d.members[all[i].Name] = true
	}

	for _, step := range []func(context.Context, *sql.DB) error{d.runs, d.launches, d.landed, d.oldestAsk} {
		if err := step(ctx, db); err != nil {
			return nil, err
		}
	}

	d.tip(tips)

	return d.lines, nil
}

type deck struct {
	now, midnight time.Time
	members       map[string]bool
	lines         map[string][]web.DeckLine
}

// add appends line to the member's deck; a name that is no member gets none.
func (d *deck) add(name string, line web.DeckLine) {
	if d.members[name] {
		d.lines[name] = append(d.lines[name], line)
	}
}

// tip ends every deck with the tip of the day, the same all day.
func (d *deck) tip(tips []string) {
	if len(tips) == 0 {
		return
	}

	ordinal := time.Date(d.now.Year(), d.now.Month(), d.now.Day(), 0, 0, 0, 0, time.UTC).Unix() / int64(day/time.Second)
	tip := tips[ordinal%int64(len(tips))]

	for name := range d.members {
		d.add(name, web.DeckLine{Text: tip, Sub: "tip"})
	}
}

// runs adds the runs started today.
func (d *deck) runs(ctx context.Context, db *sql.DB) error {
	n, err := runsSince(ctx, db, d.midnight.Unix())
	if err != nil {
		return err
	}

	for name, runs := range n {
		d.add(name, web.DeckLine{Text: count(runs, "run") + " today"})
	}

	return nil
}

// launches adds the tokens of today's launches, and the user's break line once the chats' minutes reach breakMinutes.
func (d *deck) launches(ctx context.Context, db *sql.DB) error {
	tokens, chat, err := launchesSince(ctx, db, d.midnight.Unix())
	if err != nil {
		return err
	}

	for name, n := range tokens {
		if n > 0 {
			d.add(name, web.DeckLine{Text: tokenText(n) + " tokens today"})
		}
	}

	if chat >= breakMinutes {
		d.add(bus.SubscriberUser, web.DeckLine{Text: fmt.Sprintf("%d minutes in chat today", chat), Sub: "Time for a break"})
	}

	return nil
}

// landed adds the issues landed today and this week and the days without a failed land to the steward and the user.
func (d *deck) landed(ctx context.Context, db *sql.DB) error {
	now := d.now

	var today, week int

	var first sql.NullInt64

	err := db.QueryRowContext(ctx, `SELECT coalesce(sum(e.at >= ?1), 0), coalesce(sum(e.at >= ?2), 0), min(e.at)
		FROM event e JOIN item ON item.id = e.item AND item.kind = 'issue'
		WHERE e.kind = ?3 AND json_extract(e.payload, '$.to') = ?4`,
		d.midnight.Unix(), now.AddDate(0, 0, -daysPerWeek).Unix(), tracker.EventState, tracker.StateLanded).Scan(&today, &week, &first)
	if err != nil {
		return fmt.Errorf("deck landed: %w", err)
	}

	var lines []web.DeckLine

	if today > 0 {
		lines = append(lines, web.DeckLine{Text: count(today, "issue") + " landed today"})
	}

	if week > today {
		lines = append(lines, web.DeckLine{Text: count(week, "issue") + " landed this week"})
	}

	var since sql.NullInt64

	if err = db.QueryRowContext(ctx, `SELECT max(at) FROM event WHERE kind = ?1 AND substr(text, 1, length(?2)) = ?2`,
		tracker.EventProblem, landFailure).Scan(&since); err != nil {
		return fmt.Errorf("deck streak: %w", err)
	}

	if !since.Valid {
		since = first
	}

	if since.Valid {
		if days := int(now.Sub(time.Unix(since.Int64, 0)) / day); days >= streakFrom {
			lines = append(lines, web.DeckLine{Text: fmt.Sprintf("%d days without a failed land", days)})
		}
	}

	for _, l := range lines {
		d.add(tracker.RoleSteward, l)
		d.add(bus.SubscriberUser, l)
	}

	return nil
}

// oldestAsk adds the oldest open ask, once it has waited an hour, to its sender and to the user.
func (d *deck) oldestAsk(ctx context.Context, db *sql.DB) error {
	asks, err := bus.Actions(ctx, db, bus.ActionFilter{Open: true})
	if err != nil {
		return fmt.Errorf("deck asks: %w", err)
	}

	if len(asks) == 0 {
		return nil
	}

	wait := d.now.Sub(time.Unix(asks[0].At, 0))
	if wait < time.Hour {
		return nil
	}

	line := web.DeckLine{Text: "Oldest ask waits " + waitText(wait)}
	d.add(asks[0].Sender, line)

	line.Sub = "from " + asks[0].Sender
	d.add(bus.SubscriberUser, line)

	return nil
}

// runsSince counts the area runs and the item steps started since from, by agent and by step role.
func runsSince(ctx context.Context, db *sql.DB, from int64) (map[string]int, error) {
	rows, err := db.QueryContext(ctx, `SELECT area, count(*) FROM area_run WHERE started >= ?1 GROUP BY area
		UNION ALL SELECT role, count(*) FROM item_step WHERE started >= ?1 GROUP BY role`, from)
	if err != nil {
		return nil, fmt.Errorf("deck runs: %w", err)
	}

	defer func() { _ = rows.Close() }()

	out := map[string]int{}

	for rows.Next() {
		var name string

		var n int

		if err = rows.Scan(&name, &n); err != nil {
			return nil, fmt.Errorf("deck runs: %w", err)
		}

		out[name] += n
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("deck runs: %w", err)
	}

	return out, nil
}

type launched struct {
	session         string
	tokens, minutes int
}

// launchesSince sums the tokens of the launches started since from by member, and the minutes of the chat ones.
func launchesSince(ctx context.Context, db *sql.DB, from int64) (tokens map[string]int, chatMinutes int, err error) {
	list, err := launchesStarted(ctx, db, from)
	if err != nil {
		return nil, 0, err
	}

	tokens = map[string]int{}

	for _, l := range list {
		tokens[memberOf(l.session)] += l.tokens

		if strings.HasPrefix(l.session, chatPrefix) {
			chatMinutes += l.minutes
		}
	}

	return tokens, chatMinutes, nil
}

// launchesStarted are the launches started since from, oldest first.
func launchesStarted(ctx context.Context, db *sql.DB, from int64) ([]launched, error) {
	rows, err := db.QueryContext(ctx, `SELECT session, tokens, minutes FROM launch WHERE started >= ? ORDER BY id`, from)
	if err != nil {
		return nil, fmt.Errorf("deck launches: %w", err)
	}

	defer func() { _ = rows.Close() }()

	var list []launched

	for rows.Next() {
		var l launched

		if err = rows.Scan(&l.session, &l.tokens, &l.minutes); err != nil {
			return nil, fmt.Errorf("deck launches: %w", err)
		}

		list = append(list, l)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("deck launches: %w", err)
	}

	return list, nil
}

// count is n and the noun, in the plural for any n but 1.
func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}

	return fmt.Sprintf("%d %ss", n, noun)
}

// tokenText writes n as 812, 412k or 1.2M.
func tokenText(n int) string {
	switch {
	case n >= megaTokens:
		return fmt.Sprintf("%.1fM", float64(n)/megaTokens)
	case n >= kiloTokens:
		return fmt.Sprintf("%dk", n/kiloTokens)
	}

	return strconv.Itoa(n)
}

// waitText is d in whole days from one day, else in whole hours.
func waitText(d time.Duration) string {
	if d >= day {
		return count(int(d/day), "day")
	}

	return count(int(d/time.Hour), "hour")
}

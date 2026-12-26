package remote

import (
	"cmp"
	"context"
	"crypto/ecdsa"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/journal"
)

const (
	// notifyAfter is how long a row waits before it goes out.
	notifyAfter = time.Minute
	// warnBefore is how long before a phone's token ends it is warned.
	warnBefore = 24 * time.Hour
	// retryAfter is how long a phone whose send failed is left alone.
	retryAfter = 5 * time.Minute

	// The least time between two rows pushes holding one group.
	issuesGap  = 30 * time.Minute
	tasksGap   = 30 * time.Minute
	reviewsGap = 10 * time.Minute

	groupIssues  = "issues"
	groupTasks   = "tasks"
	groupReviews = "reviews"

	rowsTTL   = time.Hour
	expiryTTL = 12 * time.Hour

	// listedRows is the most distinct phrases a notification names.
	listedRows = 10

	keyAction       = "action"
	keyProposal     = "proposal"
	keyInstructions = "instruction"

	// The kinds of what a push holds.
	sentTest   = "test"
	sentRows   = "rows"
	sentExpiry = "expiry"

	expiryBody = "patrol: phone access ends soon, open the page or pair again"

	itemIssue = "issue"
)

// Row is a row that waits for the user's answer, waiting since Since; Action is its first option's action.
type Row struct {
	ID, Since, Item  int64
	Kind             string
	ItemKind, Action string
	Sender           string
	Task             bool
	Offer            bool
	// Held keeps r out of the push and the badge without marking it.
	Held bool
}

// Feature is the feature whose row r is, "" for none.
func (r *Row) Feature() string {
	switch {
	case r.Offer:
		return groupTasks
	case r.Kind == keyProposal || r.Kind == keyInstructions:
		return ""
	}

	return r.where()
}

// label is what a notification calls r, `[where: ]who what`, of fixed words and a team member's id only.
func (r *Row) label() string {
	what, ok := map[string]string{"land": "asks to land", "ship": "asks to ship", "post": "asks to post",
		"approve": "asks for approval", "continue": "asks to continue"}[r.Action]
	if !ok {
		what, ok = map[string]string{keyAction: "needs an action from you", keyProposal: "has a proposal",
			keyInstructions: "has an instruction"}[r.Kind]
	}

	if !ok {
		what = "has a question"
	}

	who := cmp.Or(journal.Member(r.Sender), actor)

	where := r.where()
	if where != "" {
		where += ": "
	}

	return where + who + " " + what
}

// where is the group a notification names r under, "" for none.
func (r *Row) where() string {
	switch {
	case r.ItemKind == itemIssue:
		return groupIssues
	case r.ItemKind == "part" || (r.Item == 0 && r.Task):
		return groupTasks
	case r.ItemKind == "review":
		return groupReviews
	}

	return ""
}

// group is whose gap holds r.
func (r *Row) group() string { return cmp.Or(r.where(), groupIssues) }

// ungapped drops from rows those of a group some phone took a push of within its gap.
func ungapped(rows []Row, states map[int64]PushDevice, now int64) []Row {
	gaps := map[string]time.Duration{groupIssues: issuesGap, groupTasks: tasksGap, groupReviews: reviewsGap}

	return slices.DeleteFunc(rows, func(r Row) bool {
		group := r.group()

		for _, state := range states {
			if now-*state.Rows.of(group) < int64(gaps[group]/time.Second) {
				return true
			}
		}

		return false
	})
}

// groupsOf are the groups rows holds, sorted.
func groupsOf(rows []Row) []string {
	groups := make([]string, len(rows))
	for i := range rows {
		groups[i] = rows[i].group()
	}

	slices.Sort(groups)

	return slices.Compact(groups)
}

// notice is one push to one phone.
type notice struct {
	what    string
	message []byte
	rows    int
	groups  []string
	ttl     time.Duration
}

// Notify sends phones on t one push for the rows past a minute and their group's gap, and a token-end warning; none
// while present. A failed send is kept with the phone; only other errors are returned.
func (d *Devices) Notify(ctx context.Context, rows []Row, present bool, t Transport) error {
	p := d.push
	if p == nil || t.Name != TransportServe || t.Host == "" || !p.on(ctx) {
		return nil
	}

	phones, states, err := d.subscribedPhones(ctx)
	if err != nil || len(phones) == 0 {
		return err
	}

	fresh, err := p.unsent(ctx, rows)
	if err != nil || present {
		return err
	}

	now := d.now()

	held := func(r Row) bool { return r.Held }
	fresh = ungapped(slices.DeleteFunc(fresh, held), states, now.Unix())
	waiting := len(slices.DeleteFunc(slices.Clone(rows), held))

	if len(fresh) > 0 && now.Unix()-fresh[0].Since < int64(notifyAfter/time.Second) {
		fresh = nil
	}

	ids := make([]int64, len(fresh))
	for i := range fresh {
		ids[i] = fresh[i].ID
	}

	// Marked before the send: a mark that cannot be written must not leave a row to push on every pass.
	if len(ids) > 0 {
		if err := p.st.Mark(ctx, ids, now.Unix()); err != nil {
			return err
		}
	}

	took := false

	for i := range phones {
		state := states[phones[i].ID]

		sent, err := d.sendDue(ctx, &phones[i], &state, t.Host, fresh, waiting)
		if err != nil {
			return err
		}

		took = took || sent
	}

	if took || len(ids) == 0 {
		return nil
	}

	return p.st.Unmark(context.WithoutCancel(ctx), ids)
}

// sendDue sends dev its expiry warning and the push for the fresh rows; true when the phone took that one.
func (d *Devices) sendDue(ctx context.Context, dev *Device, state *PushDevice, host string, fresh []Row,
	waiting int,
) (bool, error) {
	now := d.now()
	if state.FailedAt != 0 && now.Sub(time.Unix(state.FailedAt, 0)) < retryAfter {
		return false, nil
	}

	if until := dev.Until(); until.Sub(now) <= warnBefore && state.Warned != until.Unix() {
		if sent, err := d.warn(ctx, dev.ID, until.Unix(), host); err != nil || !sent {
			return false, err
		}
	}

	if len(fresh) == 0 {
		return false, nil
	}

	message, err := rowsMessage(host, fresh, waiting)
	if err != nil {
		return false, err
	}

	groups := groupsOf(fresh)

	sent, err := d.notify(ctx, dev.ID,
		&notice{what: sentRows, message: message, rows: len(fresh), groups: groups, ttl: rowsTTL})
	if err != nil || !sent {
		return false, err
	}

	var at RowsAt
	for _, group := range groups {
		*at.of(group) = d.now().Unix()
	}

	return true, d.push.st.SetRowsAt(context.WithoutCancel(ctx), dev.ID, at)
}

// subscribedPhones are the live serve phones with a subscription, and what push keeps of each.
func (d *Devices) subscribedPhones(ctx context.Context) ([]Device, map[int64]PushDevice, error) {
	states, err := d.push.st.States(ctx)
	if err != nil || len(states) == 0 {
		return nil, nil, err
	}

	list, err := d.st.List(ctx)
	if err != nil {
		return nil, nil, err
	}

	now := d.now()
	list = slices.DeleteFunc(list, func(dev Device) bool {
		_, ok := states[dev.ID]

		return !ok || dev.Kind != DevicePhone || dev.Transport != TransportServe || !now.Before(dev.Until())
	})

	return list, states, nil
}

// unsent are the rows no push named yet, the longest waiting first; marks of rows no longer waiting are deleted.
func (p *pushes) unsent(ctx context.Context, rows []Row) ([]Row, error) {
	marked, err := p.st.Marked(ctx)
	if err != nil {
		return nil, err
	}

	var closed []int64

	for _, id := range marked {
		if !slices.ContainsFunc(rows, func(r Row) bool { return r.ID == id }) {
			closed = append(closed, id)
		}
	}

	if len(closed) > 0 {
		if err := p.st.Unmark(ctx, closed); err != nil {
			return nil, err
		}
	}

	out := slices.DeleteFunc(slices.Clone(rows), func(r Row) bool { return slices.Contains(marked, r.ID) })
	slices.SortStableFunc(out, func(a, b Row) int { return int(a.Since - b.Since) })

	return out, nil
}

// warn tells phone id its token ends at until; false when the push did not go out.
func (d *Devices) warn(ctx context.Context, id, until int64, host string) (bool, error) {
	message, err := pushMessage(expiryBody, "https://"+host+"/patrol"+pushBack, "")
	if err != nil {
		return false, err
	}

	sent, err := d.notify(ctx, id, &notice{what: sentExpiry, message: message, ttl: expiryTTL})
	if err != nil || !sent {
		return false, err
	}

	return true, d.push.st.SetWarned(context.WithoutCancel(ctx), id, until)
}

// notify sends n to phone id; false, with no error, when the send failed and was recorded.
func (d *Devices) notify(ctx context.Context, id int64, n *notice) (bool, error) {
	p := d.push

	sub, ok, err := p.st.Get(ctx, id)
	if err != nil || !ok {
		return false, err
	}

	key, err := p.key(ctx)
	if err != nil {
		return false, err
	}

	err = d.deliver(ctx, key, id, &sub, n)

	switch {
	case errors.Is(err, ErrPushSend), errors.Is(err, ErrPushGone), errors.Is(err, ErrPushEndpoint):
		return false, nil
	case err != nil:
		return false, err
	}

	return true, nil
}

// deliver posts n to sub and journals how it ended.
func (d *Devices) deliver(ctx context.Context, key *ecdsa.PrivateKey, id int64, sub *PushSubscription, n *notice) error {
	status, err := d.push.sender.send(ctx, key, sub, n.message, n.ttl)

	return d.settle(context.WithoutCancel(ctx), id, sub.Endpoint, n, status, err)
}

// rowsBody names the fresh rows: one by its phrase, several by their count and distinct phrases.
func rowsBody(fresh []Row) string {
	if len(fresh) == 1 {
		return fresh[0].label()
	}

	var phrases []string

	count := map[string]int{}

	for i := range fresh {
		phrase := fresh[i].label()
		if count[phrase] == 0 {
			phrases = append(phrases, phrase)
		}

		count[phrase]++
	}

	for i, phrase := range phrases {
		if count[phrase] > 1 {
			phrases[i] += " ×" + strconv.Itoa(count[phrase])
		}
	}

	if len(phrases) > listedRows {
		phrases = append(phrases[:listedRows], "…")
	}

	return strconv.Itoa(len(fresh)) + " waiting: " + strings.Join(phrases, "; ")
}

// rowsMessage is the push for the fresh rows, of the waiting ones.
func rowsMessage(host string, fresh []Row, waiting int) ([]byte, error) {
	return pushMessage(rowsBody(fresh), "https://"+host+"/patrol"+pushBack+"&row="+strconv.FormatInt(fresh[0].ID, 10),
		strconv.Itoa(waiting))
}

// pushMessage is a declarative push message of body whose tap opens navigate; badge "" leaves the app's badge alone.
func pushMessage(body, navigate, badge string) ([]byte, error) {
	notification := map[string]string{"title": pushTitle, "body": body, "navigate": navigate}
	if badge != "" {
		notification["app_badge"] = badge
	}

	message, err := json.Marshal(map[string]any{"web_push": webPushMark, "notification": notification})
	if err != nil {
		return nil, fmt.Errorf("push message: %w", err)
	}

	return message, nil
}

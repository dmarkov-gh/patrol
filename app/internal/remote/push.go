package remote

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"

	"patrol/internal/features"
	"patrol/internal/journal"
	"patrol/internal/store"
)

// The outcomes of a remote.push event.
const (
	pushSubscribed = "subscribed"
	pushSent       = "sent"
	pushFailed     = "failed"
	pushDropped    = "dropped"

	keyOutcome = "outcome"
	keyStatus  = "status"

	// webPushMark is the number that marks a declarative push message.
	webPushMark = 8030
	pushTitle   = "patrol"
	// pushBack is the query a tapped notification opens the page with.
	pushBack = "?from=push"
)

// The refusals of a phone's notifications, as the page shows them.
var (
	ErrPushOff  = errors.New("the tailnet entry is off, so notifications are too")
	ErrNoPush   = errors.New("notifications are not turned on for this phone")
	ErrPushGone = errors.New("this phone's notifications ended; reload its page and turn them on again")
)

// PushStore keeps patrol's VAPID key and the push subscriptions, one a device; Save, Drop and DropAll record their event
// in the same transaction. Revoking a device drops its subscription.
type PushStore interface {
	// Key is the P-256 scalar of the VAPID key, made on its first use.
	Key(ctx context.Context) ([]byte, error)
	// Save keeps sub in place of the one before it; false when id is no live phone.
	Save(ctx context.Context, id int64, sub *PushSubscription, e *journal.Event) (bool, error)
	Get(ctx context.Context, id int64) (PushSubscription, bool, error)
	// Drop drops the subscription of id while its endpoint is still that one.
	Drop(ctx context.Context, id int64, endpoint string, e *journal.Event) error
	DropAll(ctx context.Context, tx store.Querier, e *journal.Event) error
	// States is what is kept of each subscribed device.
	States(ctx context.Context) (map[int64]PushDevice, error)
	SetWarned(ctx context.Context, id, until int64) error
	// SetRowsAt moves the times of id forward; a zero one stays.
	SetRowsAt(ctx context.Context, id int64, at RowsAt) error
	// SetFailed keeps the last send's failure; at 0 clears it.
	SetFailed(ctx context.Context, id, at int64, text string) error
	// Marked are the rows a push named.
	Marked(ctx context.Context) ([]int64, error)
	Mark(ctx context.Context, rows []int64, at int64) error
	Unmark(ctx context.Context, rows []int64) error
}

// RowsAt is when a phone last took a rows push holding each group.
type RowsAt struct{ Issues, Tasks, Reviews int64 }

func (a *RowsAt) of(group string) *int64 {
	switch group {
	case groupTasks:
		return &a.Tasks
	case groupReviews:
		return &a.Reviews
	}

	return &a.Issues
}

// PushDevice is a subscribed phone's sends: Warned is the token end it was warned of, FailedAt and Failed the last
// send's failure.
type PushDevice struct {
	Warned, FailedAt int64
	Failed           string
	Rows             RowsAt
}

type sqlPush struct {
	w func() TxQuerier
	r func() store.Querier
}

// SQLPush is the PushStore over `remote_push` and `remote_push_key`, writing through w and reading through r.
func SQLPush(w func() TxQuerier, r func() store.Querier) PushStore { return sqlPush{w: w, r: r} }

func (s sqlPush) Key(ctx context.Context) ([]byte, error) {
	var raw []byte

	err := s.r().QueryRowContext(ctx, `SELECT private_key FROM remote_push_key WHERE id = 1`).Scan(&raw)
	if err == nil {
		return raw, nil
	}

	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("push key: %w", err)
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("make the push key: %w", err)
	}

	made, err := key.Bytes()
	if err != nil {
		return nil, fmt.Errorf("make the push key: %w", err)
	}

	// The key another call made meanwhile stays.
	if err = s.w().QueryRowContext(ctx, `INSERT INTO remote_push_key (id, private_key) VALUES (1, ?)
		ON CONFLICT (id) DO UPDATE SET private_key = private_key RETURNING private_key`, made).Scan(&raw); err != nil {
		return nil, fmt.Errorf("keep the push key: %w", err)
	}

	return raw, nil
}

func (s sqlPush) Save(ctx context.Context, id int64, sub *PushSubscription, e *journal.Event) (bool, error) {
	return s.change(ctx, e, `INSERT INTO remote_push (device_id, endpoint, p256dh, auth)
		SELECT id, ?, ?, ? FROM remote_devices WHERE id = ? AND kind = 'phone' AND revoked = 0
		ON CONFLICT (device_id) DO UPDATE SET endpoint = excluded.endpoint, p256dh = excluded.p256dh, auth = excluded.auth,
			failed_at = 0, failed = ''`,
		sub.Endpoint, sub.P256dh, sub.Auth, id)
}

func (s sqlPush) Get(ctx context.Context, id int64) (PushSubscription, bool, error) {
	var sub PushSubscription

	err := s.r().QueryRowContext(ctx, `SELECT endpoint, p256dh, auth FROM remote_push WHERE device_id = ?`, id).
		Scan(&sub.Endpoint, &sub.P256dh, &sub.Auth)

	switch {
	case errors.Is(err, sql.ErrNoRows):
		return PushSubscription{}, false, nil
	case err != nil:
		return PushSubscription{}, false, fmt.Errorf("push subscription: %w", err)
	}

	return sub, true, nil
}

func (s sqlPush) Drop(ctx context.Context, id int64, endpoint string, e *journal.Event) error {
	_, err := s.change(ctx, e, `DELETE FROM remote_push WHERE device_id = ? AND endpoint = ?`, id, endpoint)

	return err
}

func (s sqlPush) DropAll(ctx context.Context, tx store.Querier, e *journal.Event) error {
	_, err := changePush(ctx, tx, e, `DELETE FROM remote_push`)

	return err
}

func (s sqlPush) States(ctx context.Context) (map[int64]PushDevice, error) {
	out := map[int64]PushDevice{}

	_, err := store.All(ctx, s.r(), func(row store.Scanner) (struct{}, error) {
		var (
			id int64
			d  PushDevice
		)

		err := row.Scan(&id, &d.Warned, &d.FailedAt, &d.Failed, &d.Rows.Issues, &d.Rows.Tasks, &d.Rows.Reviews)
		out[id] = d

		return struct{}{}, err
	}, `SELECT device_id, warned, failed_at, failed, issues_at, tasks_at, reviews_at FROM remote_push`)
	if err != nil {
		return nil, fmt.Errorf("push subscriptions: %w", err)
	}

	return out, nil
}

func (s sqlPush) SetWarned(ctx context.Context, id, until int64) error {
	if _, err := s.w().ExecContext(ctx, `UPDATE remote_push SET warned = ? WHERE device_id = ?`, until, id); err != nil {
		return fmt.Errorf("push warning: %w", err)
	}

	return nil
}

func (s sqlPush) SetRowsAt(ctx context.Context, id int64, at RowsAt) error {
	if _, err := s.w().ExecContext(ctx, `UPDATE remote_push SET issues_at = max(issues_at, ?),
		tasks_at = max(tasks_at, ?), reviews_at = max(reviews_at, ?) WHERE device_id = ?`,
		at.Issues, at.Tasks, at.Reviews, id); err != nil {
		return fmt.Errorf("push times: %w", err)
	}

	return nil
}

func (s sqlPush) SetFailed(ctx context.Context, id, at int64, text string) error {
	if _, err := s.w().ExecContext(ctx, `UPDATE remote_push SET failed_at = ?, failed = ? WHERE device_id = ?`,
		at, text, id); err != nil {
		return fmt.Errorf("push failure: %w", err)
	}

	return nil
}

func (s sqlPush) Marked(ctx context.Context) ([]int64, error) {
	ids, err := store.All(ctx, s.r(), func(row store.Scanner) (int64, error) {
		var id int64

		err := row.Scan(&id)

		return id, err
	}, `SELECT delivery_id FROM remote_push_row`)
	if err != nil {
		return nil, fmt.Errorf("pushed rows: %w", err)
	}

	return ids, nil
}

func (s sqlPush) Mark(ctx context.Context, rows []int64, at int64) error {
	err := s.w().Tx(ctx, func(ctx context.Context, tx store.Querier) error {
		for _, id := range rows {
			if _, err := tx.ExecContext(ctx, `INSERT INTO remote_push_row (delivery_id, at) VALUES (?, ?)
				ON CONFLICT (delivery_id) DO NOTHING`, id, at); err != nil {
				return fmt.Errorf("mark row %d: %w", id, err)
			}
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("pushed rows: %w", err)
	}

	return nil
}

func (s sqlPush) Unmark(ctx context.Context, rows []int64) error {
	err := s.w().Tx(ctx, func(ctx context.Context, tx store.Querier) error {
		for _, id := range rows {
			if _, err := tx.ExecContext(ctx, `DELETE FROM remote_push_row WHERE delivery_id = ?`, id); err != nil {
				return fmt.Errorf("unmark row %d: %w", id, err)
			}
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("pushed rows: %w", err)
	}

	return nil
}

func (s sqlPush) change(ctx context.Context, e *journal.Event, query string, args ...any) (bool, error) {
	var done bool

	err := s.w().Tx(ctx, func(ctx context.Context, tx store.Querier) error {
		var err error

		done, err = changePush(ctx, tx, e, query, args...)

		return err
	})
	if err != nil {
		return false, fmt.Errorf("push subscriptions: %w", err)
	}

	return done, nil
}

// changePush runs query and records e when it changed a row.
func changePush(ctx context.Context, tx store.Querier, e *journal.Event, query string, args ...any) (bool, error) {
	res, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return false, fmt.Errorf("change push subscriptions: %w", err)
	}

	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("change push subscriptions: %w", err)
	}

	if n == 0 {
		return false, nil
	}

	_, err = journal.Record(ctx, features.Service(tx, features.Writes), e)

	return err == nil, err
}

// pushes is what Devices sends with: on says the tailnet entry runs.
type pushes struct {
	st     PushStore
	on     func(context.Context) bool
	sender *pushSender
}

// SetPush lets the phones subscribe into st and be sent to while on says the tailnet entry runs, each push naming contact
// to Apple; call it before serving.
func (d *Devices) SetPush(st PushStore, contact string, on func(context.Context) bool) {
	d.push = &pushes{st: st, on: on, sender: newPushSender(d.now, contact)}
}

// PushState is the VAPID public key a page subscribes with, "" when push is not set, and whether device id is subscribed.
func (d *Devices) PushState(ctx context.Context, id int64) (key string, subscribed bool, err error) {
	if d.push == nil {
		return "", false, nil
	}

	private, err := d.push.key(ctx)
	if err != nil {
		return "", false, err
	}

	public, err := private.PublicKey.Bytes()
	if err != nil {
		return "", false, fmt.Errorf("push key: %w", err)
	}

	_, subscribed, err = d.push.st.Get(ctx, id)

	return base64.RawURLEncoding.EncodeToString(public), subscribed, err
}

func (p *pushes) key(ctx context.Context) (*ecdsa.PrivateKey, error) {
	raw, err := p.st.Key(ctx)
	if err != nil {
		return nil, err
	}

	key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), raw)
	if err != nil {
		return nil, fmt.Errorf("push key: %w", err)
	}

	return key, nil
}

// Subscribe keeps sub as the one subscription of dev, a phone on serve.
func (d *Devices) Subscribe(ctx context.Context, dev *Device, sub PushSubscription) error {
	if d.push == nil || dev.Kind != DevicePhone || dev.Transport != TransportServe || !d.push.on(ctx) {
		return ErrPushOff
	}

	if err := sub.check(); err != nil {
		return err
	}

	done, err := d.push.st.Save(ctx, dev.ID, &sub, pushEvent(actorUser, dev.ID, pushSubscribed, 0, nil,
		fmt.Sprintf("turned on notifications of device %d", dev.ID)))
	if err != nil {
		return err
	}

	if !done {
		return ErrNoDevice
	}

	d.changed()

	return nil
}

// DropPush drops every subscription in tx.
func (d *Devices) DropPush(ctx context.Context, tx store.Querier) error {
	if d.push == nil {
		return nil
	}

	return d.push.st.DropAll(ctx, tx, pushEvent(actor, 0, pushDropped, 0, nil, "dropped the notifications of every phone"))
}

// SendTest sends the test notification to device id, whose tap opens the page of t.
func (d *Devices) SendTest(ctx context.Context, id int64, t Transport) error {
	p := d.push
	if p == nil || t.Name != TransportServe || t.Host == "" || !p.on(ctx) {
		return ErrPushOff
	}

	if err := d.mayPush(ctx, id); err != nil {
		return err
	}

	sub, ok, err := p.st.Get(ctx, id)
	if err != nil {
		return err
	}

	if !ok {
		return ErrNoPush
	}

	key, err := p.key(ctx)
	if err != nil {
		return err
	}

	message, err := testMessage(t.Host)
	if err != nil {
		return err
	}

	return d.deliver(ctx, key, id, &sub, &notice{what: sentTest, message: message, ttl: pushTTL})
}

// testMessage is the declarative push message of the test notification, whose tap opens the page of host.
func testMessage(host string) ([]byte, error) {
	return pushMessage("patrol: test notification", "https://"+host+"/patrol"+pushBack, "")
}

// mayPush wants id to be a phone on serve that is neither forgotten nor past its life.
func (d *Devices) mayPush(ctx context.Context, id int64) error {
	list, err := d.st.List(ctx)
	if err != nil {
		return err
	}

	for i := range list {
		dev := &list[i]

		switch {
		case dev.ID != id || dev.Kind != DevicePhone || dev.Transport != TransportServe:
		case !d.now().Before(dev.Until()):
			return fmt.Errorf("%w: its pairing expired", ErrNoDevice)
		default:
			return nil
		}
	}

	return ErrNoDevice
}

// settle journals how the push to device id at endpoint ended, dropping a subscription the push service no longer knows.
func (d *Devices) settle(ctx context.Context, id int64, endpoint string, n *notice, status int, err error) error {
	by, name := actor, "a notification"

	switch n.what {
	case sentTest:
		by, name = actorUser, "a test notification"
	case sentRows:
		name = fmt.Sprintf("a notification of %d waiting rows", n.rows)
	case sentExpiry:
		name = "a warning that the pairing ends"
	}

	switch {
	case err != nil:
	case status == http.StatusNotFound || status == http.StatusGone:
		e := pushEvent(actor, id, pushDropped, status, n,
			fmt.Sprintf("dropped the notifications of device %d: Apple answered %d", id, status))
		if dropErr := d.push.st.Drop(ctx, id, endpoint, e); dropErr != nil {
			return dropErr
		}

		d.changed()

		return ErrPushGone
	case status >= http.StatusOK && status < http.StatusMultipleChoices:
		if kept := d.failure(ctx, id, 0, ""); kept != nil {
			return kept
		}

		d.record(ctx, pushEvent(by, id, pushSent, status, n, fmt.Sprintf("sent %s to device %d", name, id)))

		return nil
	case status == http.StatusForbidden:
		err = fmt.Errorf("%w: Apple's push service answered %d and may refuse the contact, remote.push_contact in config.yml",
			ErrPushSend, status)
	default:
		err = fmt.Errorf("%w: Apple's push service answered %d", ErrPushSend, status)
	}

	if kept := d.failure(ctx, id, d.now().Unix(), err.Error()); kept != nil {
		return kept
	}

	d.record(ctx, pushEvent(by, id, pushFailed, status, n, fmt.Sprintf("%s to device %d failed: %v", name, id, err)))

	return err
}

// failure keeps how the last send to device id failed, at 0 clearing it, and tells the board of a change.
func (d *Devices) failure(ctx context.Context, id, at int64, text string) error {
	states, err := d.push.st.States(ctx)
	if err != nil {
		return err
	}

	if state, ok := states[id]; !ok || at == 0 && state.FailedAt == 0 {
		return nil
	}

	if err := d.push.st.SetFailed(ctx, id, at, text); err != nil {
		return err
	}

	d.changed()

	return nil
}

// pushEvent is a remote.push of device id, 0 for every one, of what n holds; it never names the endpoint or a key.
func pushEvent(by string, id int64, outcome string, status int, n *notice, text string) *journal.Event {
	if n == nil {
		n = &notice{}
	}

	return &journal.Event{Kind: KindPush, Actor: by, Text: text, Payload: journal.JSON(map[string]any{
		keyID: id, keyOutcome: outcome, keyStatus: status, "what": n.what, "rows": n.rows, "groups": n.groups})}
}

// pushed is what push keeps of the subscribed devices.
func (d *Devices) pushed(ctx context.Context) (map[int64]PushDevice, error) {
	if d.push == nil {
		return map[int64]PushDevice{}, nil
	}

	return d.push.st.States(ctx)
}

package remote

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"sync"
	"time"

	"patrol/internal/features"
	"patrol/internal/journal"
	"patrol/internal/store"
	"patrol/internal/textcut"
)

const (
	// DeviceLife is how long the token of a phone on serve or of a desktop browser lives from its pairing, and DeviceIdle
	// how long it lives unused.
	DeviceLife = 30 * 24 * time.Hour
	DeviceIdle = 7 * 24 * time.Hour

	touchEvery = time.Minute
	actor      = "patrol"
)

// ErrNoDevice: the id names no live device.
var ErrNoDevice = errors.New("no such device")

// Device is one paired phone or admitted desktop browser, by Kind.
type Device struct {
	ID                         int64
	Kind                       string
	Transport                  TransportName // a phone's, "" of a desktop browser
	Login, Node, Name          string
	Created, LastSeen, Revoked int64
	// Credential and PublicKey, SPKI DER, are a phone's passkey; empty without one.
	Credential, PublicKey []byte
}

// Until is when d's token stops working unless it is used again.
func (d *Device) Until() time.Time {
	life, idle := DeviceLife, DeviceIdle
	if d.Transport == TransportLAN {
		life, idle = LANLife, LANIdle
	}

	end, unused := time.Unix(d.Created, 0).Add(life), time.Unix(d.LastSeen, 0).Add(idle)
	if unused.Before(end) {
		return unused
	}

	return end
}

// DevicesView is the device list and the pairing as the desktop page shows them.
type DevicesView struct {
	Devices []Device
	Pairing PairingView
	// Pushed holds the devices with a push subscription.
	Pushed map[int64]PushDevice
}

// TxQuerier is a write connection that runs a transaction.
type TxQuerier interface {
	store.Querier
	Tx(ctx context.Context, fn func(ctx context.Context, tx store.Querier) error) error
}

// DeviceStore keeps the devices; Add, SetPasskey and Revoke record their event in the same transaction. SetPasskey is
// false unless id is a live phone created at since or later that has no passkey; Revoke drops the passkey.
type DeviceStore interface {
	Add(ctx context.Context, d *Device, hash string, e *journal.Event) (int64, error)
	ByHash(ctx context.Context, hash string) (Device, bool, error)
	Touch(ctx context.Context, id, at int64) error
	List(ctx context.Context) ([]Device, error)
	SetPasskey(ctx context.Context, id, since int64, credential, publicKey []byte, e *journal.Event) (bool, error)
	Revoke(ctx context.Context, id, at int64, e *journal.Event) (bool, error)
}

type sqlDevices struct {
	w func() TxQuerier
	r func() store.Querier
}

// SQLDevices is the DeviceStore over `remote_devices`, writing through w and reading through r.
func SQLDevices(w func() TxQuerier, r func() store.Querier) DeviceStore {
	return sqlDevices{w: w, r: r}
}

const deviceCols = `id, kind, transport, login, node, name, created, last_seen, revoked, credential, public_key`

// The payload keys of the remote events.
const (
	keyID     = "id"
	keyLogin  = "login"
	keyNode   = "node"
	keyClaim  = "claim"
	keyReason = "reason"
	actorUser = "user"

	keyTransport = "transport"
)

func scanDevice(s store.Scanner) (Device, error) {
	var d Device

	err := s.Scan(&d.ID, &d.Kind, &d.Transport, &d.Login, &d.Node, &d.Name, &d.Created, &d.LastSeen, &d.Revoked,
		&d.Credential, &d.PublicKey)

	return d, err
}

func (s sqlDevices) Add(ctx context.Context, d *Device, hash string, e *journal.Event) (int64, error) {
	var id int64

	err := s.w().Tx(ctx, func(ctx context.Context, tx store.Querier) error {
		if err := tx.QueryRowContext(ctx, `INSERT INTO remote_devices (token_hash, kind, transport, login, node, name, created, last_seen)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`, hash, d.Kind, d.Transport, d.Login, d.Node, d.Name, d.Created,
			d.LastSeen).Scan(&id); err != nil {
			return fmt.Errorf("add device: %w", err)
		}

		e.Payload = journal.JSON(map[string]any{keyID: id, "kind": d.Kind, keyTransport: d.Transport, keyLogin: d.Login,
			keyNode: d.Node, "name": d.Name})
		_, err := journal.Record(ctx, features.Service(tx, features.Writes), e)

		return err
	})
	if err != nil {
		return 0, fmt.Errorf("devices: %w", err)
	}

	return id, nil
}

func (s sqlDevices) ByHash(ctx context.Context, hash string) (Device, bool, error) {
	d, err := scanDevice(s.r().QueryRowContext(ctx, `SELECT `+deviceCols+` FROM remote_devices WHERE token_hash = ?`, hash))

	switch {
	case errors.Is(err, sql.ErrNoRows):
		return Device{}, false, nil
	case err != nil:
		return Device{}, false, fmt.Errorf("device: %w", err)
	}

	return d, true, nil
}

func (s sqlDevices) Touch(ctx context.Context, id, at int64) error {
	if _, err := s.w().ExecContext(ctx, `UPDATE remote_devices SET last_seen = ? WHERE id = ?`, at, id); err != nil {
		return fmt.Errorf("touch device: %w", err)
	}

	return nil
}

func (s sqlDevices) List(ctx context.Context) ([]Device, error) {
	out, err := store.All(ctx, s.r(), scanDevice, `SELECT `+deviceCols+` FROM remote_devices WHERE revoked = 0 ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("devices: %w", err)
	}

	return out, nil
}

func (s sqlDevices) SetPasskey(ctx context.Context, id, since int64, credential, publicKey []byte, e *journal.Event) (bool, error) {
	return s.change(ctx, e, func(login, node string) map[string]any {
		return map[string]any{keyID: id, keyLogin: login, keyNode: node}
	}, `UPDATE remote_devices SET credential = ?, public_key = ?
		WHERE id = ? AND kind = 'phone' AND revoked = 0 AND credential IS NULL AND created >= ? RETURNING login, node`,
		credential, publicKey, id, since)
}

func (s sqlDevices) Revoke(ctx context.Context, id, at int64, e *journal.Event) (bool, error) {
	by := e.Payload

	return s.change(ctx, e, func(login, _ string) map[string]any {
		return map[string]any{keyID: id, keyLogin: login, "by": by}
	}, `UPDATE remote_devices SET revoked = ?, credential = NULL, public_key = NULL
		WHERE id = ? AND revoked = 0 RETURNING login, node`, at, id)
}

// change runs update, which returns the login and node of the one device it changed, and records e with their payload;
// false, without an event, when it changed none.
func (s sqlDevices) change(ctx context.Context, e *journal.Event, payload func(login, node string) map[string]any,
	update string, args ...any,
) (bool, error) {
	var done bool

	err := s.w().Tx(ctx, func(ctx context.Context, tx store.Querier) error {
		var login, node string
		if err := tx.QueryRowContext(ctx, update, args...).Scan(&login, &node); errors.Is(err, sql.ErrNoRows) {
			return nil
		} else if err != nil {
			return fmt.Errorf("change device: %w", err)
		}

		done = true
		e.Payload = journal.JSON(payload(login, node))
		_, err := journal.Record(ctx, features.Service(tx, features.Writes), e)

		return err
	})
	if err != nil {
		return false, fmt.Errorf("devices: %w", err)
	}

	return done, nil
}

// Devices admits the paired phones: the one open pairing, the device tokens, the requests bound to a device, the passkey
// challenges by device id and the ends of the confirm windows, each window long.
type Devices struct {
	st      DeviceStore
	record  func(context.Context, *journal.Event)
	changed func()
	now     func() time.Time
	push    *pushes // nil until SetPush

	mu         sync.Mutex
	p          pairing
	binds      map[int64]map[*int]context.CancelFunc
	challenges map[int64][]*challenge
	window     time.Duration
	windows    map[windowKey]time.Time
}

// NewDevices is the service over st with the windows off: record journals what has no row, changed tells the board, now
// is the clock.
func NewDevices(st DeviceStore, record func(context.Context, *journal.Event), changed func(), now func() time.Time) *Devices {
	return &Devices{st: st, record: record, changed: changed, now: now, binds: map[int64]map[*int]context.CancelFunc{},
		challenges: map[int64][]*challenge{}, windows: map[windowKey]time.Time{}}
}

// Pair opens a pairing for a phone on t, ending the one before it, and answers its key and end.
func (d *Devices) Pair(ctx context.Context, t TransportName) (string, time.Time, error) {
	d.mu.Lock()
	key, until, err := d.p.start(d.now(), t)
	d.mu.Unlock()

	if err != nil {
		return "", time.Time{}, err
	}

	d.record(ctx, &journal.Event{Kind: KindPair, Actor: actorUser, Text: "opened a pairing for a phone",
		Payload: journal.JSON(map[string]int64{"expires": until.Unix()})})
	d.changed()

	return key, until, nil
}

// Claim burns the live key of t for the phone of login on node.
func (d *Devices) Claim(ctx context.Context, t TransportName, key, login, node, name string) (Claim, error) {
	d.mu.Lock()
	c, err := d.p.take(d.now(), t, key, login, node, name)
	d.mu.Unlock()

	if err != nil {
		return Claim{}, err
	}

	d.record(ctx, &journal.Event{Kind: KindClaim, Actor: actor, Text: "a phone " + whose(login, node) + " claimed the pairing",
		Payload: journal.JSON(map[string]string{keyTransport: string(t), keyLogin: login, keyNode: node, keyClaim: c.ID})})
	d.changed()

	return c, nil
}

func whose(login, node string) string {
	if login == "" {
		return "at " + node
	}

	return "of " + login
}

// Approve marks the claim id when code is its own; the last allowed wrong code ends the claim.
func (d *Devices) Approve(ctx context.Context, id, code string) error {
	d.mu.Lock()
	destroyed, err := d.p.approve(d.now(), id, code)
	d.mu.Unlock()

	if destroyed {
		d.record(ctx, &journal.Event{Kind: KindPairEnd, Actor: actor, Text: "the pairing ended after wrong codes",
			Payload: journal.JSON(map[string]string{keyReason: "wrong codes", keyClaim: id})})
		d.changed()
	}

	return err
}

// Cancel ends the open pairing, its key or claim.
func (d *Devices) Cancel(ctx context.Context) {
	d.mu.Lock()
	was := d.p.open(d.now())
	d.p = pairing{}
	d.mu.Unlock()

	if was {
		d.record(ctx, &journal.Event{Kind: KindPairEnd, Actor: actorUser, Text: "cancelled the pairing",
			Payload: journal.JSON(map[string]string{keyReason: "cancelled"})})
	}

	d.changed()
}

// Poll answers the holder of the pending secret of a claim on t its state; once approved, it adds the device and answers
// its token, only this once.
func (d *Devices) Poll(ctx context.Context, t TransportName, pending string) (token, state string, err error) {
	d.mu.Lock()
	c, state := d.p.handOut(d.now(), t, pending)
	d.mu.Unlock()

	if c == nil {
		return "", state, nil
	}

	token, err = randText(tokenBytes)
	if err != nil {
		return "", PollGone, err
	}

	now := d.now().Unix()
	dev := &Device{Kind: DevicePhone, Transport: c.transport, Login: c.login, Node: c.node, Name: c.name, Created: now, LastSeen: now}

	if _, err = d.st.Add(ctx, dev, Hash(token), &journal.Event{Kind: KindPaired, Actor: actor,
		Text: "paired a phone " + whose(c.login, c.node)}); err != nil {
		return "", PollGone, err
	}

	d.changed()

	return token, PollApproved, nil
}

// Hash is what the store keeps of token.
func Hash(token string) string {
	sum := sha256.Sum256([]byte(token))

	return hex.EncodeToString(sum[:])
}

// AddDesktop admits a desktop browser named name, answering its token, only this once.
func (d *Devices) AddDesktop(ctx context.Context, name string) (token string, err error) {
	token, err = randText(tokenBytes)
	if err != nil {
		return "", err
	}

	now := d.now().Unix()
	dev := &Device{Kind: DeviceDesktop, Node: "loopback", Name: textcut.Cut(name, nameMax), Created: now, LastSeen: now}

	if _, err = d.st.Add(ctx, dev, Hash(token), &journal.Event{Kind: KindPaired, Actor: actor,
		Text: "paired a desktop browser"}); err != nil {
		return "", err
	}

	d.changed()

	return token, nil
}

// Auth is the phone of token used by login on t, or the reason it is refused.
func (d *Devices) Auth(ctx context.Context, t Transport, token, login string) (dev Device, refused string) {
	dev, refused = d.live(ctx, token, t.Life, t.Idle)

	switch {
	case refused != "":
		return Device{}, refused
	case dev.Kind != DevicePhone:
		return Device{}, RefusedKind
	case t.Name == "" || t.Name != dev.Transport:
		return Device{}, RefusedTransport
	case login != dev.Login || login == "" && !t.NoLogin:
		return Device{}, RefusedOtherLogin
	}

	d.touch(ctx, &dev)

	return dev, ""
}

// AuthDesktop is the desktop device of token, or the reason it is refused.
func (d *Devices) AuthDesktop(ctx context.Context, token string) (dev Device, refused string) {
	dev, refused = d.live(ctx, token, DeviceLife, DeviceIdle)

	switch {
	case refused != "":
		return Device{}, refused
	case dev.Kind != DeviceDesktop:
		return Device{}, RefusedKind
	}

	d.touch(ctx, &dev)

	return dev, ""
}

// Bind is ctx ending when dev is forgotten or life has passed since its pairing.
func (d *Devices) Bind(ctx context.Context, dev *Device, life time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancelLife := context.WithDeadline(ctx, time.Unix(dev.Created, 0).Add(life))
	ctx, cancel := context.WithCancel(ctx)
	key := new(int)

	d.mu.Lock()
	if d.binds[dev.ID] == nil {
		d.binds[dev.ID] = map[*int]context.CancelFunc{}
	}

	d.binds[dev.ID][key] = cancel
	d.mu.Unlock()

	return ctx, func() {
		d.mu.Lock()
		delete(d.binds[dev.ID], key)

		if len(d.binds[dev.ID]) == 0 {
			delete(d.binds, dev.ID)
		}
		d.mu.Unlock()

		cancel()
		cancelLife()
	}
}

// The tap that forgets a device: the desktop page's, the device's own, or the one that made or removed the LAN certificate.
const (
	ByDesktop     = "desktop"
	ByDevice      = "device"
	ByCertificate = "certificate"
)

// Forget revokes device id on by's tap, dropping its passkey, challenges and windows, and ends the requests bound to it.
func (d *Devices) Forget(ctx context.Context, id int64, by string) error {
	done, err := d.st.Revoke(ctx, id, d.now().Unix(), &journal.Event{Kind: KindForgot, Actor: actorUser,
		Text: fmt.Sprintf("forgot device %d from the %s", id, by), Payload: journal.JSON(by)})
	if err != nil {
		return err
	}

	if !done {
		return ErrNoDevice
	}

	d.mu.Lock()
	for _, cancel := range d.binds[id] {
		cancel()
	}

	delete(d.challenges, id)
	maps.DeleteFunc(d.windows, func(k windowKey, _ time.Time) bool { return k.device == id })
	d.mu.Unlock()

	d.changed()

	return nil
}

// ForgetTransport ends the open pairing of t and forgets every device paired on it, as the LAN certificate changed.
func (d *Devices) ForgetTransport(ctx context.Context, t TransportName) error {
	d.mu.Lock()

	v := d.p.view(d.now())
	if was := v.Open && v.Transport == t; was {
		d.p = pairing{}
		d.mu.Unlock()

		d.record(ctx, &journal.Event{Kind: KindPairEnd, Actor: actorUser, Text: "the pairing ended with the certificate",
			Payload: journal.JSON(map[string]string{keyReason: ByCertificate})})
	} else {
		d.mu.Unlock()
	}

	list, err := d.st.List(ctx)
	if err != nil {
		return err
	}

	var failed []error

	for i := range list {
		if list[i].Transport != t {
			continue
		}

		if err = d.Forget(ctx, list[i].ID, ByCertificate); err != nil && !errors.Is(err, ErrNoDevice) {
			failed = append(failed, err)
		}
	}

	d.changed()

	return errors.Join(failed...)
}

// View is the live devices and the pairing.
func (d *Devices) View(ctx context.Context) (DevicesView, error) {
	list, err := d.st.List(ctx)
	if err != nil {
		return DevicesView{}, err
	}

	pushed, err := d.pushed(ctx)
	if err != nil {
		return DevicesView{}, err
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	return DevicesView{Devices: list, Pairing: d.p.view(d.now()), Pushed: pushed}, nil
}

// live is the device of token when it is known, not forgotten and within life and idle, else the reason.
func (d *Devices) live(ctx context.Context, token string, life, idle time.Duration) (dev Device, refused string) {
	if token == "" {
		return Device{}, RefusedPaired
	}

	dev, ok, err := d.st.ByHash(ctx, Hash(token))
	now := d.now()

	switch {
	case err != nil:
		return Device{}, RefusedStore
	case !ok:
		return Device{}, RefusedPaired
	case dev.Revoked != 0:
		return Device{}, RefusedRevoked
	case now.Sub(time.Unix(dev.Created, 0)) >= life:
		return Device{}, RefusedExpired
	case now.Sub(time.Unix(dev.LastSeen, 0)) >= idle:
		return Device{}, RefusedIdle
	}

	return dev, ""
}

func (d *Devices) touch(ctx context.Context, dev *Device) {
	now := d.now()

	if now.Sub(time.Unix(dev.LastSeen, 0)) >= touchEvery {
		if err := d.st.Touch(ctx, dev.ID, now.Unix()); err == nil {
			dev.LastSeen = now.Unix()

			d.changed()
		}
	}
}

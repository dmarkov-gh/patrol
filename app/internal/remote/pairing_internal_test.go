package remote

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"patrol/internal/journal"
	"patrol/internal/paths"
	"patrol/internal/store"
	"patrol/internal/store/storetest"
)

const login = "alice@example.com"

// clock is a fake now the test moves.
type clock struct {
	mu sync.Mutex
	at time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.at
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.at = c.at.Add(d)
}

// testDevices is Devices over a migrated temp database and a fake clock; events lists what record got.
type testDevices struct {
	*Devices

	db     *sql.DB
	clock  *clock
	mu     sync.Mutex
	events []journal.Event
}

func newTestDevices(t *testing.T, db *sql.DB) *testDevices {
	t.Helper()

	if db == nil {
		var err error
		if db, err = storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")}); err != nil {
			t.Fatal(err)
		}
	}

	td := &testDevices{db: db, clock: &clock{at: time.Unix(1_800_000_000, 0)}}
	td.Devices = NewDevices(onDB(db), func(_ context.Context, e *journal.Event) {
		td.mu.Lock()
		defer td.mu.Unlock()

		td.events = append(td.events, *e)
	}, func() {}, td.clock.now)

	return td
}

// dbTx is a TxQuerier over a plain database.
type dbTx struct{ *sql.DB }

func (d dbTx) Tx(ctx context.Context, fn func(ctx context.Context, tx store.Querier) error) error {
	return store.Tx(ctx, d.DB, func(ctx context.Context, tx *sql.Tx) error { return fn(ctx, tx) })
}

func onDB(db *sql.DB) DeviceStore {
	return SQLDevices(func() TxQuerier { return dbTx{db} }, func() store.Querier { return db })
}

func (td *testDevices) open(t *testing.T) bool {
	t.Helper()

	v, err := td.View(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	return v.Pairing.Open
}

// auth is Auth on serve.
func (td *testDevices) auth(ctx context.Context, token, login string) (dev Device, refused string) {
	return td.Auth(ctx, ServeTransport(entryHost), token, login)
}

// paired walks a pairing on serve through to its token.
func (td *testDevices) paired(t *testing.T) string {
	t.Helper()

	return td.pairedOn(t, TransportServe, login)
}

func (td *testDevices) pairedOn(t *testing.T, via TransportName, login string) string {
	t.Helper()

	ctx := t.Context()

	key, _, err := td.Pair(ctx, via)
	if err != nil {
		t.Fatal(err)
	}

	c, err := td.Claim(ctx, via, key, login, "100.88.3.44", "Phone")
	if err != nil {
		t.Fatal(err)
	}

	if err = td.Approve(ctx, c.ID, c.Code); err != nil {
		t.Fatal(err)
	}

	token, state, err := td.Poll(ctx, via, c.Pending)
	if err != nil || state != PollApproved || token == "" {
		t.Fatalf("poll: %q %q %v", token, state, err)
	}

	return token
}

func TestPairingKey(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	td := newTestDevices(t, nil)

	key, until, err := td.Pair(ctx, TransportServe)
	if err != nil || until.Sub(td.clock.now()) != pairLife || len(key) < 22 {
		t.Fatalf("pair: %q %v %v", key, until, err)
	}

	if _, err = td.Claim(ctx, TransportServe, "wrong", login, "n", ""); !errors.Is(err, ErrWrongKey) || !td.open(t) {
		t.Errorf("wrong key: %v, open %v", err, td.open(t))
	}

	td.clock.add(pairLife)

	if _, err = td.Claim(ctx, TransportServe, key, login, "n", ""); !errors.Is(err, ErrPairingClosed) {
		t.Errorf("expired key: %v", err)
	}

	first, _, _ := td.Pair(ctx, TransportServe)
	if _, _, err = td.Pair(ctx, TransportServe); err != nil {
		t.Fatal(err)
	}

	if _, err = td.Claim(ctx, TransportServe, first, login, "n", ""); !errors.Is(err, ErrWrongKey) {
		t.Errorf("key of an ended pairing: %v", err)
	}
}

// claimed opens a pairing and claims it, checking the claim, the used key and the view.
func (td *testDevices) claimed(t *testing.T) (key string, c Claim) {
	t.Helper()

	ctx := t.Context()

	key, _, err := td.Pair(ctx, TransportServe)
	if err != nil {
		t.Fatal(err)
	}

	c, err = td.Claim(ctx, TransportServe, key, login, "100.88.3.44", strings.Repeat("x", 100))
	if err != nil || len(c.Code) != 6 || len(c.Pending) < 22 {
		t.Fatalf("claim: %+v %v", c, err)
	}

	if _, err = td.Claim(ctx, TransportServe, key, login, "n", ""); !errors.Is(err, ErrPairingClosed) {
		t.Errorf("used key: %v", err)
	}

	v, _ := td.View(ctx)
	if v.Pairing.Claim == nil || v.Pairing.Claim.Login != login || v.Pairing.Claim.Node != "100.88.3.44" {
		t.Errorf("view %+v", v.Pairing)
	}

	return key, c
}

// noSecrets fails on an event holding one of secrets.
func (td *testDevices) noSecrets(t *testing.T, secrets ...string) {
	t.Helper()

	td.mu.Lock()
	defer td.mu.Unlock()

	for i := range td.events {
		e := &td.events[i]
		for _, secret := range secrets {
			if strings.Contains(e.Text+string(e.Payload), secret) {
				t.Errorf("event %s holds a secret", e.Kind)
			}
		}
	}
}

func wrongCode(code string) string {
	if code == "000000" {
		return "111111"
	}

	return "000000"
}

func TestPairingCode(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	td := newTestDevices(t, nil)
	key, c := td.claimed(t)

	if _, state, _ := td.Poll(ctx, TransportServe, c.Pending); state != PollWaiting {
		t.Errorf("before approve: %s", state)
	}

	for range maxCodeMisses - 1 {
		if err := td.Approve(ctx, c.ID, wrongCode(c.Code)); !errors.Is(err, ErrWrongCode) {
			t.Errorf("wrong code: %v", err)
		}
	}

	if err := td.Approve(ctx, "other", c.Code); !errors.Is(err, ErrNoClaim) {
		t.Errorf("other claim id: %v", err)
	}

	if err := td.Approve(ctx, c.ID, c.Code); err != nil {
		t.Fatalf("right code after 4 misses: %v", err)
	}

	if tok, state, _ := td.Poll(ctx, TransportServe, "forged"); tok != "" || state != PollGone {
		t.Errorf("foreign pending: %q %s", tok, state)
	}

	tok, state, err := td.Poll(ctx, TransportServe, c.Pending)
	if err != nil || state != PollApproved || len(tok) < 43 {
		t.Fatalf("poll: %q %s %v", tok, state, err)
	}

	if again, state, _ := td.Poll(ctx, TransportServe, c.Pending); again != "" || state != PollGone {
		t.Errorf("second poll: %q %s", again, state)
	}

	var row string
	if err = td.db.QueryRowContext(ctx, `SELECT token_hash FROM remote_devices`).Scan(&row); err != nil || row != Hash(tok) {
		t.Errorf("stored %q, %v", row, err)
	}

	td.noSecrets(t, key, c.Code, c.Pending, tok)
}

func TestPairingEndsAfterMisses(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	td := newTestDevices(t, nil)
	key, c := td.claimed(t)

	for range maxCodeMisses {
		_ = td.Approve(ctx, c.ID, wrongCode(c.Code))
	}

	if err := td.Approve(ctx, c.ID, c.Code); !errors.Is(err, ErrNoClaim) || td.open(t) {
		t.Errorf("after 5 misses: %v, open %v", err, td.open(t))
	}

	td.noSecrets(t, key, c.Code, c.Pending)
}

// TestPairingStaysOnItsTransport pairs a phone on a transport without logins, whose devices live shorter than serve's.
func TestPairingStaysOnItsTransport(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	td := newTestDevices(t, nil)
	other := Transport{Name: "other", Host: "patrol.example:7443", Life: 3 * time.Hour, Idle: time.Hour, NoLogin: true}

	key, _, err := td.Pair(ctx, other.Name)
	if err != nil {
		t.Fatal(err)
	}

	for _, name := range []TransportName{TransportServe, ""} {
		if _, err = td.Claim(ctx, name, key, "", "n", ""); !errors.Is(err, ErrWrongKey) || !td.open(t) {
			t.Errorf("key on %q: %v, open %v", name, err, td.open(t))
		}
	}

	opened, _ := td.View(ctx)

	c, err := td.Claim(ctx, other.Name, key, "", "n", "")
	if err != nil {
		t.Fatalf("key on its own transport after foreign tries: %v", err)
	}

	if claimed, _ := td.View(ctx); opened.Pairing.Transport != other.Name || claimed.Pairing.Transport != other.Name {
		t.Errorf("the view shows a pairing on %q, then %q", opened.Pairing.Transport, claimed.Pairing.Transport)
	}

	if err = td.Approve(ctx, c.ID, c.Code); err != nil {
		t.Fatal(err)
	}

	if tok, state, perr := td.Poll(ctx, TransportServe, c.Pending); tok != "" || state != PollGone || perr != nil {
		t.Errorf("pending secret on serve: %q %s %v", tok, state, perr)
	}

	tok, state, err := td.Poll(ctx, other.Name, c.Pending)
	if err != nil || state != PollApproved || tok == "" {
		t.Fatalf("pending secret on its own transport: %s %v", state, err)
	}

	serve := ServeTransport(entryHost)
	served := td.paired(t)

	renamed := serve
	renamed.Name = other.Name

	loggedIn := other
	loggedIn.NoLogin = false

	auth := func(name string, t2 Transport, token, login, want string) {
		t.Helper()

		if _, got := td.Auth(ctx, t2, token, login); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}

	auth("its own transport", other, tok, "", "")
	auth("the other's device on serve", serve, tok, "", RefusedTransport)
	auth("serve's device on the other", renamed, served, login, RefusedTransport)
	auth("a login the device lacks", other, tok, login, RefusedOtherLogin)
	auth("no login where one is wanted", loggedIn, tok, "", RefusedOtherLogin)
	auth("the zero transport", Transport{}, tok, "", RefusedExpired)
	auth("no idle time", Transport{Name: other.Name, Life: other.Life, NoLogin: true}, tok, "", RefusedIdle)
	auth("no name", Transport{Life: other.Life, Idle: other.Idle, NoLogin: true}, tok, "", RefusedTransport)

	td.clock.add(other.Idle)
	auth("idle", other, tok, "", RefusedIdle)

	td.clock.add(other.Life - other.Idle)
	auth("past its life", other, tok, "", RefusedExpired)
	auth("serve's device of that age", serve, served, login, "")

	if n := td.count(t, `SELECT count(*) FROM remote_devices WHERE transport = 'other' AND login = ''`); n != 1 {
		t.Errorf("%d devices stored on the other transport", n)
	}
}

func TestForgetTransport(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	td := newTestDevices(t, nil)
	lan := LANTransport("mac-studio.local:7443")

	served, first, second := td.paired(t), td.pairedOn(t, TransportLAN, ""), td.pairedOn(t, TransportLAN, "")

	dev, refused := td.Auth(ctx, lan, first, "")
	if refused != "" {
		t.Fatalf("a LAN phone: %s", refused)
	}

	bound, cancel := td.Bind(ctx, &dev, lan.Life)
	defer cancel()

	if _, _, err := td.Pair(ctx, TransportLAN); err != nil {
		t.Fatal(err)
	}

	if err := td.ForgetTransport(ctx, TransportLAN); err != nil {
		t.Fatal(err)
	}

	if bound.Err() == nil || td.open(t) {
		t.Errorf("the phone's request: %v, pairing open %v", bound.Err(), td.open(t))
	}

	for _, token := range []string{first, second} {
		if _, got := td.Auth(ctx, lan, token, ""); got != RefusedRevoked {
			t.Errorf("a LAN phone: %q", got)
		}
	}

	if _, got := td.auth(ctx, served, login); got != "" {
		t.Errorf("the serve phone: %q", got)
	}

	if _, _, err := td.Pair(ctx, TransportServe); err != nil {
		t.Fatal(err)
	}

	if err := td.ForgetTransport(ctx, TransportLAN); err != nil || !td.open(t) {
		t.Errorf("a pairing on serve: %v, open %v", err, td.open(t))
	}
}

// touchTells fails unless only a use that moves last_seen tells the board.
func (td *testDevices) touchTells(t *testing.T, token string) {
	t.Helper()

	changes, was := 0, td.changed
	td.changed = func() { changes++ }

	defer func() { td.changed = was }()

	for _, want := range []int{0, 1} {
		if _, reason := td.auth(t.Context(), token, login); reason != "" || changes != want {
			t.Errorf("auth: %q, %d changes, want %d", reason, changes, want)
		}

		td.clock.add(touchEvery)
	}
}

func TestDeviceUntil(t *testing.T) {
	t.Parallel()

	const day = int64(24 * 60 * 60)

	for _, c := range []struct {
		name           string
		transport      TransportName
		seen, wantDays int64
	}{
		{"a serve phone by idle", TransportServe, 1, 8},
		{"a serve phone by life", TransportServe, 29, 30},
		{"a LAN phone by idle", TransportLAN, 1, 4},
		{"a LAN phone by life", TransportLAN, 6, 7},
		{"a desktop by idle", "", 1, 8},
		{"a desktop by life", "", 29, 30},
	} {
		d := Device{Transport: c.transport, Created: 0, LastSeen: c.seen * day}
		if got := d.Until().Unix(); got != c.wantDays*day {
			t.Errorf("%s: day %d, want %d", c.name, got/day, c.wantDays)
		}
	}
}

func TestDeviceAuth(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	td := newTestDevices(t, nil)
	tok := td.paired(t)

	dev, reason := td.auth(ctx, tok, login)
	if reason != "" || dev.Login != login {
		t.Fatalf("auth: %+v %q", dev, reason)
	}

	td.touchTells(t, tok)

	for _, c := range []struct{ name, token, login, want string }{
		{"unknown", "forged", login, RefusedPaired},
		{"no token", "", login, RefusedPaired},
		{"other login", tok, "bob@example.com", RefusedOtherLogin},
		{"empty login", tok, "", RefusedOtherLogin},
	} {
		if _, got := td.auth(ctx, c.token, c.login); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}

	again := newTestDevices(t, td.db)
	again.clock.at = td.clock.now()

	if _, reason = again.auth(ctx, tok, login); reason != "" {
		t.Errorf("a new Devices over the same database: %q", reason)
	}

	td.clock.add(DeviceIdle)

	if _, reason = td.auth(ctx, tok, login); reason != RefusedIdle {
		t.Errorf("idle: %q", reason)
	}

	expiring := td.paired(t)
	for range 4 {
		td.clock.add(DeviceIdle - time.Hour)

		if _, reason = td.auth(ctx, expiring, login); reason != "" {
			t.Fatalf("used within the idle span: %q", reason)
		}
	}

	td.clock.add(DeviceLife - 4*(DeviceIdle-time.Hour))

	if _, reason = td.auth(ctx, expiring, login); reason != RefusedExpired {
		t.Errorf("past 30 days: %q", reason)
	}

	live := td.paired(t)
	dev, _ = td.auth(ctx, live, login)

	bound, cancel := td.Bind(ctx, &dev, DeviceLife)
	defer cancel()

	if err := td.Forget(ctx, dev.ID, ByDesktop); err != nil {
		t.Fatal(err)
	}

	if bound.Err() == nil {
		t.Error("the bound ctx outlives Forget")
	}

	if _, reason = td.auth(ctx, live, login); reason != RefusedRevoked {
		t.Errorf("forgotten: %q", reason)
	}

	if err := td.Forget(ctx, dev.ID, ByDesktop); !errors.Is(err, ErrNoDevice) {
		t.Errorf("forget twice: %v", err)
	}

	list, _ := td.View(ctx)
	for _, d := range list.Devices {
		if d.ID == dev.ID {
			t.Error("a forgotten device is listed")
		}
	}

	var forgot int
	if err := td.db.QueryRowContext(ctx, `SELECT count(*) FROM event WHERE kind = ?`, KindForgot).Scan(&forgot); err != nil || forgot != 1 {
		t.Errorf("forgot events %d, %v", forgot, err)
	}

	desktopAuth(t, td, td.paired(t))
}

// desktopAuth walks a desktop device through live, idle, expired and forgotten; phone is a live phone token.
func desktopAuth(t *testing.T, td *testDevices, phone string) {
	t.Helper()

	ctx := t.Context()

	desk := func() string {
		tok, err := td.AddDesktop(ctx, "Firefox")
		if err != nil || tok == "" {
			t.Fatalf("add desktop: %q %v", tok, err)
		}

		return tok
	}

	live := desk()

	dev, reason := td.AuthDesktop(ctx, live)
	if reason != "" || dev.Kind != DeviceDesktop || dev.Login != "" || dev.Name != "Firefox" {
		t.Fatalf("desktop auth: %+v %q", dev, reason)
	}

	if _, reason = td.auth(ctx, live, login); reason != RefusedKind {
		t.Errorf("a desktop token on the tailnet entry: %q", reason)
	}

	for _, c := range []struct{ name, token, want string }{
		{"phone token", phone, RefusedKind},
		{"unknown", "forged", RefusedPaired},
		{"no token", "", RefusedPaired},
	} {
		if _, got := td.AuthDesktop(ctx, c.token); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}

	var paired int
	if err := td.db.QueryRowContext(ctx, `SELECT count(*) FROM event WHERE kind = ? AND payload LIKE '%desktop%'`,
		KindPaired).Scan(&paired); err != nil || paired != 1 {
		t.Errorf("desktop paired events %d, %v", paired, err)
	}

	if err := td.Forget(ctx, dev.ID, ByDesktop); err != nil {
		t.Fatal(err)
	}

	if _, reason = td.AuthDesktop(ctx, live); reason != RefusedRevoked {
		t.Errorf("forgotten: %q", reason)
	}

	idle := desk()

	td.clock.add(DeviceIdle)

	if _, reason = td.AuthDesktop(ctx, idle); reason != RefusedIdle {
		t.Errorf("idle: %q", reason)
	}

	expiring := desk()

	for range 4 {
		td.clock.add(DeviceIdle - time.Hour)

		if _, reason = td.AuthDesktop(ctx, expiring); reason != "" {
			t.Fatalf("used within the idle span: %q", reason)
		}
	}

	td.clock.add(DeviceLife - 4*(DeviceIdle-time.Hour))

	if _, reason = td.AuthDesktop(ctx, expiring); reason != RefusedExpired {
		t.Errorf("past 30 days: %q", reason)
	}
}

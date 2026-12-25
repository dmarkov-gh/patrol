package remote

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/journal"
	"patrol/internal/store"
)

// pushRig is testDevices whose pushes reach apple while on.
type pushRig struct {
	*testDevices

	apple *fakeApple
	on    bool
	errs  []string
}

func newPushRig(t *testing.T) *pushRig {
	t.Helper()

	rig := &pushRig{testDevices: newTestDevices(t, nil), apple: &fakeApple{status: http.StatusCreated}, on: true}
	rig.SetPush(SQLPush(func() TxQuerier { return dbTx{rig.db} }, func() store.Querier { return rig.db }), pushContact,
		func(context.Context) bool { return rig.on })
	rig.push.sender.client.Transport = rig.apple

	return rig
}

func (rig *pushRig) subscribe(t *testing.T, dev *Device, endpoint string) error {
	t.Helper()

	return rig.noted(rig.Subscribe(t.Context(), dev, subscriptionAt(t, endpoint)))
}

func (rig *pushRig) test(t *testing.T, id int64) error {
	t.Helper()

	return rig.noted(rig.SendTest(t.Context(), id, ServeTransport(entryHost)))
}

// noted keeps the text of err for the check on secrets.
func (rig *pushRig) noted(err error) error {
	if err != nil {
		rig.errs = append(rig.errs, err.Error())
	}

	return err
}

// subscribed is a new phone subscribed at endpoint.
func (rig *pushRig) subscribed(t *testing.T, endpoint string) Device {
	t.Helper()

	dev, _ := rig.phone(t)
	if err := rig.subscribe(t, &dev, endpoint); err != nil {
		t.Fatal(err)
	}

	return dev
}

// wantSubscribed fails unless want are the devices with a subscription.
func (rig *pushRig) wantSubscribed(t *testing.T, name string, want ...int64) {
	t.Helper()

	states, err := rig.push.st.States(t.Context())
	if got := slices.Sorted(maps.Keys(states)); err != nil || !slices.Equal(got, want) {
		t.Errorf("%s: subscribed %v, %v, want %v", name, got, err, want)
	}
}

// wantNothingSent fails unless a test to id is refused with want and reaches no push service.
func (rig *pushRig) wantNothingSent(t *testing.T, name string, id int64, want error) {
	t.Helper()

	before := rig.apple.count()
	if err := rig.test(t, id); !errors.Is(err, want) || rig.apple.count() != before {
		t.Errorf("%s: %v, want %v; %d requests", name, err, want, rig.apple.count()-before)
	}
}

func TestPushDropped(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	rig := newPushRig(t)

	forgotten := rig.subscribed(t, pushEndpoint)
	if err := rig.Forget(ctx, forgotten.ID, ByDesktop); err != nil {
		t.Fatal(err)
	}

	rig.wantSubscribed(t, "forgotten")
	rig.wantNothingSent(t, "forgotten", forgotten.ID, ErrNoDevice)

	if err := rig.subscribe(t, &forgotten, pushEndpoint); !errors.Is(err, ErrNoDevice) {
		t.Errorf("a subscribe behind Forget: %v", err)
	}

	rig.wantSubscribed(t, "a subscribe behind Forget")

	dev := rig.subscribed(t, pushEndpoint+"-old")

	for _, status := range []int{http.StatusNotFound, http.StatusGone} {
		rig.apple.status = status

		if err := rig.test(t, dev.ID); !errors.Is(err, ErrPushGone) {
			t.Errorf("%d: %v", status, err)
		}

		rig.wantSubscribed(t, http.StatusText(status))

		if err := rig.subscribe(t, &dev, pushEndpoint); err != nil {
			t.Fatal(err)
		}
	}

	if err := rig.settle(ctx, dev.ID, pushEndpoint+"-old", &notice{what: sentTest}, http.StatusGone, nil); !errors.Is(err, ErrPushGone) {
		t.Errorf("a late answer: %v", err)
	}

	rig.wantSubscribed(t, "410 of an old endpoint", dev.ID)

	rig.apple.status = http.StatusForbidden
	if err := rig.test(t, dev.ID); !errors.Is(err, ErrPushSend) || !strings.Contains(err.Error(), "remote.push_contact") {
		t.Errorf("403: %v, want the config key of the contact named", err)
	}

	rig.wantSubscribed(t, "403", dev.ID)

	rig.on = false
	rig.wantNothingSent(t, "transport off", dev.ID, ErrPushOff)

	if err := rig.subscribe(t, &dev, pushEndpoint); !errors.Is(err, ErrPushOff) {
		t.Errorf("a subscribe with the transport off: %v", err)
	}

	rig.on = true
	rig.apple.status = http.StatusCreated

	if err := (dbTx{rig.db}).Tx(ctx, rig.DropPush); err != nil {
		t.Fatal(err)
	}

	rig.wantSubscribed(t, "remote off")
	rig.wantNothingSent(t, "remote off", dev.ID, ErrNoPush)

	if err := rig.subscribe(t, &dev, pushEndpoint); err != nil {
		t.Fatal(err)
	}

	rig.clock.add(DeviceIdle)
	rig.wantNothingSent(t, "expired", dev.ID, ErrNoDevice)
	rig.wantNoSecrets(t)
}

// wantNoSecrets fails when an event or a refusal holds the endpoint, a key of the subscription or patrol's own.
func (rig *pushRig) wantNoSecrets(t *testing.T) {
	t.Helper()

	stored, err := journal.List(t.Context(), rig.db, &journal.Query{})
	if err != nil {
		t.Fatal(err)
	}

	stored = append(stored, rig.events...)

	pushes := 0

	for i := range stored {
		if stored[i].Kind == KindPush {
			pushes++
		}

		rig.errs = append(rig.errs, stored[i].Text, string(stored[i].Payload))
	}

	if pushes == 0 {
		t.Error("no push event")
	}

	key, err := rig.push.st.Key(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	all := strings.Join(rig.errs, "\n")

	for _, b := range [][]byte{key, unbase64(t, rfcUAPublic), unbase64(t, rfcAuth)} {
		for _, secret := range []string{pushToken, base64.StdEncoding.EncodeToString(b), base64.RawURLEncoding.EncodeToString(b),
			hex.EncodeToString(b)} {
			if strings.Contains(all, secret) {
				t.Errorf("an event or an error holds %s:\n%s", secret, all)
			}
		}
	}
}

func TestPushSubscribeAndTest(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	rig := newPushRig(t)
	dev, _ := rig.phone(t)

	rig.wantNothingSent(t, "not subscribed", dev.ID, ErrNoPush)

	for name, raw := range badEndpoints() {
		if err := rig.subscribe(t, &dev, raw); !errors.Is(err, ErrPushEndpoint) {
			t.Errorf("%s: %v", name, err)
		}
	}

	for name, spoil := range map[string]func(*PushSubscription){
		"point off the curve": func(s *PushSubscription) { s.P256dh[pushPointLen-1] ^= 1 },
		"no point":            func(s *PushSubscription) { s.P256dh = nil },
		"short auth":          func(s *PushSubscription) { s.Auth = s.Auth[1:] },
	} {
		sub := subscriptionAt(t, pushEndpoint)
		spoil(&sub)

		if err := rig.Subscribe(ctx, &dev, sub); !errors.Is(err, ErrPushKeys) {
			t.Errorf("%s: %v", name, err)
		}
	}

	lan := dev
	lan.Transport = TransportLAN

	if err := rig.subscribe(t, &lan, pushEndpoint); !errors.Is(err, ErrPushOff) {
		t.Errorf("a phone on the LAN: %v", err)
	}

	rig.wantSubscribed(t, "refused")

	key, on, err := rig.PushState(ctx, dev.ID)
	if err != nil || on || len(unbase64(t, key)) != pushPointLen {
		t.Errorf("state %q %v, %v", key, on, err)
	}

	for _, endpoint := range []string{pushEndpoint + "-old", pushEndpoint} {
		if err = rig.subscribe(t, &dev, endpoint); err != nil {
			t.Fatal(err)
		}
	}

	if again, isOn, serr := rig.PushState(ctx, dev.ID); serr != nil || !isOn || again != key {
		t.Errorf("subscribed state %q %v, %v", again, isOn, serr)
	}

	rig.clock.add(time.Hour)

	seen := rig.lastSeen(t, dev.ID)
	if err = rig.test(t, dev.ID); err != nil || rig.apple.count() != 1 || rig.apple.got[0].url != pushEndpoint {
		t.Fatalf("test: %v, sent %+v", err, rig.apple.got)
	}

	if now := rig.lastSeen(t, dev.ID); now != seen {
		t.Errorf("a send moved last_seen from %d to %d", seen, now)
	}

	if _, err = rig.db.ExecContext(ctx, `UPDATE remote_push SET endpoint = 'https://push.example.com/x'`); err != nil {
		t.Fatal(err)
	}

	rig.wantNothingSent(t, "a stored foreign endpoint", dev.ID, ErrPushEndpoint)
	rig.wantNoSecrets(t)
}

func (rig *pushRig) lastSeen(t *testing.T, id int64) int {
	t.Helper()

	return rig.count(t, `SELECT last_seen FROM remote_devices WHERE id = ?`, id)
}

func TestTestMessage(t *testing.T) {
	t.Parallel()

	b, err := testMessage(entryHost)
	if err != nil {
		t.Fatal(err)
	}

	var m struct {
		Mark         int `json:"web_push"`
		Notification struct {
			Title    string `json:"title"`
			Navigate string `json:"navigate"`
		} `json:"notification"`
	}
	if err = json.Unmarshal(b, &m); err != nil || m.Mark != 8030 || m.Notification.Title == "" ||
		m.Notification.Navigate != "https://"+entryHost+"/patrol?from=push" {
		t.Errorf("message %s, %v", b, err)
	}
}

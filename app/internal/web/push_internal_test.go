package web

import (
	"context"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"patrol/internal/remote"
	"patrol/internal/store"
)

const (
	pushSecret  = "s3cret-device-token"
	pushAt      = "https://web.push.apple.com/" + pushSecret
	pushContact = "mailto:patrol@example.com"
)

// askedPush is a PushStore that keeps whose subscription was read and answers a foreign endpoint, so no push goes out.
type askedPush struct {
	remote.PushStore

	asked []int64
}

func (a *askedPush) Get(_ context.Context, id int64) (remote.PushSubscription, bool, error) {
	a.asked = append(a.asked, id)

	return remote.PushSubscription{Endpoint: "https://push.example.com/" + pushSecret}, true, nil
}

func pushForm(endpoint string) url.Values {
	return url.Values{"endpoint": {endpoint}, "auth": {"BTBZMqHH6r4Tts7J_aSIgg"},
		"p256dh": {"BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"}}
}

func TestPushRoutes(t *testing.T) {
	t.Parallel()

	rig := phoneSeeded(t)
	kept := remote.SQLPush(func() remote.TxQuerier { return dbTx{rig.db} }, func() store.Querier { return rig.db })
	devices := rig.s.tail.devices
	devices.SetPush(kept, pushContact, func(context.Context) bool { return true })

	list, err := devices.View(t.Context())
	if err != nil || len(list.Devices) != 2 {
		t.Fatalf("devices %+v, %v", list, err)
	}

	mine, other := list.Devices[0].ID, list.Devices[1].ID

	subscribed := func(name string, want ...int64) {
		t.Helper()

		states, serr := kept.States(t.Context())
		if got := slices.Sorted(maps.Keys(states)); serr != nil || !slices.Equal(got, want) {
			t.Errorf("%s: subscribed %v, %v, want %v", name, states, serr, want)
		}
	}

	rig.wantUnsigned(t, pushSubscribePath, pushForm(pushAt))
	rig.wantUnsigned(t, pushTestPath, url.Values{})

	stranger := pushForm(pushAt)
	stranger.Set("t", rig.s.TailnetToken(remote.TransportServe))

	for _, path := range []string{pushSubscribePath, pushTestPath} {
		if w := onTailnet(rig.s, phone(t, http.MethodPost, path, stranger)); w.Code != http.StatusForbidden {
			t.Errorf("%s without a device: %d %q", path, w.Code, w.Body.String())
		}
	}

	if w := rig.post(t, phoneToken, pushSubscribePath, pushForm("https://push.example.com/"+pushSecret)); w.Code != http.StatusBadRequest ||
		strings.Contains(w.Body.String(), pushSecret) {
		t.Errorf("a foreign endpoint: %d %q", w.Code, w.Body.String())
	}

	subscribed("refused")
	rig.pushOnLAN(t)
	subscribed("on the LAN")

	page := func() string {
		return onTailnet(rig.s, phone(t, http.MethodGet, "/patrol", nil, deviceOfToken(phoneToken))).Body.String()
	}

	if body := page(); !strings.Contains(body, `<meta name="patrol-push-key" content="`) ||
		!strings.Contains(body, `<meta name="patrol-push" content="off">`) {
		t.Error("the phone's page names no push key or is subscribed already")
	}

	if w := rig.post(t, phoneToken, pushSubscribePath, pushForm(pushAt)); w.Code != http.StatusOK {
		t.Errorf("subscribe: %d %q", w.Code, w.Body.String())
	}

	subscribed("subscribed", mine)

	if !strings.Contains(page(), `<meta name="patrol-push" content="on">`) {
		t.Error("the page of a subscribed phone says it is not")
	}

	asked := &askedPush{PushStore: kept}
	devices.SetPush(asked, pushContact, func(context.Context) bool { return true })
	rig.pushTests(t, asked, mine, other)

	for i := range rig.j.events {
		if e := &rig.j.events[i]; strings.Contains(e.Text+string(e.Payload), pushSecret) {
			t.Errorf("the event %s holds the endpoint: %s %s", e.Kind, e.Text, e.Payload)
		}
	}
}

func TestHereNeedsNoPasskey(t *testing.T) {
	t.Parallel()

	rig, beats := phoneSeeded(t), 0
	rig.s.OnHere(func() { beats++ })

	if rig.s.UserSeen(time.Minute) {
		t.Error("seen before any beat")
	}

	if w := rig.unsigned(t, phoneToken, herePath, url.Values{}); w.Code != http.StatusOK || !rig.s.UserSeen(time.Minute) || beats != 1 {
		t.Errorf("a beat: %d %q, heard %d times", w.Code, w.Body.String(), beats)
	}

	for i := range rig.j.events {
		if rig.j.events[i].Kind == remote.KindAct {
			t.Errorf("a beat wrote %s", rig.j.events[i].Text)
		}
	}
}

// pushOnLAN fails unless both push routes refuse a phone paired on the LAN, whose page names no push key.
func (rig *phoneRig) pushOnLAN(t *testing.T) {
	t.Helper()

	const token = "tok-lan"

	lan := lanSide()
	rig.s.SetTransport(lan.t)

	addDevice(t, rig.db, token, time.Minute, time.Minute, false)

	if _, err := rig.db.ExecContext(t.Context(), `UPDATE remote_devices SET transport = 'lan', login = '' WHERE token_hash = ?`,
		remote.Hash(token)); err != nil {
		t.Fatal(err)
	}

	rig.keys[token] = addPasskey(t, rig.db, token)

	serve := rig.side
	rig.side = lan

	defer func() { rig.side = serve }()

	for path, form := range map[string]url.Values{pushSubscribePath: pushForm(pushAt), pushTestPath: {}} {
		if w := rig.post(t, token, path, form); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), remote.RefusedTransport) {
			t.Errorf("%s on the LAN: %d %q", path, w.Code, w.Body.String())
		}
	}

	if body := lan.send(rig.s, lan.phone(t, http.MethodGet, "/patrol", nil, deviceOfToken(token))).Body.String(); strings.Contains(body, "patrol-push") {
		t.Error("the page on the LAN names a push key")
	}
}

// pushTests sends tests from the phone mine, which reach only itself, and from the Mac, which name any device.
func (rig *phoneRig) pushTests(t *testing.T, asked *askedPush, mine, other int64) {
	t.Helper()

	id := func(n int64) url.Values { return url.Values{"id": {strconv.FormatInt(n, 10)}} }

	if w := rig.post(t, phoneToken, pushTestPath, id(other)); w.Code != http.StatusForbidden || len(asked.asked) != 0 {
		t.Errorf("a phone's test of another: %d %q, read %v", w.Code, w.Body.String(), asked.asked)
	}

	wants := func(name string, code int, body string, want int64) {
		t.Helper()

		if code != http.StatusBadRequest || !slices.Equal(asked.asked, []int64{want}) || strings.Contains(body, pushSecret) {
			t.Errorf("%s: %d %q, read %v, want %d", name, code, body, asked.asked, want)
		}

		asked.asked = nil
	}

	w := rig.post(t, phoneToken, pushTestPath, url.Values{})
	wants("a phone's test", w.Code, w.Body.String(), mine)

	w = desk(t, rig.s, pushTestPath, id(other))
	wants("the Mac's test", w.Code, w.Body.String(), other)

	if w = desk(t, rig.s, pushTestPath, url.Values{}); w.Code != http.StatusBadRequest || len(asked.asked) != 0 {
		t.Errorf("the Mac's test of no device: %d, read %v", w.Code, asked.asked)
	}

	if w = desk(t, rig.s, pushSubscribePath, pushForm(pushAt)); !refusedEntry(w) {
		t.Errorf("a subscribe on loopback: %d %q", w.Code, w.Body.String())
	}
}

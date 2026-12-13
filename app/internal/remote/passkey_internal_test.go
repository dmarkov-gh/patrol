package remote

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"patrol/internal/remote/remotetest"
)

const entryHost = "patrol.tail0.ts.net"

// phone pairs a phone and answers its row and token.
func (td *testDevices) phone(t *testing.T) (dev Device, token string) {
	t.Helper()

	token = td.paired(t)

	return td.reread(t, token), token
}

func (td *testDevices) reread(t *testing.T, token string) Device {
	t.Helper()

	dev, reason := td.auth(t.Context(), token, login)
	if reason != "" {
		t.Fatalf("auth: %s", reason)
	}

	return dev
}

func (td *testDevices) offer(t *testing.T, dev *Device) string {
	t.Helper()

	c, err := td.OfferPasskey(dev)
	if err != nil {
		t.Fatal(err)
	}

	return c
}

func (td *testDevices) challenge(t *testing.T, dev *Device, action [sha256.Size]byte) string {
	t.Helper()

	c, err := td.Challenge(dev, action)
	if err != nil {
		t.Fatal(err)
	}

	return c
}

func registration(k *remotetest.Key, a *remotetest.Answer) *Registration {
	return &Registration{Credential: a.Credential, ClientData: a.ClientData, AuthData: a.AuthData, PublicKey: k.SPKI,
		Algorithm: algES256}
}

func assertion(a *remotetest.Answer) *Assertion {
	return &Assertion{Credential: a.Credential, ClientData: a.ClientData, AuthData: a.AuthData, Signature: a.Signature}
}

// withPasskey pairs a phone and registers a passkey for it.
func (td *testDevices) withPasskey(t *testing.T) (dev Device, token string, key *remotetest.Key) {
	t.Helper()

	dev, token = td.phone(t)
	key = remotetest.NewKey(t)
	a := key.Register(t, entryHost, td.offer(t, &dev))

	if err := td.RegisterPasskey(t.Context(), entryHost, &dev, registration(key, &a)); err != nil {
		t.Fatalf("register: %v", err)
	}

	return td.reread(t, token), token, key
}

func (td *testDevices) count(t *testing.T, query string, args ...any) int {
	t.Helper()

	var n int
	if err := td.db.QueryRowContext(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}

	return n
}

// The spoilt parts a registration and an assertion refuse alike.
func spoilt() map[string]func(*remotetest.Parts) {
	return map[string]func(*remotetest.Parts){
		"type":          func(p *remotetest.Parts) { p.Type = "picture.get" },
		"origin":        func(p *remotetest.Parts) { p.Origin = "https://evil.example.com" },
		"http origin":   func(p *remotetest.Parts) { p.Origin = "http://" + entryHost },
		"cross origin":  func(p *remotetest.Parts) { p.CrossOrigin = true },
		"relying party": func(p *remotetest.Parts) { p.RP = "example.com" },
		"not present":   func(p *remotetest.Parts) { p.Flags &^= remotetest.Present },
		"not verified":  func(p *remotetest.Parts) { p.Flags &^= remotetest.Verified },
		"credential":    func(p *remotetest.Parts) { p.Credential = []byte("another-credential") },
		"challenge":     func(p *remotetest.Parts) { p.Challenge = strings.Repeat("A", 43) },
	}
}

func TestPasskeyRegisterRefuses(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	td := newTestDevices(t, nil)
	dev, _ := td.phone(t)
	key := remotetest.NewKey(t)

	spoils := spoilt()
	spoils["not attested"] = func(p *remotetest.Parts) { p.Flags &^= remotetest.Attested }

	for name, spoil := range spoils {
		a := key.Register(t, entryHost, td.offer(t, &dev), spoil)
		if err := td.RegisterPasskey(ctx, entryHost, &dev, registration(key, &a)); !errors.Is(err, ErrPasskey) {
			t.Errorf("%s: %v", name, err)
		}
	}

	other, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	p384, err := x509.MarshalPKIXPublicKey(&other.PublicKey)
	if err != nil {
		t.Fatal(err)
	}

	for name, c := range map[string]struct {
		edit func(*Registration)
		want error
	}{
		"algorithm":     {func(r *Registration) { r.Algorithm = -257 }, ErrPasskeyKey},
		"curve":         {func(r *Registration) { r.PublicKey = p384 }, ErrPasskeyKey},
		"no key":        {func(r *Registration) { r.PublicKey = nil }, ErrPasskeyKey},
		"no client":     {func(r *Registration) { r.ClientData = nil }, ErrPasskey},
		"cut auth data": {func(r *Registration) { r.AuthData = r.AuthData[:credentialAt+1] }, ErrPasskey},
		"no credential": {func(r *Registration) { r.AuthData, r.Credential = r.AuthData[:credLenAt], nil }, ErrPasskey},
	} {
		a := key.Register(t, entryHost, td.offer(t, &dev))
		r := registration(key, &a)
		c.edit(r)

		if err = td.RegisterPasskey(ctx, entryHost, &dev, r); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}

	burnt := td.offer(t, &dev)
	for range 2 {
		a := key.Register(t, entryHost, burnt)
		r := registration(key, &a)
		r.Algorithm = 0

		if err = td.RegisterPasskey(ctx, entryHost, &dev, r); err == nil {
			t.Fatal("no algorithm passed")
		}
	}

	if !errors.Is(err, ErrPasskey) {
		t.Errorf("reused challenge: %v", err)
	}

	if n := td.count(t, `SELECT count(*) FROM remote_devices WHERE credential IS NOT NULL OR public_key IS NOT NULL`); n != 0 {
		t.Fatalf("%d devices hold a refused passkey", n)
	}
}

func TestPasskeyRegister(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	td := newTestDevices(t, nil)
	dev, token := td.phone(t)
	key := remotetest.NewKey(t)

	first, second := td.offer(t, &dev), td.offer(t, &dev)
	a := key.Register(t, entryHost, first)

	err := td.RegisterPasskey(ctx, entryHost, &dev, registration(key, &a))
	if err != nil {
		t.Fatalf("a valid registration: %v", err)
	}

	again := remotetest.NewKey(t)
	a = again.Register(t, entryHost, second)

	// dev is the row as it was read before the first registration.
	if err = td.RegisterPasskey(ctx, entryHost, &dev, registration(again, &a)); !errors.Is(err, ErrHasPasskey) {
		t.Errorf("second registration: %v", err)
	}

	now := td.reread(t, token)
	if !bytes.Equal(now.Credential, key.ID) || !bytes.Equal(now.PublicKey, key.SPKI) {
		t.Errorf("stored %x", now.Credential)
	}

	if _, err = td.OfferPasskey(&now); !errors.Is(err, ErrHasPasskey) {
		t.Errorf("offer with a passkey: %v", err)
	}

	var payload string
	if err = td.db.QueryRowContext(ctx, `SELECT payload FROM event WHERE kind = ?`, KindPasskey).Scan(&payload); err != nil ||
		!strings.Contains(payload, login) || strings.Contains(payload, "credential") || strings.Contains(payload, "key") {
		t.Errorf("event payload %s: %v", payload, err)
	}

	if err = td.Forget(ctx, dev.ID, ByDesktop); err != nil {
		t.Fatal(err)
	}

	if n := td.count(t, `SELECT count(*) FROM remote_devices WHERE id = ? AND credential IS NULL AND public_key IS NULL`, dev.ID); n != 1 {
		t.Error("a forgotten device keeps its passkey")
	}
}

func TestPasskeyRegisterOnlyFreshPhone(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	td := newTestDevices(t, nil)
	key := remotetest.NewKey(t)
	late, _ := td.phone(t)

	td.clock.add(passkeyWindow - time.Second)
	a := key.Register(t, entryHost, td.offer(t, &late))
	td.clock.add(2 * time.Second)

	if err := td.RegisterPasskey(ctx, entryHost, &late, registration(key, &a)); !errors.Is(err, ErrPasskeyLate) {
		t.Errorf("past 10 minutes: %v", err)
	}

	if _, err := td.OfferPasskey(&late); !errors.Is(err, ErrPasskeyLate) {
		t.Errorf("offer past 10 minutes: %v", err)
	}

	gone, _ := td.phone(t)
	if err := td.Forget(ctx, gone.ID, ByDevice); err != nil {
		t.Fatal(err)
	}

	token, err := td.AddDesktop(ctx, "Firefox")
	if err != nil {
		t.Fatal(err)
	}

	desktop, reason := td.AuthDesktop(ctx, token)
	if _, err = td.OfferPasskey(&desktop); reason != "" || err == nil {
		t.Errorf("a desktop device: %q, %v", reason, err)
	}

	// The store refuses what Devices would not ask of it.
	since := td.clock.now().Add(-passkeyWindow).Unix()
	for name, id := range map[string]int64{"late": late.ID, "forgotten": gone.ID, "desktop": desktop.ID} {
		if done, err := td.st.SetPasskey(ctx, id, since, key.ID, key.SPKI, nil); done || err != nil {
			t.Errorf("%s: %v, %v", name, done, err)
		}
	}
}

func TestPasskeyAssert(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	td := newTestDevices(t, nil)
	dev, token, key := td.withPasskey(t)
	other, _, otherKey := td.withPasskey(t)
	action, rival := sha256.Sum256([]byte("approve 1")), sha256.Sum256([]byte("approve 2"))

	pass := func(challenge string, spoil ...func(*remotetest.Parts)) error {
		a := key.Assert(t, entryHost, challenge, spoil...)

		return td.Assert(entryHost, &dev, assertion(&a), action)
	}

	for range 2 {
		if err := pass(td.challenge(t, &dev, action)); err != nil {
			t.Errorf("a valid assertion with an unchanged counter: %v", err)
		}
	}

	spoils := spoilt()
	spoils["signature"] = func(p *remotetest.Parts) { p.Forged = true }

	for name, spoil := range spoils {
		c := td.challenge(t, &dev, action)
		if err := pass(c, spoil); !errors.Is(err, ErrPasskey) {
			t.Errorf("%s: %v", name, err)
		}

		if err := pass(c); name != "challenge" && !errors.Is(err, ErrPasskey) {
			t.Errorf("%s: the challenge outlives the failed try: %v", name, err)
		}
	}

	used := td.challenge(t, &dev, action)
	if err := pass(used); err != nil {
		t.Fatal(err)
	}

	fresh, _ := td.phone(t)

	expired := td.challenge(t, &dev, action)
	td.clock.add(challengeLife)

	for name, c := range map[string]string{
		"reused": used, "expired": expired, "other action": td.challenge(t, &dev, rival),
		"other device": td.challenge(t, &other, action), "registration": td.offer(t, &fresh),
	} {
		if err := pass(c); !errors.Is(err, ErrPasskey) {
			t.Errorf("%s challenge: %v", name, err)
		}
	}

	// A registration's challenge of the same device never signs an action.
	reg, err := td.issue(dev.ID, &challenge{register: true})
	if err != nil {
		t.Fatal(err)
	}

	if err = pass(reg); !errors.Is(err, ErrPasskey) {
		t.Errorf("own registration challenge: %v", err)
	}

	stolen := otherKey.Assert(t, entryHost, td.challenge(t, &dev, action), func(p *remotetest.Parts) { p.Credential = key.ID })
	if err = td.Assert(entryHost, &dev, assertion(&stolen), action); !errors.Is(err, ErrPasskey) {
		t.Errorf("another device's key: %v", err)
	}

	oldest := td.challenge(t, &dev, action)
	for range maxChallenges {
		td.challenge(t, &dev, action)
	}

	if err = pass(oldest); !errors.Is(err, ErrPasskey) {
		t.Errorf("the oldest of too many: %v", err)
	}

	if _, err = td.Challenge(&fresh, action); !errors.Is(err, ErrNoPasskey) {
		t.Errorf("a challenge without a passkey: %v", err)
	}

	left := td.challenge(t, &dev, action)
	if err = td.Forget(ctx, dev.ID, ByDevice); err != nil {
		t.Fatal(err)
	}

	if err = pass(left); !errors.Is(err, ErrPasskey) {
		t.Errorf("a challenge of a forgotten device: %v", err)
	}

	if _, reason := td.auth(ctx, token, login); reason != RefusedRevoked {
		t.Errorf("forgotten: %q", reason)
	}
}

// A host with a port keeps it in the origin alone.
func TestPasskeyHostWithPort(t *testing.T) {
	t.Parallel()

	const host, name = "patrol.example:7443", "patrol.example"

	for in, want := range map[string]string{host: name, "Patrol.Example:7443": name, entryHost: entryHost, entryHost + ".": entryHost} {
		if got := RelyingParty(in); got != want {
			t.Errorf("relying party of %s: %s, want %s", in, got, want)
		}
	}

	td := newTestDevices(t, nil)
	dev, token := td.phone(t)
	key := remotetest.NewKey(t)
	named := func(p *remotetest.Parts) { p.RP = name }

	a := key.Register(t, host, td.offer(t, &dev), named)
	if err := td.RegisterPasskey(t.Context(), host, &dev, registration(key, &a)); err != nil {
		t.Fatalf("register: %v", err)
	}

	dev = td.reread(t, token)
	action := sha256.Sum256([]byte("approve 1"))

	for what, c := range map[string]struct {
		spoil func(*remotetest.Parts)
		want  error
	}{
		"its origin":              {named, nil},
		"an origin with no port":  {func(p *remotetest.Parts) { p.RP, p.Origin = name, "https://"+name }, ErrPasskey},
		"another port":            {func(p *remotetest.Parts) { p.RP, p.Origin = name, "https://"+name+":8443" }, ErrPasskey},
		"a relying party's port":  {func(p *remotetest.Parts) { p.RP = host }, ErrPasskey},
		"the serve host's origin": {func(p *remotetest.Parts) { p.RP, p.Origin = name, "https://"+entryHost }, ErrPasskey},
	} {
		a = key.Assert(t, host, td.challenge(t, &dev, action), c.spoil)
		if err := td.Assert(host, &dev, assertion(&a), action); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", what, err, c.want)
		}
	}
}

func TestActionHash(t *testing.T) {
	t.Parallel()

	hash := func(method, target string, form url.Values) [sha256.Size]byte {
		u, err := url.Parse(target)
		if err != nil {
			t.Fatal(err)
		}

		h, err := ActionHash(method, u, form)
		if err != nil {
			t.Fatal(err)
		}

		return h
	}

	const path = "/patrol/api/ask/1"

	base := hash(http.MethodPost, path, url.Values{"key": {"Go"}})
	form := url.Values{"key": {"Go"}, FieldPageToken: {"tok"}, PasskeyPrefix + "auth": {"x"}}

	if hash(http.MethodPost, path, form) != base || form.Get(FieldPageToken) != "tok" {
		t.Error("the page token and the passkey's fields count, or the form was changed")
	}

	for name, h := range map[string][sha256.Size]byte{
		"method": hash(http.MethodPut, path, url.Values{"key": {"Go"}}),
		"path":   hash(http.MethodPost, "/patrol/api/ask/2", url.Values{"key": {"Go"}}),
		"query":  hash(http.MethodPost, path+"?key=Go", url.Values{"key": {"Go"}}),
		"value":  hash(http.MethodPost, path, url.Values{"key": {"Rework"}}),
		"field":  hash(http.MethodPost, path, url.Values{"key": {"Go"}, "text": {""}}),
		"repeat": hash(http.MethodPost, path, url.Values{"key": {"Go", "Go"}}),
		"split":  hash(http.MethodPost, "/patrol/api/ask", url.Values{"/1": {""}, "key": {"Go"}}),
	} {
		if h == base {
			t.Errorf("another %s has the same hash", name)
		}
	}
}

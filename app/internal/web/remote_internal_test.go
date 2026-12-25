package web

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"patrol/internal/features"
	"patrol/internal/journal"
	"patrol/internal/paths"
	"patrol/internal/remote"
	"patrol/internal/remote/remotetest"
	"patrol/internal/store"
	"patrol/internal/store/storetest"
	"patrol/internal/testkit"
)

const (
	tailnetHost = "patrol.tail0.ts.net"
	phoneLogin  = "alice@example.com"
)

func devicesDB(t *testing.T) *sql.DB {
	t.Helper()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	return db
}

// withDevices has s admit the devices of db, journalling into j.
func withDevices(s *Server, db *sql.DB, j *memJournal) {
	s.OnJournal(j)

	st := remote.SQLDevices(func() remote.TxQuerier { return dbTx{db} }, func() store.Querier { return db })
	s.SetDevices(remote.NewDevices(st, func(ctx context.Context, e *journal.Event) { _, _ = j.Record(ctx, e) },
		func() {}, time.Now), remote.ServeTransport(tailnetHost))
}

// dbTx is a remote.TxQuerier over a plain database.
type dbTx struct{ *sql.DB }

func (d dbTx) Tx(ctx context.Context, fn func(ctx context.Context, tx store.Querier) error) error {
	return store.Tx(ctx, d.DB, func(ctx context.Context, tx *sql.Tx) error { return fn(ctx, tx) })
}

// addDevice stores a device of phoneLogin whose token is token, created and last seen that long ago.
func addDevice(t *testing.T, db *sql.DB, token string, created, seen time.Duration, revoked bool) {
	t.Helper()

	now := time.Now()
	gone := 0

	if revoked {
		gone = int(now.Unix())
	}

	if _, err := db.ExecContext(t.Context(), `INSERT INTO remote_devices (token_hash, transport, login, node, created, last_seen, revoked)
		VALUES (?, 'serve', ?, '100.88.3.44', ?, ?, ?)`, remote.Hash(token), phoneLogin, now.Add(-created).Unix(), now.Add(-seen).Unix(),
		gone); err != nil {
		t.Fatal(err)
	}
}

// addPasskey stores a passkey on the device of token.
func addPasskey(t *testing.T, db *sql.DB, token string) *remotetest.Key {
	t.Helper()

	key := remotetest.NewKey(t)
	if _, err := db.ExecContext(t.Context(), `UPDATE remote_devices SET credential = ?, public_key = ? WHERE token_hash = ?`,
		key.ID, key.SPKI, remote.Hash(token)); err != nil {
		t.Fatal(err)
	}

	return key
}

// phone is a request as serve forwards it from the phone of phoneLogin; a POST comes from the entry's own origin.
func phone(t *testing.T, method, target string, form url.Values, cookies ...*http.Cookie) *http.Request {
	t.Helper()

	req := httptest.NewRequestWithContext(t.Context(), method, target, strings.NewReader(form.Encode()))
	req.Host = tailnetHost
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Forwarded-For", "100.88.3.44")
	req.Header.Set("Tailscale-User-Login", phoneLogin)

	if method == http.MethodPost {
		req.Header.Set("Origin", "https://"+tailnetHost)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}

	for _, c := range cookies {
		req.AddCookie(c)
	}

	return req
}

func onTailnet(s *Server, req *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.TailnetHandler(remote.TransportServe, remote.ServeRefusal(tailnetHost)).ServeHTTP(w, req)

	return w
}

func TestTailnetRefusesAll(t *testing.T) {
	t.Parallel()

	db := devicesDB(t)
	addDevice(t, db, "tok-revoked", time.Hour, time.Hour, true)
	addDevice(t, db, "tok-expired", remote.DeviceLife+time.Hour, time.Hour, false)
	addDevice(t, db, "tok-idle", 10*24*time.Hour, remote.DeviceIdle+time.Hour, false)
	addDevice(t, db, "tok-live", time.Hour, time.Hour, false)

	forged := map[string]string{"X-Forwarded-Proto": "https", "Tailscale-User-Login": phoneLogin}
	stream := "/patrol/api/stream"

	for _, c := range []struct {
		name, method, host, target string
		head                       map[string]string
		cookie                     bool
		device                     string
		reason                     string
	}{
		{name: "forged login, no token", host: tailnetHost, target: "/patrol/api/board", head: forged, reason: remote.RefusedPaired},
		{name: "unpaired read route", host: tailnetHost, target: "/patrol/api/config", head: forged, reason: remote.RefusedPaired},
		{name: "desktop cookie", host: tailnetHost, target: "/patrol/api/board", head: forged, cookie: true,
			reason: remote.RefusedPaired},
		{name: "k key", host: tailnetHost, target: stream + "?k=preview-key", head: forged, reason: remote.RefusedPaired},
		{name: "unknown token", host: tailnetHost, target: stream, head: forged, device: "forged", reason: remote.RefusedPaired},
		{name: "revoked", host: tailnetHost, target: stream, head: forged, device: "tok-revoked", reason: remote.RefusedRevoked},
		{name: "expired", host: tailnetHost, target: stream, head: forged, device: "tok-expired", reason: remote.RefusedExpired},
		{name: "idle", host: tailnetHost, target: stream, head: forged, device: "tok-idle", reason: remote.RefusedIdle},
		{name: "other login", host: tailnetHost, target: stream, device: "tok-live", reason: remote.RefusedOtherLogin,
			head: map[string]string{"X-Forwarded-Proto": "https", "Tailscale-User-Login": "root@example.com"}},
		{name: "empty login", host: tailnetHost, target: stream, device: "tok-live", reason: remote.RefusedLogin,
			head: map[string]string{"X-Forwarded-Proto": "https"}},
		{name: "foreign host", host: "127.0.0.1:7306", target: "/patrol", head: forged, reason: remote.RefusedHost},
		{name: "foreign origin", method: http.MethodPost, host: tailnetHost, target: "/patrol/api/cmd", reason: remote.RefusedOrigin,
			head: map[string]string{"X-Forwarded-Proto": "https", "Tailscale-User-Login": phoneLogin, "Origin": "https://evil.example.com"}},
		{name: "plain http", host: tailnetHost, target: "/patrol", reason: remote.RefusedProto,
			head: map[string]string{"Tailscale-User-Login": phoneLogin}},
		{name: "no login", host: tailnetHost, target: "/patrol", reason: remote.RefusedLogin,
			head: map[string]string{"X-Forwarded-Proto": "https"}},
		{name: "funnel", host: tailnetHost, target: "/patrol", reason: remote.RefusedFunnel,
			head: map[string]string{"X-Forwarded-Proto": "https", "Tailscale-User-Login": phoneLogin, "Tailscale-Funnel-Request": "?1"}},
	} {
		j := &memJournal{}

		s := seeded(t)
		withDevices(s, db, j)

		method := http.MethodGet
		if c.method != "" {
			method = c.method
		}

		req := httptest.NewRequestWithContext(t.Context(), method, c.target, http.NoBody)
		req.Host = c.host

		for k, v := range c.head {
			req.Header.Set(k, v)
		}

		if c.cookie {
			req.AddCookie(&http.Cookie{Name: s.cookieName(), Value: s.secret}) //nolint:gosec // a request cookie
		}

		if c.device != "" {
			req.AddCookie(&http.Cookie{Name: deviceCookie, Value: c.device}) //nolint:gosec // a request cookie
		}

		w := onTailnet(s, req)

		if w.Code != http.StatusForbidden || len(w.Result().Cookies()) > 0 {
			t.Errorf("%s: %d, cookies %v", c.name, w.Code, w.Result().Cookies())
		}

		if len(j.events) != 1 || j.events[0].Kind != remote.KindRefused {
			t.Fatalf("%s: events %+v", c.name, j.events)
		}

		var got struct {
			Host    string            `json:"host"`
			Origin  string            `json:"origin"`
			Reason  string            `json:"reason"`
			Headers map[string]string `json:"headers"`
		}
		if err := json.Unmarshal(j.events[0].Payload, &got); err != nil {
			t.Fatal(err)
		}

		if got.Reason != c.reason || got.Host != c.host || got.Origin != c.head["Origin"] {
			t.Errorf("%s: payload %+v", c.name, got)
		}

		for k, v := range c.head {
			if k != "Origin" && got.Headers[k] != v {
				t.Errorf("%s: header %s = %q, want %q", c.name, k, got.Headers[k], v)
			}
		}
	}
}

func TestServeTailnetClosesOpenRequests(t *testing.T) {
	t.Parallel()

	db := devicesDB(t)
	addDevice(t, db, "tok-live", time.Hour, time.Hour, false)

	s := seeded(t)
	withDevices(s, db, &memJournal{})
	s.limits.ShutdownTimeout = 10 * time.Millisecond

	var lc net.ListenConfig

	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	served := make(chan error, 1)

	go func() { served <- s.ServeTailnet(ctx, ln, remote.TransportServe, remote.ServeRefusal(tailnetHost)) }()

	req := phone(t, http.MethodGet, "/patrol/api/stream", nil,
		&http.Cookie{Name: deviceCookie, Value: "tok-live"}) //nolint:gosec // a request cookie
	req.URL.Scheme, req.URL.Host, req.RequestURI = "http", ln.Addr().String(), ""

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = resp.Body.Close() }()

	stream := bufio.NewReader(resp.Body)
	if _, err = stream.ReadString('\n'); err != nil {
		t.Fatalf("stream %d: %v", resp.StatusCode, err)
	}

	cancel()

	ended := make(chan struct{})

	go func() {
		_, _ = io.Copy(io.Discard, stream)

		close(ended)
	}()

	testkit.Await(t, "the open stream ends", ended)

	if err = <-served; err != nil {
		t.Error(err)
	}
}

// answer is the JSON a pairing route answers.
type pairAnswer struct {
	OK    bool   `json:"ok"`
	URL   string `json:"url"`
	Code  string `json:"code"`
	State string `json:"state"`
}

func decode(t *testing.T, w *httptest.ResponseRecorder) pairAnswer {
	t.Helper()

	var a pairAnswer
	if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil {
		t.Fatalf("%d %q: %v", w.Code, w.Body.String(), err)
	}

	return a
}

func cookieOf(w *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}

	return nil
}

// desk posts form with the page's cookie and token on loopback.
func desk(t *testing.T, s *Server, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()

	form.Set("t", s.token)

	return do(t, s, http.MethodPost, path, defaultAddr, "http://"+defaultAddr, form)
}

// hostCookie reports whether c is a __Host- cookie of that max age.
func hostCookie(c *http.Cookie, maxAge int) bool {
	return c != nil && c.Secure && c.HttpOnly && c.SameSite == http.SameSiteStrictMode && c.Path == "/" && c.MaxAge == maxAge
}

// claimPhone opens a pairing and claims it from the phone, answering the claim cookie and the code.
func claimPhone(t *testing.T, s *Server, secrets *[]string) (claim *http.Cookie, code string) {
	t.Helper()

	start := decode(t, desk(t, s, pairPath, url.Values{}))
	_, key, ok := strings.Cut(start.URL, "#pair=")

	if !ok || !strings.HasPrefix(start.URL, "https://"+tailnetHost+"/patrol#") {
		t.Fatalf("pair url %q", start.URL)
	}

	if w := onTailnet(s, phone(t, http.MethodPost, claimPath, url.Values{"key": {"wrong"}})); w.Code != http.StatusForbidden {
		t.Errorf("wrong key: %d", w.Code)
	}

	w := onTailnet(s, phone(t, http.MethodPost, claimPath, url.Values{"key": {key}}))
	claim = cookieOf(w, claimCookie)
	code = decode(t, w).Code

	if !hostCookie(claim, claimMaxAge) || len(code) != 6 {
		t.Fatalf("claim: %d %q, cookie %+v", w.Code, w.Body.String(), claim)
	}

	*secrets = append(*secrets, key, code)

	if w = onTailnet(s, phone(t, http.MethodPost, claimPath, url.Values{"key": {key}})); w.Code != http.StatusForbidden {
		t.Errorf("reused key: %d", w.Code)
	}

	return claim, code
}

// pairPhone walks a pairing from the desktop's Pair to the phone's device cookie; secrets collects the key and code.
func pairPhone(t *testing.T, s *Server, secrets *[]string) *http.Cookie {
	t.Helper()

	claim, code := claimPhone(t, s, secrets)

	v, _ := s.tail.devices.View(t.Context())
	if v.Pairing.Claim == nil || v.Pairing.Claim.Login != phoneLogin {
		t.Fatalf("pairing %+v", v.Pairing)
	}

	id := v.Pairing.Claim.ID
	wrong := "000000"

	if code == wrong {
		wrong = "111111"
	}

	if w := desk(t, s, approvePath, url.Values{"claim": {id}, "code": {wrong}}); w.Code != http.StatusForbidden {
		t.Errorf("wrong code: %d", w.Code)
	}

	if a := decode(t, onTailnet(s, phone(t, http.MethodPost, pollPath, nil, claim))); a.State != remote.PollWaiting {
		t.Errorf("poll before approve: %+v", a)
	}

	if w := desk(t, s, approvePath, url.Values{"claim": {id}, "code": {code}}); w.Code != http.StatusOK {
		t.Fatalf("approve: %d %s", w.Code, w.Body.String())
	}

	w := onTailnet(s, phone(t, http.MethodPost, pollPath, nil, claim))
	dev := cookieOf(w, deviceCookie)

	if !hostCookie(dev, int(remote.DeviceLife.Seconds())) || decode(t, w).State != remote.PollApproved {
		t.Fatalf("poll: %d %q, cookie %+v", w.Code, w.Body.String(), dev)
	}

	if w = onTailnet(s, phone(t, http.MethodPost, pollPath, nil, claim)); cookieOf(w, deviceCookie) != nil {
		t.Error("a second poll sets the device cookie again")
	}

	return &http.Cookie{Name: dev.Name, Value: dev.Value} //nolint:gosec // a request cookie
}

func TestTailnetPairing(t *testing.T) {
	t.Parallel()

	db := devicesDB(t)
	j := &memJournal{}

	s := seeded(t)
	s.OnDashboard(func(Want) Dashboard { return Dashboard{} }, func(string, string, string) {})
	withDevices(s, db, j)

	var secrets []string

	dev := pairPhone(t, s, &secrets)

	const meta = `<meta name="patrol-token" content="`

	if v, _ := s.tail.devices.View(t.Context()); len(v.Devices) != 1 || v.Devices[0].HasPasskey() {
		t.Fatalf("a fresh phone has a passkey: %+v", v.Devices)
	}

	if w := onTailnet(s, phone(t, http.MethodGet, "/patrol", nil, dev)); w.Code != http.StatusOK ||
		!strings.Contains(w.Body.String(), meta+s.TailnetToken(remote.TransportServe)+`">`) || strings.Contains(w.Body.String(), s.token) {
		t.Errorf("paired page: %d", w.Code)
	}

	if w := onTailnet(s, phone(t, http.MethodGet, "/patrol", nil)); w.Code != http.StatusOK || strings.Contains(w.Body.String(), meta) {
		t.Errorf("pair page: %d, token meta %v", w.Code, strings.Contains(w.Body.String(), meta))
	}

	loop := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/patrol", http.NoBody)
	loop.Host = defaultAddr
	loop.AddCookie(dev)

	if w := httptest.NewRecorder(); serveLoopback(s, w, loop) != http.StatusForbidden {
		t.Error("the device cookie passes on loopback")
	}

	again := seeded(t)
	again.OnDashboard(func(Want) Dashboard { return Dashboard{} }, func(string, string, string) {})
	withDevices(again, db, &memJournal{})

	if w := onTailnet(again, phone(t, http.MethodGet, "/patrol", nil, dev)); !strings.Contains(w.Body.String(), meta) {
		t.Errorf("a new server over the same database: %d", w.Code)
	}

	forgetDropsStream(t, s, dev)

	mine := forgetSelf(t, s, db, &secrets)

	var kept, stored int

	if err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM remote_devices
		WHERE credential IS NOT NULL OR public_key IS NOT NULL`).Scan(&kept); err != nil || kept != 0 {
		t.Errorf("%d forgotten devices keep a passkey, %v", kept, err)
	}

	if err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM remote_devices WHERE token_hash = ?`,
		remote.Hash(dev.Value)).Scan(&stored); err != nil || stored != 1 {
		t.Errorf("hash rows %d, %v", stored, err)
	}

	for _, e := range j.events {
		for _, secret := range append(secrets, dev.Value, mine.Value) {
			if strings.Contains(e.Text+string(e.Payload), secret) {
				t.Errorf("event %s holds a secret", e.Kind)
			}
		}
	}
}

// forgetDropsStream has the desktop Forget the one device while its stream is open.
func forgetDropsStream(t *testing.T, s *Server, dev *http.Cookie) {
	t.Helper()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	out, done := &syncRecorder{}, make(chan struct{})

	go func() {
		defer close(done)

		s.TailnetHandler(remote.TransportServe, remote.ServeRefusal(tailnetHost)).ServeHTTP(out,
			phone(t, http.MethodGet, "/patrol/api/stream", nil, dev).WithContext(ctx))
	}()

	testkit.Eventually(t, "the phone's stream sends its first frame", func() bool { return strings.Contains(out.String(), "data: ") })

	list, _ := s.tail.devices.View(t.Context())
	if len(list.Devices) != 1 {
		t.Fatalf("devices %+v", list.Devices)
	}

	if w := desk(t, s, forgetPath, url.Values{"id": {strconv.FormatInt(list.Devices[0].ID, 10)}}); w.Code != http.StatusOK {
		t.Fatalf("forget: %d %s", w.Code, w.Body.String())
	}

	testkit.Eventually(t, "forget ends the stream", func() bool {
		select {
		case <-done:
			return true
		default:
			return false
		}
	})
}

// forgetSelf pairs two phones and has the first, which has a passkey, forget itself after its forget of the other is
// refused; it answers that phone's cookie.
func forgetSelf(t *testing.T, s *Server, db *sql.DB, secrets *[]string) *http.Cookie {
	t.Helper()

	mine, other := pairPhone(t, s, secrets), pairPhone(t, s, secrets)
	addPasskey(t, db, mine.Value)

	list, _ := s.tail.devices.View(t.Context())
	form := url.Values{"t": {s.TailnetToken(remote.TransportServe)}, "id": {strconv.FormatInt(list.Devices[1].ID, 10)}}

	if w := onTailnet(s, phone(t, http.MethodPost, forgetPath, form, mine)); w.Code != http.StatusForbidden {
		t.Fatalf("forget another from the phone: %d %s", w.Code, w.Body.String())
	}

	form.Del("id")

	if w := onTailnet(s, phone(t, http.MethodPost, forgetPath, form, mine)); w.Code != http.StatusOK {
		t.Fatalf("forget self: %d %s", w.Code, w.Body.String())
	}

	if w := onTailnet(s, phone(t, http.MethodGet, "/patrol/api/stream", nil, mine)); w.Code != http.StatusForbidden {
		t.Errorf("forgotten phone: %d", w.Code)
	}

	if after, _ := s.tail.devices.View(t.Context()); len(after.Devices) != 1 || after.Devices[0].ID != list.Devices[1].ID {
		t.Errorf("forget self forgot %+v", after.Devices)
	}

	if w := onTailnet(s, phone(t, http.MethodGet, "/patrol", nil, other)); !strings.Contains(w.Body.String(), `name="patrol-token"`) {
		t.Errorf("the other phone after forget self: %d", w.Code)
	}

	return mine
}

func serveLoopback(s *Server, w *httptest.ResponseRecorder, req *http.Request) int {
	req.AddCookie(&http.Cookie{Name: s.cookieName(), Value: s.secret}) //nolint:gosec // a request cookie
	s.handler(features.EntryLoopback).ServeHTTP(w, req)

	return w.Code
}

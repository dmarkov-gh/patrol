package web

import (
	"database/sql"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"patrol/internal/features"
	"patrol/internal/remote"
)

// loopbackReq is a request to the loopback entry with credential, unless it is empty, and the cookies given.
func loopbackReq(t *testing.T, s *Server, method, target string, form url.Values, credential string,
	cookies ...*http.Cookie,
) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequestWithContext(t.Context(), method, target, strings.NewReader(form.Encode()))
	req.Host = defaultAddr
	req.Header.Set("User-Agent", "Firefox/200")

	if credential != "" {
		req.Header.Set(CredentialHeader, credential)
	}

	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", "http://"+defaultAddr)
	}

	for _, c := range cookies {
		req.AddCookie(c)
	}

	w := httptest.NewRecorder()
	s.handler(features.EntryLoopback).ServeHTTP(w, req)

	return w
}

func desktopRows(t *testing.T, db *sql.DB) (n int, id int64) {
	t.Helper()

	if err := db.QueryRowContext(t.Context(),
		`SELECT count(*), coalesce(max(id), 0) FROM remote_devices WHERE kind = 'desktop' AND login = '' AND revoked = 0`).
		Scan(&n, &id); err != nil {
		t.Fatal(err)
	}

	return n, id
}

func TestDesktopDeviceSurvivesRestart(t *testing.T) {
	t.Parallel()

	const data = "/patrol/api/runtime"

	db := devicesDB(t)
	j := &memJournal{}

	first := seeded(t)
	withDevices(first, db, j)

	w := trade(t, first.Handler(), defaultAddr, first.KeyURL("/patrol"), "")
	desktop := w.Body.String()

	if w.Code != http.StatusOK || desktop == "" || desktop == first.secret || len(w.Result().Cookies()) != 0 {
		t.Fatalf("the exchange: %d, cookies %v", w.Code, w.Result().Cookies())
	}

	if w = trade(t, first.Handler(), defaultAddr, first.KeyURL("/patrol"), desktop); w.Body.String() != desktop {
		t.Errorf("a second exchange beside a live credential gave another: %d", w.Code)
	}

	if n, _ := desktopRows(t, db); n != 1 {
		t.Fatalf("desktop devices after two exchanges: %d", n)
	}

	var name string
	if err := db.QueryRowContext(t.Context(), `SELECT name FROM remote_devices WHERE kind = 'desktop'`).Scan(&name); err != nil ||
		name != "Firefox/200" {
		t.Errorf("device name %q, %v", name, err)
	}

	if tokenRows(t, db, desktop) != 0 || tokenRows(t, db, remote.Hash(desktop)) != 1 {
		t.Error("the store keeps the desktop token, not its hash")
	}

	restarted := seeded(t)
	withDevices(restarted, db, &memJournal{})

	if w = loopbackReq(t, restarted, http.MethodGet, data, nil, first.secret); w.Code != http.StatusForbidden {
		t.Errorf("the old run's secret after a restart: %d", w.Code)
	}

	if w = loopbackReq(t, restarted, http.MethodGet, data, nil, desktop); w.Code == http.StatusForbidden {
		t.Errorf("the desktop credential after a restart: %d", w.Code)
	}

	_, id := desktopRows(t, db)
	form := url.Values{"id": {strconv.FormatInt(id, 10)}, "t": {restarted.token}}

	w = loopbackReq(t, restarted, http.MethodPost, forgetPath, form, desktop)
	if w.Code != http.StatusOK {
		t.Fatalf("forget from the desktop page: %d %s", w.Code, w.Body.String())
	}

	if w = loopbackReq(t, restarted, http.MethodGet, data, nil, desktop); w.Code != http.StatusForbidden ||
		w.Header().Get(refusedHeader) == "" {
		t.Errorf("a forgotten desktop: %d", w.Code)
	}

	if n, _ := desktopRows(t, db); n != 0 {
		t.Errorf("a forgotten desktop is still live: %d", n)
	}
}

// byHost serves a request by the handler of its URL's host, any other over the network.
type byHost map[string]http.Handler

func (b byHost) RoundTrip(r *http.Request) (*http.Response, error) {
	h, ok := b[r.URL.Host]
	if !ok {
		return http.DefaultTransport.RoundTrip(r)
	}

	in := httptest.NewRequestWithContext(r.Context(), r.Method, r.URL.RequestURI(), http.NoBody)
	in.Host = r.URL.Host
	in.Header = r.Header.Clone()

	w := httptest.NewRecorder()
	h.ServeHTTP(w, in)

	return w.Result(), nil
}

// A browser with the old cookies opens the page and the view, then visits another port of the host, which replays all it got.
func TestOtherPortGetsNoCredential(t *testing.T) {
	t.Parallel()

	const board = "/patrol/api/board"

	s := viewed(t)
	withDevices(s, devicesDB(t), &memJournal{})

	token, err := s.tail.devices.AddDesktop(t.Context(), "old")
	if err != nil {
		t.Fatal(err)
	}

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}

	host := &url.URL{Scheme: "http", Host: defaultAddr, Path: "/"}
	old := func() {
		for name, value := range map[string]string{
			"patrol-7307": s.secret, "patrol-desktop-7307": token, "patrol-view-7362": s.ro.secret,
		} {
			jar.SetCookies(host, []*http.Cookie{{Name: name, Value: value, Path: "/"}}) //nolint:gosec // a cookie of an old patrol
		}
	}

	client := &http.Client{Jar: jar, Transport: byHost{defaultAddr: s.Handler(), viewAddr: s.ViewHandler()}}
	get := func(target string, head http.Header) *http.Response {
		t.Helper()

		req, rerr := http.NewRequestWithContext(t.Context(), http.MethodGet, target, http.NoBody)
		if rerr != nil {
			t.Fatal(rerr)
		}

		if head != nil {
			req.Header = head.Clone()
		}

		res, rerr := client.Do(req)
		if rerr != nil {
			t.Fatal(rerr)
		}

		_ = res.Body.Close()

		return res
	}

	view, err := s.ViewKeyURL()
	if err != nil {
		t.Fatal(err)
	}

	for addr, link := range map[string]string{defaultAddr: s.KeyURL(PageURL(defaultAddr)), viewAddr: view} {
		old()

		if res := get("http://"+addr+board, nil); res.StatusCode != http.StatusForbidden {
			t.Errorf("the old cookies on %s: %d", addr, res.StatusCode)
		}

		old()

		if res := get(link, nil); res.StatusCode != http.StatusOK {
			t.Errorf("the key URL on %s: %d", addr, res.StatusCode)
		}

		if left := jar.Cookies(host); len(left) != 0 {
			t.Errorf("the page on %s left cookies %v", addr, left)
		}

		_, key, _ := strings.Cut(link, keyParam+"=")
		if res := get("http://"+addr+OpenPath, http.Header{KeyHeader: {key}}); res.StatusCode != http.StatusOK {
			t.Errorf("the exchange on %s: %d", addr, res.StatusCode)
		}
	}

	got := make(chan http.Header, 1)
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got <- r.Header.Clone() }))

	defer other.Close()

	get(other.URL+"/patrol", nil)

	seen := <-got
	if seen.Get("Cookie") != "" {
		t.Errorf("another port got %q", seen.Get("Cookie"))
	}

	client.Jar = nil

	for _, addr := range []string{defaultAddr, viewAddr} {
		if res := get("http://"+addr+board, seen); res.StatusCode != http.StatusForbidden {
			t.Errorf("a replay on %s: %d", addr, res.StatusCode)
		}
	}
}

func TestRefusedDockLoadRekeys(t *testing.T) {
	t.Parallel()

	const dock = "/patrol/api/stream?in=cmux"

	s := seeded(t)

	var (
		log   strings.Builder
		calls int
	)

	s.refusals = &log
	s.OnTabRefused(func() { calls++ })

	const stale = "stale-secret"

	for _, c := range []struct {
		target, want string
		hook         int
	}{
		{"/patrol/api/runtime?in=cmux", `credential="stale" key=none`, 0},
		{"/patrol/api/stream", `in=""`, 0},
		{dock + "&bridge", "bridge=true", 1},
		{dock + "&kit", "kit=true", 0},
		{dock, `credential="stale" key=none`, 1},
	} {
		log.Reset()

		calls = 0

		s.tabRefusedAt.Store(0)

		w := loopbackReq(t, s, http.MethodGet, c.target, nil, stale)
		loopbackReq(t, s, http.MethodGet, c.target, nil, stale)

		if w.Code != http.StatusForbidden || calls != c.hook || !strings.Contains(log.String(), c.want) {
			t.Errorf("%s: %d, hook %d, log %q", c.target, w.Code, calls, log.String())
		}

		if strings.Contains(log.String(), stale) {
			t.Errorf("%s: a secret in the log: %q", c.target, log.String())
		}
	}

	spent := s.KeyURL("/patrol")
	trade(t, s.Handler(), defaultAddr, spent, "")
	log.Reset()
	trade(t, s.Handler(), defaultAddr, spent, stale)

	_, key, _ := strings.Cut(spent, keyParam+"=")
	if !strings.Contains(log.String(), "key=spent") || strings.Contains(log.String(), key) || strings.Contains(log.String(), stale) {
		t.Errorf("a spent key: log %q", log.String())
	}
}

func tokenRows(t *testing.T, db *sql.DB, token string) int {
	t.Helper()

	var n int
	if err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM remote_devices WHERE token_hash = ?`, token).Scan(&n); err != nil {
		t.Fatal(err)
	}

	return n
}

func TestDesktopTokenRefusedOffLoopback(t *testing.T) {
	t.Parallel()

	db := devicesDB(t)
	j := &memJournal{}

	s := seeded(t)
	withDevices(s, db, j)

	w := trade(t, s.Handler(), defaultAddr, s.KeyURL("/patrol"), "")
	if w.Code != http.StatusOK {
		t.Fatalf("the exchange: %d", w.Code)
	}

	stolen := &http.Cookie{Name: deviceCookie, Value: w.Body.String()} //nolint:gosec // a request cookie

	req := phone(t, http.MethodGet, "/patrol/api/stream", nil, stolen)
	if w = onTailnet(s, req); w.Code != http.StatusForbidden || len(w.Result().Cookies()) > 0 ||
		strings.TrimSpace(w.Body.String()) != remote.RefusedKind {
		t.Errorf("a desktop token on the tailnet entry: %d %q", w.Code, w.Body.String())
	}

	var refusals int

	for _, e := range j.events {
		if e.Kind == remote.KindRefused && strings.Contains(string(e.Payload), remote.RefusedKind) {
			refusals++
		}
	}

	if refusals != 1 {
		t.Errorf("refusal events %d: %+v", refusals, j.events)
	}

	addDevice(t, db, "tok-phone", 0, 0, false)

	if w = loopbackReq(t, s, http.MethodGet, "/patrol/api/runtime", nil, "tok-phone"); w.Code != http.StatusForbidden {
		t.Errorf("a phone token as the credential: %d", w.Code)
	}

	phoneCookie := &http.Cookie{Name: deviceCookie, Value: "tok-phone"} //nolint:gosec // a request cookie

	if w = loopbackReq(t, s, http.MethodGet, "/patrol", nil, "", phoneCookie); w.Code != http.StatusForbidden {
		t.Errorf("a phone cookie on loopback: %d", w.Code)
	}
}

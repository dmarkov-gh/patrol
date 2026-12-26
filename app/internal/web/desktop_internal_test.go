package web

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"patrol/internal/features"
	"patrol/internal/remote"
)

// loopbackReq is a request to the loopback entry carrying only the cookies given.
func loopbackReq(t *testing.T, s *Server, method, target string, form url.Values, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequestWithContext(t.Context(), method, target, strings.NewReader(form.Encode()))
	req.Host = defaultAddr
	req.Header.Set("User-Agent", "Firefox/200")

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

	db := devicesDB(t)
	j := &memJournal{}

	first := seeded(t)
	withDevices(first, db, j)

	w := loopbackReq(t, first, http.MethodGet, first.KeyURL("/patrol"), nil)
	page, desktop := cookieOf(w, first.cookieName()), cookieOf(w, first.desktopCookieName())

	if w.Code != http.StatusSeeOther || page == nil || page.Value != first.secret || desktop == nil || !desktop.HttpOnly ||
		desktop.SameSite != http.SameSiteStrictMode || desktop.Secure || desktop.MaxAge != int(remote.DeviceLife.Seconds()) {
		t.Fatalf("key URL: %d, cookies %v", w.Code, w.Result().Cookies())
	}

	if n, _ := desktopRows(t, db); n != 1 {
		t.Fatalf("desktop devices after the key URL: %d", n)
	}

	var name string
	if err := db.QueryRowContext(t.Context(), `SELECT name FROM remote_devices WHERE kind = 'desktop'`).Scan(&name); err != nil ||
		name != "Firefox/200" {
		t.Errorf("device name %q, %v", name, err)
	}

	if tokenRows(t, db, desktop.Value) != 0 || tokenRows(t, db, remote.Hash(desktop.Value)) != 1 {
		t.Error("the store keeps the desktop token, not its hash")
	}

	restarted := seeded(t)
	withDevices(restarted, db, &memJournal{})

	if w = loopbackReq(t, restarted, http.MethodGet, "/patrol", nil, page); w.Code != http.StatusForbidden {
		t.Errorf("the old page cookie after a restart: %d", w.Code)
	}

	if w = loopbackReq(t, restarted, http.MethodGet, "/patrol", nil, desktop); w.Code == http.StatusForbidden {
		t.Errorf("the desktop cookie after a restart: %d", w.Code)
	}

	fresh := &http.Cookie{Name: restarted.cookieName(), Value: restarted.secret} //nolint:gosec // a request cookie

	_, id := desktopRows(t, db)
	form := url.Values{"id": {strconv.FormatInt(id, 10)}, "t": {restarted.token}}

	w = loopbackReq(t, restarted, http.MethodPost, forgetPath, form, fresh, desktop)
	if w.Code != http.StatusOK {
		t.Fatalf("forget from the desktop page: %d %s", w.Code, w.Body.String())
	}

	if w = loopbackReq(t, restarted, http.MethodGet, "/patrol", nil, fresh, desktop); w.Code != http.StatusForbidden {
		t.Errorf("a forgotten desktop beside a valid page cookie: %d", w.Code)
	}

	if n, _ := desktopRows(t, db); n != 0 {
		t.Errorf("a forgotten desktop is still live: %d", n)
	}
}

func TestRefusedDockLoadRekeys(t *testing.T) {
	t.Parallel()

	const dock = "/patrol?in=cmux"

	s := seeded(t)

	var (
		log   strings.Builder
		calls int
	)

	s.refusals = &log
	s.OnTabRefused(func() { calls++ })

	spent := s.KeyURL(dock)
	loopbackReq(t, s, http.MethodGet, spent, nil)

	_, key, _ := strings.Cut(spent, keyParam+"=")
	stale := &http.Cookie{Name: s.cookieName(), Value: "stale-secret"} //nolint:gosec // a request cookie

	for _, c := range []struct {
		target, want string
		hook         int
	}{
		{"/patrol/api/stream?in=cmux", "page=stale key=none", 0},
		{dock + "&bridge", "bridge=true", 1},
		{dock + "&kit", "kit=true", 0},
		{dock, "desktop=\"absent\" page=stale key=none", 1},
		{spent, "key=spent", 1},
	} {
		log.Reset()

		calls = 0

		s.tabRefusedAt.Store(0)

		w := loopbackReq(t, s, http.MethodGet, c.target, nil, stale)
		loopbackReq(t, s, http.MethodGet, c.target, nil, stale)

		if w.Code != http.StatusForbidden || calls != c.hook || !strings.Contains(log.String(), c.want) {
			t.Errorf("%s: %d, hook %d, log %q", c.target, w.Code, calls, log.String())
		}

		if strings.Contains(log.String(), key) || strings.Contains(log.String(), stale.Value) {
			t.Errorf("%s: a secret in the log: %q", c.target, log.String())
		}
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

	w := loopbackReq(t, s, http.MethodGet, s.KeyURL("/patrol"), nil)
	desktop := cookieOf(w, s.desktopCookieName())

	if desktop == nil {
		t.Fatalf("no desktop cookie: %v", w.Result().Cookies())
	}

	stolen := &http.Cookie{Name: deviceCookie, Value: desktop.Value} //nolint:gosec // a request cookie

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

	phoneCookie := &http.Cookie{Name: deviceCookie, Value: "tok-phone"} //nolint:gosec // a request cookie

	if w = loopbackReq(t, s, http.MethodGet, "/patrol", nil, phoneCookie); w.Code != http.StatusForbidden {
		t.Errorf("a phone token on loopback: %d", w.Code)
	}
}

func TestKeyURLWithoutDevicesKeepsOneCookie(t *testing.T) {
	t.Parallel()

	s := seeded(t)
	w := loopbackReq(t, s, http.MethodGet, s.KeyURL("/patrol"), nil)

	if w.Code != http.StatusSeeOther || cookieOf(w, s.cookieName()) == nil || len(w.Result().Cookies()) != 1 {
		t.Errorf("key URL with no devices: %d, cookies %v", w.Code, w.Result().Cookies())
	}
}

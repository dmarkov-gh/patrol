package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"patrol/internal/features"
	"patrol/internal/testkit"
)

const viewAddr = "127.0.0.1:7362"

// viewed is seeded with a board, a page command and the read-only view.
func viewed(t *testing.T) *Server {
	t.Helper()

	s := seeded(t)
	s.OnDashboard(func(Want) Dashboard { return Dashboard{State: "a"} }, func(cmd, _, _ string) { t.Errorf("the view ran %s", cmd) })
	s.SetModules([]features.Command{features.PageCommand("merge")}, nil)

	if err := s.SetView(viewAddr); err != nil {
		t.Fatal(err)
	}

	return s
}

// onHost sends a request with the page's own Origin and page token, and credential, to h at addr.
func onHost(t *testing.T, s *Server, h http.Handler, method, addr, target, credential string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequestWithContext(t.Context(), method, target, strings.NewReader(url.Values{"t": {s.token}}.Encode()))
	req.Host = addr
	req.Header.Set("Origin", "http://"+addr)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set(CredentialHeader, credential)

	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)

	return w
}

// openView trades a key URL of the view for its credential.
func openView(t *testing.T, s *Server, h http.Handler) string {
	t.Helper()

	link, err := s.ViewKeyURL()
	if err != nil {
		t.Fatal(err)
	}

	if w := trade(t, s.Handler(), defaultAddr, link, ""); w.Code != http.StatusForbidden {
		t.Errorf("the view's key on the page answered %d", w.Code)
	}

	w := trade(t, h, viewAddr, link, "")
	if w.Code != http.StatusOK || w.Body.String() == "" || w.Body.String() == s.secret || len(w.Result().Cookies()) != 0 {
		t.Fatalf("the exchange answered %d with cookies %+v", w.Code, w.Result().Cookies())
	}

	if used := trade(t, h, viewAddr, link, ""); used.Code != http.StatusForbidden {
		t.Errorf("a used key answered %d", used.Code)
	}

	return w.Body.String()
}

func TestViewReadOnly(t *testing.T) {
	t.Parallel()

	s := viewed(t)
	h := s.ViewHandler()
	own := openView(t, s, h)
	wildcard := regexp.MustCompile(`\{[^}]+\}`)

	posts := []string{"/patrol/merge"}

	for _, rt := range s.routes() {
		if method, path, _ := strings.Cut(rt.pattern, " "); method == http.MethodPost {
			posts = append(posts, wildcard.ReplaceAllString(path, "1"))
		}
	}

	for _, path := range posts {
		for name, c := range map[string]string{"its own credential": own, "the page's": s.secret} {
			if w := onHost(t, s, h, http.MethodPost, viewAddr, path, c); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), viewReadOnly) {
				t.Errorf("POST %s with %s: %d %q", path, name, w.Code, w.Body.String())
			}
		}
	}

	for _, path := range []string{"/patrol/api/board", "/patrol/api/dump"} {
		w := onHost(t, s, h, http.MethodGet, viewAddr, path, own)
		if w.Code != http.StatusOK || strings.Contains(w.Body.String(), s.token) {
			t.Errorf("GET %s: %d, holds the page token: %v", path, w.Code, strings.Contains(w.Body.String(), s.token))
		}

		if w = onHost(t, s, h, http.MethodGet, viewAddr, path, s.secret); w.Code != http.StatusForbidden || w.Header().Get(refusedHeader) == "" {
			t.Errorf("GET %s with the page's credential on the view: %d", path, w.Code)
		}

		if w = onHost(t, s, s.Handler(), http.MethodGet, defaultAddr, path, own); w.Code != http.StatusForbidden {
			t.Errorf("GET %s with the view's credential on the page: %d", path, w.Code)
		}
	}

	if w := onHost(t, s, h, http.MethodGet, defaultAddr, "/patrol", own); w.Code != http.StatusForbidden {
		t.Errorf("a foreign Host answered %d", w.Code)
	}
}

func TestViewBareShell(t *testing.T) {
	t.Parallel()

	s := viewed(t)
	h := s.ViewHandler()
	own := openView(t, s, h)

	w := onHost(t, s, h, http.MethodGet, viewAddr, "/patrol", "")
	if body := w.Body.String(); w.Code != http.StatusOK || !strings.Contains(body, `<meta name="patrol-entry" content="view">`) ||
		!strings.Contains(body, `<meta name="patrol-keyed">`) || strings.Contains(body, s.token) || strings.Contains(body, own) {
		t.Errorf("the bare shell of the view: %d %q", w.Code, body)
	}

	old := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/patrol/api/board", http.NoBody)
	old.Host = viewAddr
	old.AddCookie(&http.Cookie{Name: "patrol-view-7362", Value: own}) //nolint:gosec // a request cookie

	w = httptest.NewRecorder()
	h.ServeHTTP(w, old)

	if c := cookieOf(w, "patrol-view-7362"); w.Code != http.StatusForbidden || c == nil || c.Value != "" || c.MaxAge >= 0 {
		t.Errorf("an old view cookie: %d, set %+v", w.Code, c)
	}
}

func TestViewStreamHasNoToken(t *testing.T) {
	t.Parallel()

	s := viewed(t)
	s.OnJournal(&headJournal{})

	go s.hub.run(t.Context())

	out, stop := openStream(t, s, entryView, "route=tasks")
	defer stop()

	testkit.Eventually(t, "the first frame", func() bool { return strings.Contains(out.String(), "data: ") })

	if frame := firstFrame(t, out.String()); frame["boot"] == nil || frame[tokenKey] != nil {
		t.Error("want boot and no page token")
	}
}

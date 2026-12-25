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

// onHost sends a request with the page's own Origin and page token to h at addr.
func onHost(t *testing.T, s *Server, h http.Handler, method, addr, target string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequestWithContext(t.Context(), method, target, strings.NewReader(url.Values{"t": {s.token}}.Encode()))
	req.Host = addr
	req.Header.Set("Origin", "http://"+addr)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	for _, c := range cookies {
		req.AddCookie(c)
	}

	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)

	return w
}

// openView spends a key URL of the view and returns the cookie it sets.
func openView(t *testing.T, s *Server, h http.Handler) *http.Cookie {
	t.Helper()

	link, err := s.ViewKeyURL()
	if err != nil {
		t.Fatal(err)
	}

	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}

	w := onHost(t, s, h, http.MethodGet, viewAddr, u.RequestURI())

	set := w.Result().Cookies()
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/patrol" || len(set) != 1 || set[0].Name != "patrol-view-7362" ||
		!set[0].HttpOnly || set[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("the key URL answered %d to %q with cookies %+v", w.Code, w.Header().Get("Location"), set)
	}

	if w = onHost(t, s, h, http.MethodGet, viewAddr, u.RequestURI()); w.Code != http.StatusForbidden {
		t.Errorf("a used key answered %d", w.Code)
	}

	return set[0]
}

func TestViewReadOnly(t *testing.T) {
	t.Parallel()

	s := viewed(t)
	h := s.ViewHandler()
	own := openView(t, s, h)
	page := &http.Cookie{Name: s.cookieName(), Value: s.secret} //nolint:gosec // a request cookie
	wildcard := regexp.MustCompile(`\{[^}]+\}`)

	posts := []string{"/patrol/merge"}

	for _, rt := range s.routes() {
		if method, path, _ := strings.Cut(rt.pattern, " "); method == http.MethodPost {
			posts = append(posts, wildcard.ReplaceAllString(path, "1"))
		}
	}

	for _, path := range posts {
		for _, c := range []*http.Cookie{own, page} {
			if w := onHost(t, s, h, http.MethodPost, viewAddr, path, c); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), viewReadOnly) {
				t.Errorf("POST %s with %s: %d %q", path, c.Name, w.Code, w.Body.String())
			}
		}
	}

	for _, path := range []string{"/patrol", "/patrol/api/board", "/patrol/api/dump"} {
		w := onHost(t, s, h, http.MethodGet, viewAddr, path, own)
		if w.Code != http.StatusOK || strings.Contains(w.Body.String(), s.token) {
			t.Errorf("GET %s: %d, holds the page token: %v", path, w.Code, strings.Contains(w.Body.String(), s.token))
		}

		if w = onHost(t, s, h, http.MethodGet, viewAddr, path, page); w.Code != http.StatusForbidden {
			t.Errorf("GET %s with the main cookie on the view: %d", path, w.Code)
		}

		if w = onHost(t, s, s.Handler(), http.MethodGet, defaultAddr, path, own); w.Code != http.StatusForbidden {
			t.Errorf("GET %s with the view cookie on the main page: %d", path, w.Code)
		}
	}

	w := onHost(t, s, h, http.MethodGet, viewAddr, "/patrol", own)
	if !strings.Contains(w.Body.String(), `<meta name="patrol-entry" content="view">`) {
		t.Error("the page head does not name the view")
	}

	if w = onHost(t, s, h, http.MethodGet, defaultAddr, "/patrol", own); w.Code != http.StatusForbidden {
		t.Errorf("a foreign Host answered %d", w.Code)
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

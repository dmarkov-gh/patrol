package web

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/features"
	"patrol/internal/remote"
)

func TestEveryRouteNamesAnEntry(t *testing.T) {
	t.Parallel()

	for _, rt := range seeded(t).routes() {
		if len(rt.entries) == 0 {
			t.Errorf("%s names no entry point", rt.pattern)
		}
	}

	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}

	fset := token.NewFileSet()

	for _, name := range files {
		if name == "routes.go" || strings.HasSuffix(name, "_test.go") {
			continue
		}

		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}

		ast.Inspect(f, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok && (sel.Sel.Name == "HandleFunc" || sel.Sel.Name == "Handle") {
				t.Errorf("%s: a route registered outside routes.go", fset.Position(sel.Pos()))
			}

			return true
		})
	}
}

const phoneToken = "tok-phone"

// tailnetSeeded is seeded with a device of phoneLogin whose token is phoneToken.
func tailnetSeeded(t *testing.T) *Server {
	t.Helper()

	db := devicesDB(t)
	addDevice(t, db, phoneToken, time.Hour, time.Hour, false)

	s := seeded(t)
	withDevices(s, db, &memJournal{})

	return s
}

// onEntry sends a request the guard would pass to the handler of entry: on loopback the page's, on the tailnet the
// paired phone's.
func onEntry(t *testing.T, s *Server, entry features.EntryPoint, method, target string) *httptest.ResponseRecorder {
	t.Helper()

	// A cancelled ctx ends the stream at once.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if entry == features.EntryTailnet {
		dev := &http.Cookie{Name: deviceCookie, Value: phoneToken} //nolint:gosec // a request cookie
		req := phone(t, method, target, url.Values{"t": {s.TailnetToken(remote.TransportServe)}}, dev)

		return onTailnet(s, req.WithContext(ctx))
	}

	req := httptest.NewRequestWithContext(ctx, method, target, strings.NewReader(url.Values{"t": {s.token}}.Encode()))
	req.Host = defaultAddr
	req.Header.Set("Origin", "http://"+defaultAddr)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: s.cookieName(), Value: s.secret}) //nolint:gosec // a request cookie

	w := httptest.NewRecorder()
	s.handler(entry).ServeHTTP(w, req)

	return w
}

func refusedEntry(w *httptest.ResponseRecorder) bool {
	return w.Code == http.StatusForbidden && strings.TrimSpace(w.Body.String()) == entryRefused
}

func TestSecondEntryRefusesPosts(t *testing.T) {
	t.Parallel()

	s := tailnetSeeded(t)
	s.SetModules([]features.Command{features.PageCommand("local"), features.PageCommand("remote").OnTailnet(),
		features.PageCommand(cmdReviewSeen).OnTailnet(), features.PageCommand("review-pick"), {Name: "unnamed", Page: true}}, nil)

	wildcard := regexp.MustCompile(`\{[^}]+\}`)
	phoneOnly := []string{"POST " + claimPath, "POST " + pollPath, "POST " + webauthnOptionsPath, "POST " + webauthnRegisterPath,
		"POST " + webauthnChallengePath}
	tailnet := slices.Concat(phoneOnly, []string{"GET /patrol", "GET /patrol/assets/", "GET /patrol/theme.css", "GET /patrol/api/stream",
		"POST " + forgetPath, "POST /patrol/api/ask/{id}", "POST /patrol/api/task/{key}/ask/{id}", "GET /patrol/api/phone/issue/{id}",
		"GET /patrol/api/phone/issue/{id}/file/{aid}", "POST /patrol/api/issue/new", "POST /patrol/api/issue/{id}/comment"})

	for _, rt := range s.routes() {
		method, path, _ := strings.Cut(rt.pattern, " ")
		if rt.pattern == commandRoute {
			continue
		}

		path = wildcard.ReplaceAllString(path, "1")
		want := !slices.Contains(tailnet, rt.pattern)

		if w := onEntry(t, s, features.EntryTailnet, method, path); refusedEntry(w) != want {
			t.Errorf("tailnet %s %s: %d %q, refused want %v", method, path, w.Code, w.Body.String(), want)
		}

		if w := onEntry(t, s, features.EntryLoopback, method, path); refusedEntry(w) != slices.Contains(phoneOnly, rt.pattern) {
			t.Errorf("loopback %s %s: %d, refused %v", method, path, w.Code, refusedEntry(w))
		}
	}

	for _, c := range []struct {
		path string
		want bool
	}{
		{"/patrol/local", true}, {"/patrol/unnamed", true}, {"/patrol/unknown", true}, {"/patrol/remote%2Fx", true},
		{"/patrol/remote", false}, {"/patrol/page", true}, {"/patrol/review-seen", false},
		{"/patrol/review-pick", true},
	} {
		if w := onEntry(t, s, features.EntryTailnet, http.MethodPost, c.path); refusedEntry(w) != c.want {
			t.Errorf("tailnet POST %s: %d %q, refused want %v", c.path, w.Code, w.Body.String(), c.want)
		}

		if w := onEntry(t, s, features.EntryLoopback, http.MethodPost, c.path); refusedEntry(w) {
			t.Errorf("loopback POST %s refused", c.path)
		}
	}
}

func TestTailnetPageNamesEntry(t *testing.T) {
	t.Parallel()

	s := tailnetSeeded(t)
	s.OnDashboard(func(Want) Dashboard { return Dashboard{} }, func(string, string, string) {})

	const meta, pairedMeta = `<meta name="patrol-entry" content="tailnet">`, `<meta name="patrol-token"`

	const webauthnTag = `<meta name="patrol-passkey"`

	loginMeta := `<meta name="patrol-login" content="` + phoneLogin + `">`

	for entry, want := range map[features.EntryPoint]int{features.EntryTailnet: 1, features.EntryLoopback: 0} {
		w := onEntry(t, s, entry, http.MethodGet, "/patrol")
		body := w.Body.String()

		if n, tn, ln := strings.Count(body, meta), strings.Count(body, pairedMeta), strings.Count(body, loginMeta); w.Code != http.StatusOK ||
			n != want || tn != want || ln != want {
			t.Errorf("%s: %d, entry metas %d, token metas %d, login metas %d, want %d", entry, w.Code, n, tn, ln, want)
		}

		if n := strings.Count(body, webauthnTag); n != want {
			t.Errorf("%s: passkey metas %d, want %d", entry, n, want)
		}
	}

	w := onTailnet(s, phone(t, http.MethodGet, "/patrol", nil))

	if body := w.Body.String(); w.Code != http.StatusOK || !strings.Contains(body, meta) || strings.Contains(body, pairedMeta) ||
		strings.Contains(body, `name="patrol-login"`) || strings.Contains(body, webauthnTag) {
		t.Errorf("unpaired: %d, paired metas in %q", w.Code, body)
	}
}

func TestKeyStaysOnLoopback(t *testing.T) {
	t.Parallel()

	s := keyed(t)
	withDevices(s, devicesDB(t), &memJournal{})

	w := onTailnet(s, phone(t, http.MethodGet, "/patrol?k=preview-key", nil))

	if w.Code == http.StatusSeeOther || len(w.Result().Cookies()) != 0 {
		t.Errorf("tailnet key: %d %v", w.Code, w.Result().Cookies())
	}

	if w := bare(t, s, http.MethodGet, "/patrol?k=preview-key"); w.Code != http.StatusSeeOther {
		t.Errorf("loopback key after tailnet: %d", w.Code)
	}
}

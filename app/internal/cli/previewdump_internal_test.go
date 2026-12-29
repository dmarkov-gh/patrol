//go:build preview

package cli

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"patrol/internal/features"
	"patrol/internal/web"
)

func TestPreviewServesNoFeatureSessions(t *testing.T) {
	t.Parallel()

	srv, err := previewServer(t.TempDir(), &web.Config{Addr: "127.0.0.1:1", Open: true},
		func() web.Dashboard { return web.Dashboard{} }, nil)
	if err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://127.0.0.1:1/patrol/api/feature/dotfiles/sessions", nil)
	srv.Handler().ServeHTTP(w, r)

	if got := strings.TrimSpace(w.Body.String()); w.Code != http.StatusOK || got != "[]" {
		t.Errorf("%d %s, want 200 []", w.Code, got)
	}
}

func TestPreviewPostByOrigin(t *testing.T) {
	t.Parallel()

	const self = "http://127.0.0.1:1"

	view, desk, err := fixtureBoard()
	if err != nil {
		t.Fatal(err)
	}

	srv, err := previewServer(t.TempDir(), &web.Config{Addr: "127.0.0.1:1", Open: true}, view, desk)
	if err != nil {
		t.Fatal(err)
	}

	send := func(method, path, origin, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequestWithContext(t.Context(), method, self+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")

		if origin != "" {
			r.Header.Set("Origin", origin)
		}

		srv.Handler().ServeHTTP(w, r)

		return w
	}

	var board struct{ Token string }
	if err := json.UnmarshalRead(send(http.MethodGet, "/patrol/api/board", "", "").Body, &board, json.MatchCaseInsensitiveNames(true)); err != nil || board.Token == "" {
		t.Fatalf("board token %q, %v", board.Token, err)
	}

	form := url.Values{"t": {board.Token}, "args": {`{"id":1}`}}.Encode()

	for origin, want := range map[string]int{
		self: http.StatusOK, "http://[::1]:2": http.StatusForbidden, "http://evil.example": http.StatusForbidden, "": http.StatusForbidden,
	} {
		if w := send(http.MethodPost, "/patrol/issue-live", origin, form); w.Code != want {
			t.Errorf("a press from %q: %d %s, want %d", origin, w.Code, w.Body, want)
		}
	}
}

func TestPreviewModulesServeTheDump(t *testing.T) {
	t.Parallel()

	section := func(key, dumped string) features.BoardSection {
		t.Helper()

		d := &web.Dump{}
		if dumped != "" {
			d.Sections = map[string]jsontext.Value{key: jsontext.Value(dumped)}
		}

		_, desk, err := dumpBoard(d)
		if err != nil {
			t.Fatal(err)
		}

		_, secs, _, err := previewModules(desk)
		if err != nil {
			t.Fatal(err)
		}

		for i := range secs {
			if secs[i].Key == key {
				return secs[i]
			}
		}

		t.Fatalf("the preview has no %s section", key)

		return features.BoardSection{}
	}

	served := func(key, dumped string) string {
		t.Helper()

		sec := section(key, dumped)
		if sec.Build == nil {
			t.Fatalf("the dumped %s value %s is not served", key, dumped)
		}

		v, err := sec.Build(t.Context())
		if err != nil {
			t.Fatal(err)
		}

		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}

		return string(b)
	}

	if got, want := served("machine", `{"samples":[]}`), `"now":[]`; !strings.Contains(got, want) {
		t.Errorf("machine served %s, want %s", got, want)
	}

	for _, dumped := range []string{`{"state":"off"}`, `{"state":"off","lan":{"made":true}}`} {
		if got, want := served("remote", dumped), `"steps":[]`; !strings.Contains(got, `"state":"off"`) || !strings.Contains(got, want) {
			t.Errorf("remote %s served %s, want %s", dumped, got, want)
		}
	}

	if got := served("machine", `null`); got != `null` {
		t.Errorf("a dumped null served %s", got)
	}

	if section("remote", `{"lan":1}`).Build != nil {
		t.Error("a value of another shape is served")
	}

	if section("machine", "").Build != nil {
		t.Error("a dump without machine data serves the fixtures")
	}
}

func TestPreviewViewsMatchBuilds(t *testing.T) {
	t.Parallel()

	_, desk, err := fixtureBoard()
	if err != nil {
		t.Fatal(err)
	}

	_, secs, _, err := previewModules(desk)
	if err != nil {
		t.Fatal(err)
	}

	for i := range secs {
		s := &secs[i]
		if s.Build == nil {
			continue
		}

		if s.View == nil {
			t.Errorf("section %q builds its value and declares no View", s.Key)

			continue
		}

		v, err := s.Build(t.Context())
		if err != nil {
			t.Fatal(err)
		}

		if m, ok := v.(map[string]any); ok {
			b, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}

			if err := json.Unmarshal(b, reflect.New(reflect.TypeOf(s.View)).Interface(), json.RejectUnknownMembers(true)); err != nil {
				t.Errorf("section %q: its View %T does not hold the preview's value: %v", s.Key, s.View, err)
			}
		} else if reflect.TypeOf(v) != reflect.TypeOf(s.View) {
			t.Errorf("section %q: View is %T, Build returns %T", s.Key, s.View, v)
		}
	}
}

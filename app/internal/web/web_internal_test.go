package web

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"maps"
	"math"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"
	"unicode/utf8"

	"patrol/internal/area"
	"patrol/internal/bus"
	"patrol/internal/cmux"
	"patrol/internal/features"
	"patrol/internal/instruction"
	"patrol/internal/jobrun"
	"patrol/internal/journal"
	"patrol/internal/tracker"
	"patrol/internal/vitals"
)

func TestPagesOff(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		data string
		want map[string]string
	}{
		{"", nil},
		{"{broken", nil},
		{`{"x":"Unexpected token"}`, map[string]string{"x": "Unexpected token"}},
	} {
		fsys := fstest.MapFS{}
		if c.data != "" {
			fsys["local-pages-off.json"] = &fstest.MapFile{Data: []byte(c.data)}
		}

		if got := LocalPagesOff(fsys); !maps.Equal(got, c.want) || (got == nil) != (c.want == nil) {
			t.Errorf("LocalPagesOff(%q) = %v, want %v", c.data, got, c.want)
		}
	}
}

// memReviews is the review page's reviews in memory.
type memReviews struct {
	mu   sync.Mutex
	recs map[string]*ReviewDetail
}

func (m *memReviews) Review(_ context.Context, id string) (*ReviewDetail, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.recs[id], nil
}

func (m *memReviews) Post(_ context.Context, id string, ns []int, texts map[int]string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	for k := range m.recs[id].Findings {
		f := &m.recs[id].Findings[k]
		if slices.Contains(ns, f.N) {
			f.Posted, f.Comment = true, cmp.Or(texts[f.N], f.Comment)
		}
	}

	return fmt.Sprintf("posting %d", len(ns)), nil
}

func (m *memReviews) SetFinding(_ context.Context, id string, n int, text, status *string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	for k := range m.recs[id].Findings {
		f := &m.recs[id].Findings[k]
		if f.N != n {
			continue
		}

		if text != nil {
			f.Comment = *text
		}

		if status != nil {
			f.Status = *status
		}
	}

	return nil
}

func (m *memReviews) status(id string) string {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.recs[id].Findings[0].Status
}

func seeded(t *testing.T) *Server {
	t.Helper()

	r := &memReviews{recs: map[string]*ReviewDetail{"g-p-1": {ID: "g-p-1", URL: "https://h/g/p/-/merge_requests/1", Verdict: "need-work",
		Summary: "### Summary\n\n- uses `<script>`", Findings: []ReviewFinding{
			{N: 1, Severity: "blocker", Path: "x.go", Line: 3, Text: "nil map <b>", Status: "open"},
			{N: 2, Severity: "nit", Path: "y.go", Line: 9, Text: "name", Status: "dropped"},
		}}}}

	s, err := New(&Config{Manifest: testMan, Page: testPage()}, r)
	if err != nil {
		t.Fatal(err)
	}

	return s
}

func mem(s *Server) *memReviews { return s.reviews.(*memReviews) } //nolint:forcetypeassert // the tests' own

func do(t *testing.T, s *Server, method, target, host, origin string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequestWithContext(t.Context(), method, target, strings.NewReader(form.Encode()))
	req.Host = host

	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}

	if origin != "" {
		req.Header.Set("Origin", origin)
	}

	w := httptest.NewRecorder()
	serve(s, w, req)

	return w
}

func TestHandlersKeepServeCtxValues(t *testing.T) {
	t.Parallel()

	type key struct{}

	s := seeded(t)
	got := make(chan any, 1)

	s.OnRuntime(func(ctx context.Context) vitals.Reading {
		got <- ctx.Value(key{})

		return vitals.Reading{}
	})

	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.WithValue(t.Context(), key{}, "served"))
	served := make(chan error, 1)

	go func() { served <- s.Serve(ctx, ln) }()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+ln.Addr().String()+"/patrol/api/runtime", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}

	req.Host = s.addr
	req.Header.Set(CredentialHeader, s.secret)

	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}

	_ = res.Body.Close()

	cancel()

	if err = <-served; err != nil {
		t.Fatal(err)
	}

	if res.StatusCode != http.StatusOK || <-got != "served" {
		t.Errorf("status %d: the handler's ctx lacks the value of Serve's", res.StatusCode)
	}
}

// serve sends req with the page's credential.
func serve(s *Server, w http.ResponseWriter, req *http.Request) {
	req.Header.Set(CredentialHeader, s.secret)
	s.handler(features.EntryLoopback).ServeHTTP(w, req)
}

// trade sends h the key of link as the page it opens does, beside credential unless it is empty.
func trade(t *testing.T, h http.Handler, host, link, credential string) *httptest.ResponseRecorder {
	t.Helper()

	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, OpenPath, http.NoBody)
	req.Host = host
	req.Header.Set("User-Agent", "Firefox/200")
	req.Header.Set(KeyHeader, u.Query().Get(keyParam))

	if credential != "" {
		req.Header.Set(CredentialHeader, credential)
	}

	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)

	return w
}

func bare(t *testing.T, s *Server, method, target string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequestWithContext(t.Context(), method, target, nil)
	req.Host = defaultAddr
	req.Header.Set("Origin", "http://"+defaultAddr)

	w := httptest.NewRecorder()
	s.handler(features.EntryLoopback).ServeHTTP(w, req)

	return w
}

func TestCookieGate(t *testing.T) {
	t.Parallel()
	s := seeded(t)
	s.OnDashboard(func(Want) Dashboard { return Dashboard{} }, func(string, string, string) {})

	for _, p := range []string{"/patrol/api/board", "/patrol/api/stream", "/patrol/api/review/g-p-1", "/patrol/api/board?k=" + s.secret,
		"/patrol/", "/patrol/x"} {
		if w := bare(t, s, http.MethodGet, p); w.Code != http.StatusForbidden || w.Header().Get(refusedHeader) == "" ||
			strings.Contains(w.Body.String(), s.token) {
			t.Errorf("GET %s: %d", p, w.Code)
		}
	}

	for _, p := range []string{"/patrol/api/page-error", "/patrol", "/patrol/assets/x.js", OpenPath} {
		if w := bare(t, s, http.MethodPost, p); w.Code != http.StatusForbidden {
			t.Errorf("POST %s: %d", p, w.Code)
		}
	}

	w := bare(t, s, http.MethodGet, "/patrol")
	if body := w.Body.String(); w.Code != http.StatusOK || !strings.Contains(body, `<meta name="patrol-keyed">`) ||
		strings.Contains(body, s.token) || strings.Contains(body, s.secret) {
		t.Errorf("the bare shell: %d %q", w.Code, body)
	}

	for _, p := range []string{"/patrol/assets/x.js", "/patrol/theme.css"} {
		if w := bare(t, s, http.MethodGet, p); w.Code == http.StatusForbidden {
			t.Errorf("GET %s: %d", p, w.Code)
		}
	}

	if w := do(t, s, http.MethodGet, "/patrol/api/review/g-p-1", defaultAddr, "", nil); w.Code != http.StatusOK || strings.Contains(w.Body.String(), s.token) {
		t.Errorf("with the credential: %d", w.Code)
	}

	if w := do(t, s, http.MethodGet, "/review/g-p-1", defaultAddr, "", nil); w.Code != http.StatusNotFound {
		t.Errorf("old review link: %d", w.Code)
	}
}

func TestKeyedLink(t *testing.T) {
	t.Parallel()
	s := seeded(t)

	link := s.KeyURL("http://" + defaultAddr + "/patrol?in=cmux&bridge#/task/A")
	if !strings.Contains(link, "&k=") || !strings.HasSuffix(link, "#/task/A") {
		t.Fatalf("link %q", link)
	}

	u, _ := url.Parse(link)

	if w := bare(t, s, http.MethodGet, OpenPath+"?"+u.RawQuery); w.Code != http.StatusForbidden {
		t.Errorf("a key in the query: %d", w.Code)
	}

	w := trade(t, s.Handler(), defaultAddr, link, "")
	if w.Code != http.StatusOK || w.Body.String() != s.secret || w.Header().Get("Cache-Control") != "no-store" ||
		len(w.Result().Cookies()) != 0 {
		t.Fatalf("the exchange: %d %v", w.Code, w.Header())
	}

	if w = trade(t, s.Handler(), defaultAddr, link, ""); w.Code != http.StatusForbidden || w.Header().Get(refusedHeader) != "" {
		t.Errorf("reused key: %d %v", w.Code, w.Header())
	}
}

func TestKeyURLReplacesKey(t *testing.T) {
	t.Parallel()
	s := seeded(t)

	link := s.KeyURL(s.KeyURL("http://"+defaultAddr+"/patrol?a=1&k=old") + "#/x")
	if n := strings.Count(link, "k="); n != 1 || !strings.Contains(link, "?a=1&k=") || strings.Contains(link, "old") {
		t.Errorf("link %q", link)
	}
}

func TestExpiredKey(t *testing.T) {
	t.Parallel()
	s := seeded(t)

	s.keys.life = -time.Second

	if w := trade(t, s.Handler(), defaultAddr, s.KeyURL("/patrol"), ""); w.Code != http.StatusForbidden {
		t.Errorf("expired key: %d", w.Code)
	}
}

func TestOpenServer(t *testing.T) {
	t.Parallel()

	s, err := New(&Config{Manifest: testMan, Open: true}, nil)
	if err != nil {
		t.Fatal(err)
	}

	if w := bare(t, s, http.MethodGet, "/patrol/api/board"); w.Code == http.StatusForbidden {
		t.Errorf("open server: %d", w.Code)
	}
}

func keyed(t *testing.T) *Server {
	t.Helper()

	s, err := New(&Config{Manifest: testMan, Open: true, Key: "preview-key", Page: testPage()}, nil)
	if err != nil {
		t.Fatal(err)
	}

	return s
}

func TestKeyedPreviewRefusesBare(t *testing.T) {
	t.Parallel()

	if w := bare(t, keyed(t), http.MethodGet, "/patrol/api/board"); w.Code != http.StatusForbidden {
		t.Errorf("keyed preview without key: %d", w.Code)
	}
}

func TestKeyedPreviewKeyOnce(t *testing.T) {
	t.Parallel()
	s := keyed(t)

	const link = "/patrol?k=preview-key"

	w := trade(t, s.Handler(), defaultAddr, link, "")
	if w.Code != http.StatusOK {
		t.Fatalf("the exchange: %d", w.Code)
	}

	if rec := loopbackReq(t, s, http.MethodGet, "/patrol/api/board", nil, w.Body.String()); rec.Code == http.StatusForbidden {
		t.Errorf("board with the credential: %d", rec.Code)
	}

	if w = trade(t, s.Handler(), defaultAddr, link, ""); w.Code != http.StatusForbidden {
		t.Errorf("reused key: %d", w.Code)
	}
}

func TestKeyedPreviewKeepsFixtureMark(t *testing.T) {
	t.Parallel()
	s := keyed(t)
	s.OnDashboard(func(Want) Dashboard { return Dashboard{} }, func(string, string, string) {})

	body := do(t, s, http.MethodGet, "/patrol", defaultAddr, "", nil).Body.String()
	if !strings.Contains(body, `<meta name="patrol-fixture">`) {
		t.Error("keyed preview lost the fixture meta")
	}
}

func TestPromptText(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".claude", "agents"), 0o750); err != nil {
		t.Fatal(err)
	}

	for name, text := range map[string]string{".claude/agents/editor.md": "# Editor", "secret.md": "no"} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(name)), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	s := seeded(t)
	if w := do(t, s, http.MethodGet, "/patrol/api/prompt?path=.claude/agents/editor.md", defaultAddr, "", nil); w.Code != http.StatusNotFound {
		t.Errorf("no root: %d", w.Code)
	}

	s.OnTeam(root, nil)

	if w := do(t, s, http.MethodGet, "/patrol/api/prompt?path=.claude/agents/editor.md", defaultAddr, "", nil); w.Code != http.StatusOK || w.Body.String() != "# Editor" {
		t.Errorf("agent: %d %q", w.Code, w.Body.String())
	}

	for _, p := range []string{"secret.md", ".claude/agents/../../secret.md", "/etc/passwd", ".claude/agents/missing.md"} {
		if w := do(t, s, http.MethodGet, "/patrol/api/prompt?path="+url.QueryEscape(p), defaultAddr, "", nil); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
}

// memoryFixture is a repo root with the agent folders the memory tests read.
func memoryFixture(t *testing.T) string {
	t.Helper()

	root := t.TempDir()
	ren := filepath.Join(root, "_work", "team", "renovator")
	mech := filepath.Join(root, "_work", "team", "mechanic")

	for _, d := range []string{filepath.Join(ren, "plans"), filepath.Join(ren, "files"), mech, filepath.Join(root, "elsewhere")} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}

	for name, text := range map[string]string{
		"_work/team/renovator/notes.md":       "# Notes",
		"_work/team/renovator/plans/team.md":  "# Team",
		"_work/team/renovator/plans/skip.txt": "no",
		"_work/team/renovator/files/a.md":     "attached",
		"_work/team/renovator/.hidden.md":     "no",
		"_work/team/mechanic/own.md":          "own",
		"config.yml":                          "secret",
		"elsewhere/x.md":                      "outside",
	} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(name)), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	for link, target := range map[string]string{
		filepath.Join(ren, "link.md"):       filepath.Join(root, "config.yml"),
		filepath.Join(ren, "plans", "l.md"): filepath.Join(root, "config.yml"),
		filepath.Join(mech, "plans"):        filepath.Join(root, "elsewhere"),
	} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}

	return root
}

func TestAgentMemory(t *testing.T) {
	t.Parallel()

	s := seeded(t)
	if w := do(t, s, http.MethodGet, "/patrol/api/agent/renovator/memory", defaultAddr, "", nil); w.Code != http.StatusNotFound {
		t.Errorf("no root: %d", w.Code)
	}

	s.OnTeam(memoryFixture(t), nil)

	for name, want := range map[string]string{
		"renovator": `["notes.md","plans/team.md"]`,
		"mechanic":  `["own.md"]`,
		"designer":  `[]`,
	} {
		w := do(t, s, http.MethodGet, "/patrol/api/agent/"+name+"/memory", defaultAddr, "", nil)
		if got := strings.TrimSpace(w.Body.String()); w.Code != http.StatusOK || got != want {
			t.Errorf("list %s: %d %s, want %s", name, w.Code, got, want)
		}
	}

	if w := do(t, s, http.MethodGet, "/patrol/api/agent/nobody/memory", defaultAddr, "", nil); w.Code != http.StatusNotFound {
		t.Errorf("list nobody: %d", w.Code)
	}
}

func TestAgentMemoryFile(t *testing.T) {
	t.Parallel()

	s := seeded(t)
	s.OnTeam(memoryFixture(t), nil)

	get := func(name, path string) *httptest.ResponseRecorder {
		return do(t, s, http.MethodGet, "/patrol/api/agent/"+name+"/memory/file?path="+url.QueryEscape(path), defaultAddr, "", nil)
	}

	w := get("renovator", "plans/team.md")
	if w.Code != http.StatusOK || w.Body.String() != "# Team" || w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("file: %d %q %q", w.Code, w.Body.String(), w.Header().Get("Cache-Control"))
	}

	for _, tc := range []struct{ name, path string }{
		{"nobody", "notes.md"},
		{"renovator", "../renovator/notes.md"},
		{"renovator", "plans/../notes.md"},
		{"renovator", "plans/skip.txt"},
		{"renovator", "files/a.md"},
		{"renovator", ".hidden.md"},
		{"renovator", "missing.md"},
		{"renovator", "link.md"},
		{"renovator", "plans/l.md"},
		{"mechanic", "plans/x.md"},
		{"mechanic", "../../config.yml"},
		{"renovator", ""},
	} {
		if w := get(tc.name, tc.path); w.Code != http.StatusNotFound {
			t.Errorf("%s %q: %d", tc.name, tc.path, w.Code)
		}
	}
}

var errBoom = errors.New("boom")

func TestGuards(t *testing.T) {
	t.Parallel()
	s := seeded(t)

	for _, tc := range []struct {
		name         string
		host, origin string
		token        string
		want         int
	}{
		{"rebound host", "evil.example:7307", "http://evil.example:7307", s.token, http.StatusForbidden},
		{"no origin", defaultAddr, "", s.token, http.StatusForbidden},
		{"foreign origin", defaultAddr, "http://evil.example", s.token, http.StatusForbidden},
		{"no token", defaultAddr, "http://" + defaultAddr, "", http.StatusConflict},
		{"wrong token", defaultAddr, "http://" + defaultAddr, "x", http.StatusConflict},
		{"ok", defaultAddr, "http://" + defaultAddr, s.token, http.StatusOK},
		{"localhost", "localhost:7307", "http://localhost:7307", s.token, http.StatusOK},
	} {
		w := do(t, s, http.MethodPost, "/patrol/api/review/g-p-1/finding/1", tc.host, tc.origin, url.Values{"t": {tc.token}, "status": {"dropped"}})
		if w.Code != tc.want {
			t.Errorf("%s: %d, want %d", tc.name, w.Code, tc.want)
		}
	}

	s = seeded(t)

	w := do(t, s, http.MethodPost, "/patrol/api/review/g-p-1/finding/1", defaultAddr, "http://"+defaultAddr, url.Values{"status": {"dropped"}})
	if w.Code != http.StatusConflict || w.Header().Get("Location") != "" || !strings.Contains(w.Body.String(), "stale") {
		t.Errorf("stale token answer %d %q %s", w.Code, w.Header().Get("Location"), w.Body.String())
	}

	if w.Header().Get("X-Frame-Options") != "DENY" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Errorf("headers %v", w.Header())
	}

	if mem(s).status("g-p-1") != "open" {
		t.Error("stale POST changed a finding")
	}
}

func TestPostOKBadMultipart(t *testing.T) {
	t.Parallel()
	s := seeded(t)

	multipartBody := func(token string) (string, string) {
		var buf bytes.Buffer

		mw := multipart.NewWriter(&buf)
		_ = mw.WriteField("t", token)
		fw, _ := mw.CreateFormFile("images", "a.png")
		_, _ = fw.Write([]byte("png-bytes"))
		_ = mw.Close()

		return buf.String(), mw.FormDataContentType()
	}

	whole, ctype := multipartBody(s.token)
	stale, staleType := multipartBody("x")

	for _, tc := range []struct {
		name, body, ctype string
		want              int
		ok                bool
		flash             string
	}{
		{"truncated", whole[:len(whole)/2], ctype, http.StatusBadRequest, false, "upload could not be read"},
		{"wrong token", stale, staleType, http.StatusConflict, false, "stale"},
		{"right token", whole, ctype, http.StatusOK, true, ""},
	} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/patrol/api/issue/x/comment", strings.NewReader(tc.body))
		r.Host = defaultAddr
		r.Header.Set("Origin", "http://"+defaultAddr)
		r.Header.Set("Content-Type", tc.ctype)
		r.Header.Set("Accept", "application/json")

		w := httptest.NewRecorder()
		if got := s.postOK(w, r); got != tc.ok {
			t.Errorf("%s: postOK %v, want %v", tc.name, got, tc.ok)
		}

		if !tc.ok && (w.Code != tc.want || !strings.Contains(w.Body.String(), tc.flash)) {
			t.Errorf("%s: %d %q, want %d with %q", tc.name, w.Code, w.Body.String(), tc.want, tc.flash)
		}
	}

	form := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/patrol/api/issue/x/comment", strings.NewReader("t=x"))
	form.Host = defaultAddr
	form.Header.Set("Origin", "http://"+defaultAddr)
	form.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	w := httptest.NewRecorder()
	if s.postOK(w, form) || w.Code != http.StatusConflict || w.Header().Get("Location") != "" || !strings.Contains(w.Body.String(), "stale") {
		t.Errorf("urlencoded wrong token: %d %v %q", w.Code, w.Header(), w.Body.String())
	}
}

func TestReviewJSON(t *testing.T) {
	t.Parallel()
	s := seeded(t)

	w := do(t, s, http.MethodGet, "/patrol/api/review/g-p-1", defaultAddr, "", nil)

	var rec ReviewDetail
	if err := json.Unmarshal(w.Body.Bytes(), &rec); err != nil || w.Code != http.StatusOK {
		t.Fatalf("review %d %v %s", w.Code, err, w.Body)
	}

	if rec.ID != "g-p-1" || rec.Verdict != "need-work" || len(rec.Findings) != 2 || rec.Findings[0].Text != "nil map <b>" {
		t.Errorf("record %+v", rec)
	}

	if w := do(t, s, http.MethodGet, "/patrol/api/review/nope", defaultAddr, "", nil); w.Code != http.StatusNotFound {
		t.Errorf("unknown review: %d", w.Code)
	}
}

func TestReviewPostsRefused(t *testing.T) {
	t.Parallel()
	s := seeded(t)
	origin := "http://" + defaultAddr

	for _, path := range []string{"finding/1", "post", "verdict"} {
		target := "/patrol/api/review/g-p-1/" + path
		form := url.Values{"t": {s.token}, "status": {"dropped"}, "v": {"approve"}, "n": {"1"}}

		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, target, strings.NewReader(form.Encode()))
		req.Host = defaultAddr
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", origin)

		w := httptest.NewRecorder()
		s.handler(features.EntryLoopback).ServeHTTP(w, req)

		if w.Code != http.StatusForbidden {
			t.Errorf("%s without the cookie: %d", path, w.Code)
		}

		if w := do(t, s, http.MethodPost, target, defaultAddr, "http://evil.example", form); w.Code != http.StatusForbidden {
			t.Errorf("%s with a foreign origin: %d", path, w.Code)
		}

		form.Del("t")

		if w := do(t, s, http.MethodPost, target, defaultAddr, origin, form); w.Code == http.StatusOK {
			t.Errorf("%s without a token: %d", path, w.Code)
		}
	}

	if mem(s).status("g-p-1") != "open" {
		t.Error("a refused POST changed a finding")
	}
}

func TestFindingEdit(t *testing.T) {
	t.Parallel()
	s := seeded(t)
	origin := "http://" + defaultAddr

	w := do(t, s, http.MethodPost, "/patrol/api/review/g-p-1/finding/1", defaultAddr, origin, url.Values{"t": {s.token}, "comment": {"  "}})
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), `"ok":false`) {
		t.Fatalf("empty comment: %d %s", w.Code, w.Body.String())
	}

	do(t, s, http.MethodPost, "/patrol/api/review/g-p-1/finding/1", defaultAddr, origin, url.Values{"t": {s.token}, "comment-1": {"better"}, "status": {"dropped"}})

	rec, err := s.reviews.Review(t.Context(), "g-p-1")
	if err != nil || rec.Findings[0].Comment != "better" || rec.Findings[0].Status != "dropped" {
		t.Fatalf("finding %+v %v", rec, err)
	}
}

func TestLoopbackOnly(t *testing.T) {
	t.Parallel()

	for addr, ok := range map[string]bool{"127.0.0.1:1": true, "localhost:1": true, "[::1]:1": true, "0.0.0.0:1": false, "192.168.1.5:1": false, "example.com:1": false} {
		if _, err := New(&Config{Manifest: testMan, Addr: addr}, nil); (err == nil) != ok {
			t.Errorf("%s: %v", addr, err)
		}

		if _, err := (&Config{Manifest: testMan, Addr: addr}).Address(); (err == nil) != ok {
			t.Errorf("Address %s: %v", addr, err)
		}
	}
}

func TestAddressDefault(t *testing.T) {
	t.Parallel()

	if addr, err := new(Config).Address(); err != nil || addr != defaultAddr {
		t.Errorf("%q %v", addr, err)
	}
}

func TestVerdictGone(t *testing.T) {
	t.Parallel()
	s := seeded(t)

	w := do(t, s, http.MethodPost, "/patrol/api/review/g-p-1/verdict", defaultAddr, "http://"+defaultAddr, url.Values{"t": {s.token}, "v": {"approve"}})
	if w.Code != http.StatusNotFound {
		t.Errorf("verdict post: %d", w.Code)
	}
}

func TestDashboard(t *testing.T) {
	t.Parallel()
	s := seeded(t)

	if w := do(t, s, http.MethodGet, "/patrol", defaultAddr, "", nil); w.Code != http.StatusServiceUnavailable {
		t.Errorf("without patrol: %d", w.Code)
	}

	var ran []string

	s.OnDashboard(func(Want) Dashboard {
		return Dashboard{State: "idle", Tone: "accent", Groups: []TaskGroup{{Name: "In Progress", Open: true, Tasks: []TaskRow{{Key: "DEMO-1", Summary: "<i>x</i>", Tone: "you",
			Can: map[Can]bool{"start": true, "purge": true}}}}}}
	}, func(cmd, arg, id string) {
		if id == "" {
			t.Errorf("%s %s ran without an id", cmd, arg)
		}

		ran = append(ran, cmd+" "+arg)
	})

	w := do(t, s, http.MethodGet, "/patrol", defaultAddr, "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `<div id="root">`) {
		t.Fatalf("page %d %s", w.Code, w.Body.String())
	}

	if js := do(t, s, http.MethodGet, "/patrol/api/board", defaultAddr, "", nil); !strings.Contains(js.Body.String(), `"token":"`+s.token) {
		t.Errorf("json %s", js.Body.String())
	}

	origin := "http://" + defaultAddr

	w = do(t, s, http.MethodPost, "/patrol/refresh", defaultAddr, origin, url.Values{})
	if len(ran) != 0 || w.Header().Get("Location") != "" || w.Header().Get("Content-Type") != "application/json" || w.Code != http.StatusConflict {
		t.Errorf("stale refresh ran %v: %d %q %q", ran, w.Code, w.Header().Get("Location"), w.Body.String())
	}

	s.SetModules(fixtureCommands(), nil)

	ids := map[string]bool{}

	for _, tc := range []struct {
		cmd, args, want string // want "": refused
	}{
		{"refresh", ``, "refresh "},
		{"refresh", `{"jobs":["jira","mrs"]}`, "refresh jira mrs"},
		{"check-run", `{"name":"work-net"}`, "check-run work-net"},
		{"check-run", `{}`, ""},
		{"check-run", `{"name":"work-net;x"}`, ""},
		{"check-run-all", `{}`, "check-run-all "},
		{"check-run-all", `{"name":"x"}`, ""},
		{"offline", `{}`, ""},
		{"standby", `{"state":"on"}`, ""},
		{"agent-chat", `{"name":"mechanic"}`, "agent-chat mechanic"},
		{"agent-chat", `{"name":"mechanic","text":"check:check work-net"}`, "agent-chat mechanic -- check:check work-net"},
		{"agent-chat", `{"name":"mechanic","text":"a\nb"}`, ""},
		{"agent-chat", `{"name":"../x"}`, ""},
		{"agent-chat", `{"name":"mechanic","model":"opus","effort":"high","text":"job:plugins"}`,
			"agent-chat mechanic model=opus effort=high -- job:plugins"},
		{"agent-chat", `{"name":"mechanic","effort":"low","session":"new","text":"job:plugins"}`,
			"agent-chat mechanic effort=low session=new -- job:plugins"},
		{"agent-chat", `{"name":"mechanic","browser":"cmux"}`, ""},
		{"agent-chat", `{"name":"mechanic","session":"old"}`, ""},
		{"agent-chat", `{"name":"mechanic","effort":"high -- x"}`, ""},
		{"agent-sketch", `{"name":"designer","model":"sonnet","session":"new"}`, "agent-sketch designer model=sonnet session=new"},
		{"agent-sketch", `{"name":"designer","text":"x"}`, ""},
		{"issue-sketch", `{"id":12,"effort":"medium"}`, "issue-sketch 12 effort=medium"},
		{"issue-sketch", `{"id":"12"}`, ""},
		{"issue-sketch", `{"id":12,"session":"old"}`, ""},
		{"start", `{"task":"DEMO-1","text":"fix the retry"}`, "start DEMO-1 -- fix the retry"},
		{"start", `{"task":"DEMO-1; rm"}`, ""},
		{"start", `{"task":"DEMO-1","text":"` + strings.Repeat("x", maxArg) + `"}`, ""},
		{"task-chat", `{"task":"DEMO-1","model":"opus","effort":"high","browser":"cmux"}`, "task-chat DEMO-1 model=opus effort=high browser=cmux"},
		{"task-chat", `{"task":"DEMO-1","browser":"firefox"}`, ""},
		{"task-chat", `{"task":"DEMO-1","model":"opus x"}`, ""},
		{"worktree-chat", `{"branch":"feat/x","model":"opus","browser":"cmux"}`, "worktree-chat feat/x model=opus browser=cmux"},
		{"worktree-chat", `{"browser":"none"}`, "worktree-chat browser=none"},
		{"worktree-chat", `{"browser":"chrome"}`, ""},
		{"repos-chat", `{"repos":["a/b","c"],"branch":"feat/x","model":"opus","browser":"cmux"}`, "repos-chat a/b,c feat/x model=opus browser=cmux"},
		{"repos-chat", `{"repos":"a/b"}`, ""},
		{"quit", `{}`, ""},
		{"area-ask", `{"id":3,"text":"` + strings.Repeat("я", 8000) + `"}`, "area-ask 3 -- " + strings.Repeat("я", 8000)},
		{"chat", `{"text":"hi\nstop"}`, "chat hi\nstop"},
		{"chat", `{"text":"a\tb"}`, "chat a\tb"},
		{"chat", `{"model":"opus","effort":"high","browser":"chrome","text":"/research x"}`, "chat model=opus effort=high browser=chrome /research x"},
		{"chat", `{"text":"hi\u0001"}`, ""},
		{"chat", `{"text":"` + strings.Repeat("x", maxChat+1) + `"}`, ""},
		{"chat", `not json`, ""},
	} {
		n := len(ran)

		w = do(t, s, http.MethodPost, "/patrol/"+tc.cmd, defaultAddr, origin, url.Values{"t": {s.token}, "args": {tc.args}})
		if !postedAs(w, ran, n, ids, tc.want) {
			t.Errorf("%s %s: %d %s, ran %q, want %q (empty: refused)", tc.cmd, tc.args, w.Code, w.Body.String(), ran[n:], tc.want)
		}
	}

	checkLongChat(t, s, origin, &ran)
}

// postedAs says a page command's answer and runs fit want: refused when empty, else one run of want under a new id.
func postedAs(w *httptest.ResponseRecorder, ran []string, n int, ids map[string]bool, want string) bool {
	var answer struct {
		OK bool   `json:"ok"`
		ID string `json:"id"`
	}

	_ = json.Unmarshal(w.Body.Bytes(), &answer)

	if want == "" {
		return w.Code == http.StatusBadRequest && !answer.OK && len(ran) == n
	}

	fresh := answer.ID != "" && !ids[answer.ID]
	ids[answer.ID] = true

	return w.Code == http.StatusOK && answer.OK && fresh && len(ran) == n+1 && ran[n] == want
}

// checkLongChat posts the long multi-line text of a chat: it runs unchanged, and a refused one answers a short flash.
func checkLongChat(t *testing.T, s *Server, origin string, ran *[]string) {
	t.Helper()

	post := func(cmd string, args map[string]string) *httptest.ResponseRecorder {
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}

		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/patrol/"+cmd,
			strings.NewReader(url.Values{"t": {s.token}, "args": {string(raw)}}.Encode()))
		req.Host = defaultAddr
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", origin)
		req.Header.Set("Accept", "application/json")

		rec := httptest.NewRecorder()
		serve(s, rec, req)

		return rec
	}

	long := "/task-new Нужно «обновить» `charts` $HOME\n\n" + strings.Repeat("строка \"текста\" & <b>\n", 150)
	if len(long) < 3000 {
		t.Fatalf("test text is %d bytes", len(long))
	}

	long = strings.TrimSpace(long)

	rec := post("chat", map[string]string{"text": long})
	if last := (*ran)[len(*ran)-1]; rec.Code != http.StatusOK || last != "chat "+long {
		t.Errorf("long chat %d, ran %.60q", rec.Code, last)
	}

	if strings.Contains(rec.Body.String(), long) || len(rec.Body.String()) > 400 {
		t.Errorf("long chat answer is %d bytes", len(rec.Body.String()))
	}

	rec = post("start", map[string]string{"task": "DEMO-1", "text": strings.Repeat("я", 3000)})
	if body := rec.Body.String(); rec.Code != http.StatusBadRequest || strings.Contains(body, strings.Repeat("я", maxEcho+1)) || !strings.Contains(body, "…") {
		t.Errorf("refused start %d answers %d bytes", rec.Code, len(body))
	}
}

type fakeDesk struct {
	said       []string
	areaFile   string                     // the path of the stored file every file route serves
	fileKind   string                     // its kind, doc when empty
	commentErr error                      // what CommentTask refuses with
	views      map[int64]tracker.ItemView // what IssueView answers beside its issue 5
}

// Question is a free one with options A, B and go; ask 8 is a closed one with a plain option ok and a reply option say.
func (f *fakeDesk) Question(_ context.Context, id int64) (bus.QuestionBlock, error) {
	switch id {
	case 404:
		return bus.QuestionBlock{}, tracker.ErrNoAsk
	case 8:
		return bus.QuestionBlock{Text: "?", Options: []bus.Option{{Key: "ok", Label: "ok"},
			{Key: "say", Label: "say", Action: bus.ActionReply}}}, nil
	}

	return bus.QuestionBlock{Text: "?", Free: true, Options: []bus.Option{{Key: "A", Label: "a"}, {Key: "B", Label: "b"},
		{Key: "go", Label: "go"}}}, nil
}

func (f *fakeDesk) Answer(_ context.Context, ask int64, key, text string, images, _ []tracker.Blob) error {
	if ask == 404 {
		return tracker.ErrNoAsk
	}

	f.said = append(f.said, fmt.Sprintf("answer %d %s %q", ask, key, text))
	for _, b := range images {
		f.said = append(f.said, "image "+b.Name)
	}

	return nil
}

func (f *fakeDesk) AnswerPicked(_ context.Context, ask int64, key, text string, fix, accept []int, _, _ []tracker.Blob) error {
	f.said = append(f.said, fmt.Sprintf("picked %d %s %q %v %v", ask, key, text, fix, accept))

	return nil
}

func (f *fakeDesk) AnswerTask(_ context.Context, key string, id int64, option, text string, images, docs []tracker.Blob) error {
	if id == 404 {
		return tracker.ErrNoAsk
	}

	f.said = append(f.said, fmt.Sprintf("task answer %s %d %q %q %d %d", key, id, option, text, len(images), len(docs)))

	return nil
}

func (f *fakeDesk) DeliveryFile(id int64, n int) (path, kind string) {
	if id == 9 && n == 2 {
		return f.areaFile, kindOf(f)
	}

	return "", ""
}

func kindOf(f *fakeDesk) string { return cmp.Or(f.fileKind, "doc") }

func (f *fakeDesk) PostReplies(_ context.Context, id int64, replies []tracker.Reply, answer string) error {
	f.said = append(f.said, fmt.Sprintf("post %d %+v %q", id, replies, answer))

	return nil
}

func (f *fakeDesk) ShipPart(_ context.Context, id int64, reviewers []string, draft bool, text string, fix, accept []int,
	mr tracker.MRText, _, _ []tracker.Blob,
) error {
	said := fmt.Sprintf("ship %d %q %q %v %v", id, reviewers, text, fix, accept)
	if draft {
		said += " draft"
	}

	if mr != (tracker.MRText{}) {
		said += fmt.Sprintf(" mr %q %q", mr.Subject, mr.Description)
	}

	if mr.NoDescription {
		said += " cleared"
	}

	f.said = append(f.said, said)

	return nil
}

func (f *fakeDesk) IssueFile(int64, int64) (path, kind string) { return f.areaFile, kindOf(f) }

func (f *fakeDesk) SayArea(_ context.Context, agent, text string, images, docs []tracker.Blob) error {
	if agent == "ghost" {
		return ErrNoArea
	}

	f.said = append(f.said, fmt.Sprintf("area %s %q %d %d", agent, text, len(images), len(docs)))

	return nil
}

func (f *fakeDesk) ChatFiles(images, docs []tracker.Blob) ([]string, error) {
	out := make([]string, 0, len(images)+len(docs))

	for _, b := range slices.Concat(images, docs) {
		if bytes.IndexByte(b.Data, 0) >= 0 {
			return nil, tracker.ErrDocType
		}

		out = append(out, "_work/shared/tmp/1-"+b.Name)
	}

	return out, nil
}

func (f *fakeDesk) AreaFile(id int64, n int) (path, kind string) {
	if id == 7 && n == 1 {
		return f.areaFile, kindOf(f)
	}

	return "", ""
}

// settledIssue is an issue CommentIssue refuses as settled.
const settledIssue = 13

func (f *fakeDesk) CommentIssue(_ context.Context, id int64, text string, images, docs []tracker.Blob, phone bool) (int64, error) {
	if id == settledIssue {
		return 0, tracker.ErrState
	}

	f.said = append(f.said, phoneMark(phone)+fmt.Sprintf("comment %d %q %d %d", id, text, len(images), len(docs)))

	return 1, nil
}

// phoneMark prefixes what the fake desk says of a phone's post.
func phoneMark(phone bool) string {
	if phone {
		return "phone "
	}

	return ""
}

func (f *fakeDesk) Task(_ context.Context, key string) (*TaskDetail, error) {
	return &TaskDetail{Key: key, Card: "# card"}, nil
}
func (f *fakeDesk) File(context.Context, string, string) (string, error) { return "plan text", nil }
func (f *fakeDesk) ResearchFile(string, string) (string, error)          { return "report text", nil }
func (f *fakeDesk) Diff(_ context.Context, _, repo, branch, _ string) (*Diff, error) {
	return &Diff{Repo: repo, Branch: branch}, nil
}

func (f *fakeDesk) CommentTask(_ context.Context, key, text string, images, docs []tracker.Blob) error {
	if f.commentErr != nil {
		return f.commentErr
	}

	f.said = append(f.said, fmt.Sprintf("task %s %q %d %d", key, text, len(images), len(docs)))

	return nil
}

// A post the task refuses because its research chat is open fails with the reason.
func TestTaskCommentRefusedWhileChatOpen(t *testing.T) {
	t.Parallel()

	s := seeded(t)
	f := &fakeDesk{commentErr: fmt.Errorf("%w: the research chat of DEMO-1 is open and holds the task: close it first", tracker.ErrState)}
	s.OnDesk(f)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/patrol/api/task/DEMO-1/comment",
		strings.NewReader(url.Values{"t": {s.token}, "text": {"hello"}}.Encode()))
	req.Host = defaultAddr
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "http://"+defaultAddr)
	req.Header.Set("Accept", "application/json")

	rec := httptest.NewRecorder()
	serve(s, rec, req)

	if rec.Code == http.StatusOK || !strings.Contains(rec.Body.String(), "research chat of DEMO-1 is open") {
		t.Errorf("refused comment: %d %s", rec.Code, rec.Body.String())
	}

	if len(f.said) != 0 {
		t.Errorf("reached the desk: %q", f.said)
	}
}

func (f *fakeDesk) SharedFile(_, _ string) (path string, isImage bool) {
	return f.areaFile, kindOf(f) != "doc"
}

func (f *fakeDesk) IssueDiff(_ context.Context, id int64) (*Diff, error) {
	return &Diff{Repo: "patrol", Branch: fmt.Sprintf("steward-i%d", id),
		Proposed: []Proposal{{ID: 9, Target: "file", File: "etc/config.yml", State: "waiting"}}}, nil
}

func (f *fakeDesk) ReviewDiff(_ context.Context, id int64) (*Diff, error) {
	if id != 7 {
		return nil, tracker.ErrNoItem
	}

	return &Diff{Repo: "svc", Branch: "retry", Patch: "cut", Truncated: true}, nil
}

func (f *fakeDesk) ItemDocs(_ context.Context, id int64, kind string) ([]tracker.DocVersion, error) {
	if id != 5 {
		return nil, tracker.ErrNoItem
	}

	if kind == tracker.DocDescription {
		return []tracker.DocVersion{
			{Version: 1, At: 1, Actor: tracker.RolePatrol, Body: json.RawMessage(`"first"`)},
			{Version: 2, At: 2, Actor: tracker.RolePatrol, Body: json.RawMessage(`"second"`)},
		}, nil
	}

	if kind != tracker.DocGroom {
		return []tracker.DocVersion{}, nil
	}

	return []tracker.DocVersion{
		{Version: 1, At: 1, Actor: tracker.RoleLead, Body: json.RawMessage(`{"size":"S"}`)},
		{
			Version: 2, At: 2, Actor: tracker.RoleLead, Body: json.RawMessage(`{"size":"M"}`),
			Changes: []tracker.GroomChange{{Field: tracker.ChangeSize, Op: tracker.OpChanged, From: tracker.SizeS, To: tracker.SizeM}},
		},
	}, nil
}

func (f *fakeDesk) IssueBanter(ctx context.Context, id int64, before string) (*BanterPage, error) {
	feed, err := f.IssueFeed(ctx, id)
	if err != nil {
		return nil, err
	}

	return feed.Page(before)
}

func (f *fakeDesk) IssueFeed(ctx context.Context, id int64) (*BanterFeed, error) {
	v, err := f.IssueView(ctx, id)
	if err != nil {
		return nil, err
	}

	return &BanterFeed{View: v, Window: DefaultLimits().Window}, nil
}

func (f *fakeDesk) AreaBanter(_ context.Context, agent, before string) (*BanterPage, error) {
	if agent != "keeper" {
		return nil, ErrNoArea
	}

	return AreaBanter(nil, []area.Message{{ID: 1, Area: agent, At: 10, Author: "user", Body: "hi"}}, nil, 1, before, DefaultLimits().Window)
}

func (f *fakeDesk) IssueView(_ context.Context, id int64) (tracker.ItemView, error) {
	if v, ok := f.views[id]; ok {
		return v, nil
	}

	if id != 5 {
		return tracker.ItemView{}, tracker.ErrNoItem
	}

	return tracker.ItemView{
		ID:       id,
		Docs:     map[string]json.RawMessage{tracker.DocGroom: json.RawMessage(`{"why":"g"}`)},
		Steps:    []tracker.Step{{ID: 1, Item: id, Step: tracker.StepReview, Output: tracker.Output{Report: "all clear"}}},
		Comments: []tracker.Comment{{ID: 2, Item: id, Author: tracker.AuthorUser, Body: "hi"}},
	}, nil
}

func (f *fakeDesk) AddInstruction(_ context.Context, text, detail, target string, repos []string, askOff bool) (int64, error) {
	f.said = append(f.said, fmt.Sprintf("instruction %q %q %q %q %t", text, detail, target, repos, askOff))

	if target == "nope" {
		return 0, fmt.Errorf("%w %q", instruction.ErrTarget, target)
	}

	return 3, nil
}

func (f *fakeDesk) EditInstruction(_ context.Context, id int64, text, detail, target string, repos []string, _ bool) error {
	f.said = append(f.said, fmt.Sprintf("edit %d %q %q %q %q", id, text, detail, target, repos))

	if id == 404 {
		return instruction.ErrNoInstruction
	}

	return nil
}

func (f *fakeDesk) NoteInstruction(_ context.Context, id int64, repo, note string) error {
	f.said = append(f.said, fmt.Sprintf("note %d %q %q", id, repo, note))

	return nil
}

func (f *fakeDesk) ApproveInstruction(_ context.Context, id int64) error {
	f.said = append(f.said, fmt.Sprintf("approve %d", id))

	if id == 404 {
		return instruction.ErrNoInstruction
	}

	return nil
}

func (f *fakeDesk) RejectInstruction(_ context.Context, id int64, reason string) error {
	f.said = append(f.said, fmt.Sprintf("reject %d %q", id, reason))

	if id == 409 {
		return instruction.ErrAskState
	}

	return nil
}

func (f *fakeDesk) DeleteInstruction(_ context.Context, id int64) error {
	f.said = append(f.said, fmt.Sprintf("delete %d", id))

	return nil
}

func (f *fakeDesk) NewIssue(_ context.Context, kind tracker.Category, text string, images, docs []tracker.Blob, phone bool) (int64, error) {
	f.said = append(f.said, phoneMark(phone)+fmt.Sprintf("issue %s %q %d %d", kind, text, len(images), len(docs)))

	return 9, nil
}

func TestThemeOnColor(t *testing.T) {
	t.Parallel()

	dark := cmux.Theme{Background: "#101010", Foreground: "#eeeeee"}
	dark.Palette[3], dark.Palette[4] = "#f9e2af", "#9a9aff"

	body := themeRules(":root.dark", &dark)

	for _, want := range []string{"--on-you:#101010;", "--on-work:#101010;"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in %s", want, body)
		}
	}
}

func TestThemeCSS(t *testing.T) {
	t.Parallel()
	s := seeded(t)

	calls := 0
	s.themes = func(context.Context) (cmux.Theme, cmux.Theme, error) {
		calls++

		light := cmux.Theme{Background: "#ffffff", Foreground: "#000000"}
		dark := cmux.Theme{Background: "#101010", Foreground: "#eeeeee"}
		dark.Palette[1], dark.Palette[4] = "#ff8080", "#9a9aff"

		return light, dark, nil
	}

	w := do(t, s, http.MethodGet, "/patrol/theme.css", defaultAddr, "", nil)
	body := w.Body.String()

	if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/css") || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("theme.css %d %v", w.Code, w.Header())
	}

	for _, want := range []string{
		":root:root:not(.dark){--bg:#ffffff;--fg:#000000;--panel:color-mix(in srgb,#ffffff 94%,#000000);",
		"--mute:color-mix(in srgb,#000000 70%,#ffffff);--faint:color-mix(in srgb,#000000 45%,#ffffff);--idle:var(--faint);}",
		":root.dark{--bg:#101010;--fg:#eeeeee;",
		"--fail:#ff8080;--on-fail:#101010;--work:#9a9aff;--on-work:#101010;--accent:#9a9aff;--on-accent:#101010;}",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in %s", want, body)
		}
	}

	if strings.Contains(body, "--done") {
		t.Errorf("empty slot kept: %s", body)
	}

	do(t, s, http.MethodGet, "/patrol/theme.css", defaultAddr, "", nil)

	if calls != 1 {
		t.Errorf("loader ran %d times", calls)
	}

	s = seeded(t)
	s.themes = func(context.Context) (cmux.Theme, cmux.Theme, error) {
		return cmux.Theme{}, cmux.Theme{}, errBoom
	}

	if w = do(t, s, http.MethodGet, "/patrol/theme.css", defaultAddr, "", nil); w.Code != http.StatusOK || w.Body.Len() != 0 {
		t.Errorf("on error %d %q", w.Code, w.Body.String())
	}
}

// postPageError posts a page error as the page's script does, asking for JSON.
func postPageError(t *testing.T, s *Server, form url.Values) *httptest.ResponseRecorder {
	t.Helper()

	form.Set("t", s.token)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/patrol/api/page-error", strings.NewReader(form.Encode()))
	req.Host = defaultAddr
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Origin", "http://"+defaultAddr)

	w := httptest.NewRecorder()
	serve(s, w, req)

	return w
}

func TestPageErrorPost(t *testing.T) {
	t.Parallel()

	s := seeded(t)

	if w := postPageError(t, s, url.Values{"message": {"boom"}}); w.Code != http.StatusServiceUnavailable {
		t.Errorf("no hook: %d", w.Code)
	}

	var message, text string

	s.OnPageError(func(m, x string) { message, text = m, x })

	if w := postPageError(t, s, url.Values{"message": {"  "}, "detail": {"stack"}}); w.Code != http.StatusBadRequest || message != "" {
		t.Errorf("empty message: %d %q", w.Code, message)
	}

	if w := postPageError(t, s, url.Values{"message": {"boom"}, "detail": {"at x"}}); w.Code != http.StatusOK || message != "boom" || text != "boom\nat x" {
		t.Errorf("report: %d %q %q", w.Code, message, text)
	}
}

func TestPageErrorPostCapsFields(t *testing.T) {
	t.Parallel()

	var message, text string

	s := seeded(t)
	s.OnPageError(func(m, x string) { message, text = m, x })

	whole := strings.Repeat("s", maxPageError+1)
	postPageError(t, s, url.Values{"message": {"boom"}, "detail": {whole}})

	if text != "boom\n"+whole {
		t.Errorf("detail over the message cap: %d bytes", len(text))
	}

	// The odd first byte puts each cap inside a two-byte rune.
	long := "a" + strings.Repeat("é", maxPageDetail)
	postPageError(t, s, url.Values{"message": {long}, "detail": {long}})

	detail := strings.TrimPrefix(text, message+"\n")
	if len(message) != maxPageError-1 || !utf8.ValidString(message) || len(detail) != maxPageDetail-1 || !utf8.ValidString(detail) {
		t.Errorf("oversized: message %d bytes, detail %d bytes", len(message), len(detail))
	}
}

func TestCommandRefusedReported(t *testing.T) {
	t.Parallel()

	type refusal struct{ cmd, text string }

	var (
		got []refusal
		ran int
	)

	s := seeded(t)
	s.OnDashboard(func(Want) Dashboard { return Dashboard{} }, func(string, string, string) { ran++ })
	s.OnRefused(func(cmd, text string) { got = append(got, refusal{cmd, text}) })
	s.SetModules(append(fixtureCommands(), features.PageCommand("log")), nil)

	origin := "http://" + defaultAddr
	post := func(s *Server, cmd, args string) *httptest.ResponseRecorder {
		return do(t, s, http.MethodPost, "/patrol/"+cmd, defaultAddr, origin, url.Values{"t": {s.token}, "args": {args}})
	}

	for _, tc := range []struct{ cmd, args, text string }{
		{"no-such-command", `{}`, `bad command: no-such-command`},
		{"log", `{"x":1}`, `bad command: log: unknown field "x"`},
		{"check-run", `{"name":"a b"}`, `bad command: check-run: field "name": bad value "a b"`},
		{"check-run", `[1]`, `bad command: check-run: args are not a JSON object`},
	} {
		w := post(s, tc.cmd, tc.args)

		var answer struct {
			OK    bool   `json:"ok"`
			Flash string `json:"flash"`
		}

		if err := json.Unmarshal(w.Body.Bytes(), &answer); err != nil || w.Code != http.StatusBadRequest || answer.OK || answer.Flash != tc.text {
			t.Errorf("%s %s: %d %q", tc.cmd, tc.args, w.Code, w.Body.String())
		}
	}

	want := []refusal{{"no-such-command", "bad command: no-such-command"}, {"log", `bad command: log: unknown field "x"`},
		{"check-run", `bad command: check-run: field "name": bad value "a b"`}, {"check-run", "bad command: check-run: args are not a JSON object"}}
	if !slices.Equal(got, want) {
		t.Errorf("refused %v, want %v", got, want)
	}

	if w := post(s, "refresh", ""); w.Code != http.StatusOK || len(got) != len(want) || ran != 1 {
		t.Errorf("valid command: %d, refused %v, ran %d", w.Code, got, ran)
	}

	silent := seeded(t)
	silent.OnDashboard(func(Want) Dashboard { return Dashboard{} }, func(string, string, string) {})

	if w := post(silent, "no-such-command", "{}"); w.Code != http.StatusBadRequest {
		t.Errorf("without OnRefused: %d", w.Code)
	}
}

func TestAppLinksTheme(t *testing.T) {
	t.Parallel()
	s := seeded(t)
	s.OnDashboard(func(Want) Dashboard { return Dashboard{} }, func(string, string, string) {})

	if n := strings.Count(do(t, s, http.MethodGet, "/patrol", defaultAddr, "", nil).Body.String(), `<link rel="stylesheet" href="/patrol/theme.css"></head>`); n != 1 {
		t.Errorf("theme links: %d", n)
	}
}

func TestAppFixtureMeta(t *testing.T) {
	t.Parallel()

	open, err := New(&Config{Manifest: testMan, Open: true, Page: testPage()}, nil)
	if err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		name string
		s    *Server
		want int
	}{{"open", open, 1}, {"closed", seeded(t), 0}} {
		c.s.OnDashboard(func(Want) Dashboard { return Dashboard{} }, func(string, string, string) {})

		body := do(t, c.s, http.MethodGet, "/patrol", defaultAddr, "", nil).Body.String()

		if n := strings.Count(body, `<meta name="patrol-fixture">`); n != c.want {
			t.Errorf("%s: fixture metas: %d", c.name, n)
		}

		if !strings.Contains(body, `<link rel="stylesheet" href="/patrol/theme.css"></head>`) {
			t.Errorf("%s: theme link not before </head>", c.name)
		}
	}
}

func TestPreviewEpochScript(t *testing.T) {
	t.Parallel()

	epoch := ""
	page := func(cfg *Config) string {
		s, err := New(cfg, nil)
		if err != nil {
			t.Fatal(err)
		}

		s.OnDashboard(func(Want) Dashboard { return Dashboard{} }, func(string, string, string) {})

		return do(t, s, http.MethodGet, "/patrol", defaultAddr, "", nil).Body.String()
	}

	if strings.Contains(page(&Config{Manifest: testMan, Open: true, Page: testPage()}), "patrol-preview:epoch") {
		t.Error("nil epoch injected the script")
	}

	cfg := &Config{Manifest: testMan, Open: true, Page: testPage(), Epoch: func() string { return epoch }}

	for _, v := range []string{"0af1", "beef", "", `");alert(1)//`} {
		epoch = v
		body := page(cfg)

		if v != "0af1" && v != "beef" {
			if strings.Contains(body, "patrol-preview:epoch") {
				t.Errorf("epoch %q injected the script", v)
			}

			continue
		}

		script, end := strings.Index(body, `localStorage.clear()`), strings.Index(body, "</head>")
		if script < 0 || script > end || !strings.Contains(body, `})("`+v+`")</script>`) {
			t.Errorf("epoch %q: no clearing script before </head>", v)
		}
	}
}

func TestPreviewIsolationScript(t *testing.T) {
	t.Parallel()

	page := func(isolate bool) string {
		s, err := New(&Config{
			Manifest: testMan, Open: true, Page: testPage(), Isolate: isolate, Epoch: func() string { return "beef" },
		}, nil)
		if err != nil {
			t.Fatal(err)
		}

		s.OnDashboard(func(Want) Dashboard { return Dashboard{} }, func(string, string, string) {})

		return do(t, s, http.MethodGet, "/patrol", defaultAddr, "", nil).Body.String()
	}

	if strings.Contains(page(false), isolateScript) {
		t.Error("a page without Isolate has the script")
	}

	body := page(true)

	at, epoch, end := strings.Index(body, isolateScript), strings.Index(body, "patrol-preview:epoch"),
		strings.Index(body, "</head>")
	if at < 0 || at > epoch || at > end {
		t.Errorf("script at %d, epoch at %d, </head> at %d", at, epoch, end)
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("no node: %v", err)
	}

	cmd := exec.CommandContext(t.Context(), node, "--input-type=module")
	cmd.Stdin = strings.NewReader(`const sessionStorage = {}, document = {documentElement: {dataset: {}}}
const calls = [], seen = () => document.documentElement.dataset.fetching
const real = {}
const window = {localStorage: real, fetch: () => new Promise((ok, fail) => calls.push({ok, fail}))};
` + strings.TrimSuffix(strings.TrimPrefix(isolateScript, "<script>"), "</script>") + `
const out = [window.localStorage === sessionStorage, window.patrolStorage === real]
const a = window.fetch(), b = window.fetch().catch(() => {})
out.push(seen())
calls[0].ok()
await a
out.push(seen())
calls[1].fail()
await b
out.push(seen())
console.log(out.join())`)

	raw, err := cmd.CombinedOutput()
	if err != nil || string(raw) != "true,true,2,1,0\n" {
		t.Errorf("%v: %q", err, raw)
	}
}

// fixtureCommands are the page commands the server tests post, in the shapes patrol's modules give them.
func fixtureCommands() []features.Command {
	name, task := features.Field("name", features.ArgName), features.Field("task", features.ArgTask)
	model, effort, session := features.Pick("model"), features.Pick("effort"), features.Pick("session", "new")
	browser := features.Pick("browser", "none", "chrome", "cmux")
	answer := features.Field("text", features.ArgText).Opt()
	answer.Max = 8000

	return []features.Command{
		features.PageCommand("area-ask", features.Field("id", features.ArgID), answer),
		features.PageCommand("refresh", features.Field("jobs", features.ArgJobs).Opt()),
		features.PageCommand("check-run", name),
		features.PageCommand("check-run-all"),
		features.PageCommand("start", task, features.Field("text", features.ArgText).Opt()),
		features.PageCommand("task-chat", task, model, effort, browser),
		features.PageCommand("chat", model, effort, browser, features.Field("text", features.ArgLine).Opt()),
		features.PageCommand("agent-chat", name, model, effort, session, features.Field("text", features.ArgText).Opt()),
		features.PageCommand("agent-sketch", name, model, effort, session),
		features.PageCommand("issue-sketch", features.Field("id", features.ArgID), model, effort, session),
		features.PageCommand("worktree-chat", features.Field("branch", features.ArgBranch).Opt(), model, effort,
			features.Pick("browser", "cmux", "none")),
		features.PageCommand("repos-chat", features.Field("repos", features.ArgPaths), features.Field("branch", features.ArgBranch).Opt(),
			model, effort, features.Pick("browser", "cmux", "none")),
		{Name: "quit"},
	}
}

func themeVar(body, name string) string {
	_, rest, ok := strings.Cut(body, "--"+name+":")
	if !ok {
		return ""
	}

	v, _, _ := strings.Cut(rest, ";")

	return v
}

func TestThemeMuteContrast(t *testing.T) {
	t.Parallel()

	for _, th := range []cmux.Theme{
		{Background: "#eff1f5", Foreground: "#4c4f69"},
		{Background: "#1e1e2e", Foreground: "#cdd6f4"},
		{Background: "#101010", Foreground: "#808080"},
	} {
		pct := muteMix(th.Background, th.Foreground)
		if pct < mixMute || pct > 100 {
			t.Fatalf("%s: mix %d", th.Background, pct)
		}

		b, f := parseHex(th.Background), parseHex(th.Foreground)

		var panel, mute [3]float64
		for i := range panel {
			panel[i] = math.Round(float64(b[i])*.94 + float64(f[i])*.06)
			mute[i] = math.Round(float64(f[i])*float64(pct)/100 + float64(b[i])*float64(100-pct)/100)
		}

		if c := contrast(luminance(rgbHex(mute)), luminance(rgbHex(panel))); c < 4.5 && pct < 100 {
			t.Errorf("%s: mute %d%% on panel %.2f", th.Background, pct, c)
		}
	}
}

func TestThemeReadableFill(t *testing.T) {
	t.Parallel()

	latte := cmux.Theme{Background: "#eff1f5", Foreground: "#4c4f69"}
	latte.Palette = [16]string{1: "#d20f39", 2: "#40a02b", 3: "#df8e1d", 4: "#1e66f5", 5: "#ea76cb", 6: "#179299", 12: "#456eff"}

	body := themeRules(":root", &latte)
	bg, fg := parseHex(latte.Background), parseHex(latte.Foreground)

	var mix [3]float64
	for i := range mix {
		mix[i] = math.Round(float64(bg[i])*.88 + float64(fg[i])*.12)
	}

	surface := rgbHex(mix)

	for _, n := range []string{"fail", "done", "you", "work", "claude", "team", "accent"} {
		fill, on := themeVar(body, n), themeVar(body, "on-"+n)
		if c := contrast(luminance(fill), luminance(surface)); c < 4.5 {
			t.Errorf("%s %s on surface %.2f", n, fill, c)
		}

		if c := contrast(luminance(on), luminance(fill)); c < 4.5 {
			t.Errorf("on-%s %s on %s %.2f", n, on, fill, c)
		}
	}

	mocha := cmux.Theme{Background: "#1e1e2e", Foreground: "#cdd6f4"}
	mocha.Palette = [16]string{1: "#f38ba8", 2: "#a6e3a1", 3: "#f9e2af", 4: "#89b4fa", 5: "#f5c2e7", 6: "#94e2d5", 12: "#74a8fc"}

	body = themeRules(":root.dark", &mocha)

	for n, want := range map[string]string{"fail": "#f38ba8", "done": "#a6e3a1", "you": "#f9e2af", "work": "#89b4fa", "claude": "#f5c2e7", "team": "#94e2d5", "accent": "#74a8fc"} {
		if got := themeVar(body, n); got != want {
			t.Errorf("mocha %s %s want %s", n, got, want)
		}
	}
}

func TestThemeReadableFillLightensDark(t *testing.T) {
	t.Parallel()

	dark := cmux.Theme{Background: "#101010", Foreground: "#eeeeee"}
	dark.Palette[4] = "#0000ee"

	work := themeVar(themeRules(":root.dark", &dark), "work")
	if work == "#0000ee" {
		t.Fatalf("work not lightened: %s", work)
	}

	if c := contrast(luminance(work), luminance("#2b2b2b")); c < 4.5 {
		t.Errorf("work %s on hover %.2f", work, c)
	}
}

func TestOnColorForeground(t *testing.T) {
	t.Parallel()

	if got := onColor("#101010", "#ffffff", "#000000"); got != "#ffffff" {
		t.Errorf("dark fill: got %s", got)
	}

	if got := onColor("#f0f0f0", "#ffffff", "#000000"); got != "#000000" {
		t.Errorf("light fill: got %s", got)
	}

	if got := onColor("bad", "#ffffff", "#000000"); got != "" {
		t.Errorf("bad fill: got %q", got)
	}
}

func TestBundleName(t *testing.T) {
	t.Parallel()

	s := seeded(t)

	name := s.ui
	if name != "index-stub.js" {
		t.Fatalf("bundle name %q", name)
	}

	if w := bare(t, s, http.MethodGet, "/patrol/assets/"+name); w.Code != http.StatusOK {
		t.Errorf("bundle %q: %d", name, w.Code)
	}

	s.OnDashboard(func(Want) Dashboard { return Dashboard{} }, nil)

	w := do(t, s, http.MethodGet, "/patrol/api/board", defaultAddr, "", nil)
	if !strings.Contains(w.Body.String(), `"ui":"`+name+`"`) {
		t.Errorf("board lacks ui: %s", w.Body.String())
	}
}

func TestPageNotBuilt(t *testing.T) {
	t.Parallel()

	s, err := New(&Config{Manifest: testMan}, nil)
	if err != nil {
		t.Fatal(err)
	}

	s.OnDashboard(func(Want) Dashboard { return Dashboard{} }, nil)

	w := do(t, s, http.MethodGet, "/patrol", defaultAddr, "", nil)
	if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "the page is not built") {
		t.Errorf("page %d %s", w.Code, w.Body.String())
	}

	if w = bare(t, s, http.MethodGet, "/patrol/assets/index-stub.js"); w.Code != http.StatusNotFound {
		t.Errorf("asset: %d", w.Code)
	}

	if s.ui != "" {
		t.Errorf("bundle name %q", s.ui)
	}

	if off := LocalPagesOff(nil); off != nil {
		t.Errorf("pages off %v", off)
	}
}

// memJournal keeps what is recorded and lists it by kind, newest first when asked, at most Limit.
type memJournal struct {
	mu     sync.Mutex
	events []journal.Event
}

func (m *memJournal) After(context.Context, int64, int) ([]journal.Event, error) { return nil, nil }

func (m *memJournal) Last(context.Context) (int64, error) { return int64(len(m.events)), nil }

func (m *memJournal) Record(_ context.Context, e *journal.Event) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	rec := *e
	rec.Seq = int64(len(m.events) + 1)

	if rec.At == 0 {
		rec.At = time.Now().Unix()
	}

	m.events = append(m.events, rec)

	return rec.Seq, nil
}

func (m *memJournal) List(_ context.Context, q *journal.Query) ([]journal.Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var out []journal.Event

	for k := range m.events {
		if len(q.Kinds) == 0 || slices.Contains(q.Kinds, m.events[k].Kind) {
			out = append(out, m.events[k])
		}
	}

	if q.Limit > 0 && len(out) > q.Limit {
		out = out[len(out)-q.Limit:]
	}

	return out, nil
}

func actEvent(kind string, at int64, payload string) journal.Event {
	return journal.Event{Kind: kind, Actor: "user", At: at, Payload: json.RawMessage(payload)}
}

func TestUserActs(t *testing.T) {
	t.Parallel()

	now := time.Now().Unix()
	old := now - int64(DefaultLimits().UserActKeep.Seconds()) - 60
	j := &memJournal{events: []journal.Event{
		actEvent("act.review-verdict", now-5, `{"target":"7","outcome":"ok"}`),
		actEvent("act.proposal-apply", now-4, `{"target":"5","outcome":"ok"}`),
		actEvent("act.comment", now-3, `{"target":"task:DEMO-1","outcome":"ok","page":true}`),
		actEvent("act.post", now-2, `{"target":"DEMO-1","outcome":"ok"}`),
		actEvent("act.stage", now-2, `{"target":"https://h/g/p/-/merge_requests/1","outcome":"boom"}`),
		actEvent("act.intake", now-2, `{"target":"intake","outcome":"ok"}`),
		actEvent("act.tag", old, `{"target":"https://h/g/p/-/merge_requests/2","outcome":"ok"}`),
	}}

	s := seeded(t)
	s.OnJournal(j)

	got := s.userActs(t.Context())
	want := []UserAct{
		{Kind: "review-verdict", Target: "review:7", At: now - 5},
		{Kind: "proposal-apply", Target: "proposal:5", At: now - 4},
		{Kind: "comment", Target: "task:DEMO-1", At: now - 3},
	}

	if !slices.Equal(got, want) {
		t.Errorf("acts %+v, want %+v", got, want)
	}
}

var errWriterHeld = errors.New("writer held")

// failJournal fails every list, as a writer held past its deadline would.
type failJournal struct{ memJournal }

func (*failJournal) List(context.Context, *journal.Query) ([]journal.Event, error) {
	return nil, errWriterHeld
}

func TestUserActsReadPool(t *testing.T) {
	t.Parallel()

	now := time.Now().Unix()
	read := &memJournal{events: []journal.Event{actEvent("act.comment", now-3, `{"target":"task:DEMO-1","outcome":"ok","page":true}`)}}
	want := []UserAct{{Kind: "comment", Target: "task:DEMO-1", At: now - 3}}

	s := seeded(t)
	s.OnJournal(&failJournal{})
	s.OnReadJournal(read)

	if got := s.userActs(t.Context()); !slices.Equal(got, want) {
		t.Errorf("with a read journal: acts %+v, want %+v", got, want)
	}

	s = seeded(t)
	s.OnJournal(&memJournal{events: read.events})

	if got := s.userActs(t.Context()); !slices.Equal(got, want) {
		t.Errorf("without one: acts %+v, want the writer journal's %+v", got, want)
	}
}

func TestUserActsCapped(t *testing.T) {
	t.Parallel()

	j := &memJournal{}
	s := seeded(t)
	s.OnJournal(j)

	for k := range userActMax + 5 {
		s.noteUserAct(t.Context(), "answer", "task:DEMO-"+strconv.Itoa(k))
	}

	got := s.userActs(t.Context())
	if len(got) != userActMax || got[len(got)-1].Target != "task:DEMO-24" {
		t.Errorf("%d acts, last %+v", len(got), got[len(got)-1])
	}
}

func TestNoteUserActJournals(t *testing.T) {
	t.Parallel()

	j := &memJournal{}
	s := seeded(t)
	s.OnJournal(j)
	s.OnDesk(&fakeDesk{})

	form := url.Values{"text": {"look"}, "t": {s.token}}

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/patrol/api/issue/7/comment", strings.NewReader(form.Encode()))
	req.Host = defaultAddr
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "http://"+defaultAddr)
	req.Header.Set("Accept", "application/json")

	w := httptest.NewRecorder()
	serve(s, w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("comment: %d %s", w.Code, w.Body)
	}

	if len(j.events) != 1 {
		t.Fatalf("events %+v", j.events)
	}

	e := j.events[0]
	if e.Kind != "act.comment" || e.Actor != "user" || string(e.Payload) != `{"target":"issue:7","outcome":"ok","page":true}` {
		t.Errorf("event %+v %s", e, e.Payload)
	}
}

const targetTexts = "tasks.texts"

func TestDeskInstructions(t *testing.T) {
	t.Parallel()
	s := seeded(t)
	f := &fakeDesk{}
	s.OnDesk(f)

	long := strings.Repeat("x", maxSay+1)

	for _, tc := range []struct {
		path string
		v    url.Values
		code int
	}{
		{"instruction", url.Values{"text": {"be brief"}, "target": {targetTexts}, "repos": {"a  b"}, "ask_off": {"true"}}, http.StatusOK},
		{"instruction", url.Values{"text": {"be brief"}, "target": {"nope"}}, http.StatusBadRequest},
		{"instruction", url.Values{"text": {" "}, "target": {targetTexts}}, http.StatusBadRequest},
		{"instruction", url.Values{"text": {long}, "target": {targetTexts}}, http.StatusBadRequest},
		{"instruction", url.Values{"text": {"x"}, "target": {strings.Repeat("r", maxTarget+1)}}, http.StatusBadRequest},
		{"instruction", url.Values{"text": {"x"}, "target": {targetTexts}, "repos": {strings.Repeat("r", maxTarget+1)}}, http.StatusBadRequest},
		{"instruction", url.Values{"text": {"x"}, "target": {targetTexts}, "repos": {strings.Repeat("group/a ", 100)}}, http.StatusOK},
		{"instruction", url.Values{"text": {"\xff"}, "target": {targetTexts}}, http.StatusBadRequest},
		{"instruction/edit", url.Values{"id": {"2"}, "text": {"y"}, "target": {"tasks.request"}, "repos": {"a"}}, http.StatusOK},
		{"instruction/edit", url.Values{"id": {"404"}, "text": {"y"}, "target": {targetTexts}}, http.StatusNotFound},
		{"instruction/edit", url.Values{"id": {"x"}, "text": {"y"}, "target": {targetTexts}}, http.StatusBadRequest},
		{"instruction", url.Values{"text": {"x"}, "detail": {strings.Repeat("d", instruction.MaxDetail+1)}, "target": {targetTexts}}, http.StatusBadRequest},
		{"instruction/edit", url.Values{"id": {"2"}, "text": {"y"}, "detail": {"## more"}, "target": {targetTexts}}, http.StatusOK},
		{"instruction/note", url.Values{"id": {"2"}, "repo": {"a"}, "note": {"later"}}, http.StatusOK},
		{"instruction/note", url.Values{"id": {"2"}, "repo": {""}, "note": {"later"}}, http.StatusBadRequest},
		{"instruction/note", url.Values{"id": {"2"}, "repo": {"a"}, "note": {"\xff"}}, http.StatusBadRequest},
		{"instruction/approve", url.Values{"id": {"2"}}, http.StatusOK},
		{"instruction/approve", url.Values{"id": {"404"}}, http.StatusNotFound},
		{"instruction/approve", url.Values{"id": {"0"}}, http.StatusBadRequest},
		{"instruction/reject", url.Values{"id": {"2"}, "reason": {"not now"}}, http.StatusOK},
		{"instruction/reject", url.Values{"id": {"2"}, "reason": {" "}}, http.StatusBadRequest},
		{"instruction/reject", url.Values{"id": {"2"}}, http.StatusBadRequest},
		{"instruction/reject", url.Values{"id": {"2"}, "reason": {strings.Repeat("r", instruction.MaxText+1)}}, http.StatusBadRequest},
		{"instruction/reject", url.Values{"id": {"409"}, "reason": {"no"}}, http.StatusBadRequest},
		{"instruction/reject", url.Values{"reason": {"no"}}, http.StatusBadRequest},
		{"instruction/active", url.Values{"id": {"2"}, "on": {"false"}}, http.StatusNotFound},
		{"instruction/reopen", url.Values{"id": {"2"}}, http.StatusNotFound},
		{"instruction/delete", url.Values{"id": {"2"}}, http.StatusOK},
		{"instruction/delete", url.Values{}, http.StatusBadRequest},
		{"issue/new", url.Values{"kind": {"bug"}, "text": {"it breaks"}}, http.StatusOK},
		{"issue/new", url.Values{"kind": {"nope"}, "text": {"it breaks"}}, http.StatusBadRequest},
		{"issue/new", url.Values{"kind": {"bug"}, "text": {" "}}, http.StatusBadRequest},
		{"issue/new", url.Values{"kind": {"bug"}, "text": {long}}, http.StatusBadRequest},
		{"task/DEMO-1/comment", url.Values{"text": {"see the log"}}, http.StatusOK},
		{"task/DEMO-1/comment", url.Values{"text": {" "}}, http.StatusBadRequest},
		{"task/demo/comment", url.Values{"text": {"x"}}, http.StatusBadRequest},
		{"task/DEMO-1/ask/7", url.Values{"key": {"go"}}, http.StatusOK},
		{"task/DEMO-1/ask/7", url.Values{"text": {"the second"}}, http.StatusOK},
		{"task/DEMO-1/ask/404", url.Values{"key": {"go"}}, http.StatusNotFound},
		{"task/DEMO-1/ask/7", url.Values{}, http.StatusBadRequest},
		{"task/DEMO-1/ask/x", url.Values{"key": {"go"}}, http.StatusBadRequest},
		{"task/demo/ask/7", url.Values{"key": {"go"}}, http.StatusBadRequest},
	} {
		tc.v.Set("t", s.token)

		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/patrol/api/"+tc.path, strings.NewReader(tc.v.Encode()))
		req.Host = defaultAddr
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", "http://"+defaultAddr)
		req.Header.Set("Accept", "application/json")

		rec := httptest.NewRecorder()
		serve(s, rec, req)

		if rec.Code != tc.code {
			t.Errorf("%s %v: %d %s", tc.path, tc.v, rec.Code, rec.Body.String())
		}
	}

	if len(f.said) != 16 || f.said[0] != `instruction "be brief" "" "tasks.texts" ["a" "b"] true` ||
		!slices.Contains(f.said, `edit 2 "y" "" "tasks.request" ["a"]`) {
		t.Errorf("reached the desk: %q", f.said)
	}
}

func TestPartShipPassesText(t *testing.T) {
	t.Parallel()
	s := seeded(t)
	f := &fakeDesk{}
	s.OnDesk(f)

	for _, tc := range []struct {
		path string
		v    url.Values
		code int
	}{
		{"part/5/ship", url.Values{"reviewers": {"anna", "bob"}, "fix": {"0", "2"}, "accept": {"1"}}, http.StatusOK},
		{"part/5/ship", url.Values{"accept": {"0", "1"}}, http.StatusOK},
		{"part/5/ship", url.Values{"text": {" also a test "}, "fix": {"1"}}, http.StatusOK},
		{"part/5/ship", url.Values{"text": {strings.Repeat("x", maxSay+1)}}, http.StatusBadRequest},
		{"part/5/ship", url.Values{"fix": {"x"}}, http.StatusBadRequest},
		{"part/5/ship", url.Values{"accept": {"1.5"}}, http.StatusBadRequest},
		{"part/x/ship", url.Values{"accept": {"0"}}, http.StatusBadRequest},
		{"part/0/ship", url.Values{"accept": {"0"}}, http.StatusBadRequest},
		{"part/5/ship", url.Values{"subject": {" New title "}, "description": {"- one\r\n- two"}}, http.StatusOK},
		{"part/5/ship", url.Values{"subject": {"  "}}, http.StatusUnprocessableEntity},
		{"part/5/ship", url.Values{"description": {"\r\n"}}, http.StatusOK},
		{"part/5/ship", url.Values{"draft": {"true"}}, http.StatusOK},
	} {
		tc.v.Set("t", s.token)

		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/patrol/api/"+tc.path, strings.NewReader(tc.v.Encode()))
		req.Host = defaultAddr
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", "http://"+defaultAddr)
		req.Header.Set("Accept", "application/json")

		rec := httptest.NewRecorder()
		serve(s, rec, req)

		if rec.Code != tc.code {
			t.Errorf("%s %v: %d %s", tc.path, tc.v, rec.Code, rec.Body.String())
		}
	}

	want := []string{`ship 5 ["anna" "bob"] "" [0 2] [1]`, `ship 5 [] "" [] [0 1]`, `ship 5 [] "also a test" [1] []`,
		`ship 5 [] "" [] [] mr "New title" "- one\n- two"`, `ship 5 [] "" [] [] mr "" "" cleared`,
		`ship 5 [] "" [] [] draft`}
	if !slices.Equal(f.said, want) {
		t.Errorf("reached the desk: %q, want %q", f.said, want)
	}
}

// postArea posts a multipart message to the agent's say endpoint; doc is sent as a file named notes.md when not empty.
func postArea(t *testing.T, s *Server, agent, text, doc string) *httptest.ResponseRecorder {
	t.Helper()

	var body bytes.Buffer

	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("t", s.token)
	_ = mw.WriteField("text", text)

	if doc != "" {
		part, err := mw.CreateFormFile("doc", "notes.md")
		if err != nil {
			t.Fatal(err)
		}

		_, _ = part.Write([]byte(doc))
	}

	_ = mw.Close()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/patrol/api/area/"+agent+"/say", &body)
	req.Host = defaultAddr
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Origin", "http://"+defaultAddr)
	req.Header.Set("Accept", "application/json")

	rec := httptest.NewRecorder()
	serve(s, rec, req)

	return rec
}

func TestAreaSayEndpoint(t *testing.T) {
	t.Parallel()
	s := seeded(t)
	f := &fakeDesk{}
	s.OnDesk(f)

	for _, tc := range []struct {
		name, agent, text, doc string
		code                   int
	}{
		{"text and file", "keeper", "look\nat this", "# notes", http.StatusOK},
		{"file only", "keeper", "", "# notes", http.StatusOK},
		{"text only", "keeper", "why so slow?", "", http.StatusOK},
		{"empty", "keeper", "  ", "", http.StatusBadRequest},
		{"too long", "keeper", strings.Repeat("x", maxSay+1), "", http.StatusBadRequest},
		{"bad agent", "Keeper_1", "hi", "", http.StatusBadRequest},
		{"unknown area", "ghost", "hi", "", http.StatusNotFound},
	} {
		if rec := postArea(t, s, tc.agent, tc.text, tc.doc); rec.Code != tc.code {
			t.Errorf("%s: %d %s", tc.name, rec.Code, rec.Body.String())
		}
	}

	want := []string{"area keeper \"look\\nat this\" 0 1", "area keeper \"\" 0 1", "area keeper \"why so slow?\" 0 0"}
	if !slices.Equal(f.said, want) {
		t.Errorf("reached the desk: %q, want %q", f.said, want)
	}
}

func TestChatNewEndpoint(t *testing.T) {
	t.Parallel()
	s := seeded(t)
	s.OnDesk(&fakeDesk{})

	var ran []string

	s.OnDashboard(func(Want) Dashboard { return Dashboard{} }, func(cmd, arg, _ string) { ran = append(ran, cmd+" "+arg) })
	s.SetModules(fixtureCommands(), nil)

	post := func(args, doc string) *httptest.ResponseRecorder {
		var body bytes.Buffer

		mw := multipart.NewWriter(&body)
		_ = mw.WriteField("t", s.token)
		_ = mw.WriteField("args", args)

		part, err := mw.CreateFormFile("doc", "notes.md")
		if err != nil {
			t.Fatal(err)
		}

		_, _ = part.Write([]byte(doc))
		_ = mw.Close()

		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, chatNewPath, &body)
		req.Host = defaultAddr
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("Origin", "http://"+defaultAddr)
		req.Header.Set("Accept", "application/json")

		rec := httptest.NewRecorder()
		serve(s, rec, req)

		return rec
	}

	ids := map[string]bool{}

	for _, tc := range []struct{ args, doc, want string }{
		{`{"model":"opus","text":"read this"}`, "# notes", "chat model=opus read this\n\nFiles: _work/shared/tmp/1-notes.md"},
		{`not json`, "# notes", ""},
		{`{"text":"x"}`, "a\x00b", ""},
	} {
		n := len(ran)
		if w := post(tc.args, tc.doc); !postedAs(w, ran, n, ids, tc.want) {
			t.Errorf("%s: %d %s, ran %q, want %q", tc.args, w.Code, w.Body.String(), ran[n:], tc.want)
		}
	}
}

func TestAreaFileRoute(t *testing.T) {
	t.Parallel()
	s := seeded(t)

	path := filepath.Join(t.TempDir(), "notes.md")
	if err := os.WriteFile(path, []byte("# notes"), 0o600); err != nil {
		t.Fatal(err)
	}

	s.OnDesk(&fakeDesk{areaFile: path})

	get := func(target string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
		req.Host = defaultAddr
		rec := httptest.NewRecorder()
		serve(s, rec, req)

		return rec
	}

	if rec := get("/patrol/api/area/message/7/file/1"); rec.Code != http.StatusOK || rec.Body.String() != "# notes" ||
		rec.Header().Get("Content-Type") != mimeText {
		t.Errorf("file: %d %q %q", rec.Code, rec.Body.String(), rec.Header().Get("Content-Type"))
	}

	for _, target := range []string{"/patrol/api/area/message/7/file/2", "/patrol/api/area/message/8/file/1",
		"/patrol/api/area/message/x/file/1", "/patrol/api/area/message/7/file/x", "/patrol/api/area/message/7/file/-1"} {
		if rec := get(target); rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d", target, rec.Code)
		}
	}
}

func TestStoredFileNeverRunsScript(t *testing.T) {
	t.Parallel()

	png := "\x89PNG\r\n\x1a\n0000"

	for _, c := range []struct{ body, mime string }{
		{"<!DOCTYPE html><script>alert(1)</script>", mimeText},
		{png, "image/png"},
	} {
		s := seeded(t)

		path := filepath.Join(t.TempDir(), "x.png")
		if err := os.WriteFile(path, []byte(c.body), 0o600); err != nil {
			t.Fatal(err)
		}

		s.OnDesk(&fakeDesk{areaFile: path, fileKind: "image"})

		for _, target := range []string{"/patrol/api/issue/1/file/1", "/patrol/api/area/message/7/file/1",
			"/patrol/api/delivery/9/file/2", "/patrol/api/task/DEMO-1/shared/x.png"} {
			rec := do(t, s, http.MethodGet, target, defaultAddr, "", nil)
			h := rec.Header()
			csp := h.Get("Content-Security-Policy")

			if rec.Code != http.StatusOK || h.Get("Content-Type") != c.mime || h.Get("X-Content-Type-Options") != "nosniff" ||
				!strings.HasPrefix(csp, "default-src 'none';") || !strings.Contains(csp, "; sandbox;") ||
				strings.Contains(csp, "script-src") {
				t.Errorf("%s: %d %q %q", target, rec.Code, h.Get("Content-Type"), csp)
			}
		}
	}
}

// postTaskAsk posts a multipart answer to a task's question; image is sent as a file named shot.png when not empty.
func postTaskAsk(t *testing.T, s *Server, image []byte) *httptest.ResponseRecorder {
	t.Helper()

	var body bytes.Buffer

	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("t", s.token)
	_ = mw.WriteField("text", "see the shot")

	if image != nil {
		part, err := mw.CreateFormFile("image", "shot.png")
		if err != nil {
			t.Fatal(err)
		}

		_, _ = part.Write(image)
	}

	_ = mw.Close()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/patrol/api/task/DEMO-1/ask/7", &body)
	req.Host = defaultAddr
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Origin", "http://"+defaultAddr)
	req.Header.Set("Accept", "application/json")

	rec := httptest.NewRecorder()
	serve(s, rec, req)

	return rec
}

func TestTaskAskTakesUploads(t *testing.T) {
	t.Parallel()
	s := seeded(t)
	f := &fakeDesk{}
	s.OnDesk(f)

	if rec := postTaskAsk(t, s, []byte("\x89PNG\r\n\x1a\n")); rec.Code != http.StatusOK {
		t.Fatalf("answer: %d %s", rec.Code, rec.Body.String())
	}

	if want := []string{`task answer DEMO-1 7 "" "see the shot" 1 0`}; !slices.Equal(f.said, want) {
		t.Errorf("reached the desk: %q, want %q", f.said, want)
	}
}

func TestTaskAskOverLimitIs413(t *testing.T) {
	t.Parallel()
	s := seeded(t)
	f := &fakeDesk{}
	s.OnDesk(f)

	if rec := postTaskAsk(t, s, make([]byte, maxIssueUpload+1)); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("over the limit: %d %s", rec.Code, rec.Body.String())
	}

	if len(f.said) != 0 {
		t.Errorf("reached the desk: %q", f.said)
	}
}

func TestDeliveryFileRoute(t *testing.T) {
	t.Parallel()
	s := seeded(t)

	path := filepath.Join(t.TempDir(), "notes.md")
	if err := os.WriteFile(path, []byte("# notes"), 0o600); err != nil {
		t.Fatal(err)
	}

	s.OnDesk(&fakeDesk{areaFile: path})

	get := func(target string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
		req.Host = defaultAddr
		rec := httptest.NewRecorder()
		serve(s, rec, req)

		return rec
	}

	if rec := get("/patrol/api/delivery/9/file/2"); rec.Code != http.StatusOK || rec.Body.String() != "# notes" {
		t.Errorf("file: %d %q", rec.Code, rec.Body.String())
	}

	for _, target := range []string{"/patrol/api/delivery/9/file/1", "/patrol/api/delivery/x/file/2", "/patrol/api/delivery/9/file/x",
		"/patrol/api/delivery/9/file/-1", "/patrol/api/delivery/-9/file/2"} {
		if rec := get(target); rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d", target, rec.Code)
		}
	}
}

func TestIssueDiff(t *testing.T) {
	t.Parallel()
	s := seeded(t)
	s.OnDesk(&fakeDesk{})

	w := do(t, s, http.MethodGet, "/patrol/api/issue/5/diff", defaultAddr, "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"steward-i5"`) {
		t.Fatalf("diff: %d %s", w.Code, w.Body.String())
	}

	var got struct {
		Proposed []struct {
			File string `json:"file"`
		} `json:"proposed"`
	}

	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || len(got.Proposed) != 1 || got.Proposed[0].File != "etc/config.yml" {
		t.Fatalf("proposed: %v %s", err, w.Body.String())
	}

	if w = do(t, s, http.MethodGet, "/patrol/api/issue/0/diff", defaultAddr, "", nil); w.Code != http.StatusBadRequest {
		t.Fatalf("issue 0: %d", w.Code)
	}
}

func TestReviewDiff(t *testing.T) {
	t.Parallel()
	s := seeded(t)
	s.OnDesk(&fakeDesk{})

	if w := bare(t, s, http.MethodGet, "/patrol/api/review/7/diff"); w.Code != http.StatusForbidden {
		t.Errorf("without the page's cookie: %d, want 403", w.Code)
	}

	for target, want := range map[string]int{"7": http.StatusOK, "0": http.StatusBadRequest, "x": http.StatusBadRequest,
		"9": http.StatusNotFound} {
		w := do(t, s, http.MethodGet, "/patrol/api/review/"+target+"/diff", defaultAddr, "", nil)
		if w.Code != want {
			t.Errorf("review %s: %d, want %d", target, w.Code, want)
		}

		if want == http.StatusOK && !strings.Contains(w.Body.String(), `"truncated":true`) {
			t.Errorf("a cut diff does not say so: %s", w.Body)
		}
	}
}

func TestIssueViewEndpoint(t *testing.T) {
	t.Parallel()
	s := seeded(t)
	s.OnDesk(&fakeDesk{})

	w := do(t, s, http.MethodGet, "/patrol/api/issue/5", defaultAddr, "", nil)

	var got tracker.ItemView
	if err := json.Unmarshal(w.Body.Bytes(), &got); w.Code != http.StatusOK || err != nil || got.ID != 5 || len(got.Steps) != 1 ||
		got.Steps[0].Output.Report != "all clear" || len(got.Comments) != 1 || got.Docs[tracker.DocGroom] == nil {
		t.Fatalf("issue: %d %v %s", w.Code, err, w.Body.String())
	}

	for path, want := range map[string]int{"6": http.StatusNotFound, "0": http.StatusBadRequest, "x": http.StatusBadRequest,
		"5/steps": http.StatusNotFound} {
		if w = do(t, s, http.MethodGet, "/patrol/api/issue/"+path, defaultAddr, "", nil); w.Code != want {
			t.Fatalf("issue %s: %d, want %d", path, w.Code, want)
		}
	}
}

func TestWindowsHoldTen(t *testing.T) {
	t.Parallel()

	for name, got := range map[string]int{
		"banter": DefaultLimits().Window, "deliveries": DefaultLimits().Window, "subscriptions": DefaultLimits().Window,
		"events": DefaultLimits().Window, "records": DefaultLimits().Window,
	} {
		if got != 10 {
			t.Errorf("%s window %d, want 10", name, got)
		}
	}
}

func TestBanterRoutes(t *testing.T) {
	t.Parallel()
	s := seeded(t)
	s.OnDesk(&fakeDesk{})

	w := do(t, s, http.MethodGet, "/patrol/api/issue/5/banter", defaultAddr, "", nil)

	var got BanterPage
	if err := json.Unmarshal(w.Body.Bytes(), &got); w.Code != http.StatusOK || err != nil {
		t.Fatalf("issue banter: %d %v %s", w.Code, err, w.Body.String())
	}

	if want := [3]any{2, 2, DefaultLimits().Window}; [3]any{got.Total, len(got.Entries), got.Window} != want {
		t.Fatalf("issue banter %+v, want total, entries and window %v", got, want)
	}

	w = do(t, s, http.MethodGet, "/patrol/api/area/keeper/banter", defaultAddr, "", nil)

	got = BanterPage{}
	if err := json.Unmarshal(w.Body.Bytes(), &got); w.Code != http.StatusOK || err != nil || got.Total != 1 {
		t.Fatalf("area banter: %d %v %s", w.Code, err, w.Body.String())
	}

	if len(got.Entries) != 1 || got.Entries[0].Message == nil {
		t.Fatalf("area banter entries %+v, want its one message", got.Entries)
	}
}

func TestBanterRouteStatus(t *testing.T) {
	t.Parallel()
	s := seeded(t)
	s.OnDesk(&fakeDesk{})

	for path, want := range map[string]int{"issue/5/banter?before=x": http.StatusBadRequest, "issue/5/banter?before=1:comment:z": http.StatusBadRequest,
		"issue/0/banter": http.StatusBadRequest, "issue/6/banter": http.StatusNotFound, "area/keeper/banter?before=1:2": http.StatusBadRequest,
		"area/nobody/banter": http.StatusNotFound, "area/Bad_Name/banter": http.StatusBadRequest, "issue/5/banter?before=1:comment:2": http.StatusOK} {
		if code := do(t, s, http.MethodGet, "/patrol/api/"+path, defaultAddr, "", nil).Code; code != want {
			t.Fatalf("%s: %d, want %d", path, code, want)
		}
	}
}

func TestItemDocsRoute(t *testing.T) {
	t.Parallel()
	s := seeded(t)
	s.OnDesk(&fakeDesk{})

	w := do(t, s, http.MethodGet, "/patrol/api/item/5/docs/groom", defaultAddr, "", nil)

	var got []tracker.DocVersion
	if err := json.Unmarshal(w.Body.Bytes(), &got); w.Code != http.StatusOK || err != nil || len(got) != 2 ||
		got[0].Changes != nil || got[1].Version != 2 || got[1].Actor != tracker.RoleLead || len(got[1].Changes) != 1 ||
		got[1].Changes[0].Field != tracker.ChangeSize || got[1].Changes[0].To != tracker.SizeM {
		t.Fatalf("docs: %d %v %s", w.Code, err, w.Body.String())
	}
}

func TestItemDocsRouteDescription(t *testing.T) {
	t.Parallel()
	s := seeded(t)
	s.OnDesk(&fakeDesk{})

	w := do(t, s, http.MethodGet, "/patrol/api/item/5/docs/description", defaultAddr, "", nil)

	var got []tracker.DocVersion
	if err := json.Unmarshal(w.Body.Bytes(), &got); w.Code != http.StatusOK || err != nil || len(got) != 2 ||
		string(got[0].Body) != `"first"` || string(got[1].Body) != `"second"` {
		t.Fatalf("description docs: %d %v %s", w.Code, err, w.Body.String())
	}
}

func TestItemDocsRouteStatus(t *testing.T) {
	t.Parallel()
	s := seeded(t)
	s.OnDesk(&fakeDesk{})

	for path, want := range map[string]int{"5/docs/plan": http.StatusOK, "5/docs/spec": http.StatusOK, "5/docs/threads": http.StatusOK,
		"5/docs/description": http.StatusOK, "5/docs/body": http.StatusBadRequest, "0/docs/groom": http.StatusBadRequest, "x/docs/groom": http.StatusBadRequest,
		"6/docs/groom": http.StatusNotFound} {
		if code := do(t, s, http.MethodGet, "/patrol/api/item/"+path, defaultAddr, "", nil).Code; code != want {
			t.Fatalf("item %s: %d, want %d", path, code, want)
		}
	}
}

func TestResearchFileRoute(t *testing.T) {
	t.Parallel()
	s := seeded(t)
	s.OnDesk(&fakeDesk{})

	w := do(t, s, http.MethodGet, "/patrol/api/research/s/file/report.md", defaultAddr, "", nil)
	if w.Code != http.StatusOK || w.Body.String() != "report text" {
		t.Fatalf("research file: %d %q", w.Code, w.Body.String())
	}
}

func TestInstructionSavedQuietly(t *testing.T) {
	t.Parallel()
	s := seeded(t)
	s.OnDesk(&fakeDesk{})

	for _, tc := range []struct {
		path  string
		v     url.Values
		ok    bool
		flash string
	}{
		{"instruction", url.Values{"text": {"be brief"}, "target": {targetTexts}}, true, ""},
		{"instruction/edit", url.Values{"id": {"2"}, "text": {"y"}, "target": {targetTexts}}, true, ""},
		{"instruction", url.Values{"text": {"x"}, "target": {"nope"}}, false, "invalid target"},
	} {
		tc.v.Set("t", s.token)

		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/patrol/api/"+tc.path, strings.NewReader(tc.v.Encode()))
		req.Host = defaultAddr
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", "http://"+defaultAddr)
		req.Header.Set("Accept", "application/json")

		rec := httptest.NewRecorder()
		serve(s, rec, req)

		var got struct {
			OK    bool   `json:"ok"`
			Flash string `json:"flash"`
		}

		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}

		if got.OK != tc.ok || (tc.ok && got.Flash != "") || (!tc.ok && got.Flash == "") {
			t.Errorf("%s: %+v", tc.path, got)
		}
	}
}

func TestDeskAnswer(t *testing.T) {
	t.Parallel()
	s := seeded(t)
	f := &fakeDesk{}
	s.OnDesk(f)

	for _, tc := range []struct {
		path string
		v    url.Values
		code int
	}{
		{"ask/7", url.Values{"key": {"A"}}, http.StatusOK},
		{"ask/7", url.Values{"key": {"B"}, "text": {"shorter label"}}, http.StatusOK},
		{"ask/7", url.Values{}, http.StatusBadRequest},
		{"ask/x", url.Values{"key": {"A"}}, http.StatusBadRequest},
		{"ask/404", url.Values{"key": {"A"}}, http.StatusNotFound},
		{"ask/7", url.Values{"key": {"A"}, "text": {strings.Repeat("x", maxSay+1)}}, http.StatusBadRequest},
	} {
		tc.v.Set("t", s.token)

		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/patrol/api/"+tc.path, strings.NewReader(tc.v.Encode()))
		req.Host = defaultAddr
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", "http://"+defaultAddr)
		req.Header.Set("Accept", "application/json")

		rec := httptest.NewRecorder()
		serve(s, rec, req)

		if rec.Code != tc.code {
			t.Errorf("%s %v: %d %s", tc.path, tc.v, rec.Code, rec.Body.String())
		}
	}

	if want := []string{`answer 7 A ""`, `answer 7 B "shorter label"`}; !slices.Equal(f.said, want) {
		t.Errorf("reached the desk: %q", f.said)
	}
}

func postForm(t *testing.T, s *Server, path string, v url.Values) int {
	t.Helper()

	v.Set("t", s.token)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/patrol/api/"+path, strings.NewReader(v.Encode()))
	req.Host = defaultAddr
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "http://"+defaultAddr)
	req.Header.Set("Accept", "application/json")

	rec := httptest.NewRecorder()
	serve(s, rec, req)

	return rec.Code
}

func TestAskAnswerChecksQuestion(t *testing.T) {
	t.Parallel()
	s := seeded(t)
	f := &fakeDesk{}
	s.OnDesk(f)

	for _, tc := range []struct {
		v    url.Values
		code int
	}{
		{url.Values{"key": {"nope"}}, http.StatusBadRequest},
		{url.Values{"key": {"say"}}, http.StatusBadRequest},
		{url.Values{"key": {"say"}, "text": {"  "}}, http.StatusBadRequest},
		{url.Values{"key": {"say"}, "text": {"because"}}, http.StatusOK},
		{url.Values{"key": {"ok"}}, http.StatusOK},
		{url.Values{"key": {"say"}, "fix": {"x"}}, http.StatusBadRequest},
		{url.Values{"key": {"say"}, "accept": {"1"}}, http.StatusBadRequest},
		{url.Values{"key": {"say"}, "fix": {"0", "2"}, "accept": {"1"}}, http.StatusOK},
	} {
		if got := postForm(t, s, "ask/8", tc.v); got != tc.code {
			t.Errorf("%v: %d, want %d", tc.v, got, tc.code)
		}
	}

	if want := []string{`answer 8 say "because"`, `answer 8 ok ""`, `picked 8 say "" [0 2] [1]`}; !slices.Equal(f.said, want) {
		t.Errorf("reached the desk: %q, want %q", f.said, want)
	}
}

func TestTaskAskChecksQuestion(t *testing.T) {
	t.Parallel()
	s := seeded(t)
	f := &fakeDesk{}
	s.OnDesk(f)

	if got := postForm(t, s, "task/DEMO-1/ask/8", url.Values{"key": {"nope"}}); got != http.StatusBadRequest {
		t.Errorf("unknown option: %d", got)
	}

	if got := postForm(t, s, "task/DEMO-1/ask/8", url.Values{"text": {"free words"}}); got != http.StatusBadRequest {
		t.Errorf("text on a closed question: %d", got)
	}

	if len(f.said) != 0 {
		t.Errorf("reached the desk: %q", f.said)
	}
}

func TestPartPostForm(t *testing.T) {
	t.Parallel()
	s := seeded(t)
	f := &fakeDesk{}
	s.OnDesk(f)

	for _, tc := range []struct {
		path string
		v    url.Values
		code int
	}{
		{"part/7/post", url.Values{"thread": {"d1", "d2"}, "body": {"X, edited.", "Y."}, "open": {"false", "true"},
			"skip": {"false", "true"}, "answer": {"Call it Foo"}}, http.StatusOK},
		{"part/7/post", url.Values{"thread": {"d1", "d2"}, "body": {"X."}, "open": {"false", "false"},
			"skip": {"false", "false"}}, http.StatusBadRequest},
		{"part/x/post", url.Values{}, http.StatusBadRequest},
		{"part/7/post", url.Values{"answer": {strings.Repeat("x", maxSay+1)}}, http.StatusBadRequest},
	} {
		tc.v.Set("t", s.token)

		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/patrol/api/"+tc.path, strings.NewReader(tc.v.Encode()))
		req.Host = defaultAddr
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", "http://"+defaultAddr)
		req.Header.Set("Accept", "application/json")

		rec := httptest.NewRecorder()
		serve(s, rec, req)

		if rec.Code != tc.code {
			t.Errorf("%s %v: %d %s", tc.path, tc.v, rec.Code, rec.Body.String())
		}
	}

	want := []string{`post 7 [{Thread:d1 Body:X, edited. Open:false Skip:false Resolved:false} ` +
		`{Thread:d2 Body:Y. Open:true Skip:true Resolved:false}] "Call it Foo"`}
	if !slices.Equal(f.said, want) {
		t.Errorf("reached the desk: %q", f.said)
	}
}

func TestDiffKeysSendsOnlyTheChange(t *testing.T) {
	t.Parallel()

	last := boardKeys{"a": json.RawMessage(`1`), "b": json.RawMessage(`[1]`), "gone": json.RawMessage(`true`)}
	cur := boardKeys{"a": json.RawMessage(`1`), "b": json.RawMessage(`[2]`), "new": json.RawMessage(`"x"`)}

	got, err := json.Marshal(diffKeys(last, cur))
	if err != nil || string(got) != `{"set":{"b":[2],"new":"x"},"del":["gone"]}` {
		t.Errorf("patch %s %v", got, err)
	}
}

type fakeJournal []journal.Event

func (f fakeJournal) After(_ context.Context, after int64, _ int) ([]journal.Event, error) {
	var out []journal.Event

	for k := range f {
		if f[k].Seq > after {
			out = append(out, f[k])
		}
	}

	return out, nil
}

func (f fakeJournal) Last(context.Context) (int64, error) { return f[len(f)-1].Seq, nil }

func (f fakeJournal) Record(context.Context, *journal.Event) (int64, error) { return 0, nil }

// List keeps the events of q's task and agent before q.Before, at most q.Limit of the newest.
func (f fakeJournal) List(_ context.Context, q *journal.Query) ([]journal.Event, error) {
	var out []journal.Event

	for k := range f {
		if f[k].Task == q.Task && (q.Agent == "" || f[k].Actor == q.Agent) && (q.Before == 0 || f[k].Seq < q.Before) {
			out = append(out, f[k])
		}
	}

	return out[max(0, len(out)-q.Limit):], nil
}

func TestJournalPage(t *testing.T) {
	t.Parallel()

	s := seeded(t)
	s.OnJournal(fakeJournal{{Seq: 1, Task: "K-1"}, {Seq: 2, Task: "K-2"}, {Seq: 3, Task: "K-1", Actor: "lead"},
		{Seq: 4, Task: "K-1"}})

	get := func(query string) (int, string) {
		w := httptest.NewRecorder()
		s.journalJSON(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/patrol/api/journal?"+query, nil))

		return w.Code, w.Body.String()
	}

	for query, want := range map[string]string{
		"task=K-1&limit=2":          `"seq":3`,
		"task=K-1&before=3&limit=2": `"seq":1`,
		"task=K-1&agent=lead":       `[{"seq":3,"at":0,"kind":"","actor":"lead","task":"K-1"}]`,
	} {
		if code, body := get(query); code != http.StatusOK || !strings.Contains(body, want) {
			t.Errorf("%s: %d %s, want %s", query, code, body, want)
		}
	}

	for _, bad := range []string{"limit=0", "limit=9999", "before=-1", "item=x", "agent=a*", "agent=A", "agent=a:b", "agent=a%5Bb"} {
		if code, _ := get(bad); code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", bad, code)
		}
	}
}

func TestJournalQueryFeature(t *testing.T) {
	t.Parallel()

	parse := func(query string) (*journal.Query, bool) {
		return journalQuery(testMan, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/patrol/api/journal?"+query, nil), DefaultLimits().Window)
	}

	q, ok := parse("kind=feature.state&feature=docker")
	if !ok || !q.Newest || !slices.Equal(q.Kinds, []string{"feature.state"}) || len(q.Payload) != 1 || q.Payload["feature"] != "docker" {
		t.Errorf("feature=docker: %+v, %v", q, ok)
	}

	if q, ok := parse("kind=feature.state"); !ok || q.Payload != nil {
		t.Errorf("no feature: %+v, %v", q, ok)
	}

	for _, bad := range []string{"feature=Bad!", "feature=a%27b", "feature=-x"} {
		if _, ok := parse(bad); ok {
			t.Errorf("%s accepted", bad)
		}
	}
}

func TestJournalQueryOf(t *testing.T) {
	t.Parallel()

	parse := func(query string) (*journal.Query, bool) {
		return journalQuery(testMan, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/patrol/api/journal?"+query, nil), DefaultLimits().Window)
	}

	for of, want := range map[string][]string{
		"issues":  {"issue"},
		"reviews": {"review"},
		"tasks":   {"part"},
		"work":    nil,
	} {
		if q, ok := parse("kind=say&of=" + of); !ok || !slices.Equal(q.ItemKinds, want) || !slices.Equal(q.Kinds, []string{"say"}) {
			t.Errorf("of=%s: %+v, %v, want %v", of, q, ok, want)
		}
	}

	if q, ok := parse("kind=say"); !ok || q.ItemKinds != nil {
		t.Errorf("no of: %+v, %v", q, ok)
	}

	for _, bad := range []string{"of=Bad!", "of=-x", "of=a%27b"} {
		if _, ok := parse(bad); ok {
			t.Errorf("%s accepted", bad)
		}
	}
}

func TestJournalQueryKindPrefix(t *testing.T) {
	t.Parallel()

	parse := func(query string) (*journal.Query, bool) {
		return journalQuery(testMan, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/patrol/api/journal?"+query, nil), DefaultLimits().Window)
	}

	q, ok := parse("kind=say,item.*")
	if !ok || !slices.Equal(q.Kinds, []string{"say"}) || !slices.Equal(q.KindPrefixes, []string{"item."}) {
		t.Errorf("say,item.*: %+v, %v", q, ok)
	}

	for _, bad := range []string{"kind=it*em.*", "kind=a%5B.*", "kind=Item.*", "kind=*", "kind=say*", "kind=.*"} {
		if _, ok := parse(bad); ok {
			t.Errorf("%s accepted", bad)
		}
	}
}

// fakeFeatureSessions answers with one row named for the feature asked for.
type fakeFeatureSessions struct{}

func (fakeFeatureSessions) Ended(_ context.Context, feature string) ([]EndedRow, error) {
	return []EndedRow{{Name: "area:" + feature + ":1", Kind: "step", At: 5}}, nil
}

func TestFeatureSessionsEndpoint(t *testing.T) {
	t.Parallel()

	get := func(s *Server, name string) (int, string) {
		w := httptest.NewRecorder()
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/patrol/api/feature/"+name+"/sessions", nil)
		r.SetPathValue("name", name)
		s.featureSessionsJSON(w, r)

		return w.Code, w.Body.String()
	}

	s := seeded(t)

	if code, _ := get(s, "issues"); code != http.StatusServiceUnavailable {
		t.Errorf("no source: %d, want 503", code)
	}

	s.OnFeatureSessions(fakeFeatureSessions{})

	if code, body := get(s, "issues"); code != http.StatusOK || !strings.Contains(body, `"name":"area:issues:1"`) {
		t.Errorf("issues: %d %s", code, body)
	}

	for _, bad := range []string{"Bad", "a_b", "-x"} {
		if code, _ := get(s, bad); code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", bad, code)
		}
	}
}

// fakeDeliveries answers with one row per call: its recipient the member asked for, its body settled, its log runs.
type fakeDeliveries struct{}

func (fakeDeliveries) Deliveries(_ context.Context, f DeliveryFilter) ([]DeliveryRow, error) {
	return []DeliveryRow{{ID: 1, Recipient: f.Member, Kind: f.Kind, State: f.State, Body: strconv.FormatBool(f.Settled),
		Log: strconv.FormatBool(f.Runs)}}, nil
}

type fakeSubscriptions struct{}

func (fakeSubscriptions) Subscriptions(context.Context) ([]SubscriptionRow, error) {
	return []SubscriptionRow{{ID: 4, Subscriber: "steward", Filter: "job.failed"}}, nil
}

// fakeRecords serves delivery 1 and counts its calls.
type fakeRecords struct{ calls *atomic.Int32 }

func (f fakeRecords) Record(_ context.Context, table, id string) (*RecordView, error) {
	f.calls.Add(1)

	if table != "delivery" || id != "1" {
		return nil, fmt.Errorf("%w: %s/%s", ErrNoRecord, table, id)
	}

	return &RecordView{Table: table, ID: id, Owner: "bus", Fields: []RecordField{{Name: "id", Type: "INTEGER", Value: jsontext.Value("1")}},
		In: []RecordIn{}}, nil
}

func (f fakeRecords) RecordIn(_ context.Context, table, id, src, col, _ string) (*RecordPage, error) {
	f.calls.Add(1)

	if table != "delivery" || id != "1" || src != "delivery" || col != "reply_to" {
		return nil, fmt.Errorf("%w: %s.%s in %s/%s", ErrNoRecord, src, col, table, id)
	}

	return &RecordPage{Refs: []RecordRef{{Table: src, Column: col, ID: "5"}}, Total: 1}, nil
}

func TestRecordInRoute(t *testing.T) {
	t.Parallel()

	s := seeded(t)
	get := func(path string) (int, string) {
		w := do(t, s, http.MethodGet, path, defaultAddr, "", nil)

		return w.Code, w.Body.String()
	}

	const ok = "/patrol/api/record/delivery/1/in/delivery/reply_to"

	if code, _ := get(ok); code != http.StatusServiceUnavailable {
		t.Errorf("no source: %d, want 503", code)
	}

	s.OnRecords(fakeRecords{calls: &atomic.Int32{}})

	if code, body := get(ok + "?before=9"); code != http.StatusOK || !strings.Contains(body, `"refs":[{"table":"delivery","column":"reply_to","id":"5"}]`) ||
		!strings.Contains(body, `"total":1`) {
		t.Errorf("page: %d %s", code, body)
	}

	for path, want := range map[string]int{
		"/patrol/api/record/delivery/2/in/delivery/reply_to":    http.StatusNotFound,
		"/patrol/api/record/delivery/1/in/delivery/cause_event": http.StatusNotFound,
		"/patrol/api/record/Delivery/1/in/delivery/reply_to":    http.StatusBadRequest,
		"/patrol/api/record/delivery/1/in/Delivery/reply_to":    http.StatusBadRequest,
		"/patrol/api/record/delivery/1/in/delivery/a%3Bb":       http.StatusBadRequest,
		ok + "?before=" + strings.Repeat("9", maxRecordID+1):    http.StatusBadRequest,
	} {
		if code, _ := get(path); code != want {
			t.Errorf("%s: %d, want %d", path, code, want)
		}
	}
}

func TestRecordRoute(t *testing.T) {
	t.Parallel()

	s := seeded(t)
	get := func(path string) (int, string) {
		w := do(t, s, http.MethodGet, path, defaultAddr, "", nil)

		return w.Code, w.Body.String()
	}

	if code, _ := get("/patrol/api/record/delivery/1"); code != http.StatusServiceUnavailable {
		t.Errorf("no source: %d, want 503", code)
	}

	calls := &atomic.Int32{}
	s.OnRecords(fakeRecords{calls: calls})

	if code, body := get("/patrol/api/record/delivery/1"); code != http.StatusOK || !strings.Contains(body, `"fields":[{"name":"id","type":"INTEGER","value":1}]`) {
		t.Errorf("delivery 1: %d %s", code, body)
	}

	for path, want := range map[string]int{"/patrol/api/record/delivery/2": http.StatusNotFound, "/patrol/api/record/Delivery/1": http.StatusBadRequest,
		"/patrol/api/record/a%3Bb/1": http.StatusBadRequest, "/patrol/api/record/delivery/" + strings.Repeat("9", maxRecordID+1): http.StatusBadRequest} {
		if code, _ := get(path); code != want {
			t.Errorf("%s: %d, want %d", path, code, want)
		}
	}

	s.OnDashboard(func(Want) Dashboard { return Dashboard{} }, nil)
	calls.Store(0)

	if code, _ := get("/patrol/api/board"); code != http.StatusOK || calls.Load() != 0 {
		t.Errorf("board: %d with %d record reads, want none", code, calls.Load())
	}
}

// fakeJobRuns answers every job with one run whose id is the `before` it was asked below.
type fakeJobRuns struct{}

func (fakeJobRuns) JobRuns(_ context.Context, job string, before int64) (*jobrun.Page, error) {
	return &jobrun.Page{Runs: []jobrun.Run{{ID: before, Job: job}}, Total: 7}, nil
}

func TestJobRunsRoute(t *testing.T) {
	t.Parallel()

	s := seeded(t)

	const ok = "/patrol/api/job-runs?job=security/govulncheck&before=9"

	if w := do(t, s, http.MethodGet, ok, defaultAddr, "", nil); w.Code != http.StatusServiceUnavailable {
		t.Errorf("no source: %d, want 503", w.Code)
	}

	s.OnJobRuns(fakeJobRuns{})

	w := do(t, s, http.MethodGet, ok, defaultAddr, "", nil)
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" ||
		!strings.Contains(w.Body.String(), `"runs":[{"id":9,"job":"security/govulncheck"`) || !strings.Contains(w.Body.String(), `"total":7`) {
		t.Errorf("page: %d %v %s", w.Code, w.Header(), w.Body.String())
	}

	for path, want := range map[string]int{
		"/patrol/api/job-runs?job=items":                                            http.StatusOK,
		"/patrol/api/job-runs":                                                      http.StatusBadRequest,
		"/patrol/api/job-runs?job=Items":                                            http.StatusBadRequest,
		"/patrol/api/job-runs?job=a%3Bb":                                            http.StatusBadRequest,
		"/patrol/api/job-runs?job=" + strings.Repeat("a", maxJobName+1):             http.StatusBadRequest,
		"/patrol/api/job-runs?job=items&before=-1":                                  http.StatusBadRequest,
		"/patrol/api/job-runs?job=items&before=x":                                   http.StatusBadRequest,
		"/patrol/api/job-runs?job=" + strings.Repeat("a", maxJobName) + "&before=0": http.StatusOK,
	} {
		if w := do(t, s, http.MethodGet, path, defaultAddr, "", nil); w.Code != want {
			t.Errorf("%s: %d, want %d", path, w.Code, want)
		}
	}
}

// fakeCheckRuns answers every check with one attempt whose id is the `before` it was asked below.
type fakeCheckRuns struct{}

func (fakeCheckRuns) CheckRuns(_ context.Context, _ string, before int64) (*CheckRunPage, error) {
	return &CheckRunPage{Runs: []CheckRun{{ID: before, State: "down", Output: "refused", Changed: true}}, Total: 3}, nil
}

func TestCheckRunsRoute(t *testing.T) {
	t.Parallel()

	s := seeded(t)

	const ok = "/patrol/api/check-runs?check=work-net&before=9"

	if w := do(t, s, http.MethodGet, ok, defaultAddr, "", nil); w.Code != http.StatusServiceUnavailable {
		t.Errorf("no source: %d, want 503", w.Code)
	}

	s.OnCheckRuns(fakeCheckRuns{})

	w := do(t, s, http.MethodGet, ok, defaultAddr, "", nil)
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" ||
		!strings.Contains(w.Body.String(), `"runs":[{"id":9,"at":0,"state":"down","ok":false,"output":"refused","changed":true}]`) ||
		!strings.Contains(w.Body.String(), `"total":3`) {
		t.Errorf("page: %d %v %s", w.Code, w.Header(), w.Body.String())
	}

	for path, want := range map[string]int{
		"/patrol/api/check-runs":                                            http.StatusBadRequest,
		"/patrol/api/check-runs?check=Internet":                             http.StatusBadRequest,
		"/patrol/api/check-runs?check=" + strings.Repeat("a", maxJobName+1): http.StatusBadRequest,
		"/patrol/api/check-runs?check=internet&before=-1":                   http.StatusBadRequest,
		"/patrol/api/check-runs?check=internet&before=x":                    http.StatusBadRequest,
		"/patrol/api/check-runs?check=internet":                             http.StatusOK,
	} {
		if w := do(t, s, http.MethodGet, path, defaultAddr, "", nil); w.Code != want {
			t.Errorf("%s: %d, want %d", path, w.Code, want)
		}
	}
}

// fakeTables serves the table delivery and echoes the before it was asked for.
type fakeTables struct{}

func (fakeTables) Tables(context.Context) ([]TableInfo, error) {
	return []TableInfo{{Table: "delivery", Owner: "bus", Rows: 2, Bytes: 4096}}, nil
}

func (fakeTables) TableRows(_ context.Context, table, before string) (*TablePage, error) {
	if table != "delivery" {
		return nil, fmt.Errorf("%w: %s", ErrNoRecord, table)
	}

	return &TablePage{Rows: []TableRow{{ID: "before-" + before, Refs: []RecordRef{{Table: "event", Column: "seq", ID: "4"}}}}, Total: 2}, nil
}

func TestTablesRoutes(t *testing.T) {
	t.Parallel()

	s := seeded(t)
	get := func(path string) (int, string) {
		w := do(t, s, http.MethodGet, path, defaultAddr, "", nil)

		return w.Code, w.Body.String()
	}

	for _, path := range []string{"/patrol/api/tables", "/patrol/api/tables/delivery"} {
		if code, _ := get(path); code != http.StatusServiceUnavailable {
			t.Errorf("%s with no source: %d, want 503", path, code)
		}
	}

	s.OnTables(fakeTables{})

	if code, body := get("/patrol/api/tables"); code != http.StatusOK || !strings.Contains(body, `"table":"delivery","owner":"bus","rows":2,"bytes":4096`) {
		t.Errorf("tables: %d %s", code, body)
	}

	code, body := get("/patrol/api/tables/delivery?before=9")
	if code != http.StatusOK || !strings.Contains(body, `"id":"before-9"`) || !strings.Contains(body, `"total":2`) {
		t.Errorf("rows: %d %s", code, body)
	}

	long := "/patrol/api/tables/delivery?before=" + strings.Repeat("9", maxRecordID+1)

	for path, want := range map[string]int{
		"/patrol/api/tables/nope":     http.StatusNotFound,
		"/patrol/api/tables/Delivery": http.StatusBadRequest,
		"/patrol/api/tables/a%3Bb":    http.StatusBadRequest,
		long:                          http.StatusBadRequest,
	} {
		if code, _ := get(path); code != want {
			t.Errorf("%s: %d, want %d", path, code, want)
		}
	}
}

func TestSubscriptionsJSON(t *testing.T) {
	t.Parallel()

	get := func(s *Server) (int, string) {
		w := httptest.NewRecorder()
		s.subscriptionsJSON(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/patrol/api/subscriptions", nil))

		return w.Code, w.Body.String()
	}

	s := seeded(t)

	if code, _ := get(s); code != http.StatusServiceUnavailable {
		t.Errorf("no source: %d, want 503", code)
	}

	s.OnSubscriptions(fakeSubscriptions{})

	if code, body := get(s); code != http.StatusOK || !strings.Contains(body, `"subscriber":"steward"`) {
		t.Errorf("subscriptions: %d %s", code, body)
	}
}

func TestDeliveriesJSONReadsFilter(t *testing.T) {
	t.Parallel()

	s := seeded(t)
	s.OnDeliveries(fakeDeliveries{})

	get := func(query string) (int, string) {
		w := httptest.NewRecorder()
		s.deliveriesJSON(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/patrol/api/deliveries?"+query, nil))

		return w.Code, w.Body.String()
	}

	code, body := get("member=bob&kind=action&state=failed&settled=true")
	for _, want := range []string{`"recipient":"bob"`, `"kind":"action"`, `"state":"failed"`, `"body":"true"`} {
		if code != http.StatusOK || !strings.Contains(body, want) {
			t.Errorf("filter: %d %s, want %s", code, body, want)
		}
	}

	if code, body = get("recipient=bob"); code != http.StatusOK || !strings.Contains(body, `"recipient":"bob"`) {
		t.Errorf("recipient alias: %d %s", code, body)
	}

	for _, bad := range []string{"kind=A", "kind=a-b", "state=x%20y", "settled=maybe", "member=a:b"} {
		if code, _ = get(bad); code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", bad, code)
		}
	}
}

// listDeliveries serves its rows narrowed as the dump does.
type listDeliveries []DeliveryRow

func (l listDeliveries) Deliveries(_ context.Context, f DeliveryFilter) ([]DeliveryRow, error) {
	return filterDeliveries(l, f), nil
}

type listSubscriptions []SubscriptionRow

func (l listSubscriptions) Subscriptions(context.Context) ([]SubscriptionRow, error) { return l, nil }

// getWindow reads a window route into out and says its status.
func getWindow(t *testing.T, h http.HandlerFunc, path string, out any) int {
	t.Helper()

	w := httptest.NewRecorder()
	h(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))

	_ = json.Unmarshal(w.Body.Bytes(), out)

	return w.Code
}

// fixtureDeliveries and fixtureSubscriptions are the rows the window tests seed, several windows long.
const (
	fixtureDeliveries    = 40
	fixtureSubscriptions = 35
)

// windowDeliveries are fixtureDeliveries deliveries, each fifth stuck and failed, and one running step.
func windowDeliveries() listDeliveries {
	rows := make(listDeliveries, 0, fixtureDeliveries+1)

	for id := int64(1); id <= fixtureDeliveries; id++ {
		d := DeliveryRow{ID: id, Source: sourceDelivery, At: 1000 + id, Member: "steward", Recipient: "steward", Kind: "message",
			State: "queued", Transport: transportQueued, Attempts: int(id % 2)}
		if id%5 == 0 {
			d.State, d.Transport, d.Kind, d.Stuck = "failed", "failed", "action", true
		}

		rows = append(rows, d)
	}

	return append(rows, DeliveryRow{ID: 1, Source: sourceStep, At: 2000, Member: "coder", State: "running"})
}

const deliveriesPath = "/patrol/api/deliveries/window?settled=true&runs=true"

func TestDeliveriesWindow(t *testing.T) {
	t.Parallel()

	rows := windowDeliveries()
	s := seeded(t)
	s.OnDeliveries(rows)

	var p DeliveryPage

	if code := getWindow(t, s.deliveryWindowJSON, deliveriesPath, &p); code != http.StatusOK || len(p.Entries) != DefaultLimits().Window ||
		p.Total != len(rows) || p.Window != DefaultLimits().Window || p.Before == "" {
		t.Fatalf("newest window: %d, %d entries of %d, window %d, before %q", code, len(p.Entries), p.Total, p.Window, p.Before)
	}

	want := DeliveryCounts{Stuck: 8, Failed: 8, Retrying: 16, Open: 33, Settled: 8}
	if p.Entries[0].Source != sourceStep || p.Entries[1].ID != fixtureDeliveries || p.Counts != want {
		t.Errorf("window starts with %s %d then %d, counts %+v, want the newest row first and %+v over the whole list",
			p.Entries[0].Source, p.Entries[0].ID, p.Entries[1].ID, p.Counts, want)
	}
}

func TestDeliveriesWindowNextPage(t *testing.T) {
	t.Parallel()

	rows := windowDeliveries()
	s := seeded(t)
	s.OnDeliveries(rows)

	var first, next DeliveryPage

	getWindow(t, s.deliveryWindowJSON, deliveriesPath, &first)
	getWindow(t, s.deliveryWindowJSON, deliveriesPath+"&before="+url.QueryEscape(first.Before), &next)

	if len(next.Entries) != DefaultLimits().Window || next.Before == "" || next.Entries[0].At >= first.Entries[DefaultLimits().Window-1].At {
		t.Errorf("next page %d entries, before %q, want the %d older rows with more below", len(next.Entries), next.Before, DefaultLimits().Window)
	}
}

func TestDeliveriesWindowFilters(t *testing.T) {
	t.Parallel()

	s := seeded(t)
	s.OnDeliveries(windowDeliveries())

	for query, total := range map[string]int{
		"kind=action&state=failed&settled=true": 8,
		"member=coder&settled=true&runs=true":   1,
		"settled=true":                          fixtureDeliveries,
	} {
		var p DeliveryPage

		if code := getWindow(t, s.deliveryWindowJSON, "/patrol/api/deliveries/window?"+query, &p); code != http.StatusOK || p.Total != total {
			t.Errorf("%s: %d, total %d, want %d", query, code, p.Total, total)
		}
	}

	if code := getWindow(t, s.deliveryWindowJSON, "/patrol/api/deliveries/window?before=x", &DeliveryPage{}); code != http.StatusBadRequest {
		t.Errorf("before=x: %d, want 400", code)
	}
}

// windowSubscriptions are fixtureSubscriptions subscriptions, each tenth failed and each seventh fired.
func windowSubscriptions() listSubscriptions {
	rows := make(listSubscriptions, 0, fixtureSubscriptions)

	for id := int64(1); id <= fixtureSubscriptions; id++ {
		state := "open"
		if id%10 == 0 {
			state = "failed"
		} else if id%7 == 0 {
			state = "fired"
		}

		rows = append(rows, SubscriptionRow{ID: id, State: state})
	}

	return rows
}

func TestSubscriptionsWindow(t *testing.T) {
	t.Parallel()

	rows := windowSubscriptions()
	s := seeded(t)
	s.OnSubscriptions(rows)

	const path = "/patrol/api/subscriptions/window"

	var p, next SubscriptionPage

	if code := getWindow(t, s.subscriptionWindowJSON, path, &p); code != http.StatusOK || len(p.Entries) != DefaultLimits().Window ||
		p.Total != len(rows) || p.Entries[0].ID != int64(len(rows)) {
		t.Fatalf("newest window: %d, %d entries of %d, first %d", code, len(p.Entries), p.Total, p.Entries[0].ID)
	}

	if want := (SubscriptionCounts{Failed: 3, Open: 27, Closed: 5}); p.Counts != want {
		t.Errorf("counts %+v, want %+v over the whole list", p.Counts, want)
	}

	getWindow(t, s.subscriptionWindowJSON, path+"?before="+url.QueryEscape(p.Before), &next)

	if len(next.Entries) != DefaultLimits().Window || next.Entries[0].ID != fixtureSubscriptions-int64(DefaultLimits().Window) || next.Before == "" {
		t.Errorf("next page %d entries from %d, before %q, want the next %d ids with more below",
			len(next.Entries), next.Entries[0].ID, next.Before, DefaultLimits().Window)
	}

	if code := getWindow(t, s.subscriptionWindowJSON, path+"?before=x", &next); code != http.StatusBadRequest {
		t.Errorf("a bad cursor: %d, want 400", code)
	}
}

func TestJournalAfter(t *testing.T) {
	t.Parallel()

	events := make([]journal.Event, 0, 120)
	for seq := int64(1); seq <= 120; seq++ {
		events = append(events, journal.Event{Seq: seq})
	}

	for query, want := range map[string][2]int64{
		"":                           {121 - int64(DefaultLimits().Window), 120},
		"after=89&before=111":        {111 - int64(DefaultLimits().Window), 110},
		"after=9&before=111&limit=5": {106, 110},
	} {
		parsed, ok := journalQuery(testMan, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/patrol/api/journal?"+query, nil), DefaultLimits().Window)
		if !ok {
			t.Fatalf("%q is no journal query", query)
		}

		got := filterJournal(events, parsed, nil)
		if len(got) == 0 || got[0].Seq != want[0] || got[len(got)-1].Seq != want[1] {
			t.Errorf("%q: %d events, want %d to %d", query, len(got), want[0], want[1])
		}
	}

	if _, ok := journalQuery(testMan, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/patrol/api/journal?after=-1", nil), DefaultLimits().Window); ok {
		t.Error("after=-1 is a journal query")
	}
}

func TestDeliveriesJSONReadsRuns(t *testing.T) {
	t.Parallel()

	s := seeded(t)
	s.OnDeliveries(fakeDeliveries{})

	get := func(query string) (int, string) {
		w := httptest.NewRecorder()
		s.deliveriesJSON(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/patrol/api/deliveries?"+query, nil))

		return w.Code, w.Body.String()
	}

	for query, want := range map[string]string{"": `"log":"false"`, "runs=true": `"log":"true"`, "runs=false": `"log":"false"`} {
		if code, body := get(query); code != http.StatusOK || !strings.Contains(body, want) {
			t.Errorf("%q: %d %s, want %s", query, code, body, want)
		}
	}

	if code, _ := get("runs=maybe"); code != http.StatusBadRequest {
		t.Errorf("runs=maybe: %d, want 400", code)
	}
}

func TestDeliveriesEndpoint(t *testing.T) {
	t.Parallel()

	get := func(s *Server, query string) (int, string) {
		w := httptest.NewRecorder()
		s.deliveriesJSON(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/patrol/api/deliveries?"+query, nil))

		return w.Code, w.Body.String()
	}

	s := seeded(t)

	if code, _ := get(s, ""); code != http.StatusServiceUnavailable {
		t.Errorf("no source: %d, want 503", code)
	}

	s.OnDeliveries(fakeDeliveries{})

	for query, want := range map[string]string{"recipient=KEY-1": `"recipient":"KEY-1"`, "": `"recipient":""`} {
		if code, body := get(s, query); code != http.StatusOK || !strings.Contains(body, want) {
			t.Errorf("%q: %d %s, want %s", query, code, body, want)
		}
	}

	for _, bad := range []string{"recipient=a*", "recipient=-x", "recipient=a:b", "recipient=a%5Bb"} {
		if code, _ := get(s, bad); code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", bad, code)
		}
	}
}

func TestStreamSendsEventsAfterTheSeq(t *testing.T) {
	t.Parallel()

	s := seeded(t)
	s.OnDashboard(func(Want) Dashboard { return Dashboard{} }, nil)
	s.OnJournal(fakeJournal{{Seq: 4, Kind: tracker.EventStarted, Payload: json.RawMessage(`{}`)},
		{Seq: 5, Kind: tracker.EventEnded, Payload: json.RawMessage(`{}`)}})

	stream := func(lastID string) string {
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()

		req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/patrol/api/stream", nil)
		if lastID != "" {
			req.Header.Set("Last-Event-ID", lastID)
		}

		w := httptest.NewRecorder()
		s.stream(w, req)

		return w.Body.String()
	}

	if got := stream(""); strings.Contains(got, "event: event") {
		t.Errorf("a fresh page replayed the journal:\n%s", got)
	}

	got := stream("4")
	if strings.Contains(got, "id: 4\n") || !strings.Contains(got, "id: 5\nevent: event\ndata: {\"seq\":5") {
		t.Errorf("a reconnect after 4 did not get only 5:\n%s", got)
	}
}

func TestBoardControlsMatchRegistry(t *testing.T) {
	t.Parallel()

	var d Dashboard

	(&Server{roles: testRoles}).fill(t.Context(), &d, nil)

	want := testRoles.ControlList()
	if len(d.Controls) != len(want) || len(want) == 0 {
		t.Fatalf("board has %d controls, registry %d", len(d.Controls), len(want))
	}

	for k := range want {
		row := d.Controls[k]
		if row.Name != want[k].Name || row.Line != want[k].Line() || row.Does != want[k].Does ||
			!slices.Equal(row.Who, want[k].Who) || row.Page == nil || row.Who == nil {
			t.Errorf("control %d = %+v, want %+v", k, row, want[k])
		}
	}
}

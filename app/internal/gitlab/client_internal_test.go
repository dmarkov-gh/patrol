package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/secret"
)

func TestShipReviewers(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		developers []string
		reviewers  []string
		want       []string
	}{
		{"reviewers set", []string{"a", "b", "c"}, []string{"a", "b"}, []string{"a", "b"}},
		{"reviewers empty takes developers", []string{"a", "b", "c"}, nil, []string{"a", "b", "c"}},
		{"both empty", nil, nil, nil},
	} {
		c := &Client{cfg: &Config{Team: Team{Developers: tc.developers, Reviewers: tc.reviewers}}}

		if got := c.ShipReviewers(); !slices.Equal(got, tc.want) {
			t.Errorf("%s: ShipReviewers() = %v, want %v", tc.name, got, tc.want)
		}
	}

	var none *Client

	if got := none.ShipReviewers(); got != nil || none.Developers() == nil {
		t.Errorf("nil client: reviewers %v, developers %v", got, none.Developers())
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func rebaseWait(t *testing.T, limit int, bodies ...string) (head string, polls int, err error) {
	t.Helper()

	calls := 0

	rt := roundTrip(func(*http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()
		_, _ = rec.WriteString(bodies[min(calls, len(bodies)-1)])
		calls++

		return rec.Result(), nil
	})

	c := NewWithHTTP(&Config{Host: "gl.test", TokenCommand: []string{"echo", "t"}}, &http.Client{Transport: rt})
	got, err := c.RebaseWait(t.Context(), "https://gl.test/g/x/-/merge_requests/1", "old", "", time.Millisecond, limit)

	return got, calls, err
}

// The poll ends on a moved head, or on a rebase that ran and left the head, and never trusts a stale merge error.
func TestRebaseWait(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		limit  int
		bodies []string
		want   string
		calls  int // 0: not checked
		err    error
	}{
		{"moved head", 5, []string{`{"sha":"old"}`, `{"sha":"old","rebase_in_progress":true}`, `{"sha":"new","merge_error":"stale"}`}, "", 3, nil},
		{"failed rebase", 5, []string{`{"sha":"old","rebase_in_progress":true}`, `{"sha":"old","merge_error":"conflicts"}`}, "conflicts", 0, nil},
		{"silent failure", 5, []string{`{"sha":"old","rebase_in_progress":true}`, `{"sha":"old"}`}, "GitLab did not rebase", 0, nil},
		{"fast failure", 5, []string{`{"sha":"old","merge_error":"conflicts"}`}, "conflicts", 1, nil},
		{"unchanged head", 3, []string{`{"sha":"old"}`}, "", 3, ErrRebaseTimeout},
	} {
		got, calls, err := rebaseWait(t, tc.limit, tc.bodies...)
		if !errors.Is(err, tc.err) || got != tc.want || tc.calls != 0 && calls != tc.calls {
			t.Fatalf("%s: %q, %v after %d calls", tc.name, got, err, calls)
		}
	}
}

const testMR = "https://gl.test/acme/core/-/merge_requests/7"

func TestReadyKeepsReviewers(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, current string
		add           []int
		want          string // "": no reviewer_ids key
	}{
		{"adds to current", `[{"id":7}]`, []int{5}, "[7,5]"},
		{"adds to none", `[]`, []int{5}, "[5]"},
		{"nil keeps current", `[{"id":7}]`, nil, ""},
		{"already there", `[{"id":5},{"id":7}]`, []int{5}, ""},
		{"none and nil", `[]`, nil, ""},
	} {
		var put map[string]json.RawMessage

		rt := roundTrip(func(r *http.Request) (*http.Response, error) {
			if r.Method == http.MethodPut {
				if err := json.NewDecoder(r.Body).Decode(&put); err != nil {
					t.Error(err)
				}
			}

			rec := httptest.NewRecorder()
			_, _ = rec.WriteString(`{"title":"Draft: t","reviewers":` + tc.current + `}`)

			return rec.Result(), nil
		})

		c := NewWithHTTP(&Config{Host: "gl.test", TokenCommand: []string{"echo", "t"}}, &http.Client{Transport: rt})
		if err := c.Ready(t.Context(), testMR, tc.add); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}

		if got := string(put["reviewer_ids"]); got != tc.want || string(put["title"]) != `"t"` {
			t.Errorf("%s: reviewer_ids %q, want %q; title %s", tc.name, got, tc.want, put["title"])
		}
	}
}

func TestSetDraftAndReviewers(t *testing.T) {
	t.Parallel()

	var title, put string

	rt := roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodPut {
			b, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
			}

			put = string(b)
		}

		rec := httptest.NewRecorder()
		_, _ = rec.WriteString(`{"title":"` + title + `"}`)

		return rec.Result(), nil
	})

	c := NewWithHTTP(&Config{Host: "gl.test", TokenCommand: []string{"echo", "t"}}, &http.Client{Transport: rt})

	for _, tc := range []struct {
		title string
		draft bool
		want  string
	}{
		{"t", true, `{"title":"Draft: t"}`},
		{"Draft: t", true, `{"title":"Draft: t"}`},
		{"Draft: t", false, `{"title":"t"}`},
	} {
		title = tc.title
		if err := c.SetDraft(t.Context(), testMR, tc.draft); err != nil || put != tc.want {
			t.Errorf("SetDraft(%q, %v): PUT %s, %v", tc.title, tc.draft, put, err)
		}
	}

	for _, tc := range []struct {
		ids  []int
		want string
	}{
		{nil, `{"reviewer_ids":[]}`},
		{[]int{5, 7}, `{"reviewer_ids":[5,7]}`},
	} {
		if err := c.SetReviewers(t.Context(), testMR, tc.ids); err != nil || strings.TrimSpace(put) != tc.want {
			t.Errorf("SetReviewers(%v): PUT %s, %v", tc.ids, put, err)
		}
	}
}

func TestSendTimeoutErrorShort(t *testing.T) {
	t.Parallel()

	srv := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer srv.Close()

	h := srv.Client()
	h.Timeout = 50 * time.Millisecond

	c := NewWithHTTP(&Config{Host: srv.Listener.Addr().String(), TokenCommand: []string{"echo", "t"}}, h)

	_, err := c.MR(t.Context(), testMR)
	if err == nil {
		t.Fatal("no error")
	}

	text := err.Error()
	if strings.Contains(text, "?include_") || strings.Contains(text, "https://") || strings.Count(text, "merge_requests/7") != 1 {
		t.Errorf("error repeats the request: %q", text)
	}

	if !strings.Contains(text, "deadline exceeded") {
		t.Errorf("error lost its cause: %q", text)
	}

	var ne net.Error
	if !errors.As(err, &ne) || !ne.Timeout() {
		t.Errorf("no timeout net.Error in %v", err)
	}
}

func TestStatusErrorPathWithoutQuery(t *testing.T) {
	t.Parallel()

	rt := roundTrip(func(*http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()
		rec.WriteHeader(http.StatusInternalServerError)
		_, _ = rec.WriteString("boom")

		return rec.Result(), nil
	})

	c := NewWithHTTP(&Config{Host: "gl.test", TokenCommand: []string{"echo", "t"}}, &http.Client{Transport: rt})

	_, err := c.MR(t.Context(), testMR)
	if !errors.Is(err, ErrStatus) {
		t.Fatalf("err %v is not ErrStatus", err)
	}

	text := err.Error()
	if strings.Contains(text, "?") || !strings.Contains(text, "GET projects/acme%2Fcore/merge_requests/7: 500") || !strings.Contains(text, "boom") {
		t.Errorf("error %q", text)
	}
}

// retryClient answers with codes in turn, the last one repeating, and records the pauses instead of taking them.
func retryClient(codes ...int) (c *Client, calls *int, pauses *[]time.Duration) {
	calls, pauses = new(int), new([]time.Duration)

	rt := roundTrip(func(*http.Request) (*http.Response, error) {
		code := codes[min(*calls, len(codes)-1)]
		*calls++

		rec := httptest.NewRecorder()
		if code == http.StatusTooManyRequests || code == http.StatusServiceUnavailable {
			rec.Header().Set("Retry-After", "7")
		}

		rec.WriteHeader(code)
		_, _ = rec.WriteString(`{"username":"me"}`)

		return rec.Result(), nil
	})

	c = NewWithHTTP(&Config{Host: "gl.test", TokenCommand: []string{"echo", "t"}}, &http.Client{Transport: rt})
	if t, ok := c.http.Transport.(*retryTransport); ok {
		t.wait = func(_ context.Context, d time.Duration) error {
			*pauses = append(*pauses, d)

			return nil
		}
	}

	return c, calls, pauses
}

func TestRetryTransportGET503(t *testing.T) {
	t.Parallel()

	c, calls, _ := retryClient(http.StatusServiceUnavailable, http.StatusOK)

	got, err := c.CurrentUser(t.Context())
	if err != nil || got != "me" || *calls != 2 {
		t.Fatalf("got %q, %v after %d calls", got, err, *calls)
	}
}

func TestRetryTransportRetryAfter(t *testing.T) {
	t.Parallel()

	for _, code := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		c, calls, pauses := retryClient(code)

		_, userErr := c.CurrentUser(t.Context())
		_, traceErr := c.Trace(t.Context(), 1, 2)

		for _, err := range []error{userErr, traceErr} {
			se, ok := errors.AsType[StatusError](err)
			if !ok || !errors.Is(err, ErrStatus) || se.Code != code || se.RetryAfter != 7*time.Second {
				t.Fatalf("%d: err = %#v", code, err)
			}
		}

		if want := slices.Repeat([]time.Duration{7 * time.Second}, 4); *calls != 6 || !slices.Equal(*pauses, want) {
			t.Fatalf("%d: %d calls, pauses %v", code, *calls, *pauses)
		}
	}
}

func TestRetryTransportPOSTNotRetried(t *testing.T) {
	t.Parallel()

	c, calls, _ := retryClient(http.StatusServiceUnavailable)

	if err := c.RetryJob(t.Context(), 1, 2); !errors.Is(err, ErrStatus) || *calls != 1 {
		t.Fatalf("%v after %d calls", err, *calls)
	}
}

func TestTokenCommandTimeout(t *testing.T) {
	t.Parallel()

	c := New(&Config{Host: "gl.test", TokenCommand: []string{"sleep", "30"}, Timeout: time.Minute})
	c.tokenTimeout = 100 * time.Millisecond

	if _, err := c.CurrentUser(t.Context()); !errors.Is(err, secret.ErrTimeout) {
		t.Fatalf("err = %v", err)
	}

	if !c.tokenMu.TryLock() {
		t.Fatal("tokenMu still held")
	}

	c.tokenMu.Unlock()
}

// MyMRsFor asks for every state with the escaped key and keeps only the key's own branches.
func TestMyMRsFor(t *testing.T) {
	t.Parallel()

	rt := roundTrip(func(r *http.Request) (*http.Response, error) {
		if q := r.URL.Query(); q.Get("state") != "all" || q.Get("search") != "A B-1" || q.Get("scope") != "created_by_me" {
			t.Errorf("query %q", r.URL.RawQuery)
		}

		rec := httptest.NewRecorder()
		_, _ = rec.WriteString(`[{"source_branch":"A B-1"},{"source_branch":"A B-1-x"},{"source_branch":"A B-10-x"},{"source_branch":"other"}]`)

		return rec.Result(), nil
	})

	c := NewWithHTTP(&Config{Host: "gl.test", TokenCommand: []string{"echo", "t"}}, &http.Client{Transport: rt})

	got, err := c.MyMRsFor(t.Context(), "A B-1")
	if err != nil || len(got) != 2 || got[0].SourceBranch != "A B-1" || got[1].SourceBranch != "A B-1-x" {
		t.Errorf("%+v, %v", got, err)
	}
}

func TestProjectOfRemote(t *testing.T) {
	t.Parallel()

	c := New(&Config{Host: "gl.test"})

	for remote, want := range map[string]string{
		"git@gl.test:grp/sub/proj.git":        "grp/sub/proj",
		"ssh://git@gl.test:2222/grp/proj.git": "grp/proj",
		"https://GL.test/grp/proj.git":        "grp/proj",
		"https://gl.test/grp/proj":            "grp/proj",
		"git@other.test:grp/proj.git":         "",
		"https://other.test/grp/proj.git":     "",
		"/home/me/repos/proj":                 "",
		"":                                    "",
	} {
		got, ok := c.ProjectOfRemote(remote)
		if got != want || ok != (want != "") {
			t.Errorf("ProjectOfRemote(%q) = %q, %v, want %q", remote, got, ok, want)
		}
	}
}

func TestMergeMethod(t *testing.T) {
	t.Parallel()

	var path string

	status := http.StatusOK
	rt := roundTrip(func(r *http.Request) (*http.Response, error) {
		path = r.URL.EscapedPath()
		rec := httptest.NewRecorder()
		rec.WriteHeader(status)
		_, _ = rec.WriteString(`{"id":5,"merge_method":"ff"}`)

		return rec.Result(), nil
	})

	c := NewWithHTTP(&Config{Host: "gl.test", TokenCommand: []string{"echo", "t"}}, &http.Client{Transport: rt})

	got, err := c.MergeMethod(t.Context(), "grp/sub/proj")
	if err != nil || got != "ff" || path != "/api/v4/projects/grp%2Fsub%2Fproj" {
		t.Fatalf("got %q, %v at %s", got, err, path)
	}

	status = http.StatusForbidden

	if _, err = c.MergeMethod(t.Context(), "grp/proj"); err == nil {
		t.Error("a 403 reply returned no error")
	}
}

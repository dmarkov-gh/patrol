package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"patrol/internal/features"
)

const secretCommand = "make deploy-demo"

// stubCalls answers one call and keeps the last filter.
type stubCalls struct{ got CallFilter }

func (c *stubCalls) Calls(_ context.Context, f *CallFilter, before string, window int) (*CallPage, error) {
	if _, _, err := ParseCallCursor(before); err != nil {
		return nil, err
	}

	c.got = *f

	return &CallPage{Entries: []CallRow{{ID: 1, At: 100, Who: "coder", Kind: "other", Command: secretCommand, Status: "ok"}}, Total: 1, Window: window,
		Kinds: []string{"other"}, Statuses: []string{"ok"}}, nil
}

func TestCallsRoute(t *testing.T) {
	t.Parallel()

	const path = "/patrol/api/calls"

	calls := &stubCalls{}
	s := tailnetSeeded(t)
	s.OnCalls(calls)

	checkCallsAnswer(t, "loopback", onEntry(t, s, features.EntryLoopback, http.MethodGet, path), false)
	checkCallsAnswer(t, "tailnet", onEntry(t, s, features.EntryTailnet, http.MethodGet, path), true)
	checkCallsAnswer(t, "bare=1", onEntry(t, s, features.EntryLoopback, http.MethodGet, path+"?bare=1"), true)
	checkCallsAnswer(t, "tailnet, bare=0", onEntry(t, s, features.EntryTailnet, http.MethodGet, path+"?bare=0"), true)

	v := viewed(t)
	v.OnCalls(calls)

	h := v.ViewHandler()
	checkCallsAnswer(t, "read-only view", onHost(t, v, h, http.MethodGet, viewAddr, path, openView(t, v, h)), true)

	query := "?session=item:7:coder:1&agent=coder&task=DEMO-1&item=7&kind=git&target=lanes/i7%23a&status=ok&from=5&to=9&before=100:1"
	want := CallFilter{Session: "item:7:coder:1", Agent: "coder", Task: "DEMO-1", Item: 7, Kind: "git", Target: "lanes/i7#a", Status: "ok", From: 5, To: 9}

	if w := onEntry(t, s, features.EntryLoopback, http.MethodGet, path+query); w.Code != http.StatusOK || calls.got != want {
		t.Errorf("%d, filter %+v, want %+v", w.Code, calls.got, want)
	}

	for _, bad := range []string{"task=x%20y", "item=x", "kind=a%20b", "status=a%20b", "agent=a%20b", "session=a%0Ab", "target=a%0Ab", "from=-1", "to=x",
		"before=x", "before=1:0"} {
		if w := onEntry(t, s, features.EntryLoopback, http.MethodGet, path+"?"+bad); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", bad, w.Code)
		}
	}
}

func checkCallsAnswer(t *testing.T, entry string, w *httptest.ResponseRecorder, bare bool) {
	t.Helper()

	var page CallPage
	if err := json.Unmarshal(w.Body.Bytes(), &page); w.Code != http.StatusOK || err != nil {
		t.Fatalf("%s: %d %q, %v", entry, w.Code, w.Body.String(), err)
	}

	if page.Bare != bare || len(page.Entries) != 1 || strings.Contains(w.Body.String(), secretCommand) == bare {
		t.Errorf("%s: %s, want bare %v", entry, w.Body.String(), bare)
	}
}

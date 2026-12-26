package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/features"
)

type (
	// CallRow is one tool call; Kind is empty for a call no kind fits, RunMS nil for one whose run time is not known.
	CallRow struct {
		ID       int64  `json:"id"`
		At       int64  `json:"at"`
		Session  string `json:"session"`
		Who      string `json:"who"`
		Tool     string `json:"tool"`
		Kind     string `json:"kind"`
		Target   string `json:"target"`
		Command  string `json:"command"`
		Status   string `json:"status"`
		RunMS    *int64 `json:"run_ms,omitempty"`
		Item     int64  `json:"item,omitempty"`
		ItemKind string `json:"item_kind,omitempty"`
		Task     string `json:"task,omitempty"`
		// Query is the id of the call's db_query row, 0 for none.
		Query int64 `json:"query,omitempty"`
	}

	// CallPage is the newest Window calls of a filter below a cursor; Total counts all of them, Before is the cursor of
	// the page below, empty on the last. Kinds and Statuses are what a filter takes; Bare says the commands are left out.
	CallPage struct {
		Entries  []CallRow `json:"entries"`
		Total    int       `json:"total"`
		Before   string    `json:"before,omitempty"`
		Window   int       `json:"window"`
		Kinds    []string  `json:"kinds"`
		Statuses []string  `json:"statuses"`
		Bare     bool      `json:"bare,omitempty"`
	}
)

// CallDenied is the status of a call the gate refused; the others are the gate's.
const CallDenied = "denied"

// CallFilter narrows the calls; an empty field takes every call. From and To are unix, To exclusive.
type CallFilter struct {
	Session, Agent, Task, Kind, Target, Status string
	Item, From, To                             int64
}

// Calls is the page of f's newest window calls below the cursor before; empty before is the newest.
type Calls interface {
	Calls(ctx context.Context, f *CallFilter, before string, window int) (*CallPage, error)
}

// ErrCallFilter is a Calls answer for a filter value or a cursor it does not know.
var ErrCallFilter = errors.New("bad calls filter")

func (s *Server) OnCalls(c Calls) { s.calls = c }

// CallCursor is the cursor of the page below the call.
func CallCursor(at, id int64) string {
	return strconv.FormatInt(at, 10) + ":" + strconv.FormatInt(id, 10)
}

// ParseCallCursor splits a CallCursor; zeros for an empty one.
func ParseCallCursor(before string) (at, id int64, err error) {
	if before == "" {
		return 0, 0, nil
	}

	left, right, _ := strings.Cut(before, ":")
	at, aerr := strconv.ParseInt(left, 10, 64)
	id, ierr := strconv.ParseInt(right, 10, 64)

	if aerr != nil || ierr != nil || at < 0 || id <= 0 {
		return 0, 0, fmt.Errorf("%w: cursor %q", ErrCallFilter, before)
	}

	return at, id, nil
}

// callText is a session name or a target.
var callText = regexp.MustCompile(`^[^\x00-\x1f]{1,512}$`)

// callFilter reads a calls query; 400 (false) on a bad one.
func callFilter(w http.ResponseWriter, q url.Values) (*CallFilter, bool) {
	f := &CallFilter{}

	text := func(key string, re *regexp.Regexp, into *string) (ok bool) {
		*into, ok = queryArg(w, q, re, key)

		return ok
	}

	ok := text("session", callText, &f.Session) && text("agent", recipientArg, &f.Agent) && text("task", taskKeyArg, &f.Task) &&
		text("kind", wordArg, &f.Kind) && text("target", callText, &f.Target) && text("status", wordArg, &f.Status)
	if !ok {
		return nil, false
	}

	if f.Item, ok = itemArg(w, q); !ok {
		return nil, false
	}

	return f, timeArg(w, q, "from", &f.From) && timeArg(w, q, "to", &f.To)
}

// timeArg reads the unix time key into into, unset leaves it; 400 (false) on a bad one.
func timeArg(w http.ResponseWriter, q url.Values, key string, into *int64) bool {
	v := q.Get(key)
	if v == "" {
		return true
	}

	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		http.Error(w, "bad "+key, http.StatusBadRequest)

		return false
	}

	*into = n

	return true
}

// callsJSON is a window of the calls, newest first; only the desktop's own entry gets their commands, and not with bare=1.
func (s *Server) callsJSON(w http.ResponseWriter, r *http.Request) {
	if s.calls == nil {
		http.Error(w, errNoDesk.Error(), http.StatusServiceUnavailable)

		return
	}

	q := r.URL.Query()

	f, ok := callFilter(w, q)
	if !ok {
		return
	}

	page, err := s.calls.Calls(r.Context(), f, q.Get("before"), s.limits.Window)

	switch {
	case errors.Is(err, ErrCallFilter):
		http.Error(w, err.Error(), http.StatusBadRequest)

		return
	case err != nil:
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	if entryPointOf(r.Context()) != features.EntryLoopback || q.Get("bare") == "1" {
		page = bareCalls(page)
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	s.writeJSON(w, page)
}

// bareCalls is a copy of page without the commands.
func bareCalls(page *CallPage) *CallPage {
	out := *page
	out.Bare = true
	out.Entries = slices.Clone(page.Entries)

	for i := range out.Entries {
		out.Entries[i].Command = ""
	}

	return &out
}

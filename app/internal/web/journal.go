package web

import (
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/features"
	"patrol/internal/journal"
	"patrol/internal/tracker"
)

const (
	journalMax = 500

	// featureKey is the query parameter and the payload key of a feature's name.
	featureKey = "feature"
	// ofKey is the query parameter of the feature whose items' events are selected.
	ofKey = "of"
)

var (
	agentName   = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	featureName = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	// kindPrefix is a kind prefix of the `kind` parameter's "x.*" entry, with its dot.
	kindPrefix = regexp.MustCompile(`^[a-z][a-z0-9_.-]*\.$`)
)

// journalJSON is a timeline page, oldest first, with each event's deliveries: the newest before `before`, filtered by
// task, item, session, agent, feature, kind and `of` (a feature's items); `chatter=0` drops per-turn events.
func (s *Server) journalJSON(w http.ResponseWriter, r *http.Request) {
	j := s.reads()
	if j == nil {
		http.Error(w, errNoDesk.Error(), http.StatusServiceUnavailable)

		return
	}

	q, ok := journalQuery(s.man, r, s.limits.Window)
	if !ok {
		http.Error(w, "bad journal query", http.StatusBadRequest)

		return
	}

	events, err := j.List(r.Context(), q)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	s.writeJSON(w, events)
}

func journalQuery(man *features.Manifest, r *http.Request, window int) (*journal.Query, bool) {
	v := r.URL.Query()
	q := &journal.Query{Task: v.Get("task"), Session: v.Get("session"), Agent: v.Get("agent"), Newest: true, Deliveries: true}

	if q.Agent != "" && !agentName.MatchString(q.Agent) {
		return nil, false
	}

	item, ok1 := number(v, "item", 0, 0, math.MaxInt64)
	before, ok2 := number(v, "before", 0, 0, math.MaxInt64)
	limit, ok3 := number(v, "limit", int64(window), 1, journalMax)
	after, ok5 := number(v, "after", 0, 0, math.MaxInt64)

	kinds, prefixes, ok4 := splitKinds(v.Get("kind"))

	if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 {
		return nil, false
	}

	q.Item, q.Before, q.After, q.Limit, q.Kinds, q.KindPrefixes = item, before, after, int(limit), kinds, prefixes

	if !featureFilters(man, v, q) {
		return nil, false
	}

	if v.Get("chatter") == "0" {
		q.Skip = journal.Chatter()
	}

	return q, true
}

// featureFilters sets q's Payload from `feature` and ItemKinds from `of`; false for a name that is none.
func featureFilters(man *features.Manifest, v url.Values, q *journal.Query) bool {
	if f := v.Get(featureKey); f != "" {
		if !featureName.MatchString(f) {
			return false
		}

		q.Payload = map[string]string{featureKey: f}
	}

	if of := v.Get(ofKey); of != "" {
		if !featureName.MatchString(of) {
			return false
		}

		for _, k := range tracker.Kinds() {
			if man.OfItem(k) == of {
				q.ItemKinds = append(q.ItemKinds, string(k))
			}
		}
	}

	return true
}

// splitKinds reads the comma-separated kinds as features.EventMatches does; false for a '*' outside an "x.*" entry.
func splitKinds(s string) (kinds, prefixes []string, ok bool) {
	if s == "" {
		return nil, nil, true
	}

	for k := range strings.SplitSeq(s, ",") {
		prefix, wild := strings.CutSuffix(k, "*")

		switch {
		case wild && kindPrefix.MatchString(prefix):
			prefixes = append(prefixes, prefix)
		case strings.Contains(k, "*"):
			return nil, nil, false
		default:
			kinds = append(kinds, k)
		}
	}

	return kinds, prefixes, true
}

var payloadKeyName = regexp.MustCompile(`^[a-z_]+$`)

// filterJournal is journal.List over an oldest-first slice; itemKinds says the kind of each item for q.ItemKinds.
func filterJournal(events []journal.Event, q *journal.Query, itemKinds map[int64]string) []journal.Event {
	out := make([]journal.Event, 0, len(events))

	for i := range events {
		if eventKept(&events[i], q, itemKinds) {
			out = append(out, events[i])
		}
	}

	if q.Limit > 0 && len(out) > q.Limit {
		if q.Newest {
			out = out[len(out)-q.Limit:]
		} else {
			out = out[:q.Limit]
		}
	}

	if !q.Deliveries {
		for i := range out {
			out[i].Deliveries = nil
		}
	}

	return out
}

func eventKept(e *journal.Event, q *journal.Query, itemKinds map[int64]string) bool {
	switch {
	case e.Seq <= q.After,
		q.Before != 0 && e.Seq >= q.Before,
		q.Item != 0 && e.Item != q.Item,
		q.Session != "" && e.Session != q.Session,
		q.Agent != "" && e.Actor != q.Agent,
		slices.Contains(q.Skip, e.Kind):
		return false
	}

	return ownerKept(e, q) && kindKept(e, q, itemKinds) && payloadKept(e.Payload, q.Payload)
}

// ownerKept is whether e is of q's Task or one of its Items; true when q names neither.
func ownerKept(e *journal.Event, q *journal.Query) bool {
	if q.Task == "" && len(q.Items) == 0 {
		return true
	}

	return q.Task != "" && e.Task == q.Task || slices.Contains(q.Items, e.Item)
}

// kindKept is whether e is of one of q's Kinds, KindPrefixes or ItemKinds; true when q names none.
func kindKept(e *journal.Event, q *journal.Query, itemKinds map[int64]string) bool {
	if len(q.Kinds) == 0 && len(q.KindPrefixes) == 0 && len(q.ItemKinds) == 0 {
		return true
	}

	if slices.Contains(q.Kinds, e.Kind) || slices.ContainsFunc(q.KindPrefixes, func(p string) bool { return strings.HasPrefix(e.Kind, p) }) {
		return true
	}

	kind, ok := itemKinds[e.Item]

	return ok && slices.Contains(q.ItemKinds, kind)
}

// payloadKept is whether the payload holds each key of want with its string value; a key outside [a-z_]+ selects none.
func payloadKept(payload json.RawMessage, want map[string]string) bool {
	if len(want) == 0 {
		return true
	}

	var have map[string]any

	_ = json.Unmarshal(payload, &have)

	for key, v := range want {
		if got, ok := have[key].(string); !payloadKeyName.MatchString(key) || !ok || got != v {
			return false
		}
	}

	return true
}

// number is the parameter name as an integer in [lo, hi], def when absent; false when it is not.
func number(v url.Values, name string, def, lo, hi int64) (int64, bool) {
	s := v.Get(name)
	if s == "" {
		return def, true
	}

	n, err := strconv.ParseInt(s, 10, 64)

	return n, err == nil && n >= lo && n <= hi
}

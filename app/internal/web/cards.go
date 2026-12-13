package web

import (
	"net/http"
	"slices"

	"patrol/internal/features"
)

// cardKeys are the board keys each wide card's full page reads, by the card's name.
//
//nolint:goconst // board keys
func cardKeys() map[string][]string {
	return map[string][]string{
		"chats":    {"chats"},
		"progress": {"groups"},
		"research": {"research"},
		"group":    {"groups"},
		"loose":    {"groups", "mrs", "releases", "rollouts"},
		"issues":   {"leaders", "sessions"},
		"garage":   {"causes", "errors", "mechanic_run", "checks", "features", "areas"},
		"engine":   {"features", "checks", "jobs", "other_jobs"},
	}
}

// cardJSON answers a card's full page with the board keys the card reads and nothing else: no core key, no token.
func (s *Server) cardJSON(w http.ResponseWriter, r *http.Request) {
	keys, ok := cardKeys()[r.PathValue("name")]
	if !ok {
		http.NotFound(w, r)

		return
	}

	want := Want(func(key string) bool { return slices.Contains(keys, key) })

	d, ok := s.view(r.Context(), want, []string{features.AllRoutes})
	if !ok {
		http.Error(w, "patrol is not running", http.StatusServiceUnavailable)

		return
	}

	var built boardKeys

	board, err := encode(d)
	if err == nil {
		built, err = s.hub.sectionKeys(r.Context(), board, want)
	}

	if err != nil {
		http.Error(w, "card: "+err.Error(), http.StatusInternalServerError)

		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")

	s.writeJSON(w, built)
}

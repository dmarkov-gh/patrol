package web

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"patrol/internal/features"
)

func TestCardJSON(t *testing.T) {
	t.Parallel()

	s := seeded(t)
	s.OnDashboard(func(Want) Dashboard {
		return Dashboard{State: "idle", Chats: []ChatRow{{Name: "chat-a"}}, Research: []ResearchRow{{Slug: "r"}}}
	}, nil)

	keys := append(dashboardKeys(t), "token")
	sections := make([]features.BoardSection, 0, len(keys))

	for _, key := range keys {
		sections = append(sections, features.BoardSection{Key: key, Routes: []string{features.AllRoutes}})
	}

	s.SetModules(nil, sections)

	w := do(t, s, http.MethodGet, "/patrol/api/card/chats", defaultAddr, "", nil)

	var got map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK {
		t.Fatalf("card %d %v %s", w.Code, err, w.Body)
	}

	if len(got) != 1 || got["chats"] == nil {
		t.Errorf("chats card keys %v, want chats alone", got)
	}

	if w := do(t, s, http.MethodGet, "/patrol/api/card/nope", defaultAddr, "", nil); w.Code != http.StatusNotFound {
		t.Errorf("unknown card: %d", w.Code)
	}
}

func TestCardJSONWithoutPatrol(t *testing.T) {
	t.Parallel()

	if w := do(t, seeded(t), http.MethodGet, "/patrol/api/card/chats", defaultAddr, "", nil); w.Code != http.StatusServiceUnavailable {
		t.Errorf("without patrol: %d", w.Code)
	}
}

func TestCardKeysAreBoardKeys(t *testing.T) {
	t.Parallel()

	board := dashboardKeys(t)

	for name, keys := range cardKeys() {
		for _, key := range keys {
			if !slices.Contains(board, key) {
				t.Errorf("card %s reads %q, which is no board key", name, key)
			}
		}
	}
}

package web

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

func (f *fakeDesk) HealthFigure(_ context.Context, agent, name string) (*HealthFigureDetail, error) {
	if agent != "steward" || name != "own-time-ui" {
		return nil, ErrNoArea
	}

	return &HealthFigureDetail{Figure: HealthFigure{Name: name}, Weeks: []HealthWeek{{N: 1, Items: []HealthItem{{ID: 5}}}}}, nil
}

func TestHealthFigureRoute(t *testing.T) {
	t.Parallel()

	s := seeded(t)
	s.OnDesk(&fakeDesk{})

	w := do(t, s, http.MethodGet, "/patrol/api/area/steward/figure/own-time-ui", defaultAddr, "", nil)

	var got HealthFigureDetail
	if err := json.Unmarshal(w.Body.Bytes(), &got); w.Code != http.StatusOK || err != nil {
		t.Fatalf("figure: %d %v %s", w.Code, err, w.Body.String())
	}

	if got.Figure.Name != "own-time-ui" || len(got.Weeks) != 1 || len(got.Weeks[0].Items) != 1 || got.Weeks[0].Items[0].ID != 5 {
		t.Errorf("figure detail %+v", got)
	}

	for path, want := range map[string]int{"steward/figure/nothing": http.StatusNotFound, "steward/figure/Bad_Name": http.StatusBadRequest,
		"Bad_Name/figure/own-time-ui": http.StatusBadRequest} {
		if code := do(t, s, http.MethodGet, "/patrol/api/area/"+path, defaultAddr, "", nil).Code; code != want {
			t.Errorf("%s: %d, want %d", path, code, want)
		}
	}
}

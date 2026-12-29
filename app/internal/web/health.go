package web

import (
	"context"
	"net/http"

	"patrol/internal/tracker"
)

type (
	// HealthFigureDetail is a leader's figure with its weeks since the first stored day, the last one first, and the
	// expectations on it.
	HealthFigureDetail struct {
		Figure   HealthFigure       `json:"figure"`
		Weeks    []HealthWeek       `json:"weeks"`
		Expected []tracker.Expected `json:"expected,omitempty"`
	}

	// HealthWeek is the figure from From up to To, unix times, over N samples; Gone of them are of deleted items.
	HealthWeek struct {
		From  int64        `json:"from"`
		To    int64        `json:"to"`
		Value string       `json:"value,omitempty"`
		N     int          `json:"n"`
		Gone  int          `json:"gone,omitempty"`
		Items []HealthItem `json:"items,omitempty"`
	}

	// HealthItem is an item of a week with its own value.
	HealthItem struct {
		ID    int64  `json:"id"`
		Title string `json:"title"`
		Value string `json:"value"`
	}
)

// healthFigure serves the weeks of a leader's figure and the items behind them.
func (s *Server) healthFigure(w http.ResponseWriter, r *http.Request) {
	agent, name := r.PathValue("agent"), r.PathValue("name")
	if !areaArg.MatchString(agent) || !areaArg.MatchString(name) {
		http.Error(w, "bad figure", http.StatusBadRequest)

		return
	}

	s.reply(w, r, func(ctx context.Context) (any, error) { return s.desk.HealthFigure(ctx, agent, name) })
}

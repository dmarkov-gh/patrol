//go:build preview

//nolint:mnd,goconst // canned fixture data for the dev page
package db

import (
	"context"

	"patrol/sdk"
)

// Preview is the module's section with a fixture view, as of now, for the page's preview.
func Preview(now int64) []sdk.BoardSection {
	secs := Declaration().Sections
	v := previewQueries(now)
	secs[0].Build = func(context.Context) (any, error) { return v, nil }

	return secs
}

// previewQueries: the ids are those of the db_query records of the web preview.
func previewQueries(now int64) *QueriesView {
	const (
		task    = "DEMO-101"
		chat    = "chat-1"
		rollout = "rollout:pictures:stage:v1.2.3"
		orders  = "orders"
		posters = "pictures"
		planner = "planner"
	)

	return &QueriesView{
		Targets: []TargetView{
			{Name: orders, Way: wayPod, Running: 1, Status: "running", At: now - 40},
			{Name: posters, Way: wayDirect, Running: 1, Status: "running", At: now - 8},
		},
		Open: []OpenView{
			{ID: 3, Target: "stage/" + posters, Who: "user", Until: now + 27*60 + 30},
			{ID: 2, Target: posters, Session: chat, Who: "chat", Until: now + 4*60 + 30},
			{ID: 1, Target: orders, Session: task, Who: planner, Until: now + 2*60 + 30},
		},
		Running: []QueryView{
			{ID: 23, At: now - 8, Target: posters, Who: "chat", Session: chat, Status: "running"},
			{ID: 22, At: now - 40, Target: orders, Who: planner, Session: task, Task: task, Status: "running"},
		},
		Last: []QueryView{
			{ID: 21, Call: 76, At: now - 14*60, Target: orders, Who: planner, Session: task, Task: task,
				Status: "ok", Wait: 900, Run: 1400, Rows: 50},
			{ID: 20, At: now - 3600, Target: posters, Who: "rollout", Session: rollout, Status: "error", Wait: 700, Run: 20},
			{ID: 19, At: now - 2*3600, Target: orders, Who: "chat", Session: chat, Status: "timeout", Wait: 800, Run: 30_000},
			{ID: 18, At: now - 3*3600, Target: orders, Who: planner, Session: task, Task: task, Status: "cancelled", Wait: 600, Run: 12_000},
			{ID: 17, At: now - 4*3600, Target: posters, Who: "user", Status: "refused"},
			{ID: 16, At: now - 86400, Target: orders, Who: "chat", Session: chat, Status: "lost"},
		},
	}
}

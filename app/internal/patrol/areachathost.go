package patrol

import (
	"context"
	"database/sql"
	"time"

	"patrol/internal/area"
	"patrol/internal/areachat"
	"patrol/internal/dashboard"
	"patrol/internal/issueflow"
	"patrol/internal/paths"
	"patrol/internal/preview"
	"patrol/internal/session"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
)

// chatHost is what the area chats read of Patrol.
type chatHost struct{ p *Patrol }

func (h chatHost) Paths() *paths.Paths          { return h.p.paths }
func (h chatHost) Runner() *issueflow.Runner    { return h.p.runner }
func (h chatHost) Tasks() *tasks.Tasks          { return h.p.tasks }
func (h chatHost) Sessions() *session.Sessions  { return h.p.sessions }
func (h chatHost) Previews() *preview.Host      { return h.p.previews }
func (h chatHost) Tracker() *tracker.Store      { return h.p.tracker }
func (h chatHost) Board() *dashboard.Keeper     { return h.p.board }
func (h chatHost) Runs() *area.Runs             { return h.p.areaRuns() }
func (h chatHost) RunsOn(db *sql.DB) *area.Runs { return h.p.areaRunsOn(db) }
func (h chatHost) ReadDB() *sql.DB              { return h.p.readDB() }
func (h chatHost) DB() *sql.DB                  { return h.p.db }
func (h chatHost) Profile(agent string) string  { return h.p.agentProfile(agent) }

func (h chatHost) LimitRejected(ctx context.Context, profile string) (time.Time, bool) {
	return h.p.limitRejected(ctx, profile)
}

func (h chatHost) ChatBrief(ctx context.Context, agent string, run int64) (brief string, ok bool, err error) {
	return h.p.chatBrief(ctx, agent, run)
}

func (h chatHost) DevPreview() func(ctx context.Context, lane string) (string, error) {
	return h.p.devPreview
}

// areaChats opens and settles chats, made on first use.
func (p *Patrol) areaChats() *areachat.Chats {
	p.chatsOnce.Do(func() { p.chats = areachat.New(chatHost{p}) })

	return p.chats
}

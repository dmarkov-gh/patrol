package session

import (
	"context"

	"patrol/sdk/usage"
)

// Registry is the session store.
type Registry interface {
	Sessions() *Sessions
}

// Results opens finished work as a chat.
type Results interface {
	// ResultChat runs `ID KIND [session=new]`: the conversation behind the result, or with session=new a new chat that gets the result.
	ResultChat(ctx context.Context, arg string) error
}

// Inferred notes a busy_at that came from a cmux record, not a hook.
type Inferred interface {
	MarkInferred(name string, at int64)
}

// Upkeep is the sessions' upkeep: ending, nudging and focusing.
type Upkeep interface {
	// Sweep marks sessions whose claude exited as ended and closes the workspace or tab left behind.
	Sweep(ctx context.Context) error
	// Redeliver nudges idle sessions, queues a gone session's messages again and starts a planner for the user's notes.
	Redeliver(ctx context.Context) error
	// NoteStatusline stores the windows the chats' statuslines saved under each profile.
	NoteStatusline(ctx context.Context, byDir map[string]usage.Limits)
	// FocusPatrol selects patrol's own workspace and its terminal tab.
	FocusPatrol(ctx context.Context) error
	// StopWork stops s through its item, as a planner or as a chat, and says whether it did.
	StopWork(ctx context.Context, s *Session) (bool, error)
}

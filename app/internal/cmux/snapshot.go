package cmux

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

// ErrNoBoard is a cmux without a workspace holding patrol's published board with its beat.
var ErrNoBoard = errors.New("no patrol board in cmux")

const boardPrefix = `{"name":"patrol"`

// Snapshot is the sidebar's data read from the live cmux: Workspaces as the sidebar's `workspaces` key, Clock in epoch
// seconds.
type Snapshot struct {
	Workspaces []map[string]any
	Clock      int64
}

// TakeSnapshot reads the live workspace list: patrol's workspace with its board, selected, and every other one's id,
// title and directory; the clock is the board's beat.
func TakeSnapshot(ctx context.Context) (*Snapshot, error) {
	ws, err := Workspaces(ctx)
	if err != nil {
		return nil, err
	}

	return snapshotOf(ws)
}

func snapshotOf(ws []Workspace) (*Snapshot, error) {
	snap := &Snapshot{Workspaces: make([]map[string]any, 0, len(ws))}
	found := false

	for _, w := range ws {
		entry := map[string]any{fieldID: w.ID, "title": w.Title, "directory": w.Directory}

		if beat := boardBeat(w.Description); !found && beat > 0 {
			found, snap.Clock = true, beat
			entry["description"], entry["selected"] = w.Description, true
		}

		snap.Workspaces = append(snap.Workspaces, entry)
	}

	if !found {
		return nil, ErrNoBoard
	}

	return snap, nil
}

// boardBeat is the beat of patrol's board in description, 0 when it holds none.
func boardBeat(description string) int64 {
	if !strings.HasPrefix(description, boardPrefix) {
		return 0
	}

	var board struct {
		Beat int64 `json:"beat"`
	}

	if json.Unmarshal([]byte(description), &board) != nil {
		return 0
	}

	return board.Beat
}

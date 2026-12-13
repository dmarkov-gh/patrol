package cmux

import (
	"errors"
	"os"
	"reflect"
	"testing"
)

const (
	listBoard = `echo '{"workspaces":[` +
		`{"id":"T","ref":"workspace:1","title":"zsh","current_directory":"/t","description":"mine","selected":true,"pinned":true},` +
		`{"id":"Q","ref":"workspace:2","title":"old","current_directory":"/q","description":"{\"name\":\"patrol\"}"},` +
		`{"id":"P","ref":"workspace:3","title":"patrol","current_directory":"/p","description":"{\"name\":\"patrol\",\"beat\":1700000000}"}]}'`
	listNoBoard = `echo '{"workspaces":[{"id":"T","ref":"workspace:1","title":"zsh","current_directory":"/t"}]}'`
)

func TestSnapshotFromWorkspaceList(t *testing.T) {
	t.Parallel()

	ctx, _ := fakeCmux(t, listBoard)

	snap, err := TakeSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}

	want := []map[string]any{
		{"id": "T", "title": "zsh", "directory": "/t"},
		{"id": "Q", "title": "old", "directory": "/q"},
		{"id": "P", "title": "patrol", "directory": "/p", "description": `{"name":"patrol","beat":1700000000}`, "selected": true},
	}

	if !reflect.DeepEqual(snap.Workspaces, want) || snap.Clock != 1_700_000_000 {
		t.Errorf("snapshot %+v, want %+v at 1700000000", snap, want)
	}
}

func TestSnapshotNoBoard(t *testing.T) {
	t.Parallel()

	ctx, _ := fakeCmux(t, listNoBoard)

	if snap, err := TakeSnapshot(ctx); !errors.Is(err, ErrNoBoard) {
		t.Errorf("snapshot %+v, err %v, want ErrNoBoard", snap, err)
	}
}

func TestSnapshotReadsOnly(t *testing.T) {
	t.Parallel()

	ctx, calls := fakeCmux(t, listBoard)

	if _, err := TakeSnapshot(ctx); err != nil {
		t.Fatal(err)
	}

	if got, err := os.ReadFile(calls); err != nil || string(got) != "--json workspace list\n" {
		t.Errorf("cmux calls %q (%v), want only the workspace list", got, err)
	}
}

package tasks

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"patrol/internal/bus"
	"patrol/internal/tracker"
)

const (
	StageResearch = "research"
	StageDesign   = "design"
	StageParts    = "parts"
	StageRelease  = "release"
	StageDone     = tracker.TaskDone
)

// Stages lists the stages in their order.
func Stages() []string {
	return []string{StageResearch, StageDesign, StageParts, StageRelease, StageDone}
}

// StageOf is where a task stands by its pending design and its parts: a pending design is the user's gate, then the
// parts work until each is merged or wontfix (release) and all are settled (done).
func StageOf(design string, parts []tracker.Item) string {
	switch {
	case design != "":
		return StageDesign
	case len(parts) == 0:
		return StageResearch
	}

	merged, settled := true, true

	for k := range parts {
		p := &parts[k]
		if p.Open() {
			settled = false

			if p.SHA == "" {
				merged = false
			}
		}
	}

	switch {
	case settled:
		return StageDone
	case merged:
		return StageRelease
	default:
		return StageParts
	}
}

type taskStage struct {
	stage, design, hold string
	at, asks            int64
	run                 tracker.Run
}

func (t *Tasks) stages(ctx context.Context) (map[string]taskStage, error) {
	return readKeyed(ctx, t.db, `SELECT key, stage, design, stage_at, hold,
		`+bus.OpenQuestionsOf("task.key")+`, run FROM task`,
		[3]string{"select tasks", "scan task", "read stages"},
		func(s *taskStage) []any {
			return []any{&s.stage, &s.design, &s.at, &s.hold, &s.asks, &s.run}
		})
}

// StageMap is each task's stored stage by key; a purged task is absent.
func (t *Tasks) StageMap(ctx context.Context) (map[string]string, error) {
	all, err := t.stages(ctx)
	if err != nil {
		return nil, err
	}

	out := make(map[string]string, len(all))
	for k := range all {
		out[k] = all[k].stage
	}

	return out, nil
}

// SyncStages moves each card's task to the stage its design and parts give, journals the move and paints its group.
func (t *Tasks) SyncStages(ctx context.Context) error {
	all, err := t.stages(ctx)
	if err != nil {
		return err
	}

	cards, err := t.cards.Load(ctx)
	if err != nil {
		return err
	}

	for k := range cards {
		key := cards[k].Key

		parts, err := t.partStore().Parts(ctx, key)
		if err != nil {
			return err
		}

		cur := all[key]
		if want := StageOf(cur.design, parts); want != cur.stage {
			if serr := t.setStage(ctx, key, want); serr != nil {
				return serr
			}
		}
	}

	return nil
}

func (t *Tasks) setStage(ctx context.Context, key, stage string) error {
	_, err := t.db.ExecContext(ctx, `UPDATE task SET stage = ?, stage_at = ? WHERE key = ?`, stage, t.now().Unix(), key)
	if err != nil {
		return fmt.Errorf("task %s stage: %w", key, err)
	}

	if lerr := t.Log(ctx, key, "stage", stage); lerr != nil {
		return lerr
	}

	return nil
}

func (t *Tasks) partStore() *tracker.Store { return tracker.New(t.db) }

// Stage is the task's stored stage; research for a task with no row.
func (t *Tasks) Stage(ctx context.Context, key string) (string, error) {
	var stage string

	err := t.db.QueryRowContext(ctx, `SELECT stage FROM task WHERE key = ?`, key).Scan(&stage)
	if errors.Is(err, sql.ErrNoRows) {
		return StageResearch, nil
	}

	if err != nil {
		return "", fmt.Errorf("task %s stage: %w", key, err)
	}

	return stage, nil
}

// Active says the task started and is not done: the sidebar shows it.
func Active(t *Task) bool { return t.Stage != nil && *t.Stage != StageDone }

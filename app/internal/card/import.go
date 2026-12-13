package card

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"patrol/internal/taskitem"
)

// Repair renders the header back onto a known card whose file lost the marker to an edit; the database keeps its facts.
// It also moves a card's prose `## Next` into the task's items, once.
func (s *Cards) Repair(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	files, err := filepath.Glob(filepath.Join(s.paths.Cards(), "*", "task.md"))
	if err != nil {
		return fmt.Errorf("glob cards: %w", err)
	}

	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			return fmt.Errorf("read card: %w", err)
		}

		if strings.Contains(string(data), End+"\n") {
			continue
		}

		known, err := s.query(ctx, `card = 1 AND key = ?`, filepath.Base(filepath.Dir(f)))
		if err != nil {
			return err
		}

		if len(known) == 1 {
			err = s.render(&known[0])
			if err != nil {
				return err
			}
		}
	}

	return s.importNext(ctx)
}

// importNext moves each unread card's prose `## Next` into the table and renders the card again.
func (s *Cards) importNext(ctx context.Context) error {
	keys, err := s.items.Unimported(ctx)
	if err != nil {
		return err
	}

	for _, key := range keys {
		if err := s.importCard(ctx, key); err != nil {
			return err
		}
	}

	return nil
}

// importCard files the card's prose Next items and takes the section out; a card without a file or header waits.
func (s *Cards) importCard(ctx context.Context, key string) error {
	data, err := os.ReadFile(s.File(key))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("read card: %w", err)
	}

	head, prose, ok := strings.Cut(string(data), End+"\n")
	if !ok {
		return nil
	}

	items, rest := taskitem.Import(prose)

	if merr := s.items.MarkImported(ctx, key, items); merr != nil || rest == prose {
		return merr
	}

	if werr := s.write(key, head+End+"\n"+rest); werr != nil {
		return werr
	}

	c, err := s.Read(ctx, key)
	if err != nil {
		return err
	}

	return s.render(&c)
}

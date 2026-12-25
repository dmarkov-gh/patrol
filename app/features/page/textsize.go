package page

import (
	"context"
	"database/sql"
	"errors"
)

const (
	// CmdTextSize is the page command that stores the text size.
	CmdTextSize = "text-size"
	keyTextSize = "text_size"
	sizeDefault = "default"
)

func (pg *Page) setTextSize(ctx context.Context, size string) error {
	if _, err := pg.h.Store(Name).Write().ExecContext(ctx,
		`INSERT INTO text_size (id, size) VALUES (1, ?) ON CONFLICT (id) DO UPDATE SET size = excluded.size`, size); err != nil {
		return err
	}

	pg.h.Push(keyTextSize)

	return nil
}

func (pg *Page) textSize(ctx context.Context) (any, error) {
	v := &TextSizeView{Size: sizeDefault}

	err := pg.h.Store(Name).Read().QueryRowContext(ctx, `SELECT size FROM text_size WHERE id = 1`).Scan(&v.Size)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}

	return v, err
}

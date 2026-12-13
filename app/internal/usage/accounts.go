package usage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"patrol/internal/store"
)

// ErrLimited is a launch refused while the account's limit is rejected.
var ErrLimited = errors.New("usage limit reached")

type (
	// Accounts keeps what each Claude account reported in patrol.db.
	Accounts struct {
		DB  *sql.DB
		Now func() time.Time
	}

	// Account is one account's latest windows, keyed by ReadAccount, and when its rejection lifts.
	Account struct {
		Key           string
		Windows       []Window
		RejectedUntil int64
		SeenAt        int64
	}
)

// Record stores l's windows over any not seen later, zeroing unlisted ones when l is Complete. A status also sets the
// rejection: until its reset time when rejected, cleared otherwise.
func (a *Accounts) Record(ctx context.Context, account string, l Limits) error {
	seen := l.Seen
	if seen == 0 {
		seen = a.now().Unix()
	}

	return store.Tx(ctx, a.DB, func(ctx context.Context, tx *sql.Tx) error {
		for _, w := range l.Windows {
			if _, err := store.Exec(ctx, tx, `INSERT INTO account_usage (account, "window", utilization, resets_at, status, seen_at)
				VALUES (?, ?, ?, ?, ?, ?)
				ON CONFLICT (account, "window") DO UPDATE SET utilization = excluded.utilization,
					resets_at = excluded.resets_at, status = excluded.status, seen_at = excluded.seen_at
				WHERE excluded.seen_at >= account_usage.seen_at`,
				account, w.Name, w.Percent, w.ResetsAt, w.Status, seen); err != nil {
				return err
			}
		}

		if l.Complete {
			if err := zeroUnlisted(ctx, tx, account, l.Windows, seen); err != nil {
				return err
			}
		}

		if l.Status == "" {
			return nil
		}

		until := int64(0)
		if l.Rejected {
			until = l.Until
		}

		_, err := store.Exec(ctx, tx, `INSERT INTO account_limit (account, rejected_until, seen_at) VALUES (?, ?, ?)
			ON CONFLICT (account) DO UPDATE SET rejected_until = excluded.rejected_until, seen_at = excluded.seen_at
			WHERE excluded.seen_at >= account_limit.seen_at`, account, until, seen)

		return err
	})
}

// zeroUnlisted zeroes the account's rows ws leaves out; a deleted row would let an older statusline bring it back.
func zeroUnlisted(ctx context.Context, tx *sql.Tx, account string, ws []Window, seen int64) error {
	names := make([]string, 0, len(ws))
	for _, w := range ws {
		names = append(names, w.Name)
	}

	listed, err := json.Marshal(names)
	if err != nil {
		return fmt.Errorf("window names: %w", err)
	}

	_, err = store.Exec(ctx, tx, `UPDATE account_usage SET utilization = 0, resets_at = 0, status = '', seen_at = ?
		WHERE account = ? AND seen_at <= ? AND "window" NOT IN (SELECT value FROM json_each(?))`,
		seen, account, seen, string(listed))

	return err
}

// Latest lists every account that reported, by key, each with its windows by name.
func (a *Accounts) Latest(ctx context.Context) ([]Account, error) {
	rows, err := store.All(ctx, a.DB, func(s store.Scanner) (windowRow, error) {
		var r windowRow

		serr := s.Scan(&r.account, &r.w.Name, &r.w.Percent, &r.w.ResetsAt, &r.w.Status, &r.seen)

		return r, serr
	}, `SELECT account, "window", utilization, resets_at, status, seen_at FROM account_usage ORDER BY account, "window"`)
	if err != nil {
		return nil, err
	}

	limits, err := store.All(ctx, a.DB, func(s store.Scanner) (limitRow, error) {
		var r limitRow

		serr := s.Scan(&r.account, &r.until, &r.seen)

		return r, serr
	}, `SELECT account, rejected_until, seen_at FROM account_limit ORDER BY account`)
	if err != nil {
		return nil, err
	}

	var out []Account

	at := func(key string) *Account {
		for i := range out {
			if out[i].Key == key {
				return &out[i]
			}
		}

		out = append(out, Account{Key: key})

		return &out[len(out)-1]
	}

	for _, r := range rows {
		acc := at(r.account)
		r.w.SeenAt = r.seen
		acc.Windows = append(acc.Windows, r.w)
		acc.SeenAt = max(acc.SeenAt, r.seen)
	}

	for _, r := range limits {
		acc := at(r.account)
		acc.RejectedUntil = r.until
		acc.SeenAt = max(acc.SeenAt, r.seen)
	}

	return out, nil
}

type (
	windowRow struct {
		account string
		w       Window
		seen    int64
	}

	limitRow struct {
		account     string
		until, seen int64
	}
)

// Rejected is when the account's rejection lifts and true while that is still ahead.
func (a *Accounts) Rejected(ctx context.Context, account string) (until time.Time, ok bool, err error) {
	v, err := store.One(ctx, a.DB, func(s store.Scanner) (int64, error) {
		var n int64

		scanErr := s.Scan(&n)

		return n, scanErr
	}, `SELECT rejected_until FROM account_limit WHERE account = ?`, account)
	if errors.Is(err, store.ErrNotFound) {
		return time.Time{}, false, nil
	}

	if err != nil {
		return time.Time{}, false, err
	}

	until = time.Unix(v, 0)

	return until, v > 0 && a.now().Before(until), nil
}

func (a *Accounts) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}

	return time.Now()
}

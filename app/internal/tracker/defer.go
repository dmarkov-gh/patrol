package tracker

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// deferRef is the ref a Later answer on the item names, "" for a wait until Resume.
func (t *txn) deferRef(ctx context.Context, item int64, text string) (string, error) {
	ref := strings.TrimSpace(text)

	switch {
	case ref == "":
		return "", nil
	case !idRef.MatchString(ref) && !sessionKey.MatchString(ref):
		return "", invalid("Later takes one #N or task key, or no text: %q", ref)
	}

	var own string

	if err := t.QueryRowContext(ctx, `SELECT task FROM item WHERE id = ?`, item).Scan(&own); err != nil {
		return "", fmt.Errorf("item %d task: %w", item, err)
	}

	if ref == own || ref == fmt.Sprintf("#%d", item) {
		return "", invalid("a part cannot wait for itself or its task: %s", ref)
	}

	over, known, err := t.refOver(ctx, ref)

	switch {
	case err != nil:
		return "", err
	case !known:
		return "", invalid("nothing is called %s", ref)
	case over:
		return "", invalid("%s is already closed", ref)
	}

	return ref, nil
}

// DeferOver says the ref a deferred part waits for is closed or gone; an empty ref never is.
func (s *Store) DeferOver(ctx context.Context, ref string) (bool, error) {
	if ref == "" {
		return false, nil
	}

	var over bool

	err := s.change(ctx, func(t *txn) error {
		var rerr error

		over, _, rerr = t.refOver(ctx, ref)

		return rerr
	})

	return over, err
}

// refOver says whether the item or task ref names is closed, and known whether it exists; a missing one is over.
func (t *txn) refOver(ctx context.Context, ref string) (over, known bool, err error) {
	if m := idRef.FindStringSubmatch(ref); m != nil {
		id, perr := strconv.ParseInt(m[1], 10, 64)
		if perr != nil {
			return false, false, invalid("ref %s: %v", ref, perr)
		}

		st, serr := t.mergedState(ctx, id)
		if serr != nil {
			return false, false, serr
		}

		gone := string(st) == depMissing

		return gone || settled(st), !gone, nil
	}

	var stage string

	err = t.QueryRowContext(ctx, `SELECT stage FROM task WHERE key = ?`, ref).Scan(&stage)
	if errors.Is(err, sql.ErrNoRows) {
		return true, false, nil
	}

	if err != nil {
		return false, false, fmt.Errorf("task %s: %w", ref, err)
	}

	return stage == TaskDone, true, nil
}

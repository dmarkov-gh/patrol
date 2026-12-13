package tracker

import (
	"context"
	"fmt"
	"strings"
)

// fromPhone follows the author of what the user wrote on a paired phone.
const fromPhone = ", from the phone"

func written(by string, phone bool) string {
	if phone {
		return by + fromPhone
	}

	return by
}

// From is the item's origin, with the phone it was filed from.
func (i *Item) From() string { return written(i.Origin, i.FromPhone) }

// By is the comment's author, with the phone it was written on.
func (c *Comment) By() string { return written(c.Author, c.FromPhone) }

// AddPhoneComment appends the user's comment from a phone to an open issue; ErrState for a settled one and another kind.
func (s *Store) AddPhoneComment(ctx context.Context, id int64, body string) (int64, error) {
	body = strings.TrimSpace(body)
	if body == "" {
		return 0, invalid("empty comment")
	}

	var cid int64

	err := s.change(ctx, func(t *txn) error {
		kind, st, err := t.kindState(ctx, id)
		if err != nil {
			return err
		}

		if kind != KindIssue || settled(st) {
			return fmt.Errorf("%w: a phone's comment on %s %d, %s", ErrState, kind, id, st)
		}

		cid, err = t.insertComment(ctx, id, AuthorUser, commentPayload{FromPhone: true}, body, 0)

		return err
	})

	return cid, err
}

package web

import (
	"bytes"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"maps"
	"strconv"
	"strings"
)

const (
	leadersKey = "leaders"
	cardsField = "cards"
)

// cardKey is the wire key of a leader's card.
func cardKey(role string, id int64) string {
	return leadersKey + "/" + role + "/" + strconv.FormatInt(id, 10)
}

// wireKeys are the keys as sent: leaders holds each leader's head with its card ids in order, and each card goes under
// its own cardKey, so a patch carries only the cards that changed. With leaders as in prev, prev's split is reused.
func wireKeys(keys boardKeys, prev *snapshot) (boardKeys, error) {
	raw, ok := keys[leadersKey]
	if !ok {
		return keys, nil
	}

	out := make(boardKeys, len(keys))
	maps.Copy(out, keys)

	if prev != nil && prev.wire != nil && bytes.Equal(prev.keys[leadersKey], raw) {
		for k, v := range prev.wire {
			if k == leadersKey || strings.HasPrefix(k, leadersKey+"/") {
				out[k] = v
			}
		}

		return out, nil
	}

	var heads []boardKeys
	if err := jsonv2.Unmarshal(raw, &heads, pageJSON); err != nil {
		return nil, fmt.Errorf("split leaders: %w", err)
	}

	for _, head := range heads {
		if err := splitCards(out, head); err != nil {
			return nil, err
		}
	}

	b, err := encode(heads)
	if err != nil {
		return nil, err
	}

	out[leadersKey] = b

	return out, nil
}

// splitCards puts each card of a leader's head under its cardKey in out and leaves their ids in the head.
func splitCards(out, head boardKeys) error {
	var role string
	if err := jsonv2.Unmarshal(head["role"], &role, pageJSON); err != nil {
		return fmt.Errorf("split leaders: role: %w", err)
	}

	var cards []json.RawMessage
	if c, ok := head[cardsField]; ok {
		if err := jsonv2.Unmarshal(c, &cards, pageJSON); err != nil {
			return fmt.Errorf("split leaders: %s cards: %w", role, err)
		}
	}

	ids := make([]int64, len(cards))

	for k, c := range cards {
		var card boardKeys
		if err := jsonv2.Unmarshal(c, &card, pageJSON); err != nil {
			return fmt.Errorf("split leaders: %s card: %w", role, err)
		}

		var id int64
		if err := jsonv2.Unmarshal(card["id"], &id, pageJSON); err != nil {
			return fmt.Errorf("split leaders: %s card id: %w", role, err)
		}

		ids[k] = id
		out[cardKey(role, id)] = c
	}

	b, err := encode(ids)
	if err != nil {
		return err
	}

	head[cardsField] = b

	return nil
}

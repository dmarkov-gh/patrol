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
	leadersKey  = "leaders"
	groupsKey   = "groups"
	deputyKey   = "deputy"
	tasksKey    = "tasks"
	areasKey    = "areas"
	jobsKey     = "jobs"
	featuresKey = "features"
	cardsField  = "cards"
	partsField  = "parts"
	nowField    = "now"
	recentField = "recent"
)

// splitter puts the elements of a key's value under their own keys in out and returns what is left of the value.
type splitter func(out boardKeys, raw json.RawMessage) (json.RawMessage, error)

// wireKeys are the keys as sent: an element under its list's key and id or name (areas/AGENT/ID, areas/AGENT/sent/ID),
// a row's now and recent under features/NAME:work, ids kept in order. A key as in prev reuses prev's split.
func wireKeys(keys boardKeys, prev *snapshot) (boardKeys, error) {
	out := make(boardKeys, len(keys))
	maps.Copy(out, keys)

	splitters := map[string]splitter{
		leadersKey: splitLeaders, tasksKey: splitTasks, areasKey: splitAreas,
		jobsKey: splitNamed(jobsKey), featuresKey: splitFeatures,
		groupsKey: splitGroups, deputyKey: splitDeputy,
	}
	for key, split := range splitters {
		raw, ok := keys[key]
		if !ok {
			continue
		}

		if prev != nil && prev.wire != nil && bytes.Equal(prev.keys[key], raw) {
			reuseSplit(out, prev.wire, key)

			continue
		}

		b, err := split(out, raw)
		if err != nil {
			return nil, fmt.Errorf("split %s: %w", key, err)
		}

		out[key] = b
	}

	return out, nil
}

// reuseSplit copies key and its element keys from wire to out.
func reuseSplit(out, wire boardKeys, key string) {
	for k, v := range wire {
		if k == key || strings.HasPrefix(k, key+"/") {
			out[k] = v
		}
	}
}

// splitList puts each element of list under prefix/id in out and returns the ids in order; id reads only T of one.
func splitList[T, ID any](out boardKeys, prefix string, list json.RawMessage, id func(T) ID) (json.RawMessage, error) {
	var elems []json.RawMessage
	if err := jsonv2.Unmarshal(list, &elems, pageJSON); err != nil {
		return nil, fmt.Errorf("%s: %w", prefix, err)
	}

	ids := make([]ID, len(elems))

	for n, e := range elems {
		var v T
		if err := jsonv2.Unmarshal(e, &v, pageJSON); err != nil {
			return nil, fmt.Errorf("%s: %w", prefix, err)
		}

		ids[n] = id(v)
		out[fmt.Sprintf("%s/%v", prefix, ids[n])] = e
	}

	return encode(ids)
}

// splitField splits head's list field under prefix; an absent or null list stays as it is.
func splitField[T, ID any](out, head boardKeys, field, prefix string, id func(T) ID) error {
	list, ok := head[field]
	if !ok || string(list) == "null" {
		return nil
	}

	ids, err := splitList(out, prefix, list, id)
	if err != nil {
		return err
	}

	head[field] = ids

	return nil
}

func splitGroups(out boardKeys, raw json.RawMessage) (json.RawMessage, error) {
	type row struct {
		Key string `json:"key"`
	}

	var groups []boardKeys
	if err := jsonv2.Unmarshal(raw, &groups, pageJSON); err != nil {
		return nil, fmt.Errorf("%s: %w", groupsKey, err)
	}

	if groups == nil {
		return raw, nil
	}

	for _, g := range groups {
		if err := splitField(out, g, "tasks", groupsKey, func(r row) string { return r.Key }); err != nil {
			return nil, err
		}
	}

	return encode(groups)
}

func splitDeputy(out boardKeys, raw json.RawMessage) (json.RawMessage, error) {
	type element struct {
		ID  int64 `json:"id"`
		Ask int64 `json:"ask"`
	}

	var head boardKeys
	if err := jsonv2.Unmarshal(raw, &head, pageJSON); err != nil {
		return nil, fmt.Errorf("%s: %w", deputyKey, err)
	}

	if head == nil {
		return raw, nil
	}

	ask := func(e element) int64 { return e.Ask }
	if err := splitField(out, head, "history", deputyKey, ask); err != nil {
		return nil, err
	}

	// A decision with no ask is named by its record, as the page names its row.
	decision := func(e element) string {
		if e.Ask != 0 {
			return strconv.FormatInt(e.Ask, 10)
		}

		return "record-" + strconv.FormatInt(e.ID, 10)
	}
	if err := splitField(out, head, "decisions", deputyKey+"/decisions", decision); err != nil {
		return nil, err
	}

	if err := splitField(out, head, "summaries", deputyKey+"/summaries", func(e element) int64 { return e.ID }); err != nil {
		return nil, err
	}

	return encode(head)
}

// splitHeads splits the list field of each head under key/NAME, NAME being the head's name field.
func splitHeads(out boardKeys, raw json.RawMessage, key, name, field string) (json.RawMessage, error) {
	type element struct {
		ID int64 `json:"id"`
	}

	var heads []boardKeys
	if err := jsonv2.Unmarshal(raw, &heads, pageJSON); err != nil {
		return nil, fmt.Errorf("heads: %w", err)
	}

	for _, head := range heads {
		var of string
		if err := jsonv2.Unmarshal(head[name], &of, pageJSON); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}

		list, ok := head[field]
		if !ok {
			continue
		}

		ids, err := splitList(out, key+"/"+of, list, func(e element) int64 { return e.ID })
		if err != nil {
			return nil, err
		}

		head[field] = ids
	}

	return encode(heads)
}

// splitNamed splits the list under key by each element's name.
func splitNamed(key string) splitter {
	type element struct {
		Name string `json:"name"`
	}

	return func(out boardKeys, raw json.RawMessage) (json.RawMessage, error) {
		return splitList(out, key, raw, func(e element) string { return e.Name })
	}
}

// splitFeatures splits each row's now and recent, which every job and session moves, from the rest of it.
func splitFeatures(out boardKeys, raw json.RawMessage) (json.RawMessage, error) {
	var rows []boardKeys
	if err := jsonv2.Unmarshal(raw, &rows, pageJSON); err != nil {
		return nil, fmt.Errorf("%s: %w", featuresKey, err)
	}

	names := make([]string, len(rows))

	for n, row := range rows {
		if err := jsonv2.Unmarshal(row["name"], &names[n], pageJSON); err != nil {
			return nil, fmt.Errorf("%s: name: %w", featuresKey, err)
		}

		work := boardKeys{}

		for _, field := range []string{nowField, recentField} {
			if v, ok := row[field]; ok {
				work[field] = v
				delete(row, field)
			}
		}

		key := featuresKey + "/" + names[n]

		b, err := encode(row)
		if err != nil {
			return nil, err
		}

		out[key] = b

		if len(work) == 0 {
			continue
		}

		if out[key+":work"], err = encode(work); err != nil {
			return nil, err
		}
	}

	return encode(names)
}

func splitLeaders(out boardKeys, raw json.RawMessage) (json.RawMessage, error) {
	heads, err := splitHeads(out, raw, leadersKey, "role", cardsField)
	if err != nil {
		return nil, err
	}

	type head struct {
		Role string `json:"role"`
	}

	return splitList(out, leadersKey, heads, func(h head) string { return h.Role })
}

func splitTasks(out boardKeys, raw json.RawMessage) (json.RawMessage, error) {
	return splitHeads(out, raw, tasksKey, "key", partsField)
}

func splitAreas(out boardKeys, raw json.RawMessage) (json.RawMessage, error) {
	type card struct {
		Area struct {
			Agent string `json:"agent"`
		} `json:"area"`
	}

	type element struct {
		ID int64 `json:"id"`
	}

	id := func(e element) int64 { return e.ID }

	var cards []boardKeys
	if err := jsonv2.Unmarshal(raw, &cards, pageJSON); err != nil {
		return nil, fmt.Errorf("%s: %w", areasKey, err)
	}

	for _, c := range cards {
		var of struct {
			Agent string `json:"agent"`
		}
		if err := jsonv2.Unmarshal(c["area"], &of, pageJSON); err != nil {
			return nil, fmt.Errorf("%s: area: %w", areasKey, err)
		}

		prefix := areasKey + "/" + of.Agent
		if err := splitField(out, c, "runs", prefix, id); err != nil {
			return nil, err
		}

		for _, field := range []string{"messages", "sent"} {
			if err := splitField(out, c, field, prefix+"/"+field, id); err != nil {
				return nil, err
			}
		}
	}

	heads, err := encode(cards)
	if err != nil {
		return nil, err
	}

	return splitList(out, areasKey, heads, func(c card) string { return c.Area.Agent })
}

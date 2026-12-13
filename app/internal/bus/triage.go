package bus

import (
	"context"
	"fmt"
	"regexp"
	"strconv"

	"patrol/internal/store"
)

// triageHead opens the body of the message that hands a new issue to its lead for triage.
const triageHead = "Triage #"

var triageBody = regexp.MustCompile(`^` + triageHead + `(\d+)\b`)

// TriageBody is the message that hands issue id, titled title, to its lead for triage.
func TriageBody(id int64, title string) string {
	return fmt.Sprintf("%s%d: %s", triageHead, id, title)
}

// TriageItem is the issue a triage message hands over; false for any other body.
func TriageItem(body string) (int64, bool) {
	m := triageBody.FindStringSubmatch(body)
	if m == nil {
		return 0, false
	}

	id, err := strconv.ParseInt(m[1], 10, 64)

	return id, err == nil
}

// triageRow is the condition on a delivery row that it hands an issue over for triage, taken ahead of any other row.
const triageRow = `(item > 0 AND body LIKE '` + triageHead + `%')`

// Triaging are the issues whose triage messages an open run of agent holds, sorted.
func Triaging(ctx context.Context, q store.Querier, agent string) ([]int64, error) {
	ids, err := store.All(ctx, q, scanOne[int64], `SELECT DISTINCT item FROM delivery WHERE channel = ? AND recipient = ?
		AND `+triageRow+` AND taken_by_run IN (SELECT id FROM area_run WHERE ended = 0) ORDER BY item`, ChannelRun, agent)
	if err != nil {
		return nil, fmt.Errorf("triaging: %w", err)
	}

	return ids, nil
}

// TriagePending says agent holds a triage message of issue id that no run has finished: queued, or taken by an open run.
func TriagePending(ctx context.Context, q store.Querier, agent string, id int64) (bool, error) {
	n, err := store.One(ctx, q, scanOne[int], `SELECT count(*) FROM delivery WHERE channel = ? AND recipient = ? AND item = ?
		AND `+triageRow+` AND (transport = ? OR taken_by_run IN (SELECT id FROM area_run WHERE ended = 0))`,
		ChannelRun, agent, id, TransportQueued)
	if err != nil {
		return false, fmt.Errorf("triage of #%d pending: %w", id, err)
	}

	return n > 0, nil
}

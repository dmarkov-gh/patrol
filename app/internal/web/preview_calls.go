//go:build preview

package web

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/gate"
	"patrol/internal/journal"
)

// Calls answers the Calls source from the desk's rows.
func (d *previewDesk) Calls(_ context.Context, f *CallFilter, before string, window int) (*CallPage, error) {
	at, id, err := ParseCallCursor(before)
	if err != nil {
		return nil, err
	}

	if f.Kind != "" && !slices.Contains(d.calls.Kinds, f.Kind) || f.Status != "" && !slices.Contains(d.calls.Statuses, f.Status) {
		return nil, fmt.Errorf("%w: kind %q, status %q", ErrCallFilter, f.Kind, f.Status)
	}

	page := &CallPage{Entries: []CallRow{}, Window: window, Kinds: d.calls.Kinds, Statuses: d.calls.Statuses}

	for i := range d.calls.Entries {
		r := &d.calls.Entries[i]
		if !callMatches(r, f) {
			continue
		}

		page.Total++

		if before != "" && (r.At > at || r.At == at && r.ID >= id) {
			continue
		}

		if len(page.Entries) == window {
			last := &page.Entries[window-1]
			page.Before = CallCursor(last.At, last.ID)

			continue
		}

		page.Entries = append(page.Entries, *r)
	}

	return page, nil
}

func callMatches(r *CallRow, f *CallFilter) bool {
	for _, p := range [][2]string{{f.Session, r.Session}, {f.Agent, r.Who}, {f.Task, r.Task}, {f.Kind, r.Kind}, {f.Target, r.Target},
		{f.Status, r.Status}} {
		if p[0] != "" && p[0] != p[1] {
			return false
		}
	}

	return (f.Item == 0 || f.Item == r.Item) && r.At >= f.From && (f.To == 0 || r.At < f.To)
}

// previewCalls are the fixture calls, newest first; 77, 78 and 79 are the calls previewEvents names.
//
//nolint:goconst,lll // canned fixture data
func previewCalls(now int64) *CallPage {
	const (
		coder    = "item:203:coder:1"
		reviewer = "item:202:reviewer:1"
		issue    = "item:97:coder:2"
		steward  = "area:steward:12"
		firstID  = 82
		part     = "part"
		demo     = "DEMO-101"
	)

	type owner struct {
		item       int64
		kind, task string
	}

	owners := map[string]owner{coder: {203, part, demo}, reviewer: {202, part, "DEMO-102"}, issue: {97, "issue", ""}, demo: {0, "", demo}}

	const minute, hour, day = 60, 3600, 86400

	// ms is the run time, 0 for one not known.
	rows := []struct {
		ago                            int64
		session, kind, target, command string
		status                         string
		ms                             int64
	}{
		{20, demo, gate.KindPatrol, "", "scripts/patrol task show DEMO-101", gate.StatusBackground, 0},
		{2 * minute, issue, gate.KindGit, "lanes/i97", "git -C /work/lanes/i97 status --short", gate.StatusOK, 42},
		{3 * minute, issue, gate.KindOther, "", "make check", gate.StatusFailed, 72_000},
		{4 * minute, reviewer, gate.KindGit, "origin", "git push origin main", CallDenied, 0},
		{9 * minute, coder, gate.KindOther, "", "make check", gate.StatusOK, 65_000},
		{12 * minute, coder, gate.KindGit, "lanes/i203", "git -C /work/lanes/i203 status --short", gate.StatusOK, 38},
		{14 * minute, demo, gate.KindDatabase, "orders",
			"scripts/patrol db orders 'SELECT id, status, created_at FROM orders WHERE status = 1 ORDER BY created_at DESC LIMIT 50'", gate.StatusOK, 1400},
		{19 * minute, demo, gate.KindLogs, "demo-stage", "kubectl -n demo-stage logs deploy/api --since=30m", gate.StatusInterrupted, 30_000},
		{24 * minute, reviewer, gate.KindForge, "demo/api", "glab mr view 12 --repo demo/api", gate.StatusOK, 810},
		{32 * minute, demo, "", "", "mcp__demo__jira_get_issue key=DEMO-101", gate.StatusOK, 640},
		{50 * minute, steward, gate.KindPatrol, "", "scripts/patrol issue list", gate.StatusOK, 120},
		{hour, "rollout:pictures:stage:v1.2.3", gate.KindKubernetes, "demo-stage", "kubectl -n demo-stage get pods", gate.StatusOK, 600},
		{2 * hour, issue, gate.KindGit, "lanes/i97", "git -C /work/lanes/i97 diff main", gate.StatusUnknown, 0},
		{3 * hour, "chat-1", gate.KindOther, "", "ls docs", gate.StatusOK, 9},
		{4 * hour, "", gate.KindGit, "patrol", "git log --oneline -5", gate.StatusOK, 21},
		{5 * hour, coder, gate.KindOther, "", "go test ./pictures/...\ngo vet ./pictures/...", gate.StatusFailed, 48_000},
		{6 * hour, coder, gate.KindOther, "", "make lint", gate.StatusOK, 15_300},
		{9 * hour, steward, gate.KindPatrol, "", "scripts/patrol issue show 97", gate.StatusOK, 85},
		{14 * hour, reviewer, gate.KindForge, "demo/pictures", "glab mr diff 8 --repo demo/pictures", gate.StatusOK, 1200},
		{20 * hour, demo, gate.KindKubernetes, "demo-prod", "kubectl --context demo-prod delete pod api-0", CallDenied, 0},
		{day, demo, gate.KindDatabase, "pictures", "local/bin/db pictures 'SELECT count(*) FROM poster'", gate.StatusOK, 230},
		{2 * day, issue, gate.KindOther, "", "npm run test -- header.test.tsx", gate.StatusBackground, 0},
		{3 * day, coder, gate.KindGit, "lanes/i203", "git -C /work/lanes/i203 log --oneline -20", gate.StatusOK, 33},
		{6 * day, steward, gate.KindPatrol, "", "scripts/patrol area list", gate.StatusUnknown, 0},
		// Before the columns kind and target.
		{12 * day, coder, "", "", "git fetch origin", gate.StatusUnknown, 0},
	}

	page := &CallPage{Kinds: gate.Kinds(), Statuses: []string{gate.StatusOK, gate.StatusFailed, gate.StatusInterrupted,
		gate.StatusBackground, CallDenied, gate.StatusUnknown}}

	for i, r := range rows {
		o := owners[r.session]
		c := CallRow{ID: int64(firstID - i), At: now - r.ago, Session: r.session, Who: journal.CallActor(r.session), Tool: "Bash", Kind: r.kind,
			Target: r.target, Command: r.command, Status: r.status, Item: o.item, ItemKind: o.kind, Task: o.task}

		if tool, _, _ := strings.Cut(r.command, " "); strings.HasPrefix(tool, "mcp__") {
			c.Tool = tool
		}

		if r.ms > 0 {
			c.RunMS = &r.ms
		}

		if strings.HasPrefix(r.command, "scripts/patrol db ") {
			c.Query = previewCallQuery
		}

		page.Entries = append(page.Entries, c)
	}

	return page
}

// addCallRecords adds the call row of each of calls to recs.
func addCallRecords(recs map[string]*RecordView, calls []CallRow) {
	for i := range calls {
		recs[recordKey("call", strconv.FormatInt(calls[i].ID, 10))] = previewCallRecord(&calls[i])
	}
}

// previewCallRecord is the call row of a fixture call, with the links of its session.
//
//nolint:goconst,mnd // canned fixture data
func previewCallRecord(c *CallRow) *RecordView {
	num := func(v int64) jsontext.Value { return jsontext.Value(strconv.FormatInt(v, 10)) }
	str := func(v string) jsontext.Value { return jsontext.Value(strconv.Quote(v)) }

	verdict, status, run := "allow", c.Status, jsontext.Value("null")

	switch c.Status {
	case CallDenied:
		verdict, status = gate.Deny, ""
	case gate.StatusUnknown:
		status = ""
	}

	if c.RunMS != nil {
		run = num(*c.RunMS)
	}

	session := RecordField{Name: "session", Type: "TEXT", Value: str(c.Session)}
	if c.Session != "" {
		session.Ref = &RecordRef{Table: "session", Column: "name", ID: c.Session}
	}

	rec := &RecordView{Table: "call", ID: strconv.FormatInt(c.ID, 10), Owner: "store", Fields: []RecordField{
		{Name: "id", Type: "INTEGER", Value: num(c.ID)},
		{Name: "at", Type: "INTEGER", Value: num(c.At)},
		session,
		{Name: "command", Type: "TEXT", Value: str(c.Command)},
		{Name: "verdict", Type: "TEXT", Value: str(verdict)},
		{Name: "reason", Type: "TEXT", Value: str("")},
		{Name: "result", Type: "TEXT", Value: str("")},
		{Name: "took_ms", Type: "INTEGER", Value: num(42)},
		{Name: "tool", Type: "TEXT", Value: str(c.Tool)},
		{Name: "status", Type: "TEXT", Value: str(status)},
		{Name: "run_ms", Type: "INTEGER", Value: run},
		{Name: "kind", Type: "TEXT", Value: str(c.Kind)},
		{Name: "target", Type: "TEXT", Value: str(c.Target)},
	}, In: []RecordIn{}}

	if c.Item != 0 {
		rec.Links = append(rec.Links, RecordRef{Table: "item", Column: "id", ID: strconv.FormatInt(c.Item, 10)})
	}

	if c.Task != "" {
		rec.Links = append(rec.Links, RecordRef{Table: "task", Column: "key", ID: c.Task})
	}

	return rec
}

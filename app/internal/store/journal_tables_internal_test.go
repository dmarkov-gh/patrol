package store

import (
	"database/sql"
	"slices"
	"strings"
	"testing"
)

// unjournaled is each table without an event trigger: derived, or journaled from Go by the recorder named.
var unjournaled = map[string]string{
	"check_run":        "derived: a log of check attempts",
	"feature_state":    "derived: the last published feature rows",
	"check_state":      "derived: the last published check rows",
	"event":            "derived: the journal itself",
	"gorp_migrations":  "derived: the migration log",
	"disk_sample":      "derived: a log of disk samples",
	"job_run":          "derived: a log of job runs",
	"machine_proc":     "derived: a log of machine samples",
	"machine_sample":   "derived: a log of machine samples",
	"launch":           "derived: a log of launches",
	"account_limit":    "derived: a cache of the account's limit",
	"account_usage":    "derived: a cache of the account's usage",
	"jira_issue":       "derived: a cache of Jira",
	"jira_epic_child":  "derived: a cache of Jira",
	"mr":               "derived: a cache of GitLab",
	"mr_text":          "derived: a log of the MR texts ships sent",
	"security_result":  "derived: a cache of the guard's scans",
	"worktree_base":    "derived: a cache of the worktrees' base",
	"worktree_rebase":  "derived: the foreman's pending rebase requests",
	"mark":             "derived: a cache of loop positions",
	"actor_name":       "derived: seeded from agents.yml",
	"debrief":          "derived: a log of debriefs",
	"area_run":         "derived: a log of area runs",
	"devkube_wait":     "derived: the lease queue",
	"item_decision":    "derived: the runner's last decision per item",
	"item_slot_wait":   "derived: the last tick's slot waits",
	"item_land_wait":   "derived: the ticks' land waits",
	"item_flight":      "derived: the lane flights the loop runs",
	"item_land":        "derived: the runner's land ticket and land path",
	"item_land_batch":  "derived: the runner's land batch members",
	"land_intent":      "derived: the direct land's stored phase, which the next tick resumes",
	"land_batch":       "derived: the runner's land batch and its size",
	"notice":           "derived: the runner's last-sent notices",
	"unsent":           "derived: the queue of messages that failed to send",
	"step_retry":       "derived: the runner's reruns of steps after an API error or an outage",
	"step_cut":         "derived: the runner's steps cut by StopChecks",
	"item_failure":     "derived: the runner's rebase conflict per issue",
	"item_failed_run":  "derived: the runner's newest failed checks command per item",
	"main_filed":       "derived: the runner's main-red issue of the last main run",
	"run_first_output": "derived: the first answer of a resumed area run",
	"step_sleep":       "derived: the runner's sleep seconds not yet on their step",
	"rollout_mr":       "derived: the MRs of a rollout",
	"pin":              "derived: the page's pins, pushed to the board by the pins commands",
	"pin_setting":      "derived: the pins block's place and fold",

	"item":             "Go: tracker.txn.record",
	"item_doc":         "Go: tracker.txn.record",
	"item_step":        "Go: tracker.txn.record",
	"item_artifact":    "Go: tracker.txn.record",
	"item_finding":     "Go: tracker.txn.record",
	"item_early":       "Go: tracker.txn.record",
	"item_pull":        "Go: tracker.txn.record",
	"task":             "Go: tasks/state.go",
	"proposal":         "Go: proposal.go",
	"subscription":     "Go: bus/subscription.go",
	"instruction_repo": "Go: instruction.go",
	"request_offer":    "Go: instruction/requests.go",
	"remote_devices":   "Go: remote.Devices",
	"task_item_dep":    "Go: the task_item trigger journals the item",
}

func TestEveryTableJournals(t *testing.T) {
	t.Parallel()

	db := openTemp(t)
	triggered := triggeredTables(t, db)

	rows := queryPairs(t, db, `SELECT name, '' FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`)
	tables := make([]string, 0, len(rows))

	for _, r := range rows {
		tables = append(tables, r[0])
	}

	for _, name := range tables {
		_, listed := unjournaled[name]

		switch {
		case !triggered[name] && !listed:
			t.Errorf("table %s has no trigger writing event and is not in unjournaled", name)
		case triggered[name] && listed:
			t.Errorf("table %s has a trigger writing event; drop it from unjournaled", name)
		}
	}

	for name := range unjournaled {
		if !slices.Contains(tables, name) {
			t.Errorf("unjournaled names %s, which is no table", name)
		}
	}
}

func TestStateTriggersJournal(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name  string
		stmts []string
		want  []string // "kind actor" per event, in order
	}{
		{"intake toggle", []string{
			`INSERT INTO intake (leader, "on", by, at) VALUES ('steward', 1, 'user', 1)`,
			`UPDATE intake SET "on" = 0, by = 'user', at = 2 WHERE leader = 'steward'`,
			`UPDATE intake SET "on" = 0, by = 'user', at = 3 WHERE leader = 'steward'`,
		}, []string{"intake.on user", "intake.off user"}},
		{"power", []string{
			`INSERT INTO power (feature, wanted_at) VALUES ('docker', 5)`,
			`UPDATE power SET "on" = 1, by = 'user', at = 6 WHERE feature = 'docker'`,
			`UPDATE power SET "on" = 0, by = 'user', at = 7 WHERE feature = 'docker'`,
			`UPDATE power SET requested = 'start' WHERE feature = 'docker'`,
			`UPDATE power SET requested = '' WHERE feature = 'docker'`,
			`INSERT INTO power (feature, requested) VALUES ('kind', 'stop')`,
		}, []string{"power.on user", "power.off user", "power.start user", "power.stop user"}},
		{"review rule", []string{
			`INSERT INTO review_rule (authors, repos, level, created) VALUES ('["ann"]', '[]', 'review', 1)`,
			`UPDATE review_rule SET level = 'comment'`,
			`DELETE FROM review_rule`,
		}, []string{"review_rule.added user", "review_rule.changed user", "review_rule.removed user"}},
		{"next item", []string{
			`INSERT INTO task_item (task_key, text, created_at) VALUES ('K-1', 'ship it', 1)`,
			`UPDATE task_item SET state = 'done', closed_by = 'planner', closed_at = 2`,
		}, []string{"next_item.open patrol K-1", "next_item.done planner K-1"}},
		{"area ask", []string{
			`INSERT INTO delivery (at, channel, recipient, sender, body, transport, conversation, kind)
				VALUES (1, 'note', 'user', 'keeper', 'restart it', 'delivered', 'open', 'action')`,
			`UPDATE delivery SET conversation = 'answered', answered_at = 2`,
		}, []string{"say keeper", "say.answered patrol"}},
		{"area cleared", []string{
			`INSERT INTO area_cleared (area, run, at, by) VALUES ('keeper', 3, 1, 'user')`,
			`UPDATE area_cleared SET run = 4, at = 2, by = 'item:5:coder:1'`,
		}, []string{"area.cleared user", "area.cleared coder"}},
		{"actor from table", []string{
			`INSERT INTO actor_name (name) VALUES ('fakeagent')`,
			`INSERT INTO area_cleared (area, run, at, by) VALUES ('keeper', 1, 1, 'item:1:fakeagent:1')`,
			`UPDATE area_cleared SET run = 2, by = 'item:1:ghostagent:1'`,
		}, []string{"area.cleared fakeagent", "area.cleared patrol"}},
		{"devkube lease", []string{
			`INSERT INTO devkube_lease (context, namespace, task, worktree, session, started_at) VALUES ('c', 'ns', 'K-1', '/w', 's', 1)`,
			`INSERT OR REPLACE INTO devkube_lease (context, namespace, task, worktree, session, started_at) VALUES ('c', 'ns', 'K-2', '/w', 's', 2)`,
			`DELETE FROM devkube_lease`,
		}, []string{"devkube.leased patrol K-1", "devkube.released patrol K-1", "devkube.leased patrol K-2",
			"devkube.released patrol K-2"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			db := openTemp(t)

			for _, s := range c.stmts {
				if _, err := db.ExecContext(t.Context(), s); err != nil {
					t.Fatalf("%s: %v", s, err)
				}
			}

			events := queryPairs(t, db, `SELECT kind || ' ' || actor, task FROM event ORDER BY seq`)
			got := make([]string, 0, len(events))

			for _, r := range events {
				got = append(got, strings.TrimSpace(r[0]+" "+r[1]))
			}

			if !slices.Equal(got, c.want) {
				t.Errorf("events %q, want %q", got, c.want)
			}
		})
	}
}

// triggeredTables is the tables with a trigger that inserts into event.
func triggeredTables(t *testing.T, db *sql.DB) map[string]bool {
	t.Helper()

	out := map[string]bool{}

	for _, r := range queryPairs(t, db, `SELECT tbl_name, sql FROM sqlite_master WHERE type = 'trigger'`) {
		if strings.Contains(strings.ToLower(r[1]), "insert into event") {
			out[r[0]] = true
		}
	}

	return out
}

func queryPairs(t *testing.T, db *sql.DB, query string) [][2]string {
	t.Helper()

	rows, err := db.QueryContext(t.Context(), query)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}

	defer rows.Close()

	var out [][2]string

	for rows.Next() {
		var p [2]string
		if err = rows.Scan(&p[0], &p[1]); err != nil {
			t.Fatalf("%s: %v", query, err)
		}

		out = append(out, p)
	}

	if err = rows.Err(); err != nil {
		t.Fatalf("%s: %v", query, err)
	}

	return out
}

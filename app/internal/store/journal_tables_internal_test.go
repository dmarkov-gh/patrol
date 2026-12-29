package store

import (
	"database/sql"
	"slices"
	"strings"
	"testing"
)

// unjournaled is each table without an event trigger: derived, or journaled from Go by the recorder named.
var unjournaled = map[string]string{ //nolint:gosec // table names; G101 reads make_pass as a password
	"check_run":        "derived: a log of check attempts",
	"prompt_audit":     "derived: the models already asked about; the ask is what the user sees",
	"feature_known":    "derived: the features patrol has run; feature_off journals a new one turned off",
	"feature_state":    "derived: the last published feature rows",
	"check_state":      "derived: the last published check rows",
	"event":            "derived: the journal itself",
	"gorp_migrations":  "derived: the migration log",
	"disk_sample":      "derived: a log of disk samples",
	"job_run":          "derived: a log of job runs",
	"machine_proc":     "derived: a log of machine samples",
	"launch":           "derived: a log of launches",
	"report_chat":      "derived: the conversation that wrote each report",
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
	"text_size":        "a page preference, pushed to the board",
	"actor_name":       "derived: seeded from agents.yml",
	"debrief":          "derived: a log of debriefs",
	"area_run":         "derived: a log of area runs",
	"devkube_wait":     "derived: the lease queue",
	"board_finding":    "derived: the health job's standing findings",
	"board_figure":     "derived: the health job's figures per day",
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
	"make_pass":        "derived: a cache of a coder's passed make",
	"item_sweep":       "derived: a cache of a finished sweep",
	"pin":              "derived: the page's pins, pushed to the board by the pins commands",
	"pin_setting":      "derived: the pins block's place and fold",
	"user_presence":    "derived: the beats of the page; what they start is journaled",
	"hunt_file":        "derived: the files of a hunt, written with its hunt row, which journals",
	"finding_hit":      "derived: a copy of the steps' findings",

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
	"remote_push":      "Go: remote.Devices",
	"remote_push_key":  "Go: remote.Devices makes it once, with no event",
	"remote_push_row":  "Go: remote.Devices marks a sent row, with the send's event",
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
		{"new feature kept off, then on", []string{
			`INSERT INTO feature_off (feature, by, at) VALUES ('x', 'patrol', 1)`,
			`UPDATE feature_off SET by = 'user', at = 2 WHERE feature = 'x'`,
			`UPDATE feature_off SET by = 'user', at = 3 WHERE feature = 'x'`,
			`DELETE FROM feature_off WHERE feature = 'x'`,
			`INSERT INTO feature_off (feature, by, at) VALUES ('y', 'patrol', 1)`,
			`DELETE FROM feature_off WHERE feature = 'y'`,
		}, []string{"feature.off patrol", "feature.off user", "feature.on user", "feature.off patrol", "feature.on user"}},
		{"power", []string{
			`INSERT INTO power (feature, wanted_at) VALUES ('docker', 5)`,
			`UPDATE power SET "on" = 1, by = 'user', at = 6 WHERE feature = 'docker'`,
			`UPDATE power SET "on" = 0, by = 'user', at = 7 WHERE feature = 'docker'`,
			`UPDATE power SET requested = 'start' WHERE feature = 'docker'`,
			`UPDATE power SET requested = '' WHERE feature = 'docker'`,
			`INSERT INTO power (feature, requested) VALUES ('kind', 'stop')`,
		}, []string{"power.on user", "power.off user", "power.start user", "power.stop user"}},
		{"awake mode", []string{
			`INSERT INTO awake_mode (id, mode, by, at) VALUES (1, 'system', 'user', 1)`,
			`UPDATE awake_mode SET mode = 'display', until_at = 9, by = 'user', at = 2 WHERE id = 1`,
			`UPDATE awake_mode SET at = 3 WHERE id = 1`,
			`UPDATE awake_mode SET mode = '', until_at = 0, by = '', at = 9 WHERE id = 1`,
		}, []string{"awake.mode user", "awake.mode user", "awake.mode patrol"}},
		{"machine low power", []string{
			`INSERT INTO machine_sample (at, low_power) VALUES (1, 0)`,
			`INSERT INTO machine_sample (at, low_power) VALUES (2, 1)`,
			`INSERT INTO machine_sample (at, low_power) VALUES (3, 1)`,
			`INSERT INTO machine_sample (at) VALUES (4)`,
			`INSERT INTO machine_sample (at, low_power) VALUES (5, 1)`,
			`INSERT INTO machine_sample (at, low_power) VALUES (6, 0)`,
		}, []string{"machine.low_power patrol", "machine.low_power patrol"}},
		{"deputy level", []string{
			`INSERT INTO deputy_level (id, level, by, at) VALUES (1, 2, 'user', 1)`,
			`UPDATE deputy_level SET level = 0, at = 2 WHERE id = 1`,
			`UPDATE deputy_level SET level = 0, at = 3 WHERE id = 1`,
		}, []string{"deputy.level user", "deputy.level user"}},
		{"deputy told", []string{
			`INSERT INTO item (id, kind, category, origin, title, state, created, updated) VALUES (7, 'issue', 'bug', 'user', 'typo', 'new', 1, 1)`,
			`INSERT INTO deputy_told (key, mode, item, act, outcome, at) VALUES ('stall', 'act', 7, 'retry', 'did', 1)`,
		}, []string{"deputy.told deputy"}},
		{"deputy told dropped", []string{
			`INSERT INTO item (id, kind, category, origin, title, state, created, updated) VALUES (7, 'issue', 'bug', 'user', 'typo', 'new', 1, 1)`,
			`INSERT INTO deputy_told (key, mode, item, act, outcome, at) VALUES ('stall', 'act', 7, 'retry', 'did', 1)`,
			`DELETE FROM deputy_told WHERE key = 'stall'`,
		}, []string{"deputy.told deputy", "deputy.told user"}},
		{"deputy told of a pruned item", []string{
			`INSERT INTO item (id, kind, category, origin, title, state, created, updated) VALUES (7, 'issue', 'bug', 'user', 'typo', 'new', 1, 1)`,
			`INSERT INTO deputy_told (key, mode, item, act, outcome, at) VALUES ('stall', 'act', 7, 'retry', 'did', 1)`,
			`DELETE FROM item WHERE id = 7`,
		}, []string{"deputy.told deputy"}},
		{"deputy verdict", []string{
			`INSERT INTO item (id, kind, category, origin, title, state, created, updated) VALUES (7, 'issue', 'bug', 'user', 'typo', 'new', 1, 1)`,
			`INSERT INTO deputy_verdict (id, item, ask, approver, level, mode, started) VALUES (1, 7, 3, 'guard', 2, 'trial', 1)`,
			`UPDATE deputy_verdict SET result = 'passed', ended = 2 WHERE id = 1`,
			`UPDATE deputy_verdict SET answered_at = 3 WHERE id = 1`,
			`UPDATE deputy_verdict SET matched = 1 WHERE id = 1`,
			`UPDATE deputy_verdict SET matched = 1 WHERE id = 1`,
		}, []string{"deputy.verdict deputy", "deputy.verdict deputy", "deputy.verdict deputy"}},
		{"deputy summary", []string{
			`INSERT INTO deputy_summary (id, since, until, cause, facts, started) VALUES (1, 1, 2, 'return', '[]', 2)`,
			`UPDATE deputy_summary SET opening = 'x', ended = 3 WHERE id = 1`,
			`UPDATE deputy_summary SET read_at = 4 WHERE id = 1`,
			`UPDATE deputy_summary SET read_at = 5 WHERE id = 1`,
		}, []string{"deputy.summary deputy", "deputy.summary deputy", "deputy.summary user"}},
		{"deputy recheck", []string{
			`INSERT INTO deputy_recheck (item, ask, at) VALUES (7, 3, 1), (8, 4, 1)`,
			`UPDATE deputy_recheck SET settled = 2 WHERE item = 7`,
			`UPDATE deputy_recheck SET settled = 3 WHERE item = 7`,
			`UPDATE deputy_recheck SET batch = 5, message = 5 WHERE item = 7`,
			`UPDATE deputy_recheck SET batch = 5, message = 5 WHERE item = 8`,
			`UPDATE deputy_recheck SET message = 6, sends = 2`,
			`UPDATE deputy_recheck SET answered = 4, "right" = 1 WHERE item = 7`,
			`UPDATE deputy_recheck SET answered = 4 WHERE item = 8`,
			`UPDATE deputy_recheck SET answered = 5 WHERE item = 8`,
		}, []string{"deputy.recheck patrol", "deputy.recheck patrol", "deputy.recheck guard", "deputy.recheck guard"}},
		{"issue expect", []string{
			`INSERT INTO issue_expect (item, title, filer, figure, label, was, target, days) VALUES (7, 'a', 'user', 'rounds', 'rounds', '3.0', '2.0', 7)`,
			`UPDATE issue_expect SET target = '1.0'`,
			`UPDATE issue_expect SET target = '1.0', landed = 1, due = 2`,
			`UPDATE issue_expect SET verdict = 'met', settled = 3`,
			`UPDATE issue_expect SET verdict = '', settled = 0, landed = 0`,
		}, []string{"item.expect patrol", "item.expect patrol", "item.expect patrol"}},
		{"hunt", []string{
			`INSERT INTO hunt (id, at, head, message) VALUES (1, 1, 'abc', 5)`,
			`UPDATE hunt SET ended = 2, result = 'clean' WHERE id = 1`,
			`INSERT INTO hunt (id, at, head, message) VALUES (2, 3, 'abd', 6)`,
		}, []string{"errors.hunt patrol", "errors.hunt patrol", "errors.hunt patrol"}},
		{"finding class", []string{
			`INSERT INTO finding_class (key, kind) VALUES ('phone-targets', 'rule')`,
			`UPDATE finding_class SET issues = 3`,
			`UPDATE finding_class SET state = 'sent', message = 5`,
			`UPDATE finding_class SET state = 'sent', message = 6`,
			`UPDATE finding_class SET state = 'filed', filed = 7`,
		}, []string{"issues.classes patrol", "issues.classes patrol"}},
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

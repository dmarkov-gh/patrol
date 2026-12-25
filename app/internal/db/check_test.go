package db_test

import (
	"testing"

	"patrol/internal/db"
)

func TestCheck(t *testing.T) {
	t.Parallel()

	for _, sql := range []string{
		"select 1",
		"SELECT * FROM note WHERE id = 1;",
		"(select 1) union (select 2)",
		"with x as (select 1) select * from x",
		"table note",
		"values (1), (2)",
		"explain select 1",
		"show search_path",
		"select 'it''s; -- not a \"comment\" /* here */ u&'",
		"select copy_id, committed from note",
		"select * from pg_replication_slots",
		"select * from pg_stat_replication_slots",
		"select * from pg_replication_origin_status",
	} {
		if err := db.Check(sql); err != nil {
			t.Errorf("%q: %v", sql, err)
		}
	}

	for _, sql := range []string{
		"",
		"insert into note values (1)",
		"update note set id = 1",
		"delete from note",
		"do 'begin end'",
		"set transaction read write",
		"begin",
		"select 1; select 2",
		"select $1",
		"select $$x$$",
		"select 1 -- x",
		"select /* x */ 1",
		`select "id" from note`,
		"select U&'\\0061'",
		`select E'\'; delete from note; --'`,
		"select e'x'",
		"select 'open",
		"select 1\x00",
		"with x as (select 1) select set_config('transaction_read_only', 'off', false)",
		"explain analyze select pg_read_file('x')",
		"select lo_import('x')",
		"select pg_terminate_backend(1)",
		"select pg_reload_conf()",
		"select dblink('x', 'y')",
		"select query_to_xml('x', true, false, '')",
		"select ts_stat('x')",
		"select ts_rewrite('a', 'b')",
		"select 1 commit",
		"select copy from note",
		"select pg_wal_replay_pause()",
		"select pg_wal_replay_resume()",
		"select pg_create_physical_replication_slot('s')",
		"select pg_copy_logical_replication_slot('a', 'b')",
		"select pg_drop_replication_slot('s')",
		"select pg_replication_slot_advance('s', '0/0')",
		"select pg_sync_replication_slots()",
		"select * from pg_logical_slot_get_changes('s', null, null)",
		"select pg_logical_emit_message(true, 'p', 'm')",
		"select pg_replication_origin_create('o')",
		"select pg_replication_origin_drop('o')",
		"select pg_replication_origin_advance('o', '0/0')",
		"select pg_replication_origin_session_setup('o')",
		"select pg_replication_origin_session_reset()",
		"select pg_replication_origin_xact_reset()",
	} {
		if db.Check(sql) == nil {
			t.Errorf("%q: passed", sql)
		}
	}
}

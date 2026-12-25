package db

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// errSQL is a query the check refuses.
var errSQL = errors.New("refused SQL")

const sqlSpace = " \t\r\n\f\v"

var (
	firstWord = regexp.MustCompile(`^[a-z_]+`)

	denied = regexp.MustCompile(`read[\s_]+write|transaction_read_only|set_config|characteristics|program|lo_(export|import)` +
		`|pg_(read|write|ls)_|pg_(cancel|terminate)_backend|pg_reload_conf|pg_rotate_logfile|pg_switch_wal|pg_promote` +
		`|pg_create_restore_point|pg_log_backend_memory_contexts|pg_stat_reset|pg_stat_statements_reset|query_to_xml|dblink` +
		`|pg_wal_replay_(pause|resume)|pg_(create|copy)_(physical|logical)_replication_slot|pg_drop_replication_slot` +
		`|pg_replication_slot_advance|pg_sync_replication_slots|pg_logical_slot_|pg_logical_emit_message` +
		`|pg_replication_origin_(create|drop|advance|session_setup|session_reset|xact_)` +
		`|(^|[^a-z0-9_])ts_(stat|rewrite)|(^|[^a-z0-9_])(copy|commit|rollback|abort|begin|savepoint)([^a-z0-9_]|$)`)
)

// planned are the first words of a query EXPLAIN takes, and allowed all a query may start with.
func planned() []string { return []string{"select", "with", "table", "values"} }

func allowed() []string { return append(planned(), "explain", "show") }

// Check refuses all but one reading statement. It refuses `$`, comments, E'…' and quoted identifiers, so its scan and
// Postgres agree where a value ends; the read-only transaction is the bound behind it.
func Check(sql string) error {
	code, err := scan(sql)
	if err != nil {
		return err
	}

	if first := first(code); !slices.Contains(allowed(), first) {
		return fmt.Errorf("%w: a query starts with one of %s", errSQL, strings.Join(allowed(), ", "))
	}

	if m := denied.FindString(strings.ToLower(sql)); m != "" {
		return fmt.Errorf("%w: statement not allowed: %s", errSQL, strings.TrimSpace(m))
	}

	return nil
}

// first is the first word of code past its opening parentheses.
func first(code string) string {
	return firstWord.FindString(strings.ToLower(strings.TrimLeft(code, sqlSpace+"(")))
}

// scan is sql with each '…' value emptied.
func scan(sql string) (string, error) {
	if strings.ContainsAny(sql, "$\x00") {
		return "", fmt.Errorf("%w: $ is not allowed", errSQL)
	}

	var code strings.Builder

	in := false

	for i := 0; i < len(sql); i++ {
		c := sql[i]

		switch {
		case c != '\'' && in:
			continue
		case c != '\'':
		case in && i+1 < len(sql) && sql[i+1] == '\'':
			i++

			continue
		case in:
			in = false
		case i > 0 && (sql[i-1] == 'e' || sql[i-1] == 'E'):
			return "", fmt.Errorf("%w: E'…' strings are not allowed", errSQL)
		default:
			in = true
		}

		code.WriteByte(c)
	}

	out := code.String()

	switch {
	case in:
		return "", fmt.Errorf("%w: unclosed quote", errSQL)
	case strings.Contains(out, "--") || strings.Contains(out, "/*"):
		return "", fmt.Errorf("%w: comments are not allowed", errSQL)
	case strings.Contains(strings.TrimRight(out, sqlSpace+";"), ";"):
		return "", fmt.Errorf("%w: one statement only", errSQL)
	case strings.Contains(out, `"`) || strings.Contains(strings.ToLower(out), "u&"):
		return "", fmt.Errorf("%w: quoted and U& identifiers are not allowed", errSQL)
	}

	return out, nil
}

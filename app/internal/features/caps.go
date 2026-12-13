package features

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"patrol/internal/store"
)

// Capability is one kind of access a feature may use; a dangerous one works only when the user's config grants it.
type Capability string

// The capabilities.
const (
	CapStoreOwn    Capability = "store.own"
	CapStoreRead   Capability = "store.read"
	CapStoreWrite  Capability = "store.write"
	CapStoreDelete Capability = "store.delete"
	CapGitRead     Capability = "git.read"
	CapGitPush     Capability = "git.push"
	CapForgeWrite  Capability = "forge.write"
	CapNetwork     Capability = "network"
	CapFileOutside Capability = "file.outside"
	CapAgentLaunch Capability = "agent.launch"
)

// CapInfo is a capability's name, whether it is dangerous and what it allows.
type CapInfo struct {
	Name      Capability
	Dangerous bool
	Does      string
}

// Capabilities lists every capability in a fixed order.
func Capabilities() []CapInfo {
	return []CapInfo{
		{CapStoreOwn, false, "read and write the feature's own tables"},
		{CapStoreRead, false, "read any table"},
		{CapStoreWrite, true, "write any table"},
		{CapStoreDelete, true, "delete rows of any table"},
		{CapGitRead, false, "read git history and state"},
		{CapGitPush, true, "push to a git remote"},
		{CapForgeWrite, true, "write to the forge: merge requests, comments, tags"},
		{CapNetwork, false, "call hosts on the network"},
		{CapFileOutside, true, "write files outside the feature's own folder"},
		{CapAgentLaunch, false, "launch agents"},
	}
}

// Known says c is a capability.
func (c Capability) Known() bool {
	return slices.ContainsFunc(Capabilities(), func(i CapInfo) bool { return i.Name == c })
}

// Dangerous says c works only when the user's config grants it.
func (c Capability) Dangerous() bool {
	return slices.ContainsFunc(Capabilities(), func(i CapInfo) bool { return i.Name == c && i.Dangerous })
}

// ByConfig is the grantee of a dangerous capability in a Lack: the user's `features.NAME.grants`.
const ByConfig = "config"

// Effective are the capabilities f may use: its declared ones, a dangerous one only when f.Allowed holds it.
func (f *Feature) Effective() []Capability {
	var out []Capability

	for _, c := range f.Caps {
		if !c.Dangerous() || slices.Contains(f.Allowed, c) {
			out = append(out, c)
		}
	}

	return out
}

// CapLacks are the dangerous capabilities each feature of set declares that its config does not grant, sorted.
func CapLacks(set Set) []Lack {
	var out []Lack

	for _, name := range set.PageOrder() {
		f := set[name]

		for _, c := range f.Caps {
			if c.Dangerous() && !slices.Contains(f.Allowed, c) {
				out = append(out, Lack{Feature: name, Verb: string(c), By: ByConfig})
			}
		}
	}

	return out
}

// CheckCaps refuses a capability name no row knows, in Caps or Allowed.
func CheckCaps(name string, f *Feature) error {
	for _, c := range slices.Concat(f.Caps, f.Allowed) {
		if !c.Known() {
			return fmt.Errorf("%w %s: unknown capability %q", ErrCapability, name, c)
		}
	}

	return nil
}

// ErrCapability is a use of access the feature's manifest did not declare, or the user did not grant.
var ErrCapability = errors.New("capability")

// Store hands a feature its database connections, each checked against the feature's capabilities.
type Store struct {
	feature string
	caps    []Capability
	owns    func(table string) bool
	rw, ro  *sql.DB
	fail    func(context.Context, error)
}

// NewStore is the store of feature with the capabilities caps (its Effective ones); owns says whether the feature owns a
// table, rw and ro are the writer and the read pool, fail hears each refusal.
func NewStore(feature string, caps []Capability, owns func(string) bool, rw, ro *sql.DB, fail func(context.Context, error)) *Store {
	if ro == nil {
		ro = rw
	}

	return &Store{feature: feature, caps: caps, owns: owns, rw: rw, ro: ro, fail: fail}
}

// Read is the read connection: it needs store.read or store.own, and refuses a write.
func (s *Store) Read() Conn {
	if !s.has(CapStoreRead) && !s.has(CapStoreOwn) {
		return s.refuse(s.denial(CapStoreRead, ""))
	}

	return Conn{db: s.ro, s: s}
}

// Write is the write connection: it needs store.own or store.write.
func (s *Store) Write() Conn {
	if !s.has(CapStoreOwn) && !s.has(CapStoreWrite) {
		return s.refuse(s.denial(CapStoreOwn, ""))
	}

	return Conn{db: s.rw, s: s, write: true}
}

func (s *Store) has(c Capability) bool { return slices.Contains(s.caps, c) }

func (s *Store) denial(c Capability, table string) error {
	at := ""
	if table != "" {
		at = " on " + table
	}

	return fmt.Errorf("%w: feature %s lacks %s%s", ErrCapability, s.feature, c, at)
}

func (s *Store) refuse(err error) Conn { return Conn{db: refused(err), s: s, denied: err} }

// Conn is a connection a Store hands out; its statements are checked against the feature's tables and capabilities.
type Conn struct {
	db     *sql.DB
	s      *Store
	write  bool
	denied error
	held   *[]error
}

var _ store.Querier = Conn{}

const verbDelete = "delete"

var writeVerbs = []string{verbDelete, "insert", "update", "replace", "create", "drop", "alter"} //nolint:gochecknoglobals // a fixed list

var tableRef = regexp.MustCompile(`(?i)\b(?:from|join|into|update|table|exists)\s+(?:if\s+(?:not\s+)?exists\s+)?([a-z_][a-z0-9_]*)`)

// ExecContext runs a statement the feature may run.
func (c Conn) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if err := c.check(ctx, query); err != nil {
		return nil, err
	}

	res, err := c.db.ExecContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("exec: %w", err)
	}

	return res, nil
}

// QueryContext runs a query the feature may run.
func (c Conn) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if err := c.check(ctx, query); err != nil {
		return nil, err
	}

	rows, err := c.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}

	return rows, nil
}

// QueryRowContext runs a query the feature may run; a refusal comes back from Scan.
func (c Conn) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	if err := c.check(ctx, query); err != nil {
		return refused(err).QueryRowContext(ctx, query)
	}

	return c.db.QueryRowContext(ctx, query, args...)
}

// Tx runs fn in an immediate transaction on a write connection; the handle fn gets checks its statements as the Conn does.
func (c Conn) Tx(ctx context.Context, fn func(ctx context.Context, tx store.Querier) error) error {
	if !c.write {
		return c.report(ctx, c.s.denial(CapStoreOwn, "(read connection)"))
	}

	var held []error

	inTx := c
	inTx.held = &held

	err := store.Tx(ctx, c.db, func(ctx context.Context, tx *sql.Tx) error {
		return fn(ctx, txConn{tx: tx, c: inTx})
	})

	for _, h := range held {
		c.notify(ctx, h)
	}

	return err
}

// check refuses a statement that touches a table the feature may not use that way.
func (c Conn) check(ctx context.Context, query string) error {
	if c.s == nil {
		return nil
	}

	if c.denied != nil {
		return c.report(ctx, c.denied)
	}

	verb, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(query)), " ")
	del, writes := verb == verbDelete, slices.Contains(writeVerbs, verb)

	if writes && !c.write {
		return c.report(ctx, c.s.denial(CapStoreOwn, "(read connection)"))
	}

	for _, m := range tableRef.FindAllStringSubmatch(query, -1) {
		table := m[1]

		switch {
		case writes && !c.s.owns(table) && !c.s.has(CapStoreWrite):
			return c.report(ctx, c.s.denial(CapStoreWrite, table))
		case del && !c.s.owns(table) && !c.s.has(CapStoreDelete):
			return c.report(ctx, c.s.denial(CapStoreDelete, table))
		case !writes && !c.s.owns(table) && !c.s.has(CapStoreRead):
			return c.report(ctx, c.s.denial(CapStoreRead, table))
		}
	}

	return nil
}

// report tells the store's listener about a refusal and returns it; inside Tx the listener hears it after the commit.
func (c Conn) report(ctx context.Context, err error) error {
	if c.held != nil {
		*c.held = append(*c.held, err)

		return err
	}

	c.notify(ctx, err)

	return err
}

func (c Conn) notify(ctx context.Context, err error) {
	if c.s != nil && c.s.fail != nil {
		c.s.fail(ctx, err)
	}
}

type txConn struct {
	tx *sql.Tx
	c  Conn
}

func (t txConn) ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error) {
	if err := t.c.check(ctx, q); err != nil {
		return nil, err
	}

	res, err := t.tx.ExecContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("exec: %w", err)
	}

	return res, nil
}

func (t txConn) QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	if err := t.c.check(ctx, q); err != nil {
		return nil, err
	}

	rows, err := t.tx.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}

	return rows, nil
}

func (t txConn) QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row {
	if err := t.c.check(ctx, q); err != nil {
		return refused(err).QueryRowContext(ctx, q)
	}

	return t.tx.QueryRowContext(ctx, q, args...)
}

// Access is how an sdk service uses its tables in one call.
type Access int

// The accesses, each including the ones before it.
const (
	Reads Access = iota
	Writes
	Deletes
	// AsOpened is Writes on a write connection, else Reads: what a repository over the connection may do.
	AsOpened
)

// ServiceDB is the database handle under c for an sdk service, the vetted API over the core tables: c must be the kind of
// connection a needs, else every call of the handle fails with the refusal. The table capabilities guard a feature's own
// statements, not a service's. Only sdk packages call it.
func ServiceDB(c Conn, a Access) *sql.DB {
	if c.s == nil {
		return c.db
	}

	if err := c.serviceCheck(a); err != nil {
		return refusedHeard(err, c.report)
	}

	return c.db
}

// Service is q as an sdk service runs its statements: a Conn or its transaction is checked as ServiceDB does and yields
// the handle under it; any other querier stays.
func Service(q store.Querier, a Access) store.Querier {
	switch v := q.(type) {
	case Conn:
		return ServiceDB(v, a)
	case txConn:
		if v.c.s == nil {
			return v.tx
		}

		if err := v.c.serviceCheck(a); err != nil {
			return refusedHeard(err, v.c.report)
		}

		return v.tx
	}

	return q
}

func (c Conn) serviceCheck(a Access) error {
	if c.denied != nil {
		return c.denied
	}

	if a != Reads && a != AsOpened && !c.write {
		return c.s.denial(CapStoreOwn, "(read connection)")
	}

	return nil
}

// refused is a database handle whose every use fails with err.
func refused(err error) *sql.DB { return sql.OpenDB(refusal{err: err}) }

// refusedHeard is refused that tells hear of the refusal at its first use.
func refusedHeard(err error, hear func(context.Context, error) error) *sql.DB {
	return sql.OpenDB(refusal{err: err, hear: hear})
}

type refusal struct {
	err  error
	hear func(context.Context, error) error
}

func (r refusal) Connect(ctx context.Context) (driver.Conn, error) {
	if r.hear != nil {
		return nil, r.hear(ctx, r.err)
	}

	return nil, r.err
}
func (r refusal) Driver() driver.Driver { return refusedDriver{err: r.err} }

type refusedDriver struct{ err error }

func (d refusedDriver) Open(string) (driver.Conn, error) { return nil, d.err }

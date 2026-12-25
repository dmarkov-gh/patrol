package db

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/sync/errgroup"

	"patrol/internal/secret"
)

const (
	credentialWait = 30 * time.Second
	// bodySlack is what one protocol message may hold beyond the byte limit, such as the plan of many partitions.
	bodySlack = 8 << 20
	// serverSlack is how long the server's own timeout lies past patrol's, the bound for a cancel that got lost.
	serverSlack = 5 * time.Second

	serviceName = "patrol"
	settingOn   = "on"

	// parseFixed gives pgconn's parser every setting it would read from the environment and the home directory and could
	// fail on; connect sets the ones that count on the parsed config.
	parseFixed = "host=127.0.0.1 port=5432 dbname=postgres user=postgres " + fieldPassword + "=unused passfile=/dev/null " +
		"sslmode=disable sslcertmode=disable sslrootcert='' sslcert='' sslkey='' ssl" + fieldPassword + "='' sslsni=1 " +
		"sslnegotiation=postgres target_session_attrs=any connect_timeout=0 min_protocol_version=3.0 " +
		"max_protocol_version=3.0 channel_binding=prefer require_auth='' service=" + serviceName + " servicefile='%s'"
)

var errConnect = errors.New("connect")

// access is what a target's credential fields came to.
type access struct {
	user, password, host, database string
	port                           uint16
}

// readAccess runs the commands of t's credential fields. The user's goes first, so that a store that asks to unlock asks
// once, the others together.
func readAccess(ctx context.Context, t *Target) (*access, error) {
	var (
		a    access
		port string
	)

	fields := []struct {
		name string
		v    Value
		to   *string
	}{
		{fieldUser, t.User, &a.user}, {fieldPassword, t.Password.Value, &a.password}, {fieldDatabase, t.Database, &a.database},
		{fieldHost, t.Host, &a.host}, {fieldPort, t.Port, &port},
	}

	read := func(ctx context.Context, i int) error {
		f := fields[i]
		if len(f.v.Argv) == 0 {
			*f.to = f.v.Literal

			return nil
		}

		out, err := secret.Command(ctx, f.v.Argv, credentialWait)
		if err != nil {
			return fmt.Errorf("read the %s: %w", f.name, err)
		}

		if out == "" {
			return fmt.Errorf("%w: the command of %s printed nothing", errTarget, f.name)
		}

		*f.to = out

		return nil
	}

	if err := read(ctx, 0); err != nil {
		return nil, err
	}

	g, gctx := errgroup.WithContext(ctx)
	for i := 1; i < len(fields); i++ {
		g.Go(func() error { return read(gctx, i) })
	}

	if err := g.Wait(); err != nil {
		return nil, err //nolint:wrapcheck // read names the field
	}

	if t.Pod != nil {
		return &a, nil
	}

	if !plainHost(a.host) {
		return nil, fmt.Errorf("%w: host is no host name", errTarget)
	}

	var err error

	a.port, err = portOf(port)

	return &a, err
}

// scrub hides a's password, user and host in text.
func (a *access) scrub(text string) string {
	if a == nil {
		return text
	}

	if a.password != "" {
		text = strings.ReplaceAll(text, a.password, secret.Redacted)
	}

	for _, s := range []string{a.user, a.host} {
		if s == "" {
			continue
		}

		whole := regexp.MustCompile(`(^|[^A-Za-z0-9_])` + regexp.QuoteMeta(s) + `($|[^A-Za-z0-9_])`)
		// Two matches that share a separator need a second pass.
		for range 2 {
			text = whole.ReplaceAllString(text, "${1}"+secret.Redacted+"${2}")
		}
	}

	return text
}

// writeService writes the empty service that keeps PGSERVICE and ~/.pg_service.conf out of the parser.
func (s *Server) writeService() error {
	if err := os.WriteFile(s.serviceFile(), []byte("["+serviceName+"]\n"), 0o600); err != nil {
		return fmt.Errorf("db service file: %w", err)
	}

	return nil
}

func (s *Server) serviceFile() string { return filepath.Join(s.dir, "service.conf") }

// connect opens a read-only session of t over r; its error names no credential.
func (s *Server) connect(ctx context.Context, t *Target, a *access, r *route) (*pgconn.PgConn, error) {
	path := strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s.serviceFile())

	c, err := pgconn.ParseConfig(fmt.Sprintf(parseFixed, path))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errConnect, err)
	}

	c.Host, c.Port = loopback, defaultPort
	c.User, c.Password, c.Database = a.user, a.password, a.database
	c.DialFunc = r.dial
	c.MaxProtocolMessageBodyLen = int(t.Bytes) + bodySlack
	c.RuntimeParams = map[string]string{
		"application_name":              "patrol",
		"client_encoding":               "UTF8",
		"default_transaction_read_only": settingOn,
		"standard_conforming_strings":   settingOn,
		"statement_timeout":             strconv.FormatInt((t.Timeout + serverSlack).Milliseconds(), 10),
	}

	if t.SearchPath != "" {
		c.RuntimeParams["search_path"] = t.SearchPath
	}

	if t.Direct != nil {
		c.Host, c.Port = a.host, a.port
	}

	c.TLSConfig, c.Fallbacks = tlsOf(t, a)

	pg, err := pgconn.ConnectConfig(ctx, c)
	if err != nil {
		return nil, connectError(ctx, err, r)
	}

	return pg, nil
}

// tlsOf is the TLS of t. A tunnel is already encrypted, so TLS inside it takes any certificate, and none when the server
// has no TLS.
func tlsOf(t *Target, a *access) (*tls.Config, []*pgconn.FallbackConfig) {
	unverified := &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12} //nolint:gosec // the tunnel, or tls: require

	switch {
	case t.Direct == nil:
		return unverified, []*pgconn.FallbackConfig{{Host: loopback, Port: defaultPort}}
	case t.Direct.TLS == TLSOff:
		return nil, nil
	case t.Direct.TLS == TLSRequire:
		return unverified, nil
	}

	return &tls.Config{ServerName: a.host, MinVersion: tls.VersionTLS12}, nil
}

// connectError is what the caller may see of a failed connect: pgconn's own text holds the host, user and database.
func connectError(ctx context.Context, err error, r *route) error {
	var (
		pgErr  *pgconn.PgError
		cert   *tls.CertificateVerificationError
		netErr net.Error
	)

	switch {
	case ctx.Err() != nil:
		return fmt.Errorf("%w: %w", errConnect, ctx.Err())
	case errors.As(err, &pgErr):
		return &stateError{state: pgErr.Code, text: "connect: Postgres refused the session, SQLSTATE " + pgErr.Code}
	case errors.As(err, &cert):
		return fmt.Errorf("%w: the server's certificate does not verify", errConnect)
	case strings.Contains(err.Error(), "server refused TLS connection"):
		return fmt.Errorf("%w: the server has no TLS", errConnect)
	}

	what := "the connection failed"
	if errors.As(err, &netErr) && netErr.Timeout() {
		what = "the connection timed out"
	}

	if why := r.why(); why != "" {
		what += ": " + why
	}

	return fmt.Errorf("%w: %s", errConnect, what)
}

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"

	"patrol/internal/patrol"
	"patrol/internal/sock"
)

// PageCmd is `patrol page`.
type PageCmd struct {
	View PageView `cmd:"" help:"inside the chat of an agent with the area role and the cmux browser (designer, renovator): prints a one-time URL of patrol's page, read-only; after a restart of patrol run it again"`
}

// PageView is `page view`.
type PageView struct{}

// Run prints the URL the running patrol mints for the calling chat; a refusal exits with its text.
func (*PageView) Run(k *Ctx) error {
	reply, err := k.view(k.Context, &patrol.ViewRequest{Session: k.caller().session})
	if err != nil {
		return err
	}

	if reply.Refused != "" {
		return exitError{errors.New(reply.Refused), exitUsage}
	}

	fmt.Println(reply.URL)

	return nil
}

// view asks the running patrol for a page view URL over the view socket, or the test's own.
func (c *Ctx) view(ctx context.Context, req *patrol.ViewRequest) (patrol.ViewReply, error) {
	if c.views != nil {
		return c.views(ctx, req)
	}

	var reply patrol.ViewReply

	path, err := patrol.ViewSocket()
	if err != nil {
		return reply, err
	}

	err = askSocket(ctx, path, filepath.Base(path), req, &reply)

	return reply, err
}

// askSocket sends req to the running patrol's socket at path and reads its answer into reply; prefix names a failed
// exchange.
func askSocket(ctx context.Context, path, prefix string, req, reply any) error {
	conn, err := sock.Dial(ctx, path)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrNotRunning, err)
	}

	defer func() { _ = conn.Close() }()

	err = json.NewEncoder(conn).Encode(req)
	if err == nil {
		err = json.NewDecoder(conn).Decode(reply)
	}

	if err != nil {
		return fmt.Errorf("%s: %w", prefix, err)
	}

	return nil
}

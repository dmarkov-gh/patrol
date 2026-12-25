package patrol

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"time"

	"patrol/internal/preview"
	"patrol/internal/sock"
	"patrol/internal/supervise"
	"patrol/internal/web"
)

// viewWait bounds one page view request on the socket.
const viewWait = 10 * time.Second

// ViewRequest asks for a page view URL for Session.
type ViewRequest struct {
	Session string `json:"session"`
}

// ViewReply is the one-time URL of the read-only page view, or why it is refused.
type ViewReply struct {
	URL     string `json:"url,omitempty"`
	Refused string `json:"refused,omitempty"`
}

// PageView mints a page view URL for the session name, which only a session that ViewsPage gets.
func (p *Patrol) PageView(ctx context.Context, name string) ViewReply {
	s, err := p.sessions.Get(ctx, name)

	switch {
	case err != nil:
		return ViewReply{Refused: err.Error()}
	case s == nil || !s.ViewsPage():
		return ViewReply{Refused: "only a running chat of an area agent (designer, renovator) with the cmux browser sees patrol's page"}
	}

	url, err := p.web.ViewKeyURL()
	if err != nil {
		return ViewReply{Refused: err.Error()}
	}

	return ViewReply{URL: url}
}

// startPageView serves the read-only page view and its URLs; a failure leaves the page itself running.
func (p *Patrol) startPageView(ctx context.Context) {
	if err := p.web.SetView(web.Offset(p.web.Addr(), preview.PageViewPort)); err != nil {
		p.board.Failf(ctx, "page-view", "page view: %v", err)

		return
	}

	for name, fn := range map[string]func(context.Context) error{"page view": p.web.RunView, "page view urls": p.servePageViews} {
		p.loops.Go(name, supervise.Loop, func() {
			if err := recovering(func() error { return fn(ctx) }); err != nil && ctx.Err() == nil {
				p.board.Failf(ctx, name, "%s: %v", name, err)
			}
		})
	}
}

// servePageViews answers each ViewRequest the view socket brings, one connection at a time, until ctx ends.
func (p *Patrol) servePageViews(ctx context.Context) error {
	path, err := ViewSocket()
	if err != nil {
		return err
	}

	if err = serveSocket(ctx, path, p.servePageView); err != nil {
		return fmt.Errorf("view socket: %w", err)
	}

	return nil
}

// serveSocket hands serve each connection to the socket at path, one at a time, until ctx ends.
func serveSocket(ctx context.Context, path string, serve func(context.Context, net.Conn)) error {
	l, err := sock.Listen(ctx, path)
	if err != nil {
		return err
	}

	defer context.AfterFunc(ctx, func() { _ = l.Close() })()

	for {
		conn, err := l.Accept()

		switch {
		case err == nil:
			serve(ctx, conn)
		case ctx.Err() != nil:
			return nil
		default:
			return fmt.Errorf("accept: %w", err)
		}
	}
}

func (p *Patrol) servePageView(ctx context.Context, conn net.Conn) {
	defer func() { _ = conn.Close() }()

	_ = conn.SetDeadline(time.Now().Add(viewWait))

	var (
		req   ViewRequest
		reply ViewReply
	)

	if err := json.NewDecoder(conn).Decode(&req); err != nil {
		reply.Refused = "bad request: " + err.Error()
	} else {
		reply = p.PageView(ctx, req.Session)
	}

	if err := json.NewEncoder(conn).Encode(reply); err != nil {
		fmt.Fprintln(p.log, "patrol: page view:", err)
	}
}

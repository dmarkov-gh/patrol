package patrol

import (
	"strings"
	"testing"

	"patrol/internal/session"
	"patrol/internal/web"
)

func TestPageView(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()

	srv, err := web.New(&web.Config{Addr: "127.0.0.1:7307"}, nil)
	noErr(t, err)
	noErr(t, srv.SetView("127.0.0.1:7362"))

	p.web = srv

	for _, s := range []session.Session{
		{Name: "chat-agent-designer", Kind: session.KindChat, State: session.StateRunning, Browser: true},
		{Name: "chat-agent-renovator", Kind: session.KindChat, State: session.StateRunning, Browser: true},
		{Name: "chat-agent-coder", Kind: session.KindChat, State: session.StateRunning, Browser: true},
		{Name: "chat-agent-guard", Kind: session.KindChat, State: session.StateEnded, Browser: true},
		{Name: "chat-1", Kind: session.KindChat, State: session.StateRunning, Browser: true},
		{Name: "chat-DEMO-1", Kind: session.KindChat, Task: "DEMO-1", State: session.StateRunning, Browser: true},
	} {
		s.Cwd = t.TempDir()
		noErr(t, p.sessions.Put(ctx, &s))
	}

	for _, name := range []string{"chat-agent-designer", "chat-agent-renovator"} {
		if r := p.PageView(ctx, name); r.Refused != "" || !strings.HasPrefix(r.URL, "http://127.0.0.1:7362/patrol?k=") {
			t.Errorf("%s: %+v, want a URL", name, r)
		}
	}

	for _, name := range []string{"chat-agent-coder", "chat-agent-guard", "chat-1", "chat-DEMO-1", "chat-gone", ""} {
		if r := p.PageView(ctx, name); r.Refused == "" || r.URL != "" {
			t.Errorf("%q: %+v, want a refusal", name, r)
		}
	}
}

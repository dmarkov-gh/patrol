package tracker

import "testing"

func TestParseSession(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		want Session
	}{
		{"item:897:coder:12", Session{Kind: SessionStep, Item: 897, Role: "coder", Step: 12}},
		{"DEMO-1", Session{Kind: SessionPlanner, Key: "DEMO-1"}},
		{"NOTASK-x", Session{Kind: SessionPlanner, Key: "NOTASK-x"}},
		{"chat-DEMO-1", Session{Kind: SessionResearchChat, Key: "DEMO-1"}},
		{"chat-agent-keeper", Session{Kind: SessionAgentChat, Agent: "keeper"}},
		{"chat-review-5", Session{Kind: SessionReviewChat}},
		{"chat-1107-2120", Session{Kind: SessionChat}},
		{"chat-", Session{Kind: SessionChat}},
		{"chat-agent-", Session{Kind: SessionChat}},
		{"chat-review-x", Session{Kind: SessionChat}},
		{"rollout:svc:env:ref", Session{Kind: SessionRollout}},
		{"ask:sage:1", Session{Kind: SessionAsk, Agent: "sage"}},
		{"ask:", Session{Kind: SessionAsk}},
		{"area:keeper:1", Session{Kind: SessionArea, Agent: "keeper"}},
		{"area:keeper", Session{Kind: SessionArea, Agent: "keeper"}},
	} {
		tc.want.Name = tc.name

		if got, ok := ParseSession(tc.name); !ok || got != tc.want {
			t.Errorf("%q: %+v %t, want %+v", tc.name, got, ok, tc.want)
		}
	}

	for _, name := range []string{"", "item:0:coder:1", "item:5:coder:0", "item:5::1", "item:a:coder:1", "item:5:coder",
		"KEY", "K-1", "launch", "DEMO-1:repo", "other:897:coder:1"} {
		if got, ok := ParseSession(name); ok {
			t.Errorf("%q: %+v", name, got)
		}
	}
}

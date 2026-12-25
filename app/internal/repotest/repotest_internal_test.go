package repotest

import "testing"

func TestPathKeys(t *testing.T) {
	t.Parallel()

	tests := []struct {
		elem []string
		want string
	}{
		{[]string{".claude/worker/brief.md"}, "PATROL_TREE__claude_worker"},
		{[]string{".claude", "worker", "brief.md"}, "PATROL_TREE__claude_worker"},
		{[]string{".claude", "agents"}, "PATROL_TREE__claude_agents"},
		{[]string{".claude/settings.json"}, "PATROL_TREE__claude"},
		{[]string{".claude"}, TreeEnv},
		{[]string{"ui", "src"}, "PATROL_TREE_ui"},
		{[]string{"config.example.yml"}, "PATROL_TREE_ROOT"},
		{nil, TreeEnv},
		{[]string{"."}, TreeEnv},
	}
	for _, tc := range tests {
		if got := pathKey(tc.elem); got != tc.want {
			t.Errorf("pathKey(%q) = %q, want %q", tc.elem, got, tc.want)
		}
	}
}

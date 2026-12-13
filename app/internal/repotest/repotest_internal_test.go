package repotest

import (
	"slices"
	"testing"
)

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
	}
	for _, tc := range tests {
		if got := pathKey(tc.elem); got != tc.want {
			t.Errorf("pathKey(%q) = %q, want %q", tc.elem, got, tc.want)
		}
	}
}

func TestKeysExcept(t *testing.T) {
	t.Parallel()

	environ := []string{
		"PATROL_TREE=a", "PATROL_TREE_ROOT=b", "PATROL_TREE_ui=c", "PATROL_TREE__claude_agents=d",
		"PATROL_TREE_scripts=e", "OTHER=1",
	}
	want := []string{"PATROL_TREE_ROOT", "PATROL_TREE__claude_agents", "PATROL_TREE_scripts"}

	if got := keysExcept(environ, []string{"ui"}); !slices.Equal(got, want) {
		t.Errorf("keysExcept = %q, want %q", got, want)
	}
}

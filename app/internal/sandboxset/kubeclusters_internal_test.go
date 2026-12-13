package sandboxset

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSettingsAddsKubeClusters(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write(t, filepath.Join(root, ".claude", "settings.json"), `{"autoMode":{"allow":["read"]}}`)
	write(t, filepath.Join(root, "config.yml"),
		"rollouts:\n  kube:\n    clusters:\n      s0: {env: stage, allow: [exec]}\n      kind: {allow: [all]}\n")

	s, err := Settings(testRoles, root, "", nil)
	if err != nil {
		t.Fatal(err)
	}

	var doc map[string]any
	if err := json.Unmarshal([]byte(s), &doc); err != nil {
		t.Fatal(err)
	}

	env, allow := list(doc, "autoMode", "environment"), list(doc, "autoMode", "allow")
	if len(env) != 2 || env[0] != "$defaults" || !strings.Contains(env[1], "kind (logs, all), s0 (logs, exec)") {
		t.Errorf("environment %v", env)
	}

	if len(allow) != 4 || !slices.Equal(allow[:2], []string{"$defaults", "read"}) ||
		!strings.HasPrefix(allow[2], "On kube context kind:") || !strings.HasPrefix(allow[3], "On kube context s0:") {
		t.Errorf("allow %v", allow)
	}
}

func TestSettingsWithoutKubeClusters(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write(t, filepath.Join(root, ".claude", "settings.json"), `{}`)
	write(t, filepath.Join(root, "config.yml"), "rollouts:\n  kube:\n    clusters: {}\n")

	s, err := Settings(testRoles, root, "", nil)
	if err != nil {
		t.Fatal(err)
	}

	if strings.Contains(s, "autoMode") {
		t.Errorf("autoMode emitted: %s", s)
	}
}

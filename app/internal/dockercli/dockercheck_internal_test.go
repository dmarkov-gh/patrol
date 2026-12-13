package dockercli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUsesDocker(t *testing.T) {
	t.Parallel()

	targets := []string{"test", "docker-fix", "lint"}

	for name, tc := range map[string]struct {
		files   map[string]string
		targets []string
		want    bool
	}{
		"literal rule":     {map[string]string{"Makefile": "test:\n\tgo test\n\ndocker-fix: build\n\tdocker run x\n"}, targets, true},
		"pattern rule":     {map[string]string{"Makefile": "docker-%:\n\techo $*\n"}, targets, true},
		"rule in a mk":     {map[string]string{"Makefile": "test:\n\tgo test\n", "ci.mk": "docker-fix:\n\tdocker run x\n"}, targets, true},
		"one of many":      {map[string]string{"Makefile": "lint docker-fix:\n\tx\n"}, targets, true},
		"no Makefile":      {nil, targets, false},
		"no docker rule":   {map[string]string{"Makefile": "test:\n\tgo test\nlint:\n\tx\n"}, targets, false},
		"not a target":     {map[string]string{"Makefile": "docker-up:\n\tx\n"}, targets, false},
		"no docker target": {map[string]string{"Makefile": "docker-fix:\n\tx\n"}, []string{"test", "lint"}, false},
		"recipe line":      {map[string]string{"Makefile": "test:\n\tdocker-fix: not a rule\n"}, targets, false},
		"variable":         {map[string]string{"Makefile": "docker-fix := 1\ntest:\n\tx\n"}, targets, false},
		"comment":          {map[string]string{"Makefile": "# docker-fix: x\n"}, targets, false},
		"nested mk":        {map[string]string{"sub/ci.mk": "docker-fix:\n\tx\n"}, targets, false},
		"recipe runs docker": {map[string]string{
			"Makefile": ".PHONY: test\ntest:\n# in an image\nifdef CI\n\t@echo a\nendif\n\n\tcd x && A=1 docker run --rm \\\n\t\timg\n",
		}, targets, true},
		"inline recipe":       {map[string]string{"Makefile": "test: ; docker-compose up\n"}, targets, true},
		"docker in a path":    {map[string]string{"Makefile": "test:\n\techo docker\n\t./img/docker-x/run \\\n\t\treg/docker-x/a:1\n"}, targets, false},
		"another rule's call": {map[string]string{"Makefile": "test:\n\tgo test\nimage:\n\tdocker build .\n"}, targets, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			w := t.TempDir()

			for rel, body := range tc.files {
				p := filepath.Join(w, rel)
				if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
					t.Fatal(err)
				}

				if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			if got := UsesDocker(w, tc.targets); got != tc.want {
				t.Errorf("UsesDocker = %v, want %v", got, tc.want)
			}
		})
	}
}

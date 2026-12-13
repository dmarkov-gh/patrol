package patrol

import (
	"os"
	"path/filepath"
	"testing"

	"patrol/internal/dockercli"
	"patrol/internal/gate"
	"patrol/internal/paths"
	"patrol/internal/repocfg"
)

func TestRunChecksUseDocker(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		check string
		want  bool
	}{
		"make recipe":   {"run:make check", true},
		"docker itself": {"run:docker compose run lint", true},
		"no docker":     {"run:yamllint .", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			local, w := t.TempDir(), t.TempDir()

			for path, body := range map[string]string{
				filepath.Join(local, repocfg.EntriesFile): "gitlab/a/b:\n  checks: ['" + tc.check + "']\n",
				filepath.Join(w, "Makefile"):              "check:\n\tdocker run --rm img\n",
			} {
				if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			p := &Patrol{paths: &paths.Paths{Local: local}, gate: &gate.Config{}, containers: dockercli.Runtime{}}

			if got := (runnerSteps{p}).UsesDocker("gitlab/a/b", w); got != tc.want {
				t.Errorf("UsesDocker = %v, want %v", got, tc.want)
			}
		})
	}
}

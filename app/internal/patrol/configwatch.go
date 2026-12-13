package patrol

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"patrol/internal/config"
)

// failConfig is the board problem of a config.yml the running build refuses.
const failConfig = "config"

// cfgStamp is the mtime and size of config.yml at the last check.
type cfgStamp struct {
	mtime int64
	size  int64
}

// CheckConfigFile runs `config check` of this build when config.yml's mtime or size moved since the last pass; a
// refusal is a board problem and one patrol.error, a later pass of the file clears it.
func (p *Patrol) CheckConfigFile(ctx context.Context) error {
	fi, err := os.Stat(config.File(p.paths.Root))
	if err != nil {
		return nil //nolint:nilerr // no file: nothing to refuse
	}

	stamp := cfgStamp{mtime: fi.ModTime().UnixNano(), size: fi.Size()}

	p.cfgMu.Lock()
	seen := p.cfgSeen
	p.cfgSeen = &stamp
	p.cfgMu.Unlock()

	if seen != nil && *seen == stamp {
		return nil
	}

	run := p.configCheck
	if run == nil {
		run = p.runConfigCheck
	}

	msg, err := run(ctx)
	if err != nil {
		p.board.Failf(ctx, failConfig, "config.yml, edited %s, is refused by this build: %s; the next start fails",
			fi.ModTime().Format("15:04"), cmp.Or(msg, err.Error()))

		return nil
	}

	p.board.Dismiss(failConfig)

	return nil
}

// runConfigCheck runs this binary's `config check`; a refusal is its message and the error.
func (p *Patrol) runConfigCheck(ctx context.Context) (string, error) {
	bin, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("executable: %w", err)
	}

	cmd := exec.CommandContext(ctx, bin, "config", "check")
	cmd.Dir = p.paths.Root

	out, err := cmd.CombinedOutput()
	if err != nil {
		return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(out)), "patrol:")), err
	}

	return "", nil
}

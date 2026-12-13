package security

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	"patrol/internal/gate"
)

const (
	replTimeout = 20 * time.Second // the default of Env.ReplTimeout
	replStderr  = 500
)

// replScript prints the names of the REPL's global scope, running no cell. writeSync and exit keep a piped
// write whole and a pending timer from holding node.
const replScript = `
const fs = require("node:fs");
try {
  const path = require("node:path"), vm = require("node:vm");
  const dir = process.argv[1];
  const ctx = vm.createContext({});
  for (const f of JSON.parse(fs.readFileSync(path.join(dir, "manifest.json"), "utf8")).repl) {
    const file = path.join(dir, f);
    vm.runInContext(fs.readFileSync(file, "utf8"), ctx, { filename: file });
  }
  const repl = ctx.CmuxBrowserRepl.replHost.createBrowserRepl({
    host: { tmpdir: "/nonexistent/tmp", cwd: "/nonexistent/cwd", homedir: "/nonexistent/home" },
    driver: { on: () => () => {}, call: () => new Promise(() => {}) },
  });
  fs.writeSync(1, JSON.stringify(Object.getOwnPropertyNames(repl.scope)));
  process.exit(0);
} catch (e) {
  fs.writeSync(2, String(e));
  process.exit(1);
}
`

func replChecks() []Check {
	return []Check{{ID: "repl-globals", Area: areaGate, What: "the browser gate knows every global of cmux's REPL", Run: checkREPLGlobals}}
}

func checkREPLGlobals(ctx context.Context, env *Env) error {
	if env.REPL == "" {
		return fmt.Errorf("%w: no REPL runtime", errSkipped)
	}

	names, err := replScope(ctx, env.REPL, env.ReplTimeout)
	if err != nil {
		return err
	}

	// Each source of the scope gives one of these, so a list lacking one is partial.
	for m := range strings.FieldsSeq("setTimeout __cmuxImport fs page sites tools") {
		if !slices.Contains(names, m) {
			return fail("the REPL scope of %s is partial: no %s among %d names", env.REPL, m, len(names))
		}
	}

	if unknown := gate.UnknownGlobals(names); len(unknown) > 0 {
		return fail("REPL globals the browser gate does not know: %s", strings.Join(unknown, " "))
	}

	return nil
}

func replScope(ctx context.Context, dir string, timeout time.Duration) ([]string, error) {
	node, err := exec.LookPath("node")
	if err != nil {
		return nil, fmt.Errorf("read the REPL scope: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, cmp.Or(timeout, replTimeout))
	defer cancel()

	cmd := exec.CommandContext(ctx, node, "-e", replScript, dir)
	cmd.Env, cmd.Dir, cmd.WaitDelay = []string{}, "/", time.Second

	out, err := cmd.Output()

	var exit *exec.ExitError

	switch {
	case ctx.Err() != nil:
		return nil, fmt.Errorf("read the REPL scope of %s: %w", dir, ctx.Err())
	case errors.As(err, &exit):
		msg := strings.TrimSpace(string(exit.Stderr))

		return nil, fail("read the REPL scope of %s: %v: %s", dir, err, msg[:min(len(msg), replStderr)])
	case err != nil:
		return nil, fmt.Errorf("read the REPL scope of %s: %w", dir, err)
	}

	var names []string
	if err := json.Unmarshal(out, &names); err != nil {
		return nil, fmt.Errorf("read the REPL scope of %s: %w", dir, err)
	}

	return names, nil
}

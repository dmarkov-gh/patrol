package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"patrol/internal/containers"
	"patrol/internal/gate"
	"patrol/internal/proc"
)

// refuseFreshLong refuses --fresh-volumes for a target this call would run detached.
func refuseFreshLong(fresh bool, long map[string]time.Duration, target, work string, who caller) error {
	if _, detached := longTarget(long, target, work, who); !fresh || !detached {
		return nil
	}

	return exitError{fmt.Errorf("%w: make %s runs detached, which --fresh-volumes does not cover", errUsage, target), exitUsage}
}

// removeFreshVolumes removes the volumes of the run named by prefix.
func removeFreshVolumes(parent context.Context, waits makeWaits, prefix string) {
	removeVolumes(parent, waits, prefix, func(string) bool { return true })
}

// removeOrphanVolumes removes the fresh volumes of runs whose copy is gone from dir, as a killed run leaves them.
func removeOrphanVolumes(parent context.Context, waits makeWaits, dir string) {
	removeVolumes(parent, waits, containers.FreshVolumes, func(name string) bool {
		id, _, ok := strings.Cut(strings.TrimPrefix(name, containers.FreshVolumes), "-")
		if !ok || id == "" {
			return false
		}

		_, err := os.Lstat(filepath.Join(dir, id))

		return errors.Is(err, os.ErrNotExist)
	})
}

// removeVolumes removes the volumes starting with prefix that gone accepts, a cancel of parent notwithstanding; a
// failure is only a warning.
func removeVolumes(parent context.Context, waits makeWaits, prefix string, gone func(name string) bool) {
	if waits.rt == nil {
		return
	}

	var warn io.Writer = os.Stderr
	if waits.log != nil {
		warn = waits.log
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), cmp.Or(waits.stop, gate.DefaultMakeStopTimeout))
	defer cancel()

	argv := waits.rt.VolumeListArgv(prefix)

	out, err := proc.Output(ctx, argv[0], argv[1:]...)
	if err != nil {
		fmt.Fprintf(warn, "patrol make: list the volumes %s*: %v\n", prefix, err)

		return
	}

	names := slices.DeleteFunc(strings.Fields(string(out)), func(n string) bool {
		return !strings.HasPrefix(n, prefix) || !gone(n)
	})
	if len(names) == 0 {
		return
	}

	argv = waits.rt.VolumeRemoveArgv(names)
	if _, err = proc.Output(ctx, argv[0], argv[1:]...); err != nil {
		fmt.Fprintf(warn, "patrol make: remove the volumes %s: %v\n", strings.Join(names, " "), err)
	}
}

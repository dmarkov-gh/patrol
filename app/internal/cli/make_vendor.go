package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"patrol/internal/flow"
)

// vendorTarget is the first of the repo's targets with a rule in w's Makefile that outputs node_modules, to run before
// target; "" when w has no package.json or has node_modules, or target is not a repo target or outputs it itself.
func vendorTarget(w, target string, targets []string, outputs map[string][]string) string {
	if !slices.Contains(targets, target) || slices.Contains(outputs[target], nodeModules) {
		return ""
	}

	if fi, err := os.Stat(filepath.Join(w, "package.json")); err != nil || !fi.Mode().IsRegular() {
		return ""
	}

	if _, err := os.Lstat(filepath.Join(w, nodeModules)); err == nil {
		return ""
	}

	for _, t := range flow.MakefileTargets(w, targets) {
		if slices.Contains(outputs[t], nodeModules) {
			return t
		}
	}

	return ""
}

const nodeModules = "node_modules"

// vendorFirst runs the vendor target before target; a failed vendor run stops there, the error naming both targets and
// wrapping the run's own, so its exit code stays. An empty vendor does nothing.
func vendorFirst(vendor, target string, run func(target string) error) error {
	if vendor == "" {
		return nil
	}

	fmt.Fprintf(os.Stderr, "make: node_modules is missing, so %s runs before %s\n", vendor, target)

	if err := run(vendor); err != nil {
		return fmt.Errorf("%s failed, %s not run: %w", vendor, target, err)
	}

	return nil
}

package proc

import (
	"context"
	"fmt"
	"strings"
)

// HashFiles is the blob id of each of paths in dir, in their order, from one git process; none for no paths.
func HashFiles(ctx context.Context, dir string, paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, nil
	}

	var in strings.Builder

	for _, p := range paths {
		in.WriteString(stdinPath(p) + "\n")
	}

	// Stdin, not args: many paths would pass ARG_MAX.
	out, err := gitEnv(ctx, dir, nil, in.String(), "hash-object", "--stdin-paths")
	if err != nil {
		return nil, err
	}

	blobs := strings.Fields(out)
	if len(blobs) != len(paths) {
		return nil, fmt.Errorf("git -C %s hash-object: %d ids for %d paths", dir, len(blobs), len(paths))
	}

	return blobs, nil
}

// stdinPath is p as a line of --stdin-paths: git unquotes a line that starts with a quote and drops a trailing CR.
func stdinPath(p string) string {
	if !strings.HasPrefix(p, `"`) && !strings.Contains(p, "\n") && !strings.HasSuffix(p, "\r") {
		return p
	}

	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`).Replace(p) + `"`
}

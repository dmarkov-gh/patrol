package cli

import (
	"fmt"
	"io"
	"os"
	"reflect"
	"runtime"
	"strings"

	"github.com/alecthomas/kong"
)

// SourceCmd is `patrol source`.
type SourceCmd struct {
	Verbs []string `arg:"" help:"each one verb in quotes, as a feature grants it: \"issue show\", machine"`
}

// Run prints the file and line of each verb's command.
func (c *SourceCmd) Run(_ *Ctx) error {
	k, err := newParser(&CLI{})
	if err != nil {
		return err
	}

	return c.run(os.Stdout, k)
}

func (c *SourceCmd) run(w io.Writer, k *kong.Kong) error {
	var missing []string

	for _, verb := range c.Verbs {
		words := strings.Fields(verb)
		if n := len(words); n > 0 && strings.HasPrefix(words[n-1], "[") {
			words = words[:n-1]
		}

		node := nodeOf(k.Model.Node, words)
		if node == nil {
			missing = append(missing, verb)
			fmt.Fprintf(w, "%s: not in this build; a verb new in your worktree is in its diff\n", verb)

			continue
		}

		leaves := []*kong.Node{node}
		if len(node.Children) > 0 {
			leaves = node.Leaves(false)
		}

		for _, leaf := range leaves {
			fmt.Fprintf(w, "%s: %s\n", nodePath(leaf), runSite(leaf))
		}
	}

	if len(missing) > 0 {
		return fmt.Errorf("%w: unknown verb %q", errUsage, strings.Join(missing, `", "`))
	}

	return nil
}

// nodeOf is the command at words below n, or the command taking the words that are no subcommand; nil when none.
func nodeOf(n *kong.Node, words []string) *kong.Node {
	if len(words) == 0 {
		return nil
	}

	for _, w := range words {
		var next *kong.Node

		for _, c := range n.Children {
			if c.Type == kong.CommandNode && c.Name == w {
				next = c

				break
			}
		}

		if next == nil {
			return takingArgs(n)
		}

		n = next
	}

	return n
}

// takingArgs is the command that takes the words left after n: n itself when it has no subcommands, else its default
// command that takes arguments.
func takingArgs(n *kong.Node) *kong.Node {
	if len(n.Children) == 0 && n.Parent != nil {
		return n
	}

	for _, c := range n.Children {
		if c.Tag != nil && c.Tag.Default == "withargs" {
			return c
		}
	}

	return nil
}

// runSite is the repo-relative file and line of a command's Run method, whether or not the build is -trimpath.
func runSite(n *kong.Node) string {
	m, ok := reflect.PointerTo(n.Target.Type()).MethodByName("Run")
	if !ok {
		return "no Run method"
	}

	file, line := runtime.FuncForPC(m.Func.Pointer()).FileLine(m.Func.Pointer())

	switch {
	case strings.HasPrefix(file, "patrol/"):
		file = "app/" + strings.TrimPrefix(file, "patrol/")
	case strings.Contains(file, "/app/"):
		file = file[strings.LastIndex(file, "/app/")+1:]
	}

	return fmt.Sprintf("%s:%d", file, line)
}

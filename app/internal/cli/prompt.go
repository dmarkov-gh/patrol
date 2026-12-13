package cli

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

var (
	errNoPrompt   = errors.New("no such prompt")
	errNotRegular = errors.New("not a regular file")
)

const bytesPerToken = 4

// PromptCmd is `patrol prompt`.
type PromptCmd struct {
	Render PromptRenderCmd `cmd:"" help:"prints ROLE's first prompt at STEP from DIR's golden, with token estimates of it and the agent file; read-only"`
}

// PromptRenderCmd is `patrol prompt render`.
type PromptRenderCmd struct {
	Role  string `arg:"" help:"the agent"`
	Step  string `arg:"" help:"the step or run kind, as its golden names it (issue-code, deep, ask)"`
	From  string `placeholder:"DIR" help:"the checkout whose goldens and .claude/agents/ROLE.md are read (default: the patrol root); a worktree gives the numbers before a proposal"`
	Draft string `placeholder:"FILE" help:"a proposal draft of .claude/agents/ROLE.md, counted instead of DIR's for the number after; its content is not printed"`
}

// Run prints the golden of ROLE STEP and the token estimates.
func (c *PromptRenderCmd) Run(k *Ctx) error {
	dir, err := filepath.Abs(cmp.Or(c.From, k.Root))
	if err != nil {
		return fmt.Errorf("prompt render: %w", err)
	}

	return renderPrompt(os.Stdout, dir, c.Role, c.Step, c.Draft)
}

// promptGoldens maps "ROLE STEP" to the golden ROLE.STEP.txt under DIR's app/internal/*/testdata/prompts, relative to DIR.
func promptGoldens(dir string) (map[string]string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("prompt goldens: %w", err)
	}

	defer func() { _ = root.Close() }()

	files, err := fs.Glob(root.FS(), "app/internal/*/testdata/prompts/*.txt")
	if err != nil {
		return nil, fmt.Errorf("prompt goldens: %w", err)
	}

	out := make(map[string]string, len(files))

	for _, f := range files {
		role, step, ok := strings.Cut(strings.TrimSuffix(path.Base(f), ".txt"), ".")
		if ok {
			out[role+" "+step] = f
		}
	}

	return out, nil
}

func renderPrompt(out io.Writer, dir, role, step, draft string) error {
	goldens, err := promptGoldens(dir)
	if err != nil {
		return fmt.Errorf("prompt render: %w", err)
	}

	golden, ok := goldens[role+" "+step]
	if !ok {
		return fmt.Errorf("prompt render: %w: %s %s; one of:\n%s", errNoPrompt, role, step,
			strings.Join(slices.Sorted(maps.Keys(goldens)), "\n"))
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("prompt render: %w", err)
	}

	defer func() { _ = root.Close() }()

	text, err := root.ReadFile(golden)
	if err != nil {
		return fmt.Errorf("prompt render: %w", err)
	}

	agent, err := agentEstimate(root, role, draft)
	if err != nil {
		return fmt.Errorf("prompt render: %w", err)
	}

	body := string(text)
	if !strings.HasSuffix(body, "\n") {
		body += "\n"
	}

	if _, err = fmt.Fprintf(out, "%s≈%d tokens (bytes/4 estimate of this prompt)\n%s", body, len(text)/bytesPerToken, agent); err != nil {
		return fmt.Errorf("prompt render: %w", err)
	}

	return nil
}

// agentEstimate is the token line of draft, else of root's .claude/agents/ROLE.md, empty without one; only sizes are read.
func agentEstimate(root *os.Root, role, draft string) (string, error) {
	var (
		info os.FileInfo
		err  error
	)

	name := draft
	if draft != "" {
		info, err = os.Stat(draft)
	} else {
		name = path.Join(".claude", "agents", role+".md")
		info, err = root.Stat(name)

		if errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
	}

	if err != nil {
		return "", fmt.Errorf("agent file: %w", err)
	}

	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("agent file %s: %w", name, errNotRegular)
	}

	return fmt.Sprintf("≈%d tokens (bytes/4 estimate of %s)\n", info.Size()/bytesPerToken, name), nil
}

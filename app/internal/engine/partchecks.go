package engine

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"patrol/internal/flow"
	"patrol/internal/jsoncheck"
	"patrol/internal/proc"
	"patrol/internal/tracker"
)

// checksTailLines is how many last lines of each command's output a part's checks step keeps.
const checksTailLines = 40

// CheckPart runs the part's checks step outside the tick within StepTimeout, as its ChecksPlan says.
func (r *Engine) CheckPart(ctx context.Context, in *flow.Input) error {
	i, tree := in.Item, in.Tree
	wt := r.Checkout(i.Kind).Dir(&i)

	p, err := r.parts.ChecksPlan(ctx, &i)
	if err != nil {
		return err
	}

	return HeldOK(r.FlyFor(ctx, &i, tracker.StepChecks, r.StepTimeout, func(wctx context.Context, step int64) tracker.End {
		end := r.runPartChecks(wctx, &i, wt, &p, step)
		end.Tree, end.Base = tree, p.Base

		return end
	}, nil, nil))
}

// partCheck is one command of a part's checks step; file names its log. A printed command's output is kept whole,
// `patrol make` printing its log path, exit code, summary and tail itself.
type partCheck struct {
	name, file string
	target     string // the make target, empty for another command
	printed    bool
	run        func(ctx context.Context, out io.Writer) error
}

// runPartChecks runs p's make targets, JSON check, `run:` commands and `git diff --check BASE` in turn, each logged as
// an artifact; the first failure ends the step. A repo listing no check runs only the diff check and says so.
func (r *Engine) runPartChecks(ctx context.Context, i *tracker.Item, wt string, p *flow.PartChecks, step int64) tracker.End {
	notes := partNotes(p)

	ended := func(result string, lines []string, log string) tracker.End {
		return tracker.End{Result: result, Output: tracker.Output{Report: strings.Join(append(lines, notes...), "\n"), Log: log}}
	}

	if len(p.Targets) == 0 && len(p.Commands) == 0 && !p.JSON && !p.None && len(p.Skipped) == 0 {
		notes = append(notes, p.Repo+" lists no checks in local/repositories.yaml: only the diff check ran")
	}

	dir := filepath.Join(r.paths.Cards(), i.Task)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ended(tracker.ResFailed, []string{"log dir: " + err.Error()}, "")
	}

	var lines, logs []string

	for _, c := range r.partCommands(i, wt, p) {
		taken := r.takePass(ctx, i, wt, &c)
		log := filepath.Join(dir, fmt.Sprintf("checks-%s-%s-%d.log", cmp.Or(i.Name, "part"), c.file, step))
		out, err := r.runPartCheck(ctx, i, step, log, &c)
		rel, _ := filepath.Rel(r.paths.Root, log)

		lines = append(lines, fmt.Sprintf("%s: %s, log %s", c.name, exitText(err), rel))
		if taken != "" {
			lines = append(lines, taken)
		}

		lines = append(lines, narrowedLines(out)...)

		kept := strings.TrimRight(out, "\n")
		if !c.printed {
			kept = lastLines(out, checksTailLines)
		}

		if strings.TrimSpace(kept) != "" {
			logs = append(logs, fmt.Sprintf("$ %s (%s)\n%s", c.name, exitText(err), kept))
		}

		if err != nil {
			if c.target != "" && noRule(out, c.target) {
				return ended(tracker.ResBlocked, append(lines, staleLine(wt, p, c.target)), strings.Join(logs, "\n"))
			}

			if notFound(err) {
				return ended(tracker.ResBlocked, append(lines, fmt.Sprintf("command not found (exit 127): %s in repo %s: "+
					"update its `checks` in local/repositories.yaml or tasks.make.targets / its make.targets in config.yml, "+
					"or install the tool, then retry checks", c.name, p.Repo)), strings.Join(logs, "\n"))
			}

			return ended(tracker.ResFailed, lines, strings.Join(logs, "\n"))
		}
	}

	return tracker.End{Result: tracker.ResPassed,
		Output: tracker.Output{Report: strings.Join(append(lines, notes...), "\n"), Log: strings.Join(logs, "\n")}}
}

// takePass turns a make target of c that the item's coder passed on this very tree into a copy of that run's log, and
// returns the report line saying so; "" leaves c to run.
func (r *Engine) takePass(ctx context.Context, i *tracker.Item, wt string, c *partCheck) string {
	if c.target == "" {
		return ""
	}

	pass, ok, err := r.t.MakePass(ctx, i.ID, c.target)
	if err != nil || !ok {
		return ""
	}

	if tree, terr := ScratchTree(ctx, wt); terr != nil || tree != pass.Tree {
		return ""
	}

	data, err := os.ReadFile(pass.Log)
	if err != nil {
		return ""
	}

	from := fmt.Sprintf("code step #%d (round %d)", pass.Step, pass.Round)
	rel, _ := filepath.Rel(r.paths.Root, pass.Log)
	line := fmt.Sprintf("%s: took the pass of %s on the same tree, its log %s", c.name, from, rel)

	c.printed = false
	c.run = func(_ context.Context, out io.Writer) error {
		_, werr := fmt.Fprintf(out, "%s\n%s", line, data)

		return werr //nolint:wrapcheck // the log's own write
	}

	return line
}

// partCommands are the commands of p in the order they run.
func (r *Engine) partCommands(i *tracker.Item, wt string, p *flow.PartChecks) []partCheck {
	var cmds []partCheck

	for _, t := range p.Targets {
		cmds = append(cmds, partCheck{name: "make " + t, file: t, target: t, printed: true, run: func(ctx context.Context, out io.Writer) error {
			return r.MakeRun(WithMark(ctx, proc.Label{Name: "make " + t, Item: i.ID, Step: tracker.StepChecks}), wt, t, i.ID, out)
		}})
	}

	if p.JSON {
		cmds = append(cmds, partCheck{name: "patrol checks json", file: "json", run: func(ctx context.Context, out io.Writer) error {
			return jsoncheck.Changed(ctx, wt, out)
		}})
	}

	for n, argv := range p.Commands {
		cmds = append(cmds, partCheck{name: strings.Join(argv, " "), file: fmt.Sprintf("run-%d", n+1),
			run: func(ctx context.Context, out io.Writer) error { return proc.RunTo(ctx, wt, out, argv...) }})
	}

	return append(cmds, partCheck{name: "git diff --check " + p.Base, file: "diff-check",
		run: func(ctx context.Context, out io.Writer) error {
			cmd, cancel := proc.GitCmd(ctx, wt, nil, "diff", "--check", p.Base)
			defer cancel()

			cmd.Stdout, cmd.Stderr = out, out

			return cmd.Run()
		}})
}

// runPartCheck runs c into log, which it keeps as the step's artifact, again while `patrol make` says it still runs;
// out is the last run's output.
func (r *Engine) runPartCheck(ctx context.Context, i *tracker.Item, step int64, log string, c *partCheck) (string, error) {
	f, err := os.Create(log)
	if err != nil {
		return "", fmt.Errorf("log: %w", err)
	}

	var buf bytes.Buffer

	for {
		buf.Reset()

		err = c.run(ctx, io.MultiWriter(f, &buf))
		if !errors.Is(err, ErrMakeRunning) || ctx.Err() != nil {
			break
		}
	}

	err = cmp.Or(err, f.Close())

	if _, aerr := r.t.AddArtifact(ctx, &tracker.Artifact{Item: i.ID, Step: step, Kind: tracker.ArtLog, Path: log,
		Label: c.name}); aerr != nil {
		r.Problem(ctx, i.ID, "checks log: "+aerr.Error())
	}

	return buf.String(), err
}

// noRule reports make's own line that target has no rule; a missing prerequisite or a sub-make's line is not one.
func noRule(out, target string) bool {
	t := regexp.QuoteMeta(target)

	return regexp.MustCompile("(?m)^g?make: \\*\\*\\* No rule to make target [`']" + t + `'\.  Stop\.\r?$`).MatchString(out)
}

// notFound reports a command that ended with exit 127, the shell's command not found.
func notFound(err error) bool {
	ee, ok := errors.AsType[*exec.ExitError](err)

	return ok && ee.ExitCode() == 127
}

// staleLine names failed and every other target of p the worktree Makefile lacks, and the configs listing them.
func staleLine(wt string, p *flow.PartChecks, failed string) string {
	have := flow.MakefileTargets(wt, p.Targets)
	stale := slices.DeleteFunc(slices.Clone(p.Targets), func(t string) bool { return t != failed && slices.Contains(have, t) })

	return fmt.Sprintf("stale check config: the Makefile of %s has no target %s: update its `checks` in local/repositories.yaml "+
		"or tasks.make.targets / its make.targets in config.yml, or restore the target, then retry checks",
		p.Repo, strings.Join(stale, ", "))
}

// partNotes name the listed checks that did not run: the leader's skips with its text, and those patrol make refuses.
func partNotes(p *flow.PartChecks) []string {
	var notes []string

	if len(p.Skipped) > 0 {
		notes = append(notes, fmt.Sprintf("skipped by the leader: %s; the leader's text: %s", strings.Join(p.Skipped, ", "),
			p.Leader))
	}

	if len(p.Refused) > 0 {
		notes = append(notes, "not run, `patrol make` refuses them: "+strings.Join(p.Refused, ", "))
	}

	return notes
}

// exitText is how a command ended: its exit code, or the error that kept it from one.
func exitText(err error) string {
	if err == nil {
		return "exit 0"
	}

	if ee, ok := errors.AsType[*exec.ExitError](err); ok {
		return fmt.Sprintf("exit %d", ee.ExitCode())
	}

	return "failed: " + err.Error()
}

// narrowedLines are out's lines on how `patrol make` narrowed the tests.
func narrowedLines(out string) []string {
	var lines []string

	for l := range strings.Lines(out) {
		if strings.HasPrefix(l, "patrol make: narrowed") || strings.HasPrefix(l, "patrol make: full run") {
			lines = append(lines, strings.TrimRight(l, "\n"))
		}
	}

	return lines
}

// lastLines is the last n lines of out.
func lastLines(out string, n int) string {
	if strings.TrimSpace(out) == "" {
		return ""
	}

	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}

	return strings.Join(lines, "\n")
}

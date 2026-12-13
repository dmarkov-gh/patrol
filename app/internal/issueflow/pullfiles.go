package issueflow

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"patrol/internal/contract"
	"patrol/internal/flow"
	"patrol/internal/proc"
	"patrol/internal/tracker"
)

// maxPullDiff caps the diff of a pull request in bytes.
const maxPullDiff = 1 << 20

const (
	modeLink    = "120000"
	modeGitlink = "160000"
	modeGone    = "000000"
)

// pullFile is one path a pull request changes; mode is its git mode in the head, modeGone for a deleted one, and add
// and del its changed lines, "-" for a binary file.
type pullFile struct{ path, mode, add, del string }

func (f *pullFile) binary() bool { return f.add == "-" }

// pullFiles are the paths p changes against its base, a rename as its two paths.
func (r *Runner) pullFiles(ctx context.Context, p *tracker.Pull) ([]pullFile, error) {
	diff := func(form string) ([]string, error) {
		out, err := proc.GitRaw(ctx, r.paths.Root, "diff", noRenames, "--no-ext-diff", "--no-textconv", form, "-z", p.Base, p.Head)

		return flow.NulNames(out), err
	}

	raw, err := diff("--raw")
	if err != nil {
		return nil, err
	}

	stat, err := diff("--numstat")
	if err != nil {
		return nil, err
	}

	lines := map[string][2]string{}

	for _, row := range stat {
		add, rest, _ := strings.Cut(row, "\t")
		if del, name, ok := strings.Cut(rest, "\t"); ok {
			lines[name] = [2]string{add, del}
		}
	}

	var files []pullFile

	// A raw entry is its meta, `:MODE MODE …` with the new mode second, then its path.
	for pair := range slices.Chunk(raw, len([2]string{})) {
		_, modes, _ := strings.Cut(pair[0], " ")

		mode, _, ok := strings.Cut(modes, " ")
		if !ok || len(pair) == 1 {
			return nil, fmt.Errorf("%w: diff of pull request %d: %q", tracker.ErrInvalid, p.Number, pair[0])
		}

		n := lines[pair[1]]
		files = append(files, pullFile{path: pair[1], mode: mode, add: n[0], del: n[1]})
	}

	return files, nil
}

// pullGroup is the files of a pull request the question lists under one heading.
type pullGroup struct {
	head  string
	files []pullFile
}

// pullGroups sorts files into the groups the question lists apart and counts the rest.
func pullGroups(files []pullFile) (groups []pullGroup, rest int) {
	groups = []pullGroup{
		{head: "Agent, script and CI files"}, {head: "Build and dependency files"}, {head: "Policy files"}, {head: "Binary files"},
	}

	for _, f := range files {
		k := 0

		switch {
		case agentFile(f.path):
		case buildFile(f.path):
			k = 1
		case tracker.Risky(f.path):
			k = 2
		case f.binary():
			k = 3
		default:
			rest++

			continue
		}

		groups[k].files = append(groups[k].files, f)
	}

	return slices.DeleteFunc(groups, func(g pullGroup) bool { return len(g.files) == 0 }), rest
}

func agentFile(name string) bool {
	name = strings.ToLower(name)
	top, _, nested := strings.Cut(name, "/")

	return nested && (top == "scripts" || top == ".github") || slices.Contains(strings.Split(name, "/"), ".claude") ||
		slices.Contains([]string{"makefile", "gnumakefile", "claude.md"}, path.Base(name))
}

func buildFile(name string) bool {
	name = strings.ToLower(name)
	base := path.Base(name)
	config, _ := path.Match("*.config.*", base)
	module, _ := path.Match("ui/*.mjs", name)

	return config || module ||
		slices.Contains([]string{"go.mod", "go.sum", "package.json", "package-lock.json", ".npmrc", ".gitignore"}, base)
}

// codeSpan is s, quoted when it holds a character that does not print, in backticks.
func codeSpan(s string) string {
	if strings.ContainsFunc(s, func(c rune) bool { return c == '`' || !unicode.IsPrint(c) }) {
		s = strings.ReplaceAll(strconv.Quote(s), "`", `\x60`)
	}

	return "`" + s + "`"
}

// prefixes yields each parent of name, the topmost first, then name.
func prefixes(name string) iter.Seq[string] {
	return func(yield func(string) bool) {
		for k, c := range name {
			if c == '/' && !yield(name[:k]) {
				return
			}
		}

		yield(name)
	}
}

// refusedPull is why patrol does not take the head of p, naming the path and the rule; "" when it does.
func (r *Runner) refusedPull(ctx context.Context, p *tracker.Pull) (string, error) {
	files, err := r.pullFiles(ctx, p)
	if err != nil {
		return "", err
	}

	for k := range files {
		if why := refusedFile(&files[k]); why != "" {
			return codeSpan(files[k].path) + " " + why, nil
		}
	}

	out, err := proc.GitRaw(ctx, r.paths.Root, "ls-tree", "-r", "-z", "--name-only", mainBranch)
	if err != nil {
		return "", err
	}

	why, err := r.refusedPaths(ctx, files, flow.NulNames(out))
	if err != nil || why != "" {
		return why, err
	}

	diff, err := r.pullDiff(ctx, p)
	if err == nil && len(diff) > maxPullDiff {
		why = fmt.Sprintf("its diff is over %d bytes", maxPullDiff)
	}

	return why, err
}

func refusedFile(f *pullFile) string {
	switch {
	case strings.ContainsFunc(f.path, unicode.IsControl):
		return "holds a control character"
	case f.mode == modeLink:
		return "is a symlink"
	case f.mode == modeGitlink:
		return "is a submodule"
	case slices.Contains([]string{".gitattributes", ".gitmodules", ".lfsconfig"}, strings.ToLower(path.Base(f.path))):
		return "configures git"
	}

	return ""
}

// refusedPaths refuses a new path that main ignores, that stands in the root checkout untracked, or that differs only in
// case from another path of the result; tracked are main's files.
func (r *Runner) refusedPaths(ctx context.Context, files []pullFile, tracked []string) (string, error) {
	held, gone := map[string]bool{}, map[string]bool{}

	for _, name := range tracked {
		for p := range prefixes(name) {
			held[p] = true
		}
	}

	var added []string

	for k := range files {
		switch f := &files[k]; {
		case f.mode == modeGone:
			gone[f.path] = true
		case !held[f.path]:
			added = append(added, f.path)
		}
	}

	ignored, err := r.ignoredByMain(ctx, added)
	if err != nil {
		return "", err
	}

	if len(ignored) > 0 {
		return codeSpan(ignored[0]) + " is ignored on main", nil
	}

	byCase := map[string]string{}

	for _, name := range tracked {
		if !gone[name] {
			for p := range prefixes(name) {
				byCase[strings.ToLower(p)] = p
			}
		}
	}

	for _, name := range added {
		for p := range prefixes(name) {
			if was, ok := byCase[strings.ToLower(p)]; ok && was != p {
				return codeSpan(p) + " differs from " + codeSpan(was) + " only in case", nil
			}

			byCase[strings.ToLower(p)] = p

			if held[p] {
				continue
			}

			if _, serr := os.Lstat(filepath.Join(r.paths.Root, filepath.FromSlash(p))); serr == nil {
				return codeSpan(p) + " exists in patrol's checkout outside git", nil
			} else if !errors.Is(serr, fs.ErrNotExist) {
				return "", fmt.Errorf("pull request path: %w", serr)
			}
		}
	}

	return "", nil
}

// ignoredByMain are the names the root checkout ignores.
func (r *Runner) ignoredByMain(ctx context.Context, names []string) ([]string, error) {
	if len(names) == 0 {
		return nil, nil
	}

	root := r.paths.Root
	if err := proc.CheckConfig(ctx, root); err != nil {
		return nil, fmt.Errorf("ignored paths: %w", err)
	}

	cmd, cancel := proc.GitCmd(ctx, root, nil, "check-ignore", "--no-index", "--stdin", "-z")
	defer cancel()

	var stderr bytes.Buffer

	cmd.Stdin, cmd.Stderr = strings.NewReader(strings.Join(names, "\x00")+"\x00"), &stderr

	// Exit 1 is no ignored path.
	out, err := cmd.Output()
	if err != nil && (cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1) {
		return nil, fmt.Errorf("ignored paths: %w: %s", err, strings.TrimSpace(stderr.String()))
	}

	return flow.NulNames(string(out)), nil
}

// pullDiff is the text of p's change.
func (r *Runner) pullDiff(ctx context.Context, p *tracker.Pull) (string, error) {
	return proc.GitRaw(ctx, r.paths.Root, "diff", noRenames, "--no-ext-diff", "--no-textconv", "--no-color", "-U20", p.Base, p.Head)
}

// pullQuestion is the text of the decision on a pull request: to take the reviewed head, or what to do with a stuck one.
func (r *Runner) pullQuestion(ctx context.Context, in *flow.Input, d *flow.Decision) (string, error) {
	p := in.Pull
	if p == nil {
		return "", fmt.Errorf("%w: #%d has no pull request", tracker.ErrState, in.Item.ID)
	}

	if d.Ask.Kind == flow.AskPullStuck {
		return stuckQuestion(in, d), nil
	}

	files, err := r.pullFiles(ctx, p)
	if err != nil {
		return "", err
	}

	groups, rest := pullGroups(files)

	var b strings.Builder

	b.WriteString(flow.Lead(fmt.Sprintf("Take pull request %d into the local main?", p.Number)) + "\n\n" + pullFacts(p) + "\n\n" +
		flow.Template("Review:") + "\n\n" + stepReport(in, d.Ask.Step))

	for _, n := range contract.Lines(d.Notes) {
		b.WriteString("\n- " + strings.ReplaceAll(n, "\n", "\n  "))
	}

	for _, g := range groups {
		fmt.Fprintf(&b, "\n\n%s", flow.Template(fmt.Sprintf("%s (%d):", g.head, len(g.files))))

		for k := range g.files {
			b.WriteString("\n- " + fileLine(&g.files[k]))
		}
	}

	if rest > 0 {
		fmt.Fprintf(&b, "\n\nOther changed files: %d.", rest)
	}

	b.WriteString("\n\nAfter Accept its code runs on this Mac with all your rights: in the checks, then in patrol after a " +
		"reload. A new push to the pull request asks you again.")

	return b.String(), nil
}

// pullFacts holds the number as a link to GitHub: the page turns a bare #N into a link to issue N, and a lead with a link
// in it is no heading.
func pullFacts(p *tracker.Pull) string {
	return fmt.Sprintf("[#%d](%s) %s by %s\nGitHub check: %s, head %s", p.Number, p.URL, codeSpan(p.Title), codeSpan(p.Login),
		p.Check, codeSpan(p.Head[:min(len(p.Head), shortSHA)]))
}

func fileLine(f *pullFile) string {
	line := codeSpan(f.path)

	switch {
	case f.mode == modeGone:
		return line + " deleted"
	case f.binary():
		return line + " binary"
	}

	return line + " +" + f.add + " −" + f.del
}

// stuckQuestion leads with what stopped the pull request: the refusal of its head, patrol's note since the step ended,
// else the step's report.
func stuckQuestion(in *flow.Input, d *flow.Decision) string {
	p := in.Pull

	var last tracker.Step

	if k := slices.IndexFunc(in.Steps, func(s tracker.Step) bool { return s.ID == d.Ask.Step }); k >= 0 {
		last = in.Steps[k]
	}

	why := stepReport(in, d.Ask.Step)
	if lines := contract.Lines(last.Output.Findings); len(lines) > 0 {
		why += "\n- " + strings.Join(lines, "\n- ")
	}

	if log := strings.TrimSpace(last.Output.Log); log != "" && last.Result != tracker.ResPassed {
		why += "\n\n```\n" + strings.ReplaceAll(log, "```", "'''") + "\n```"
	}

	for _, c := range in.Comments {
		if c.Author == tracker.RolePatrol && c.At >= last.Ended && last.Result != tracker.ResFailed {
			why = c.Body
		}
	}

	switch {
	case p.Refused != "":
		why = "patrol does not take this head: " + p.Refused
	case last.Step == tracker.StepReview && p.Check == tracker.PullCheckFailed:
		why = "its check on GitHub failed\n\n" + why
	}

	return flow.Lead(fmt.Sprintf("Pull request %d is stuck after its %s step.", p.Number, flow.StepWords(last.Step))) + "\n\n" +
		pullFacts(p) + "\n\n" + why + "\n\nNothing of it is in main, and no coder fixes a pull request."
}

func stepReport(in *flow.Input, id int64) string {
	for k := range in.Steps {
		if s := &in.Steps[k]; s.ID == id && s.Output.Report != "" {
			return s.Output.Report
		}
	}

	return "The step left no report."
}

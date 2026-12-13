package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"go.yaml.in/yaml/v3"

	"patrol/internal/app"
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/repocfg"
	"patrol/internal/session"
	"patrol/internal/tasks"
)

// ReposCmd is `patrol repos`.
type ReposCmd struct {
	List ReposListCmd      `cmd:"" help:"one line per repo (key, kind, tags, description) and each checkout that has no entry; --full adds depends, limits and notes as yaml (JSON with --json); --settings adds the repo's settings from the config's repositories"`
	Get  ReposGetCmd       `cmd:"" help:"one repo with everything its entry says, as yaml (JSON with --json), and the project's merge_method from GitLab; REPO is its key or a unique path suffix"`
	Tags ReposTagsCmd      `cmd:"" help:"the latest N tags of a repo on origin (default 10), newest version first, one tag-tab-commit line each; reads origin without fetching; REPO may be a unique path suffix"`
	Show ReposShowCmd      `cmd:"" help:"fetches origin and prints a checkout's file unchanged, or a directory's entries, at [REF:]PATH (REF is origin/HEAD when left out); stderr names the commit and says when the fetch failed; REPO may be a unique path suffix"`
	Set  ReposSetChecksCmd `cmd:"set-checks" write:"" help:"replaces the checks of one entry in local/repositories.yaml, checked like config check, and commits it; a part step is refused"`
}

// ReposSetChecksCmd is `repos set-checks`.
type ReposSetChecksCmd struct {
	Repo   string   `arg:"" name:"repo" help:"the entry's key in local/repositories.yaml"`
	Checks []string `arg:"" name:"check" help:"a make target, patrol:json, patrol:none or run:COMMAND"`
}

// Run replaces the entry's checks and commits the file.
func (c *ReposSetChecksCmd) Run(k *Ctx) error {
	if err := tasks.CheckWorkScope(os.Getenv(session.Env), ""); err != nil {
		return exitError{err, exitUsage}
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	if err := setRepoChecks(k.Context, a.Tasks, a.Paths.Local, c.Repo, c.Checks); err != nil {
		return err
	}

	fmt.Printf("%s checks: %s\n", c.Repo, strings.Join(c.Checks, " "))

	return nil
}

// setRepoChecks rewrites the entry's checks in the entries file under local and commits it; a refusal leaves the file.
func setRepoChecks(ctx context.Context, tk *tasks.Tasks, local, repo string, checks []string) error {
	file := filepath.Join(local, repocfg.EntriesFile)

	data, err := os.ReadFile(file)
	if err != nil {
		return fmt.Errorf("read %s: %w", file, err)
	}

	out, err := repocfg.SetChecks(data, repo, checks)
	if err != nil {
		return exitError{err, exitUsage}
	}

	if err = os.WriteFile(file, out, 0o600); err != nil { //nolint:gosec // file is the fixed entries file under local/
		return fmt.Errorf("write %s: %w", file, err)
	}

	return tk.CommitLocal(ctx, repocfg.EntriesFile, "Update "+repocfg.EntriesFile)
}

// ReposShowCmd is `repos show`.
type ReposShowCmd struct {
	Repo string `arg:"" name:"repo" help:"a checkout's path under the repos dir or a unique suffix of it"`
	Spec string `arg:"" name:"[ref:]path" help:"split at the first colon; an empty path or . is the root"`
}

// ReposTagsCmd is `repos tags`.
type ReposTagsCmd struct {
	Repo string `arg:"" name:"repo" help:"a checkout's path under the repos dir or a unique suffix of it"`
	N    int    `arg:"" name:"n" optional:"" default:"10" help:"how many tags to print"`
}

// ReposListCmd is `repos list`.
type ReposListCmd struct {
	Full     bool `help:"all fields of each entry, as yaml"`
	Settings bool `help:"merge in each repo's settings from the config's repositories, as yaml"`
	JSON     bool `help:"print JSON instead of yaml"`
}

// ReposGetCmd is `repos get`.
type ReposGetCmd struct {
	Repo     string `arg:"" name:"repo" help:"the repo's key or a unique suffix of it"`
	Settings bool   `help:"merge in the repo's settings from the config's repositories"`
	JSON     bool   `help:"print JSON instead of yaml"`
}

// repoView is one repo as the commands print it.
type repoView struct {
	Repo       string `yaml:"repo" json:"repo"`
	Registered bool   `yaml:"registered" json:"registered"`
	Checkout   bool   `yaml:"checkout" json:"checkout"`
	// MergeMethod is the project's merge method from GitLab, `unknown` when it could not be read; `repos get` only.
	MergeMethod string `yaml:"merge_method,omitempty" json:"merge_method,omitempty"`

	repocfg.Merged `yaml:",inline"`
}

// repoSource is what the commands read: the entries file, the checkouts and the config's repo settings.
type repoSource struct {
	entries   repocfg.Entries
	checkouts []string
	config    repocfg.Config
	// merge reads a repo's merge method; nil: none is read. asked is false for a repo with no origin on the GitLab host.
	merge func(repo string) (method string, asked bool, err error)
}

func loadRepoSource(k *Ctx) (*repoSource, error) {
	a, err := k.App()
	if err != nil {
		return nil, err
	}

	entries, err := repocfg.LoadEntries(filepath.Join(a.Paths.Local, repocfg.EntriesFile))
	if err != nil {
		return nil, err
	}

	checkouts, err := a.Paths.Checkouts()
	if err != nil {
		return nil, err
	}

	return &repoSource{entries: entries, checkouts: checkouts, config: a.Gate.Repositories}, nil
}

// Run lists the repos.
func (c *ReposListCmd) Run(k *Ctx) error {
	src, err := loadRepoSource(k)
	if err != nil {
		return err
	}

	return src.list(os.Stdout, c)
}

// Run prints one repo.
func (c *ReposGetCmd) Run(k *Ctx) error {
	src, err := loadRepoSource(k)
	if err != nil {
		return err
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	src.merge = func(repo string) (string, bool, error) { return mergeMethodOf(k.Context, a, repo) }

	return src.get(os.Stdout, c)
}

// mergeMethodOf is the merge method of the project a checkout's origin names; asked is false for a repo with no checkout
// or an origin off the configured GitLab host.
func mergeMethodOf(ctx context.Context, a *app.App, repo string) (method string, asked bool, err error) {
	if a.GitLab == nil {
		return "", false, nil
	}

	remote, gerr := proc.Git(ctx, filepath.Join(a.Paths.Repos, repo), "remote", "get-url", "origin")
	if gerr != nil {
		return "", false, nil //nolint:nilerr // no checkout or no origin: nothing to read
	}

	project, ok := a.GitLab.ProjectOfRemote(remote)
	if !ok {
		return "", false, nil
	}

	method, err = a.GitLab.MergeMethod(ctx, project)

	return method, true, err
}

// Run prints a file or directory of a checkout at a ref.
func (c *ReposShowCmd) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	repo, err := resolveRepo(a, c.Repo)
	if err != nil {
		return err
	}

	noteExpanded(c.Repo, repo)

	return showRepo(k.Context, a.Paths, repo, c.Spec, os.Stdout, os.Stderr)
}

// Run prints the latest tags of a repo on origin.
func (c *ReposTagsCmd) Run(k *Ctx) error {
	if c.N < 1 {
		return exitError{fmt.Errorf("%w: N is %d, want 1 or more", errUsage, c.N), exitUsage}
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	repo, err := resolveRepo(a, c.Repo)
	if err != nil {
		return err
	}

	noteExpanded(c.Repo, repo)

	return reposTags(k.Context, a.Paths, repo, c.N, os.Stdout)
}

func reposTags(ctx context.Context, p *paths.Paths, repo string, n int, stdout io.Writer) error {
	dir, err := p.Checkout(repo)
	if err != nil {
		return exitError{err, exitUsage}
	}

	tctx, cancel := context.WithTimeout(ctx, showFetchTimeout)
	defer cancel()

	out, err := proc.Git(tctx, dir, "ls-remote", "--tags", "--sort=-version:refname", "origin")
	if err != nil {
		return fmt.Errorf("read the tags of %s on origin: %w", repo, err)
	}

	for _, t := range remoteTags(out, n) {
		fmt.Fprintf(stdout, "%s\t%s\n", t.name, t.sha)
	}

	return nil
}

type remoteTag struct{ name, sha string }

// remoteTags reads `ls-remote --tags` lines, newest first as given: an annotated tag's `^{}` line gives its commit.
func remoteTags(out string, n int) []remoteTag {
	var tags []remoteTag

	at := map[string]int{}

	for line := range strings.SplitSeq(out, "\n") {
		sha, ref, ok := strings.Cut(line, "\t")

		name, isTag := strings.CutPrefix(ref, "refs/tags/")
		if !ok || !isTag {
			continue
		}

		name, peeled := strings.CutSuffix(name, "^{}")

		i, seen := at[name]
		switch {
		case !seen:
			at[name] = len(tags)
			tags = append(tags, remoteTag{name, sha})
		case peeled:
			tags[i].sha = sha
		}
	}

	return tags[:min(n, len(tags))]
}

// showFetchTimeout leaves the stale fallback room within a step's default Bash timeout.
const showFetchTimeout = time.Minute

var (
	errBadRef   = errors.New("bad ref")
	errNotShown = errors.New("neither a file nor a directory")
)

func showRepo(ctx context.Context, p *paths.Paths, repo, spec string, stdout, stderr io.Writer) error {
	dir, err := p.Checkout(repo)
	if err != nil {
		return exitError{err, exitUsage}
	}

	ref, file, found := strings.Cut(spec, ":")
	if !found {
		ref, file = "origin/HEAD", spec
	}

	if ref == "" || strings.HasPrefix(ref, "-") {
		return exitError{fmt.Errorf("%w %q", errBadRef, ref), exitUsage}
	}

	fetchErr := fetchShown(ctx, dir)

	if err := printAt(ctx, dir, repo, ref, file, stdout, stderr); err != nil {
		return errors.Join(err, fetchErr)
	}

	if fetchErr != nil {
		fmt.Fprintf(stderr, "stale: the fetch failed, so the content may be behind origin: %v\n", fetchErr)
	}

	return nil
}

// fetchShown fetches origin, writing no tag, and sets a missing origin/HEAD.
func fetchShown(ctx context.Context, dir string) error {
	fctx, cancel := context.WithTimeout(ctx, showFetchTimeout)
	defer cancel()

	if _, err := proc.Git(fctx, dir, "fetch", "--prune", "--quiet", "--no-tags", "--no-recurse-submodules",
		"origin"); err != nil {
		return err
	}

	if _, err := proc.Git(ctx, dir, "symbolic-ref", "-q", "refs/remotes/origin/HEAD"); err != nil {
		if _, err = proc.Git(fctx, dir, "remote", "set-head", "origin", "--auto"); err != nil {
			return err
		}
	}

	return nil
}

func printAt(ctx context.Context, dir, repo, ref, file string, stdout, stderr io.Writer) error {
	sha, err := proc.Git(ctx, dir, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return err
	}

	head, err := proc.Git(ctx, dir, "show", "-s", "--no-show-signature", "--format=%h %cI", sha)
	if err != nil {
		return err
	}

	fmt.Fprintf(stderr, "%s %s %s\n", repo, ref, head)

	file = strings.TrimSuffix(file, "/")
	if file == "." {
		file = ""
	}

	object := sha + ":" + file

	kind, err := proc.Git(ctx, dir, "cat-file", "-t", object)
	if err != nil {
		return err
	}

	var out string

	switch kind {
	case "blob":
		out, err = proc.GitRaw(ctx, dir, "cat-file", "blob", object)
	case "tree":
		out, err = listTree(ctx, dir, object)
	default:
		return fmt.Errorf("%w: %s is a %s", errNotShown, file, kind)
	}

	if err != nil {
		return err
	}

	if _, err := io.WriteString(stdout, out); err != nil {
		return fmt.Errorf("print %s: %w", file, err)
	}

	return nil
}

// listTree is one line per entry of a tree, a directory with a trailing slash.
func listTree(ctx context.Context, dir, object string) (string, error) {
	out, err := proc.GitRaw(ctx, dir, "ls-tree", "-z", object)
	if err != nil {
		return "", err
	}

	var b strings.Builder

	for entry := range strings.SplitSeq(out, "\x00") {
		meta, name, ok := strings.Cut(entry, "\t")
		if !ok {
			continue
		}

		if strings.Contains(meta, " tree ") {
			name += "/"
		}

		b.WriteString(name + "\n")
	}

	return b.String(), nil
}

// keys are the entries and the checkouts, each once, sorted.
func (s *repoSource) keys() []string {
	seen := map[string]bool{}

	for k := range maps.Keys(s.entries) {
		seen[path.Clean(k)] = true
	}

	for _, c := range s.checkouts {
		if c != "." {
			seen[path.Clean(c)] = true
		}
	}

	return slices.Sorted(maps.Keys(seen))
}

func (s *repoSource) view(repo string, withConfig bool) repoView {
	_, registered := s.entries.Of(repo)
	v := repoView{Repo: repo, Registered: registered, Checkout: slices.Contains(s.checkouts, repo),
		Merged: s.entries.Merged(repo, s.config)}

	if !withConfig {
		v.Settings = nil
	}

	return v
}

func (s *repoSource) list(w io.Writer, c *ReposListCmd) error {
	keys := s.keys()
	views := make([]repoView, 0, len(keys))

	for _, key := range keys {
		v := s.view(key, c.Settings)
		if !c.Full {
			v.Depends, v.Limits, v.Notes = nil, nil, ""
		}

		views = append(views, v)
	}

	if c.Full || c.Settings || c.JSON {
		return encodeRepos(w, views, c.JSON)
	}

	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0) //nolint:mnd // column padding

	for i := range views {
		v := &views[i]
		if !v.Registered {
			fmt.Fprintf(tw, "%s\tno entry\n", v.Repo)

			continue
		}

		line := v.Repo + "\t" + dash(v.Kind) + "\t" + dash(strings.Join(v.Tags, ","))
		if v.Description != "" {
			line += "\t" + v.Description
		}

		fmt.Fprintln(tw, line)
	}

	if err := tw.Flush(); err != nil {
		return fmt.Errorf("print repos: %w", err)
	}

	return nil
}

func dash(s string) string {
	if s == "" {
		return "-"
	}

	return s
}

var errNoRepo = errors.New("no such repo")

func (s *repoSource) get(w io.Writer, c *ReposGetCmd) error {
	keys := s.keys()

	if !slices.Contains(keys, path.Clean(c.Repo)) {
		key, err := repoKey(keys, c.Repo)
		if err != nil {
			return exitError{err, exitUsage}
		}

		c.Repo = key
	}

	v := s.view(path.Clean(c.Repo), c.Settings)

	if s.merge != nil && v.Checkout {
		v.MergeMethod = s.mergeMethod(&v)
	}

	return encodeRepos(w, v, c.JSON)
}

// repoKey is the one key that ends in the path repo.
func repoKey(keys []string, repo string) (string, error) {
	var matches []string

	for _, key := range keys {
		if strings.HasSuffix(key, "/"+path.Clean(repo)) {
			matches = append(matches, key)
		}
	}

	switch len(matches) {
	case 0:
		return "", fmt.Errorf("%w %q: neither an entry nor a checkout", errNoRepo, repo)
	case 1:
		return matches[0], nil
	}

	return "", fmt.Errorf("%w %q: matches %s", errNoRepo, repo, strings.Join(matches, ", "))
}

// mergeMethod is the merge method of v's project, unknown when GitLab gave none; "" when it was not asked.
func (s *repoSource) mergeMethod(v *repoView) string {
	method, asked, err := s.merge(v.Repo)

	switch {
	case err != nil:
		fmt.Fprintf(os.Stderr, "merge_method: %v\n", err)

		return unknownLabel
	case asked && method == "":
		fmt.Fprintln(os.Stderr, "merge_method: the project reply has none")

		return unknownLabel
	case asked:
		return method
	}

	return v.MergeMethod
}

func encodeRepos(w io.Writer, v any, asJSON bool) error {
	if asJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")

		if err := enc.Encode(v); err != nil {
			return fmt.Errorf("print repos: %w", err)
		}

		return nil
	}

	enc := yaml.NewEncoder(w)
	if err := enc.Encode(v); err != nil {
		return fmt.Errorf("print repos: %w", err)
	}

	if err := enc.Close(); err != nil {
		return fmt.Errorf("print repos: %w", err)
	}

	return nil
}

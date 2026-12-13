package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"patrol/internal/app"
	"patrol/internal/card"
	"patrol/internal/paths"
)

const userSender = "user"

var (
	taskKey = regexp.MustCompile(`^` + card.TaskKey + `$`)
	name    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:._-]*$`)
	mrURL   = regexp.MustCompile(`^https://[^ ]+/-/merge_requests/\d+$`)
	slug    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

	errArg = errors.New("bad argument")
)

func bad(what, v string) error {
	return exitError{fmt.Errorf("%w %s: %q", errArg, what, v), exitUsage}
}

// TaskKey is a Jira key or NOTASK-<slug>.
type TaskKey string

// UnmarshalText checks the key's shape.
func (k *TaskKey) UnmarshalText(b []byte) error {
	if !taskKey.Match(b) {
		return bad("key", string(b))
	}

	*k = TaskKey(b)

	return nil
}

// MRURL is the web URL of a GitLab merge request.
type MRURL string

// UnmarshalText checks the URL's shape.
func (u *MRURL) UnmarshalText(b []byte) error {
	if !mrURL.Match(b) {
		return bad("MR URL", string(b))
	}

	*u = MRURL(b)

	return nil
}

// Name is a session name that is safe in a path.
type Name string

// UnmarshalText checks the name's shape.
func (n *Name) UnmarshalText(b []byte) error {
	if !name.Match(b) || strings.Contains(string(b), "..") {
		return bad("name", string(b))
	}

	*n = Name(b)

	return nil
}

// Slug is the directory name of a research report.
type Slug string

// UnmarshalText checks the slug's shape.
func (s *Slug) UnmarshalText(b []byte) error {
	if !slug.Match(b) {
		return bad("slug", string(b))
	}

	*s = Slug(b)

	return nil
}

// IssueID is an issue, ask or comment number, written 12 or #12.
type IssueID int64

// UnmarshalText reads the number.
func (i *IssueID) UnmarshalText(b []byte) error {
	n, err := strconv.ParseInt(strings.TrimPrefix(string(b), "#"), 10, 64)
	if err != nil || n <= 0 {
		return bad("id", string(b))
	}

	*i = IssueID(n)

	return nil
}

// Row names one card row: a task, its repo and its branch.
type Row struct {
	Key    TaskKey `arg:"" help:"task key"`
	Repo   string  `arg:"" help:"repo path under the repos dir, or a unique suffix"`
	Branch string  `arg:"" help:"branch of the worktree"`
}

// resolve checks the row against the repos and git and returns the repo's full path.
func (r *Row) resolve(ctx context.Context, a *app.App) (string, error) {
	path, rerr := resolveRepo(a, r.Repo)

	if err := errors.Join(rerr, checkBranch(ctx, r.Branch)); err != nil {
		return "", err
	}

	noteExpanded(r.Repo, path)

	return path, nil
}

// Message is a text given as words, or as a file inside _work/ for multi-line text.
type Message struct {
	Text []string `arg:"" optional:"" name:"text" help:"the text; words are joined with spaces"`
	File string   `short:"f" placeholder:"FILE" help:"read the text from FILE, a path from the current directory inside _work/"`
}

// read is the text, or "" when none was given.
func (m *Message) read(work string) (string, error) {
	if m.File == "" {
		return strings.Join(m.Text, " "), nil
	}

	if len(m.Text) > 0 {
		return "", fmt.Errorf("%w: give TEXT or -f FILE, not both", errUsage)
	}

	b, err := readWorkFile(work, m.File, "text file")
	if err != nil {
		return "", err
	}

	return strings.TrimRight(string(b), "\n"), nil
}

// required is read, refusing an empty text or one that starts with a flag.
func (m *Message) required(work string) (string, error) {
	text, err := m.read(work)
	if err != nil {
		return "", err
	}

	if strings.TrimSpace(text) == "" {
		return "", fmt.Errorf("%w: give TEXT or -f FILE", errUsage)
	}

	if m.File == "" && strings.HasPrefix(m.Text[0], "-") {
		return "", exitError{errors.New("text must be non-empty and not start with -"), exitUsage}
	}

	return text, nil
}

// resolveRepo expands a short repo name to its path; callers report it with noteExpanded.
func resolveRepo(a *app.App, repo string) (string, error) {
	path, err := a.Paths.Resolve(repo)
	if err != nil {
		return "", exitError{err, exitUsage}
	}

	return path, nil
}

func noteExpanded(in, out string) {
	if in != out {
		fmt.Fprintf(os.Stderr, "%s -> %s\n", in, out)
	}
}

func checkBranch(ctx context.Context, b string) error {
	if err := paths.CheckBranch(ctx, b); err != nil {
		return exitError{err, exitUsage}
	}

	return nil
}

// readWorkFile reads path, refusing one outside the work dir: patrol
// runs outside the sandbox, and a multi-line argument would take the call into it, where GitLab's TLS fails.
func readWorkFile(work, path, what string) ([]byte, error) {
	return readDraftFile(work, work, path, what)
}

// readDraftFile is readWorkFile for a file that must also lie under drafts.
func readDraftFile(work, drafts, path, what string) ([]byte, error) {
	file, err := filepath.Abs(path)
	if err == nil {
		file, err = filepath.EvalSymlinks(file)
	}

	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}

	root, err := filepath.EvalSymlinks(work)
	if err != nil {
		return nil, fmt.Errorf("work dir: %w", err)
	}

	base, err := filepath.EvalSymlinks(drafts)
	if err != nil {
		return nil, fmt.Errorf("drafts dir: %w", err)
	}

	if !within(base, file) {
		return nil, exitError{fmt.Errorf("%s %s is outside %s", what, path, drafts), exitUsage}
	}

	if !within(root, file) {
		return nil, exitError{fmt.Errorf("%s %s is outside %s", what, path, work), exitUsage}
	}

	rel, err := filepath.Rel(root, file)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}

	return readUnder(root, rel, path, what)
}

// within says whether file lies under dir.
func within(dir, file string) bool {
	rel, err := filepath.Rel(dir, file)

	return err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
}

// readUnder reads rel one component at a time under root, refusing a symlink or a component swapped after its Lstat,
// so the work-dir check holds for the file read.
func readUnder(root, rel, path, what string) ([]byte, error) {
	w := walk{
		swapped: exitError{fmt.Errorf("%s %s changed while being opened", what, path), exitUsage},
		what:    what,
	}

	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, w.wrap(err)
	}

	defer func() { _ = dir.Close() }()

	parts := strings.Split(rel, string(filepath.Separator))

	for _, name := range parts[:len(parts)-1] {
		if dir, err = w.enter(dir, name); err != nil {
			return nil, err
		}
	}

	return w.read(dir, parts[len(parts)-1])
}

type walk struct {
	swapped error
	what    string
}

func (w walk) wrap(err error) error { return fmt.Errorf("%s: %w", w.what, err) }

// lstat refuses a symlink.
func (w walk) lstat(dir *os.Root, name string) (os.FileInfo, error) {
	info, err := dir.Lstat(name)

	switch {
	case err != nil:
		return nil, w.wrap(err)
	case info.Mode()&os.ModeSymlink != 0:
		return nil, w.swapped
	}

	return info, nil
}

// enter opens the subdir name of dir in its place.
func (w walk) enter(dir *os.Root, name string) (*os.Root, error) {
	info, err := w.lstat(dir, name)
	if err != nil {
		return dir, err
	}

	sub, err := dir.OpenRoot(name)
	if err != nil {
		return dir, w.wrap(err)
	}

	_ = dir.Close()

	opened, err := sub.Stat(".")
	if err != nil {
		return sub, w.wrap(err)
	}

	if !os.SameFile(info, opened) {
		return sub, w.swapped
	}

	return sub, nil
}

// read reads name of dir if it is still the file its Lstat saw.
func (w walk) read(dir *os.Root, name string) ([]byte, error) {
	info, err := w.lstat(dir, name)
	if err != nil {
		return nil, err
	}

	f, err := dir.Open(name)
	if err != nil {
		return nil, w.wrap(err)
	}

	defer func() { _ = f.Close() }()

	opened, err := f.Stat()
	if err != nil {
		return nil, w.wrap(err)
	}

	if !os.SameFile(info, opened) {
		return nil, w.swapped
	}

	b, err := io.ReadAll(f)
	if err != nil {
		return nil, w.wrap(err)
	}

	return b, nil
}

// dropScratch removes a -f file the steward gave once its text is stored: only a regular file directly under
// <work>/issues/, never a symlink or anything in a subdirectory.
func dropScratch(work, file string) {
	if base := filepath.Base(file); file == "" || strings.HasPrefix(base, "plan-") || strings.HasPrefix(base, "wip-") {
		return
	}

	abs, err := filepath.Abs(file)
	if err != nil {
		return
	}

	info, err := os.Lstat(abs)
	if err != nil || !info.Mode().IsRegular() {
		return
	}

	dir, err := filepath.EvalSymlinks(filepath.Dir(abs))
	if err != nil {
		return
	}

	root, err := filepath.EvalSymlinks(filepath.Join(work, "issues"))
	if err != nil || dir != root {
		return
	}

	_ = os.Remove(abs)
}

// actor is the calling session, or the user outside one.
func (w caller) actor() string { return cmp.Or(w.session, userSender) }

func (w caller) getwd() (string, error) {
	if w.dir != "" {
		return w.dir, nil
	}

	return os.Getwd() //nolint:wrapcheck // the caller wraps it
}

// deref is the value of an optional argument, "" when absent.
func deref(s *string) string {
	if s == nil {
		return ""
	}

	return *s
}

func printLines[T any](items []T) error {
	enc := json.NewEncoder(os.Stdout)

	for _, i := range items {
		if err := enc.Encode(i); err != nil {
			return fmt.Errorf("encode: %w", err)
		}
	}

	return nil
}

func printJSON(v any) error {
	if err := json.NewEncoder(os.Stdout).Encode(v); err != nil {
		return fmt.Errorf("print json: %w", err)
	}

	return nil
}

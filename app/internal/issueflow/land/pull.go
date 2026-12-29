package land

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"

	"patrol/internal/flow"
	"patrol/internal/proc"
	"patrol/internal/textcut"
	"patrol/internal/tracker"
)

// PullChangedError is a lane that no longer holds the accepted head of its pull request merged onto main, Files naming
// what differs.
type PullChangedError struct{ Files []string }

func (e *PullChangedError) Error() string {
	return "the change is not the one you accepted: " + cmp.Or(strings.Join(e.Files, ", "), "another head")
}

// PullMovedError is a pull request whose head on GitHub is not the accepted one, or cannot be read.
type PullMovedError struct{ Reason string }

func (e *PullMovedError) Error() string { return e.Reason }

// PullAuthor is the commit argument that names the pull request's author, none for a nil p.
func PullAuthor(p *tracker.Pull) []string {
	if p == nil {
		return nil
	}

	return []string{"--author=" + p.AuthorName + " <" + p.AuthorEmail + ">"}
}

// PullTree writes the tree of the pull request's head merged onto the commit onto and returns it; files that conflict
// are a ConflictError. dir's index and files stay as they are.
func PullTree(ctx context.Context, dir, onto string, p *tracker.Pull) (string, error) {
	if err := proc.CheckConfig(ctx, dir); err != nil {
		return "", fmt.Errorf("pull request %d: %w", p.Number, err)
	}

	// proc.Git drops the output of a failed command, and a conflict is exit 1 with the files in it.
	cmd, cancel := proc.GitCmd(ctx, dir, nil, "merge-tree", "--write-tree", "--no-messages", "--name-only", "-z",
		"--merge-base="+p.Base, onto, p.Head)
	defer cancel()

	var stderr bytes.Buffer

	cmd.Stderr = &stderr

	out, err := cmd.Output()
	names := flow.NulNames(string(out))

	if err == nil && len(names) > 0 {
		return names[0], nil
	}

	if ee, ok := errors.AsType[*exec.ExitError](err); ok && ee.ExitCode() == 1 && len(names) > 1 {
		return "", &ConflictError{Files: slices.Compact(names[1:])}
	}

	return "", fmt.Errorf("pull request %d: merge onto %s: %w: %s",
		p.Number, textcut.Cut(onto, shortSHA), err, strings.TrimSpace(stderr.String()))
}

// checkPull is a PullChangedError unless the index env names is the accepted head of p merged onto the lane's base, with
// each protected file as that head has it and untouched by main since the pull request forked.
func (r *Land) checkPull(ctx context.Context, id int64, p *tracker.Pull, env []string) error {
	if p.Accepted == "" || p.Accepted != p.Head || p.Refused != "" {
		return &PullChangedError{}
	}

	wt := r.host.Worktree(id)

	base, err := r.host.LaneBase(ctx, wt)
	if err != nil {
		return err
	}

	want, err := PullTree(ctx, wt, base, p)
	if err != nil {
		return err
	}

	got, err := proc.GitEnv(ctx, wt, env, "write-tree")
	if err != nil {
		return err
	}

	files, err := treeFiles(ctx, wt, want, got)
	if err != nil {
		return err
	}

	changed, err := treeFiles(ctx, wt, base, want)
	if err != nil {
		return err
	}

	for _, name := range changed {
		if !tracker.Protected(name) {
			continue
		}

		same, serr := protectedAsAccepted(ctx, wt, name, base, want, p)
		if serr != nil {
			return serr
		}

		if !same {
			files = append(files, name)
		}
	}

	if len(files) > 0 {
		slices.Sort(files)

		return &PullChangedError{Files: slices.Compact(files)}
	}

	return nil
}

// protectedAsAccepted says want holds name as p's head does, the lane's base and main still holding what p forked from.
func protectedAsAccepted(ctx context.Context, wt, name, base, want string, p *tracker.Pull) (bool, error) {
	for _, pair := range [][2]string{{want, p.Head}, {base, p.Base}, {mainBranch, p.Base}} {
		a, err := treeEntry(ctx, wt, pair[0], name)
		if err != nil {
			return false, err
		}

		b, err := treeEntry(ctx, wt, pair[1], name)
		if err != nil || a != b {
			return false, err
		}
	}

	return true, nil
}

func treeEntry(ctx context.Context, wt, tree, name string) (string, error) {
	return proc.Git(ctx, wt, "ls-tree", "-z", tree, "--", ":(literal)"+name)
}

func treeFiles(ctx context.Context, wt, from, to string) ([]string, error) {
	out, err := proc.GitRaw(ctx, wt, "diff-tree", "-r", noRenames, "--name-only", "-z", from, to)

	return flow.NulNames(out), err
}

// sendBackPull is SendBack of a pull request: one note with the reason, off the land path; the flow asks the user.
func (r *Land) sendBackPull(ctx context.Context, id int64, p *tracker.Pull, err error) bool {
	_, changed := errors.AsType[*PullChangedError](err)
	_, pushed := errors.AsType[*PullMovedError](err)
	_, unproposed := errors.AsType[*UnproposedError](err)
	_, local := errors.AsType[*LocalMovedError](err)
	_, config := errors.AsType[*ConfigError](err)
	_, named := errors.AsType[*NamesError](err)
	_, conflict := errors.AsType[*ConflictError](err)

	if !changed && !pushed && !unproposed && !local && !config && !named && !conflict {
		return false
	}

	// The move onto main that met the conflict has named its files.
	if !conflict {
		r.Note(ctx, id, fmt.Sprintf("Patrol did not land pull request %d: %v", p.Number, err))
	}

	r.LeavePath(id)
	r.Release(id)
	r.ReleaseClaim(id)
	r.forget(ctx, id)

	return true
}

// pullsHeld reads the head of each pull request of b once more; a moved one is sent back to the user and refuses the
// batch.
func (r *Land) pullsHeld(ctx context.Context, b *Batch) error {
	var moved []error

	for k := range b.members {
		id := b.members[k].in.Item.ID

		err := r.host.PullHeld(ctx, id)
		if err == nil {
			continue
		}

		if r.SendBack(ctx, id, err) {
			err = errors.Join(err, r.retryCode(ctx, id))
		}

		moved = append(moved, fmt.Errorf("#%d: %w", id, err))
	}

	if len(moved) > 0 {
		return fmt.Errorf("%w: %w", ErrBatchRefused, errors.Join(moved...))
	}

	return nil
}

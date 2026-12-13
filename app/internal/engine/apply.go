package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"patrol/internal/flow"
	"patrol/internal/tracker"
)

// Apply stores what a step produced; an issue's step goes to the issue flow.
func (r *Engine) Apply(ctx context.Context, st *tracker.Step, kind tracker.Kind, end *tracker.End) error {
	if kind == tracker.KindIssue && r.issues != nil {
		return r.issues.Apply(ctx, st, end)
	}

	switch st.Step {
	case tracker.StepPlan:
		return r.ApplyPlan(ctx, st, end, nil)
	case tracker.StepMockup, tracker.StepDesign:
		return r.AddShots(ctx, st, r.RunDir(st), end.Output.Shots)
	case tracker.StepDraft:
		return r.parts.ApplyDraft(ctx, st, end)
	case tracker.StepAnswer:
		return applyAnswer(st, end)
	case tracker.StepRefute, tracker.StepEdit, tracker.StepAnswerEdit:
		return r.reviews.Apply(ctx, st, end)
	}

	return nil
}

// applyAnswer keeps the step's report as the reply the editor rewrites; nothing reaches the comments before that.
func applyAnswer(st *tracker.Step, end *tracker.End) error {
	out := &end.Output
	out.Answers = st.Output.Answers

	if end.Result != tracker.ResDone {
		return nil
	}

	if len(out.Answers) == 0 || strings.TrimSpace(out.Report) == "" {
		return fmt.Errorf("%w: an answer to no comment", flow.ErrNoResult)
	}

	out.Reply = out.Report
	out.Report = fmt.Sprintf("drafted a reply to %d comment(s)", len(out.Answers))

	return nil
}

// ApplyPlan stores a plan check accepts, and holds an open one to its options; a nil check accepts any plan.
func (r *Engine) ApplyPlan(ctx context.Context, st *tracker.Step, end *tracker.End, check func(*tracker.Plan) error) error {
	if end.Result != tracker.ResPlan && end.Result != tracker.ResOpen {
		return nil
	}

	p := end.Output.Plan
	if p == nil {
		return fmt.Errorf("%w: %s without a plan", flow.ErrNoResult, end.Result)
	}

	if end.Result == tracker.ResOpen {
		return p.Check(true)
	}

	if check != nil {
		if err := check(p); err != nil {
			return err
		}
	}

	return r.t.PutDoc(ctx, st.Item, tracker.RoleArchitect, p)
}

// AddShots keeps the shots a mockup or design step names inside runDir as the step's artifacts.
func (r *Engine) AddShots(ctx context.Context, st *tracker.Step, runDir string, shots []string) error {
	kind := tracker.ArtShot
	if st.Step == tracker.StepMockup {
		kind = tracker.ArtMockup
	}

	run, rerr := filepath.EvalSymlinks(runDir)
	if errors.Is(rerr, os.ErrNotExist) {
		return nil
	}

	if rerr != nil {
		return fmt.Errorf("run dir: %w", rerr)
	}

	for _, p := range shots {
		src, ok := Inside(run, runDir, p)
		if !ok {
			continue
		}

		dst, cerr := CopyShot(src, r.ShotsDir(st))
		if cerr != nil {
			return cerr
		}

		if _, err := r.t.AddArtifact(ctx, &tracker.Artifact{Item: st.Item, Step: st.ID, Kind: kind, Path: dst}); err != nil {
			return err
		}
	}

	return nil
}

// Inside is the resolved path of the file p names, relative p taken against base; ok is false for a missing file, a
// directory and one outside run, the resolved run dir.
func Inside(run, base, p string) (string, bool) {
	if !filepath.IsAbs(p) {
		p = filepath.Join(base, p)
	}

	src, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", false
	}

	if rel, rerr := filepath.Rel(run, src); rerr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}

	if fi, serr := os.Stat(src); serr != nil || !fi.Mode().IsRegular() {
		return "", false
	}

	return src, true
}

// CopyShot copies src into dir under its base name, a numeric suffix before the extension on a collision, and returns the copy's path.
func CopyShot(src, dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("shots dir: %w", err)
	}

	data, err := os.ReadFile(src)
	if err != nil {
		return "", fmt.Errorf("read shot: %w", err)
	}

	name := filepath.Base(src)
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)

	for n := 1; ; n++ {
		dst := filepath.Join(dir, name)
		if n > 1 {
			dst = filepath.Join(dir, fmt.Sprintf("%s-%d%s", stem, n, ext))
		}

		f, oerr := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(oerr, os.ErrExist) {
			continue
		}

		if oerr != nil {
			return "", fmt.Errorf("copy shot: %w", oerr)
		}

		_, werr := f.Write(data)

		if cerr := f.Close(); werr == nil {
			werr = cerr
		}

		if werr != nil {
			return "", fmt.Errorf("copy shot: %w", werr)
		}

		return dst, nil
	}
}

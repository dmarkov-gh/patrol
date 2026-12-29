package patrol

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/area"
	"patrol/internal/cmux"
	"patrol/internal/issueflow"
	"patrol/internal/preview"
	"patrol/internal/session"
	"patrol/internal/tasks"
	"patrol/internal/usage"
)

// sweep marks sessions whose claude exited as ended and closes the workspace or tab left behind.
func (p *Patrol) sweep(ctx context.Context) error {
	list, err := p.sessions.List(ctx, `state = ?`, session.StateRunning)
	if err != nil {
		return err
	}

	for i := range list {
		if err := p.sweepSession(ctx, &list[i]); err != nil {
			return err
		}
	}

	p.sweepUsage(list)

	return nil
}

// sweepSession ends a session whose claude exited, and hangs up a chat closed in the Claude app once no turn runs.
func (p *Patrol) sweepSession(ctx context.Context, s *session.Session) error {
	if time.Since(time.Unix(s.StartedAt, 0)) < session.StartGrace {
		return nil
	}

	if s.Alive() {
		// Not s.Busy(), which holds a chat that never had a turn.
		if !s.Remote || s.BusyAt > s.IdleAt || !p.sessions.RemoteClosed(s) {
			return nil
		}

		p.board.Sayf("  %s closed in Claude", s.Name)

		return p.sessions.Hangup(ctx, s.Name)
	}

	if s.HandIn == "" && s.Wind == "" && p.tasks != nil {
		due, err := HandInDue(ctx, p.db, p.tasks, s)
		if err != nil {
			return err
		}

		if due {
			p.board.Sayf("  %s found dead: handing in its result", s.Name)

			return p.sessions.StartHandIn(ctx, s.Name, "found dead")
		}
	}

	stopped, err := p.sessions.StopIfDead(ctx, s.Name, session.StartGrace)
	if stopped {
		p.board.Sayf("  %s exited", s.Name)

		if p.tasks != nil {
			_ = p.tasks.LogExit(ctx, s, patrolName, "found dead")
		}
	}

	return err
}

// HandInDue: an ended chat has a result to hand in, and its conversation can resume.
func HandInDue(ctx context.Context, db *sql.DB, t *tasks.Tasks, s *session.Session) (bool, error) {
	if s.Kind != session.KindChat || s.ClaudeID == "" {
		return false, nil
	}

	if agent, ok := session.AgentChatOf(s.Name); ok {
		open, err := (&area.Runs{DB: db, Now: time.Now}).Open(ctx)
		if err != nil {
			return false, err
		}

		i := slices.IndexFunc(open, func(r area.Run) bool { return r.Area == agent && r.Kind == area.KindChat })

		return i >= 0 && open[i].Output.Report == "", nil
	}

	if s.Task == "" || s.Name != session.TaskChatName(s.Task) {
		return false, nil
	}

	handed, err := t.ChatResult(ctx, s.Task, s.StartedAt)

	return !handed, err
}

// sweepUsage drops the context files of sessions no longer running.
func (p *Patrol) sweepUsage(running []session.Session) {
	keep := map[string]bool{}

	for i := range running {
		s := &running[i]

		keep[usage.File(s.Name)] = true
	}

	files, _ := filepath.Glob(filepath.Join(p.paths.Run, "usage", "*.json"))
	for _, f := range files {
		if !keep[filepath.Base(f)] {
			_ = os.Remove(f)
		}
	}
}

// sweepTimeout bounds both runs of a design sweep.
const sweepTimeout = 10 * time.Minute

var (
	diffTotal   = regexp.MustCompile(`(?m)^(\d+) routes: \d+ same, \d+ differs, (\d+) failed$`)
	shiftTotal  = regexp.MustCompile(`(?m)^(\d+) routes: \d+ shifted or failed(?:, (\d+) unmeasured)?$`)
	shiftFailed = regexp.MustCompile(`(?m)^failed (.+?): `)
	diffUnread  = regexp.MustCompile(`(?m)^failed (.+) line \d+$`)

	errSweepRun = errors.New("design sweep")
)

// count is digits a total's regexp matched.
func count(digits []byte) int {
	n, _ := strconv.Atoi(string(digits))

	return n
}

// designSweep serves the lane's and main's pages and runs preview diff and preview shift on them, lines being the page
// lines diff shoots; it runs nothing where previewStart replaces the previews.
func (p *Patrol) designSweep(ctx context.Context, lane string, lines []issueflow.PairLine) (issueflow.Sweep, error) {
	if p.previewStart != nil {
		return issueflow.Sweep{}, nil
	}

	pairs, err := issueflow.EncodePairLines(lines)
	if err != nil {
		return issueflow.Sweep{}, fmt.Errorf("%w: %w", errSweepRun, err)
	}

	start := time.Now()
	after, before, err := p.pages(ctx, lane)
	pages := time.Since(start)

	if err != nil {
		return issueflow.Sweep{Pages: pages}, fmt.Errorf("%w: pages: %w", errSweepRun, err)
	}

	bin, err := os.Executable()
	if err != nil {
		return issueflow.Sweep{Pages: pages}, fmt.Errorf("%w: executable: %w", errSweepRun, err)
	}

	runCtx, cancel := context.WithTimeout(ctx, sweepTimeout)
	defer cancel()

	// Made here so that diff and shift do not both create it; each reports a failure itself.
	_, _ = cmux.BrowserWorkspace(runCtx)

	diff, shift := preview.Sweep(runCtx, p.paths.Root, p.paths.Work, lane, []string{bin, "preview"}, before, after, pairs)

	sw, err := sweepOf(diff.Out, shift.Out, diff.Err, shift.Err, filepath.Join(preview.SweepDir(p.paths.Work, lane), "preview-diff.txt"))
	if err != nil && errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		err = fmt.Errorf("%w: not finished in %s, %w, this is not a check", errSweepRun, sweepTimeout, issueflow.ErrSweepUnread)
	}

	// Asked here, while the sweep still holds main's page up.
	if line := unreadLine(ctx, &sw, err, after, before); line != "" {
		p.board.Sayf("  lane %s: %s", lane, line)

		if errors.Is(err, issueflow.ErrSweepUnread) {
			err = fmt.Errorf("%w%s", err, strings.TrimPrefix(line, err.Error()))
		}
	}

	sw.Pages, sw.Diff, sw.Shift = pages, diff.Took, shift.Took

	if sw.File != "" {
		if lerr := timeLayout(&sw); lerr != nil {
			p.board.Sayf("  lane %s: %v", lane, lerr)
		}
	}

	return sw, err
}

// timeLayout writes how long both runs took into the sweep's layout report, if there is one.
func timeLayout(sw *issueflow.Sweep) error {
	rep, err := issueflow.ReadLayout(sw.File)
	if err != nil || rep == nil {
		return err
	}

	rep.Diff, rep.Shift = sw.Diff, sw.Shift

	return issueflow.WriteLayout(sw.File, rep)
}

// unreadLine is the journal line of a sweep with unread routes, "" when it read them all.
func unreadLine(ctx context.Context, sw *issueflow.Sweep, err error, after, before string) string {
	what := sw.Unread
	if errors.Is(err, issueflow.ErrSweepUnread) {
		what = err.Error()
	}

	if what == "" {
		return ""
	}

	return fmt.Sprintf("%s; lane page %s, main page %s", what, answerWord(ctx, after), answerWord(ctx, before))
}

// unreadRoutes are the routes either run failed to read, sorted.
func unreadRoutes(diffOut, shiftOut []byte) []string {
	found := slices.Concat(diffUnread.FindAllSubmatch(diffOut, -1), shiftFailed.FindAllSubmatch(shiftOut, -1))
	routes := make([]string, 0, len(found))

	for _, m := range found {
		routes = append(routes, string(m[1]))
	}

	slices.Sort(routes)

	return slices.Compact(routes)
}

func answerWord(ctx context.Context, url string) string {
	if pageAnswers(ctx, url) {
		return "answers"
	}

	return "silent"
}

// sweepOf reads both runs: one that failed without printing its total, or left most routes unread, is an error; the
// sweep is empty only when both passed and shift measured every route.
func sweepOf(diffOut, shiftOut []byte, diffErr, shiftErr error, file string) (issueflow.Sweep, error) {
	if diffErr != nil && !diffTotal.Match(diffOut) {
		return issueflow.Sweep{}, fmt.Errorf("%w: preview diff: %w: %s", errSweepRun, diffErr, strings.TrimSpace(string(diffOut)))
	}

	m := shiftTotal.FindSubmatch(shiftOut)
	if shiftErr != nil && m == nil {
		return issueflow.Sweep{}, fmt.Errorf("%w: preview shift: %w: %s", errSweepRun, shiftErr, strings.TrimSpace(string(shiftOut)))
	}

	var unread, routes, total int

	if d := diffTotal.FindSubmatch(diffOut); d != nil {
		routes, unread = count(d[1]), count(d[2])
		total = routes
	}

	if m != nil {
		n, failed := count(m[1]), len(shiftFailed.FindAll(shiftOut, -1))
		total = max(total, n)
		// The worse run by share: failed/n > unread/routes.
		if failed*routes > unread*n || routes == 0 {
			routes, unread = n, failed
		}
	}

	if 2*unread > routes {
		return issueflow.Sweep{}, fmt.Errorf("%w: %d of %d %w, this is not a check; see %s",
			errSweepRun, unread, routes, issueflow.ErrSweepUnread, file)
	}

	unmeasured := len(m) > 2 && len(m[2]) > 0 && string(m[2]) != "0"

	sw := issueflow.Sweep{
		Report: "preview diff:\n" + strings.TrimSpace(string(diffOut)) + "\npreview shift:\n" + strings.TrimSpace(string(shiftOut)) + "\n",
		File:   file,
		Empty:  diffErr == nil && shiftErr == nil && m != nil && !unmeasured,
	}

	if names := unreadRoutes(diffOut, shiftOut); len(names) > 0 {
		sw.Unread = fmt.Sprintf("design sweep: %d of %d routes not read: %s", len(names), total, strings.Join(names, ", "))
		sw.Report = sw.Unread + "\nThese routes were not compared with main; your report must say so.\n" + sw.Report
	}

	return sw, nil
}

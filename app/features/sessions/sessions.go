// Package sessions is the sessions feature: the upkeep of the claude sessions, their context, the pruning of launch scripts
// and the session commands.
package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"patrol/sdk"
	"patrol/sdk/cmux"
	"patrol/sdk/devkube"
	"patrol/sdk/disk"
	"patrol/sdk/journal"
	"patrol/sdk/launch"
	"patrol/sdk/lifecycle"
	"patrol/sdk/page"
	"patrol/sdk/session"
	"patrol/sdk/store"
	"patrol/sdk/tasks"
	"patrol/sdk/usage"
)

// Name is the sessions feature.
const Name = "sessions"

const kindsSession = "session.*"

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 70

	return sdk.Entry{
		Caps:      []sdk.Capability{sdk.CapStoreOwn, sdk.CapStoreRead},
		Order:     order,
		Class:     sdk.ClassCore,
		What:      "The claude sessions: their upkeep, their context and the pruning of launch scripts",
		Icon:      sdk.IconTerminal,
		Settings:  []string{"ended_span", "limit_grace", "statusline_keep", "launch_row_keep"},
		Publishes: sdk.Kinds("sessions.pruned", kindsSession),
		Grants: []sdk.Grant{
			{Verb: "session refuse", To: []string{sdk.GrantSession(sdk.SessionPlanner)}},
			{Verb: "session saved", To: []string{sdk.GrantSet(sdk.SetSession)}},
		},
	}
}

// CmdStop is `session-stop NAME`: a step stops via its item, a planner at once, a chat after /chat-done.
const CmdStop = "session-stop"

// CmdResultChat is `result-chat ID KIND [session=new]`: a report, rollout or deep run opened as a chat.
const CmdResultChat = "result-chat"

// The reclaim classes of the feature, in the order they drop: the rows the transcripts and launches are judged by go first.
const (
	classLaunch      = "launch-scripts"
	classEnded       = "ended-sessions"
	classTranscripts = "transcripts"
	classLaunches    = "launches"
)

// The journal's kinds and the sender of what patrol tells a session.
const (
	kindPatrol  = "patrol"
	kindSession = tasks.KindSession
	patrolName  = "patrol"
)

// The session fields and the states of its clear.
const (
	fieldClear = "clear"
	clearAsked = "asked"
)

var nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:._-]*$`)

// Host is what the module reads of the core and of the work modules until they have a module of their own.
type Host interface {
	sdk.CoreHost
	page.Boards
	session.Registry
	session.Upkeep
	session.Results
	journal.Recorder
	store.Pruner
	lifecycle.Stopper
	lifecycle.Stale
	tasks.Publisher
	devkube.Leases
}

// Config is what the module reads of the site: Work is the card dir, ContextSave the context percent from which a planner
// is asked to save, LaunchKeep the age from which a launch script goes.
type Config struct {
	Work        string
	Run         string
	ContextSave int
	LaunchKeep  time.Duration

	// StatuslineKeep is how long a saved statusline reading stays; LaunchRowKeep how long a finished launch row stays.
	StatuslineKeep, LaunchRowKeep time.Duration
}

// Sessions is the module over h.
type Sessions struct {
	h Host
	c Config
}

// New is the module over h.
func New(h Host, c Config) *Sessions {
	return &Sessions{h: h, c: c}
}

func job(spec *sdk.JobSpec) sdk.Job { return sdk.Job{JobSpec: *spec} }

// Declaration is the module with no run bound.
func Declaration() sdk.Module {
	everywhere, lists := []string{sdk.AllRoutes}, []string{"tasks", "patrol", "issues"}

	return sdk.Module{Name: Name, Feature: Row(), Section: func() any { return DefaultSection() },
		Jobs: []sdk.Job{
			job(&sdk.JobSpec{ID: sdk.JobSessionUpkeep, Rank: 10, Class: sdk.JobClassLocal,
				Every: 30 * time.Second, Timeout: 10 * time.Second,
				Label: "Sessions", Slot: sdk.SlotTasks,
				Refresh: true, DuringStop: true, Does: []string{"sweeps sessions", "delivers messages", "nudges", "clears idle",
					"fills task lists", "checks holds", "checks devkube leases"}}),
			job(&sdk.JobSpec{ID: JobSessionContext, Rank: 30, Class: sdk.JobClassLocal,
				Every: time.Minute, Timeout: 5 * time.Second,
				Label: "Context",
				Does:  []string{"reads each session's context", "asks to save past the limit"}}),
			job(&sdk.JobSpec{ID: JobSessionPrune, Rank: 190, Class: sdk.JobClassLocal,
				Every: 10 * time.Minute, Timeout: 30 * time.Second,
				Label: "Session prune",
				Does: []string{"removes old launch scripts", "drops ended sessions", "drops idle launches",
					"removes ended transcripts"}}),
		},
		Reclaim: []sdk.Reclaim{
			{Class: classLaunch, What: "launch scripts of sessions that started long ago", Owns: sdk.Owned{Entries: []string{".run/launch"}}},
			{Class: classEnded, What: "ended sessions past their keep, but a live task's planner and chat, an agent's chat and an open item's step",
				Owns: sdk.Owned{Tables: []string{"session"}}},
			{Class: classTranscripts, What: "claude transcripts and subagent dirs of launches whose session ended"},
			{Class: classLaunches, What: "launch rows past their keep whose session is gone or ended",
				Owns: sdk.Owned{Tables: []string{"launch"}}},
		},
		Keeps: sdk.Owned{Tables: []string{"report_chat"}, Entries: []string{".run/usage"}},
		Commands: append(sdk.PageCommandsWith([]sdk.Arg{sdk.Field("name", sdk.ArgName)},
			sdk.CmdFocus, sdk.CmdPark, sdk.CmdResume, CmdDelete, CmdStop),
			sdk.PageCommand(sdk.CmdChat, sdk.Pick("model"), sdk.Pick("effort"), sdk.Pick("browser", "none", "chrome", "cmux"),
				sdk.Field("text", sdk.ArgLine).Opt()),
			sdk.PageCommand(CmdResultChat, sdk.Field("id", sdk.ArgName), sdk.Enum("kind", "research", "rollout", "deep"),
				sdk.Pick("session", "new"))),
		Sections: []sdk.BoardSection{
			{Key: "sessions", Routes: everywhere, Kinds: []string{kindsSession}, Keeper: true,
				Reads: []sdk.Topic{sdk.TopicOther, sdk.TopicSessions}},
			{Key: "agent_chats", Routes: everywhere, Keeper: true, Reads: []sdk.Topic{sdk.TopicOther, sdk.TopicSessions}},
			{Key: "ended", Routes: everywhere},
			{Key: "mail", Routes: lists},
			{Key: "talk", Routes: lists},
		},
	}
}

// Module is Declaration with the runs and the classes set.
func (s *Sessions) Module() sdk.Module {
	m := Declaration()
	runs := map[string]func(context.Context) error{
		sdk.JobSessionUpkeep: s.upkeep,
		JobSessionContext:    s.refreshContext,
		JobSessionPrune:      func(ctx context.Context) error { return s.h.Prune(ctx, Name) },
	}

	for i := range m.Jobs {
		m.Jobs[i].Run = runs[m.Jobs[i].ID]
	}

	for i := range m.Commands {
		name := m.Commands[i].Name
		m.Commands[i].Run = func(ctx context.Context, arg string) (bool, error) { return false, s.run(ctx, name, arg) }
	}

	launches := filepath.Join(s.c.Run, "launch")
	stale := func(keep time.Duration) []string {
		globs := []string{"*.zsh", "*.agents.json", "*.instructions.md", "*.settings.json"}
		out := make([]string, 0, len(globs))

		for _, glob := range globs {
			out = append(out, olderFiles(filepath.Join(launches, glob), keep)...)
		}

		return out
	}

	m.Reclaim[0].Keep = s.c.LaunchKeep
	m.Reclaim[0].Held = func(ctx context.Context, _ time.Time, keep time.Duration) (sdk.Held, error) {
		return held(ctx, stale(keep)), nil
	}
	m.Reclaim[0].Drop = func(_ context.Context, _ time.Time, keep time.Duration) (string, error) {
		return sdk.SweepText(removeEach(stale(keep)), "old launch scripts"), nil
	}
	s.rowClasses(m.Reclaim[1:])

	return m
}

// cutoff is the unix time before which a class holds its rows.
func cutoff(now time.Time, keep time.Duration) int64 { return now.Add(-keep).Unix() }

// rowClasses sets the ended-sessions, transcripts and launches classes of rec, in Declaration's order.
func (s *Sessions) rowClasses(rec []sdk.Reclaim) {
	rec[0].Keep = sdk.RowKeep
	rec[0].Held = func(ctx context.Context, now time.Time, keep time.Duration) (sdk.Held, error) {
		n, err := s.h.Sessions().StaleEnded(ctx, cutoff(now, keep))

		return sdk.Held{Count: int(n)}, err
	}
	rec[0].Drop = func(ctx context.Context, now time.Time, keep time.Duration) (string, error) {
		n, err := s.h.Sessions().PruneEnded(ctx, cutoff(now, keep))

		return sdk.SweepText(int(n), "ended sessions"), err
	}

	rec[1].Keep = sdk.RowKeep
	rec[1].Held = func(ctx context.Context, now time.Time, keep time.Duration) (sdk.Held, error) {
		paths, n, err := s.endedTranscripts(ctx, cutoff(now, keep))
		h := held(ctx, paths)
		h.Count = n

		return h, err
	}
	rec[1].Drop = func(ctx context.Context, now time.Time, keep time.Duration) (string, error) {
		paths, n, err := s.endedTranscripts(ctx, cutoff(now, keep))
		removeEach(paths)

		return sdk.SweepText(n, "ended transcripts"), err
	}

	rec[2].Keep = s.c.LaunchRowKeep
	rec[2].Held = func(ctx context.Context, now time.Time, keep time.Duration) (sdk.Held, error) {
		n, err := launch.New(s.h.Store(Name).Read()).StaleRows(ctx, cutoff(now, keep))

		return sdk.Held{Count: int(n)}, err
	}
	rec[2].Drop = func(ctx context.Context, now time.Time, keep time.Duration) (string, error) {
		n, err := launch.New(s.h.Store(Name).Write()).PruneRows(ctx, cutoff(now, keep))

		return sdk.SweepText(int(n), "launches"), err
	}
}

// endedTranscripts are the transcript files and subagent dirs that exist under a projects dir for the launches whose
// session ended, and how many transcripts that is.
func (s *Sessions) endedTranscripts(ctx context.Context, before int64) (paths []string, n int, err error) {
	list, err := launch.New(s.h.Store(Name).Read()).EndedTranscripts(ctx, before)

	for _, file := range list {
		if filepath.Ext(file) != ".jsonl" || !strings.Contains(filepath.ToSlash(file), "/projects/") {
			continue
		}

		found := false

		for _, p := range []string{file, strings.TrimSuffix(file, ".jsonl")} {
			if _, serr := os.Lstat(p); serr == nil {
				paths, found = append(paths, p), true
			}
		}

		if found {
			n++
		}
	}

	return paths, n, err
}

// upkeep tends the sessions, then puts the tasks, the running and parked sessions and the devkube leases on the board.
func (s *Sessions) upkeep(ctx context.Context) error {
	if !s.h.Stopping() {
		if err := s.tend(ctx); err != nil {
			return err
		}
	}

	list, err := s.h.PublishTasks(ctx)
	if err != nil {
		return err
	}

	running, err := s.h.Sessions().List(ctx, `state = ? AND workspace != ''`, session.StateRunning)
	if err != nil {
		return err
	}

	parked, err := s.h.Sessions().List(ctx, `state = ?`, session.StateParked)
	if err != nil {
		return err
	}

	chats, err := s.h.Sessions().List(ctx, `name LIKE 'chat-agent-%' AND claude_id != ''`)
	if err != nil {
		return err
	}

	chats = slices.DeleteFunc(chats, func(c session.Session) bool { return !s.h.Sessions().Continues(&c) })

	kept, err := s.h.Sessions().ReportConversations(ctx)
	if err != nil {
		return err
	}

	reports := page.ResearchReports(s.c.Work)
	for i := range reports {
		_, reports[i].Continue = kept[reports[i].Slug]
	}

	s.publishSessions(running, parked, reports, agentsOf(chats))
	s.h.RefreshHolds(ctx, list)
	s.h.CheckStale(ctx)

	devkubes, err := s.h.CheckLeases(ctx)
	if err != nil {
		s.h.Board().Errorf(ctx, "devkube-leases", "→ devkube leases: %v", err)
	}

	same := false

	s.h.Board().View(func(n *page.Board) { same = equalLists(n.Devkubes, devkubes) })

	if !same {
		s.h.Board().UpdateOf(sdk.TopicDevkubes, func(n *page.Board) { n.Devkubes = devkubes })
	}

	return nil
}

// agentsOf are the sorted agents of the chat rows.
func agentsOf(rows []session.Session) []string {
	var agents []string

	for i := range rows {
		if a, ok := session.AgentChatOf(rows[i].Name); ok {
			agents = append(agents, a)
		}
	}

	slices.Sort(agents)

	return agents
}

// publishSessions puts the sessions, the research reports and the agents with a chat to continue on the board when they changed.
func (s *Sessions) publishSessions(running, parked []session.Session, research []page.ResearchReport, agentChats []string) {
	same := false

	s.h.Board().View(func(n *page.Board) {
		same = equalLists(n.Sessions, running) && equalLists(n.Parked, parked) && equalLists(n.Research, research) &&
			equalLists(n.AgentChats, agentChats)
	})

	if !same {
		s.h.Board().UpdateOf(sdk.TopicSessions, func(n *page.Board) {
			n.Sessions, n.Parked = append([]session.Session{}, running...), append([]session.Session{}, parked...)
			n.Research, n.AgentChats = research, agentChats
		})
	}
}

// equalLists says a and b hold equal elements; nil equals empty.
func equalLists[T any](a, b []T) bool {
	return slices.EqualFunc(a, b, func(x, y T) bool { return reflect.DeepEqual(x, y) })
}

// tend sweeps tasks and delivers waiting messages; only the sweep's error stops the run.
func (s *Sessions) tend(ctx context.Context) error {
	if err := s.h.Sweep(ctx); err != nil {
		return err
	}

	if err := s.h.Sessions().Deliver(ctx); err != nil {
		s.h.Failf(ctx, "deliver", "  deliver: %v", err)
	}

	if err := s.h.Redeliver(ctx); err != nil {
		s.h.Failf(ctx, "redeliver", "  redeliver: %v", err)
	}

	if err := s.clearIdle(ctx); err != nil {
		s.h.Failf(ctx, "clear idle", "  clear idle: %v", err)
	}

	return nil
}

// clearIdle starts the clear a session left `ready` while idle: no Stop hook is coming to run it, as after an interrupted
// turn or a clear-now that gave up. A busy session is left to its Stop hook.
func (s *Sessions) clearIdle(ctx context.Context) error {
	m := s.h.Sessions()

	list, err := m.List(ctx, `state = ? AND clear = 'ready' AND workspace != ''`, session.StateRunning)
	if err != nil {
		return err
	}

	var errs []error

	for i := range list {
		sess := &list[i]
		if sess.Busy() {
			continue
		}

		ok, err := m.ClaimClear(ctx, sess.Name, true)
		if err == nil && ok {
			err = m.StartClear(ctx, sess.Name)
		}

		if err != nil {
			errs = append(errs, err)

			continue
		}

		if ok {
			s.h.Board().Sayf("  → %s: clearing now (idle)", sess.Name)
			s.h.Journal(ctx, kindSession, sess.Task, "context clear: running now, "+sess.Name+" was idle")
		}
	}

	return errors.Join(errs...)
}

// refreshContext reads the sessions' context and the usage windows and asks the planners past the limit to save.
func (s *Sessions) refreshContext(ctx context.Context) error {
	u := usage.Scan(filepath.Join(s.c.Run, "usage"), time.Now(), s.c.StatuslineKeep)
	s.h.NoteStatusline(ctx, u.Limits)

	var same bool

	s.h.Board().View(func(n *page.Board) {
		a, _ := json.Marshal(n.Usage)
		b, _ := json.Marshal(u)
		same = bytes.Equal(a, b)
	})

	if !same {
		s.h.Board().Update(func(n *page.Board) { n.Usage = u })
	}

	return s.askToSave(ctx, u)
}

// askToSave tells a planner past its context limit to save its state and clear through `patrol task clear`, once per
// filling.
func (s *Sessions) askToSave(ctx context.Context, u usage.Usage) error {
	running, err := s.h.Sessions().List(ctx, `kind = ? AND state = ?`, session.KindPlanner, session.StateRunning)
	if err != nil {
		return err
	}

	for i := range running {
		if cerr := s.checkContext(ctx, &running[i], u); cerr != nil {
			return cerr
		}
	}

	return nil
}

func (s *Sessions) checkContext(ctx context.Context, sess *session.Session, u usage.Usage) error {
	pct, ok := u.Ctx[sess.Name]
	if !ok || sess.Workspace == "" || !sess.Alive() || sess.Wind != "" {
		return nil
	}

	switch {
	case pct < s.c.ContextSave && sess.Clear == clearAsked:
		return s.h.Sessions().Set(ctx, sess.Name, map[string]any{fieldClear: ""})
	case pct >= s.c.ContextSave && sess.Clear == "":
		return s.askClear(ctx, sess, pct)
	}

	return nil
}

func (s *Sessions) askClear(ctx context.Context, sess *session.Session, pct int) error {
	text := fmt.Sprintf("patrol: your context is at %d%%. At the next stop point update task.md so a fresh session "+
		"continues from it alone (Next, Done, open questions), then run `scripts/patrol task clear %s`: the context is "+
		"cleared after that turn and %s reloads the card; running workers keep going.", pct, sess.Task, tasks.PlannerCommand())
	if err := cmux.AgentMessage(ctx, sess.Target(), text); err != nil {
		return err
	}

	s.h.Sessions().Typed(ctx, sess.Name, patrolName, text)
	s.h.Journal(ctx, kindPatrol, sess.Task, fmt.Sprintf("asked the planner to save and clear (context %d%%)", pct))
	s.h.Board().Sayf("→ %s: context %d%%, asked to save and clear", sess.Name, pct)

	return s.h.Sessions().Set(ctx, sess.Name, map[string]any{fieldClear: clearAsked})
}

// run runs the command cmd; a command that changed a session runs the jobs that read the sessions and the workspaces.
func (s *Sessions) run(ctx context.Context, cmd, arg string) error {
	switch cmd {
	case sdk.CmdFocus:
		return s.focus(ctx, arg)
	case sdk.CmdChat:
		return s.after(s.chat(ctx, arg))
	case CmdResultChat:
		return s.after(s.h.ResultChat(ctx, arg))
	case CmdStop:
		return s.after(s.stopSession(ctx, arg), sdk.JobItemSteps)
	}

	return s.after(s.sessionCommand(ctx, cmd, arg))
}

// after runs the jobs a command changed, whether or not it failed.
func (s *Sessions) after(err error, more ...string) error {
	s.h.RunNow(slices.Concat([]string{sdk.JobSessionUpkeep, sdk.JobWorkspacesDock}, more)...)

	return err
}

func needName(arg string) error {
	if !nameRe.MatchString(arg) {
		return fmt.Errorf("bad argument %q", arg)
	}

	return nil
}

// focus runs `focus NAME`: patrol's own workspace or a session's.
func (s *Sessions) focus(ctx context.Context, arg string) error {
	if err := needName(arg); err != nil {
		return err
	}

	if arg == patrolName {
		return s.h.FocusPatrol(ctx)
	}

	return s.h.Sessions().Focus(ctx, arg)
}

// chat runs `chat [model=M] [effort=E] [browser=B] [PROMPT…]`: the prompt, a slash command included, opens the chat with it.
func (s *Sessions) chat(ctx context.Context, arg string) error {
	words := strings.Fields(arg)

	pick, rest, err := session.CutPick(words, true)
	if err != nil {
		return err
	}

	prompt := arg
	for range len(words) - len(rest) {
		prompt = strings.TrimLeftFunc(strings.TrimLeftFunc(prompt, unicode.IsSpace), func(r rune) bool { return !unicode.IsSpace(r) })
	}

	_, err = s.h.Sessions().NewChat(ctx, pick, strings.TrimSpace(prompt))

	return err
}

// sessionCommand runs park, resume and delete.
func (s *Sessions) sessionCommand(ctx context.Context, cmd, arg string) error {
	if err := needName(arg); err != nil {
		return err
	}

	m := s.h.Sessions()

	switch cmd {
	case sdk.CmdPark:
		return m.Park(ctx, arg)
	case sdk.CmdResume:
		return m.Resume(ctx, arg)
	}

	return m.Delete(ctx, arg)
}

// stopSession runs `session-stop NAME`: a step stops via its item, a planner at once, a chat after /chat-done.
func (s *Sessions) stopSession(ctx context.Context, arg string) error {
	if err := needName(arg); err != nil {
		return err
	}

	sess, err := s.h.Sessions().Get(ctx, arg)
	if err != nil {
		return err
	}

	if sess == nil {
		return fmt.Errorf("no session %s", arg)
	}

	if done, serr := s.h.StopWork(ctx, sess); done {
		return serr
	}

	if sess.Kind == session.KindRollout {
		return fmt.Errorf("%s is a rollout: stop it from its row", arg)
	}

	return s.h.Sessions().Stop(ctx, arg)
}

// held counts the paths and the bytes under them.
func held(ctx context.Context, files []string) sdk.Held {
	size, _ := disk.Bytes(ctx, files...)

	return sdk.Held{Count: len(files), Bytes: size}
}

// olderFiles lists the files matching glob last written more than keep ago.
func olderFiles(glob string, keep time.Duration) []string {
	files, _ := filepath.Glob(glob)

	return slices.DeleteFunc(files, func(f string) bool {
		info, err := os.Stat(f)

		return err != nil || time.Since(info.ModTime()) <= keep
	})
}

// removeEach removes each path with what it holds; it returns how many went.
func removeEach(paths []string) int {
	n := 0

	for _, path := range paths {
		if os.RemoveAll(path) == nil {
			n++
		}
	}

	return n
}

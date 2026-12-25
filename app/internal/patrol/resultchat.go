package patrol

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/area"
	"patrol/internal/arearun"
	"patrol/internal/rollouts"
	"patrol/internal/session"
)

// The kinds of `result-chat`.
const (
	resultResearch = "research"
	resultRollout  = "rollout"
	resultDeep     = "deep"
)

// errNoResult: the report, rollout or run a chat was asked on is gone or has no result yet.
var errNoResult = errors.New("no finished result")

// chatResult is a finished result a chat opens on: conv is nil without a conversation to continue, prompt is empty
// without a result to hand a new chat.
type chatResult struct {
	title  string
	conv   *session.Conversation
	prompt string
}

// ResultChat runs `result-chat ID KIND [session=new]`: ID is a report's slug, a rollout's number or a deep run's session.
func (p *Patrol) ResultChat(ctx context.Context, arg string) error {
	id, tail, _ := strings.Cut(strings.TrimSpace(arg), " ")
	kind, picks, _ := strings.Cut(strings.TrimSpace(tail), " ")

	pick, rest, err := session.CutPick(strings.Fields(picks), false)
	if err != nil {
		return err
	}

	if len(rest) > 0 {
		return fmt.Errorf("bad argument %q", arg)
	}

	res, err := p.chatResult(ctx, id, kind)
	if err != nil {
		return err
	}

	if !pick.Fresh {
		return p.continueResult(ctx, &res)
	}

	if res.prompt == "" {
		return fmt.Errorf("%s: %w", res.title, errNoResult)
	}

	chat, err := p.newChat(ctx, pick, res.prompt, nil)
	if err != nil {
		return err
	}

	return p.sessions.Retitle(ctx, chat, res.title)
}

// continueResult opens the conversation behind res; the closed research chat of a task reopens as that task's chat.
func (p *Patrol) continueResult(ctx context.Context, res *chatResult) error {
	if res.conv == nil {
		return fmt.Errorf("%s: %w", res.title, session.ErrNoConversation)
	}

	chat, err := p.sessions.ChatOn(ctx, res.conv.ClaudeID)
	if err != nil {
		return err
	}

	if chat != nil && chat.State != session.StateRunning && chat.Task != "" && chat.Name == session.TaskChatName(chat.Task) {
		return p.tasks.OpenChat(ctx, chat.Task, session.ChatPick{})
	}

	return p.sessions.ContinueChat(ctx, res.conv, res.title)
}

func (p *Patrol) chatResult(ctx context.Context, id, kind string) (chatResult, error) {
	switch kind {
	case resultResearch:
		return p.researchResult(ctx, id)
	case resultRollout:
		return p.rolloutResult(ctx, id)
	case resultDeep:
		return p.deepResult(ctx, id)
	}

	return chatResult{}, fmt.Errorf("bad result kind %q", kind)
}

func (p *Patrol) researchResult(ctx context.Context, slug string) (chatResult, error) {
	if err := needs(name, slug); err != nil {
		return chatResult{}, err
	}

	if _, err := os.Stat(filepath.Join(p.paths.Work, "tasks", "research", slug, "report.md")); err != nil {
		return chatResult{}, fmt.Errorf("research %s: %w: %w", slug, errNoResult, err)
	}

	res := chatResult{title: "research: " + slug, prompt: fmt.Sprintf("Read the report `_work/tasks/research/%s/report.md`; the user "+
		"opened this chat to go on from it. What this chat finds goes into the same report. Say in one line what it "+
		"answers, then wait for the user.", slug)}

	c, ok, err := p.sessions.ReportConversation(ctx, slug)
	if ok {
		res.conv = &c
	}

	return res, err
}

func (p *Patrol) rolloutResult(ctx context.Context, arg string) (chatResult, error) {
	id, err := strconv.ParseInt(arg, 10, 64)
	if err != nil {
		return chatResult{}, fmt.Errorf("bad argument %q", arg)
	}

	o, err := p.rollouts.Get(ctx, id)
	if err != nil {
		return chatResult{}, err
	}

	res := chatResult{title: fmt.Sprintf("rollout: %s %s %s", o.Service, o.Env, o.Ref), prompt: rolloutPrompt(o)}

	if c, ok := p.rolloutConversation(o); ok {
		res.conv = &c
	}

	return res, nil
}

// rolloutConversation is the conversation of o's checks; false while checks are still to run or its transcript is gone.
func (p *Patrol) rolloutConversation(o *rollouts.Rollout) (c session.Conversation, ok bool) {
	if o.Status != rollouts.Done && o.Status != rollouts.Stopped {
		return session.Conversation{}, false
	}

	c = session.Conversation{ClaudeID: o.ClaudeID, Profile: o.Profile, Cwd: p.paths.Root}

	ok = p.sessions.HasConversation(&c)

	return c, ok
}

const waitForUser = "\nSay in one line what the result is, then wait for the user.\n"

// rolloutPrompt hands a new chat the finished checks of o, "" before the first verdict.
func rolloutPrompt(o *rollouts.Rollout) string {
	done := slices.DeleteFunc(slices.Clone(o.Checks), func(c rollouts.Check) bool { return c.Verdict == "" })
	if len(done) == 0 {
		return ""
	}

	var b strings.Builder

	fmt.Fprintf(&b, "The user opened this chat to discuss the checks of rollout #%d: %s on %s at %s. The finished checks:\n",
		o.ID, o.Service, o.Env, o.Ref)

	for i := range done {
		fmt.Fprintf(&b, "\n%s: %s: %s\n", done[i].Name, done[i].Verdict, done[i].Text)

		if done[i].Report != "" {
			b.WriteString(done[i].Report + "\n")
		}
	}

	b.WriteString(waitForUser)

	return b.String()
}

func (p *Patrol) deepResult(ctx context.Context, sess string) (chatResult, error) {
	id, err := strconv.ParseInt(sess[strings.LastIndex(sess, ":")+1:], 10, 64)
	if err != nil {
		return chatResult{}, fmt.Errorf("bad argument %q", sess)
	}

	run, ok, err := p.areaRuns().ByID(ctx, id)
	if err != nil {
		return chatResult{}, err
	}

	if !ok || run.Kind != area.KindDeep || arearun.SessionName(&run) != sess || run.Ended == 0 {
		return chatResult{}, fmt.Errorf("deep run %s: %w", sess, errNoResult)
	}

	res := chatResult{title: fmt.Sprintf("deep: %s #%d", run.Area, run.ID)}
	if run.Output.Report != "" {
		res.prompt = fmt.Sprintf("The user opened this chat to discuss deep run #%d of the agent %s. Its result: %s. Its report:\n\n%s\n%s",
			run.ID, run.Area, run.Result, run.Output.Report, waitForUser)
	}

	l, ok, err := p.sessions.Launches().Latest(ctx, sess)
	if err != nil || !ok {
		return res, err
	}

	if c, found := p.sessions.LaunchConversation(&l); found {
		res.conv = &c
	}

	return res, nil
}

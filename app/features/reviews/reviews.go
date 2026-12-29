// Package reviews is the reviews feature: the refresh of the MRs to review, the pruning of settled reviews, and the review and
// rule commands.
package reviews

import (
	"context"
	"slices"
	"time"

	"patrol/sdk"
	"patrol/sdk/disk"
	"patrol/sdk/reviews"
	"patrol/sdk/store"
	"patrol/sdk/tracker"
)

// Name is the reviews feature.
const Name = "reviews"

const (
	agentInspector = "inspector"
	agentReviewer  = "reviewer"
	ruleEvents     = "review_rule.*"
)

// TargetReview addresses the reviews of other people's MRs.
const TargetReview = "reviews.review"

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 250

	return sdk.Entry{
		Caps:      []sdk.Capability{sdk.CapStoreRead},
		Order:     order,
		What:      "The inspector's reviews of other people's MRs",
		Icon:      sdk.IconScanEye,
		Needs:     []string{"os", "claude", sdk.RoleForge, "store"},
		Publishes: sdk.Kinds("reviews.pruned", ruleEvents),
		Settings:  []string{"modules_timeout"},
		Lead:      agentInspector,
		Expert:    agentInspector,
		Scripts: []sdk.Script{
			{Name: "stuck", Every: 1 * time.Hour, Timeout: 5 * time.Minute},
			{Name: "health", Every: 1 * time.Hour, Timeout: 5 * time.Minute},
			{Name: "load", Every: 24 * time.Hour, Timeout: time.Minute},
		},
		Deep:  168 * time.Hour,
		Route: Name,
		Grants: []sdk.Grant{
			{Verb: "review list", To: []string{sdk.GrantSet(sdk.SetRead), sdk.GrantSet(sdk.SetExpert)}},
			{Verb: "review show", To: []string{sdk.GrantSet(sdk.SetRead), sdk.GrantSet(sdk.SetExpert)}},
			{Verb: "review", Group: true, To: []string{sdk.GrantKind(sdk.LaunchStep), sdk.GrantSession(sdk.SessionReviewChat)}},
		},
	}
}

// The review commands: `review-refresh|console|post|chat ID`, `review-pick ID N…`, `review-verdict ID V`,
// `review-seen ID…`, `review-take|stop|reset ID[ -- TEXT]`, `review-retry ID STEP[ -- TEXT]`,
// `rule-add LEVEL AUTHORS REPOS`, `rule-edit ID LEVEL AUTHORS REPOS`, `rule-drop ID`.
const (
	CmdChat     = "review-chat"
	CmdStop     = "review-stop"
	CmdReset    = "review-reset"
	CmdTake     = "review-take"
	CmdRefresh  = "review-refresh"
	CmdConsole  = "review-console"
	CmdPick     = "review-pick"
	CmdPost     = "review-post"
	CmdVerdict  = "review-verdict"
	CmdSeen     = "review-seen"
	CmdRetry    = "review-retry"
	CmdRuleAdd  = "rule-add"
	CmdRuleEdit = "rule-edit"
	CmdRuleDrop = "rule-drop"
)

const classReviews = "reviews"

// Host is what the module reads of the core.
type Host interface {
	sdk.CoreHost
	store.Pruner
	tracker.Items
	reviews.Service
}

// Config is what the module reads of the site: Work is the card dir, IssueKeep the age from which a settled review goes.
type Config struct {
	Work      string
	IssueKeep time.Duration
}

// Reviews is the module over h.
type Reviews struct {
	h Host
	c Config
}

// New is the module over h.
func New(h Host, c Config) *Reviews { return &Reviews{h: h, c: c} }

// Declaration is the module with no run bound.
func Declaration() sdk.Module {
	id, ids := sdk.Field("id", sdk.ArgID), sdk.Field("ids", sdk.ArgIDs)
	rule := []sdk.Arg{sdk.Enum("level", "review", "comment", "approve"), sdk.Field("authors", sdk.ArgWord),
		sdk.Field("repos", sdk.ArgWord)}

	commands := slices.Concat(
		[]sdk.Command{
			sdk.PageCommand(sdk.CmdReviewPage, sdk.Field("name", sdk.ArgName)),
			sdk.PageCommand(CmdRetry, id, sdk.Enum("step", "review", "refute", "post"), sdk.Note()),
			sdk.PageCommand(CmdTake, id, sdk.Note()),
			sdk.PageCommand(CmdStop, id, sdk.Note()), sdk.PageCommand(CmdReset, id, sdk.Note()),
			sdk.PageCommand(CmdChat, id, sdk.Pick("model"), sdk.Pick("effort")),
			sdk.PageCommand(CmdVerdict, id, sdk.Enum("verdict", "approve", "need-work")),
			sdk.PageCommand(CmdRuleAdd, rule...), {Name: CmdPost},
			sdk.PageCommand(CmdRuleEdit, append([]sdk.Arg{id}, rule...)...),
			sdk.PageCommand(CmdPick, ids), sdk.PageCommand(CmdSeen, ids),
		},
		sdk.PageCommandsWith([]sdk.Arg{id}, CmdRefresh, CmdConsole, CmdRuleDrop))

	return sdk.Module{Name: Name, Feature: Row(), Section: func() any { return DefaultSection() },
		Jobs: []sdk.Job{
			{ID: sdk.JobReviewMRs, Rank: 70, Class: sdk.JobClassNetwork,
				Every: 15 * time.Minute, Timeout: 30 * time.Second, Busy: 5 * time.Minute,
				Label:   "Reviews",
				Service: sdk.ServiceGitLab, Slot: sdk.SlotReviews, Refresh: true,
				Does: []string{"files MRs to review", "settles gone ones", "forwards authors' replies"}},
			{ID: JobReviewPrune, Rank: 170, Class: sdk.JobClassLocal,
				Every: 10 * time.Minute, Timeout: 30 * time.Second,
				Label: "Review prune",
				Does:  []string{"prunes settled reviews", "removes their item dirs"}},
		},
		Reclaim: []sdk.Reclaim{{Class: classReviews, What: "settled reviews with their rows and item dirs", Settled: true,
			Owns: sdk.Owned{Tables: []string{"item"}, Entries: []string{"shared/items"}}}},
		Keeps:    sdk.Owned{Tables: []string{"review_rule"}},
		Commands: commands,
		Sections: []sdk.BoardSection{
			{Key: "rules", Routes: []string{Name}, Kinds: []string{ruleEvents, "item.*"}},
			{Key: "developers", Routes: []string{Name}, Keeper: true, Reads: []sdk.Topic{sdk.TopicOther}},
		},
		Targets: []sdk.Target{{ID: TargetReview, Title: "MR review", Repos: sdk.ReposOptional, Lifecycle: sdk.LifecycleStanding,
			Does: "The reviewer reads it when it reviews another person's MR, the inspector in its deep pass: it changes what is flagged",
			Readers: []sdk.TargetReader{
				{Agent: agentReviewer, Kind: tracker.KindReview, Step: sdk.StepReview},
				{Agent: agentReviewer, Kind: tracker.KindReview, Step: sdk.StepRefute},
				{Agent: agentReviewer, Kind: tracker.KindReview, Step: sdk.StepAnswer},
				{Agent: agentInspector, Run: sdk.RunDeep}},
			Proposers: []string{agentInspector}}},
		Switches: []sdk.Switch{{Key: "inspector-intake",
			Doc:     "Whether the inspector takes new reviews into work; off also holds the next step of auto reviews in work",
			Default: sdk.StateOff, Store: "patrol.db: intake", Advised: true,
			Values: sdk.Choices(sdk.CmdIntake, "state", map[string]string{"leader": agentInspector}, sdk.StateOn, sdk.StateOff)}},
		Links: []sdk.SettingLink{{Key: "review-rules", Doc: "Which MRs the inspector reviews, comments on or approves by itself",
			To: "#/reviews#sq-rules"}},
	}
}

// Module is Declaration with the runs, the classes and the sidebar rows set.
func (r *Reviews) Module() sdk.Module {
	m := Declaration()
	m.Sidebar = r.h.SidebarReviews

	runs := map[string]func(context.Context) error{
		sdk.JobReviewMRs: r.h.RefreshReviews,
		JobReviewPrune:   func(ctx context.Context) error { return r.h.Prune(ctx, Name) },
	}

	for i := range m.Jobs {
		m.Jobs[i].Run = runs[m.Jobs[i].ID]
	}

	for i := range m.Commands {
		name := m.Commands[i].Name
		m.Commands[i].Run = func(ctx context.Context, arg string) (bool, error) { return false, r.run(ctx, name, arg) }
	}

	m.Switches[0].IsSet = sdk.SetByRow(r.h, Name, `SELECT count(*) FROM intake WHERE leader = ?`, agentInspector)
	m.Switches[0].InEffect = sdk.StateByRow(r.h, Name, `SELECT count(*) FROM intake WHERE leader = ? AND "on" = 1`, agentInspector)

	r.classes(m.Reclaim)

	return m
}

// run runs the command name; a retry, stop or reset runs the jobs that read the sessions and the items, whether or not it failed.
func (r *Reviews) run(ctx context.Context, name, arg string) error {
	switch name {
	case sdk.CmdReviewPage:
		return r.h.ShowReview(ctx, arg)
	case CmdChat:
		return r.h.ReviewChat(ctx, arg)
	case CmdRetry, CmdStop, CmdReset:
		var err error
		if name == CmdRetry {
			err = r.h.RetryReview(ctx, arg)
		} else {
			err = r.h.ReviewStep(ctx, name, arg)
		}

		r.h.RunNow(sdk.JobSessionUpkeep, sdk.JobWorkspacesDock, sdk.JobItemSteps)

		return err
	}

	return r.h.ReviewCommand(ctx, name, arg)
}

// classes sets the Keep, Held and Drop of the reviews class of rec.
func (r *Reviews) classes(rec []sdk.Reclaim) {
	c := &rec[0]
	c.Keep = r.c.IssueKeep
	c.Held = func(ctx context.Context, now time.Time, keep time.Duration) (sdk.Held, error) {
		ids, err := r.h.Tracker().Settled(ctx, tracker.KindReview, settledCutoff(now, keep), keep < 0)

		dirs := make([]string, 0, len(ids))
		for _, id := range ids {
			dirs = append(dirs, tracker.ItemDir(r.c.Work, id))
		}

		size, _ := disk.Bytes(ctx, dirs...)

		return sdk.Held{Count: len(dirs), Bytes: size}, err
	}
	c.Drop = func(ctx context.Context, now time.Time, keep time.Duration) (string, error) {
		gone, err := r.h.Tracker().Prune(ctx, r.c.Work, tracker.KindReview, settledCutoff(now, keep), keep < 0)

		return sdk.PrunedText(gone, "settled review"), err
	}
}

// settledCutoff is the second before which an item counts as settled; a zero keep takes every item settled so far.
func settledCutoff(now time.Time, keep time.Duration) int64 {
	if keep <= 0 {
		return now.Unix() + 1
	}

	return now.Add(-keep).Unix()
}

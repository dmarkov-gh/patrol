package release

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"patrol/internal/card"
	"patrol/internal/claude"
	"patrol/internal/cmux"
	"patrol/internal/proc"
	"patrol/internal/roles"
	"patrol/internal/rollouts"
	"patrol/internal/session"
	"patrol/internal/taskitem"
	"patrol/internal/tasks"
)

// rolloutSHALen is the commit length shown in a stuck rollout's ref.
const rolloutSHALen = 8

var (
	refSlug           = regexp.MustCompile(`[^a-z0-9]+`)
	errNoConversation = errors.New("no check has run yet")
	errNoTranscript   = errors.New("conversation not found")
)

// CheckRollouts records the deploys card items name, follows recorded deploys until they serve, then runs their
// checks in rollout sessions, unless paused, hands the verdicts on and closes the items of done tasks by them.
func (p *Releaser) CheckRollouts(ctx context.Context, now time.Time, paused bool, running map[string]map[string][]Runs) error {
	errs := []error{p.recordCardRollouts(ctx), p.followDeploys(ctx, now), p.endReleasedPicks(ctx, now, running),
		p.endStaleChecks(ctx, now)}
	if !paused {
		errs = append(errs, p.startDueChecks(ctx, now))
	}

	errs = append(errs, p.routeVerdicts(ctx), p.closeLateItems(ctx), p.settleWaiting(ctx, p.repoTags(), running))

	return errors.Join(errs...)
}

// settleWaiting ends the rollout step of each part whose merge a finished prod tag rollout holds, whether or not that
// rollout lists the part's MR: the newest rollout with a verdict decides. Else prod's running tag opens one.
func (p *Releaser) settleWaiting(ctx context.Context, src repoTags, running map[string]map[string][]Runs) error {
	waits, err := p.host.OpenRollouts(ctx)
	if err != nil || len(waits) == 0 {
		return err
	}

	list, err := p.rollouts.List(ctx)
	if err != nil {
		return err
	}

	cache := &tagCache{src: src, verdict: map[[3]string]bool{}, fetched: map[string]error{}, tags: map[[2]string][]string{}}

	var errs []error

	for _, w := range waits {
		if err := p.settleWait(ctx, cache, list, w, running); err != nil {
			p.host.Failf(ctx, w.Task, "  rollout of %s: %v", w.URL, err)
			errs = append(errs, err)
		}
	}

	return errors.Join(errs...)
}

// settleWait settles the part with the first prod tag rollout, newest first, holding its merge that has a verdict.
func (p *Releaser) settleWait(ctx context.Context, cache *tagCache, list []*rollouts.Rollout, w RolloutWait,
	running map[string]map[string][]Runs,
) error {
	if w.SHA == "" || w.Repo == "" {
		return nil
	}

	held, err := p.settleHeld(ctx, cache, list, w)
	if err != nil || held {
		return err
	}

	tag, err := p.runningTag(ctx, cache, list, w, running)
	if err != nil || tag == "" {
		return err
	}

	return p.openWaitRollout(ctx, w, tag)
}

// settleHeld settles the part from the prod tag rollout deciding it; held: a prod tag rollout holds its merge.
func (p *Releaser) settleHeld(ctx context.Context, cache *tagCache, list []*rollouts.Rollout, w RolloutWait) (held bool, err error) {
	prod := slices.DeleteFunc(slices.Clone(list), func(o *rollouts.Rollout) bool {
		return o.Env != p.kube.Envs.Prod || o.Repo != w.Repo || p.cfg.refKind(o.Repo, o.Ref) != refTag
	})
	if len(prod) == 0 {
		return false, nil
	}

	o, verdict, held, err := decidingRollout(ctx, cache, prod, w)
	if err != nil {
		return false, err
	}

	if o != nil {
		p.settleFrom(ctx, w.URL, o, verdict)
	}

	return held, nil
}

// runningTag is the release tag prod runs, settled, that holds the part's merge and has no prod rollout yet, else "".
func (p *Releaser) runningTag(ctx context.Context, cache *tagCache, list []*rollouts.Rollout, w RolloutWait,
	running map[string]map[string][]Runs,
) (string, error) {
	for _, r := range running[path.Base(w.Repo)][p.kube.Envs.Prod] {
		tag := cmp.Or(r.Tag, r.Version)
		if r.Rolling || p.cfg.refKind(w.Repo, tag) != refTag {
			continue
		}

		if slices.ContainsFunc(list, func(o *rollouts.Rollout) bool {
			return o.Env == p.kube.Envs.Prod && o.Repo == w.Repo && o.Ref == tag
		}) {
			continue
		}

		in, err := cache.contains(ctx, w.Repo, w.SHA, tag)
		if err != nil || in {
			return tag, err
		}
	}

	return "", nil
}

// openWaitRollout records the prod deploy of tag for the waiting part and has it await the user's pick of checks.
func (p *Releaser) openWaitRollout(ctx context.Context, w RolloutWait, tag string) error {
	prod := p.kube.Envs.Prod
	if !p.watched(prod) {
		return nil
	}

	cards, err := p.cards.Load(ctx)
	if err != nil {
		return err
	}

	mr := rollouts.MR{Key: w.Task, URL: w.URL}

	if c, r, ok := cardRow(cards, w.Task, w.URL); ok {
		if item, ok := rolloutItem(c, &r, prod); ok {
			mr.Signals = item.Text
		}
	}

	d := rollouts.Deploy{Repo: w.Repo, Service: path.Base(w.Repo), Env: prod, Ref: tag}

	id, err := p.rollouts.Open(ctx, &d, []rollouts.MR{mr}, time.Now())
	if err != nil {
		return err
	}

	o, err := p.rollouts.Get(ctx, id)
	if err != nil {
		return err
	}

	if o.Status == rollouts.Deploying {
		if aerr := p.awaitChoice(ctx, o, time.Now()); aerr != nil {
			return aerr
		}
	}

	p.host.Sayf("  %s: rollout #%d prod %s %s opened for the waiting part", w.Task, id, d.Service, tag)

	return nil
}

// settleFrom ends the rollout step of the part on MR url as the verdict of the finished rollout o says.
func (p *Releaser) settleFrom(ctx context.Context, url string, o *rollouts.Rollout, verdict string) {
	what := map[string]string{rollouts.OK: "checks ok", rollouts.Skipped: "skipped by the user"}[verdict]
	if what == "" {
		what = "checks failed"
	}

	detail := fmt.Sprintf("rollout #%d %s %s %s: %s (settled from a finished rollout)", o.ID, o.Env, o.Service, o.Ref, what)

	var settled bool
	if verdict == rollouts.Skipped {
		settled = p.host.RolloutSkipped(ctx, url, detail)
	} else {
		settled = p.host.RolloutEvent(ctx, url, verdict == rollouts.OK, detail)
	}

	if settled {
		p.host.Sayf("  %s: %s", url, detail)
	}
}

// decidingRollout is the first rollout, newest first, whose tag holds the merge and whose checks decide; held: an unfinished one holds it.
func decidingRollout(ctx context.Context, cache *tagCache, prod []*rollouts.Rollout, w RolloutWait,
) (deciding *rollouts.Rollout, verdict string, held bool, err error) {
	// A tag listing needs the commit known locally.
	if _, done := cache.fetched[w.Repo]; !done {
		cache.fetched[w.Repo] = cache.src.fetch(ctx, w.Repo)
	}

	if err := cache.fetched[w.Repo]; err != nil {
		return nil, "", false, fmt.Errorf("fetch tags %s: %w", w.Repo, err)
	}

	for _, o := range prod {
		in, err := cache.contains(ctx, w.Repo, w.SHA, o.Ref)
		if err != nil {
			return nil, "", held, err
		}

		if !in {
			continue
		}

		if decided, verdict := rolloutVerdict(o); decided {
			return o, verdict, true, nil
		}

		held = held || o.Status != rollouts.Done
	}

	return nil, "", held, nil
}

// rolloutVerdict: skipped by the user; off on an off or error check; ok once every check has a verdict, none stopped, one ok.
func rolloutVerdict(o *rollouts.Rollout) (decided bool, verdict string) {
	if o.SkippedByUser() {
		return true, rollouts.Skipped
	}

	if slices.ContainsFunc(o.Checks, func(c rollouts.Check) bool { return c.Verdict == rollouts.Off || c.Verdict == rollouts.Error }) {
		return true, rollouts.Off
	}

	if slices.ContainsFunc(o.Checks, func(c rollouts.Check) bool { return c.Verdict == "" || c.Verdict == rollouts.Stopped }) {
		return false, ""
	}

	if slices.ContainsFunc(o.Checks, func(c rollouts.Check) bool { return c.Verdict == rollouts.OK }) {
		return true, rollouts.OK
	}

	return false, ""
}

// RolloutEvery follows a deploy or a running check every interval, waits for the next due check, and otherwise
// checks rarely: a deploy patrol opens runs the job at once.
func (p *Releaser) RolloutEvery(list []*rollouts.Rollout, now time.Time) time.Duration {
	cfg := p.cfg.RolloutPace
	every := cfg.Quiet

	for _, o := range list {
		if o.Status == rollouts.Deploying {
			return cfg.Every
		}

		if o.Status != rollouts.Running {
			continue
		}

		if p.cfg.refKind(o.Repo, o.Ref) == refBranch && slices.ContainsFunc(o.Checks, func(c rollouts.Check) bool { return c.Verdict == "" }) {
			return cfg.Every
		}

		for _, c := range o.Checks {
			switch {
			case c.Verdict != "":
			case c.StartedAt > 0:
				return cfg.Every
			case c.DueAt > 0:
				every = min(every, max(cfg.Every, time.Unix(c.DueAt, 0).Sub(now)))
			}
		}
	}

	return every
}

// RequeueChecks puts the running checks back to run when the pause ends, as they may judge the cluster through a dead VPN.
func (p *Releaser) RequeueChecks(ctx context.Context) error {
	now := time.Now()

	running, err := p.rollouts.Stale(ctx, now.Add(time.Second))
	if err != nil {
		return err
	}

	var (
		errs  []error
		names []string
	)

	for _, c := range running {
		o, err := p.rollouts.Get(ctx, c.RolloutID)
		if err != nil {
			errs = append(errs, err)

			continue
		}

		errs = append(errs, p.rollouts.Requeue(ctx, c.RolloutID, c.Name, "paused"))
		names = append(names, o.Session())
	}

	// A stop waits up to stopWait per signal, longer than the online job may run.
	p.host.Go(ctx, "requeue", func() {
		for _, n := range names {
			if err := p.sessions.Stop(context.WithoutCancel(ctx), n); err != nil {
				p.host.Failf(ctx, "requeue:"+n, "  requeue %s: %v", n, err)
			}
		}
	})

	return errors.Join(errs...)
}

// ShellRollout opens a workspace with a fork of the deploy's check conversation, so the user's questions stay out of
// the checks; while a check runs, it follows the check first.
func (p *Releaser) ShellRollout(ctx context.Context, id int64) error {
	o, err := p.rollouts.Get(ctx, id)
	if err != nil {
		return err
	}

	live, err := p.liveCheck(ctx, o)
	if err != nil {
		return err
	}

	return p.shellRollout(ctx, o, live)
}

func (p *Releaser) shellRollout(ctx context.Context, o *rollouts.Rollout, live bool) error {
	claudeID, profile, err := p.rolloutClaudeID(ctx, o)
	if err != nil {
		return err
	}

	if claudeID == "" || len(o.MRs) == 0 {
		return fmt.Errorf("rollout #%d: %w", o.ID, errNoConversation)
	}

	s := &session.Session{Name: o.Session(), Kind: session.KindRollout, Cwd: p.paths.Root, ClaudeID: claudeID, Profile: profile}
	log := p.sessions.Transcript(s)

	if _, serr := os.Stat(log); serr != nil && !live {
		return fmt.Errorf("rollout #%d: %w: profile %s, %s", o.ID, errNoTranscript, s.Profile, log)
	}

	name := o.Session() + ":fork"
	m := p.sessions.Models().AgentProfile(roles.Rollout).Model

	r, err := p.sessions.Resolve(&session.LaunchSpec{Role: roles.Rollout, Kind: roles.Session, Name: name,
		Servers: m.MCP, Cwd: p.paths.Root})
	if err != nil {
		return err
	}

	args := claude.Launch(p.sessions.Roles(), "", claude.Interactive, &claude.Params{Cause: roles.Session, Role: roles.Rollout,
		Model: m.Model, Effort: m.Effort, Name: name, Settings: r.Settings, MCP: r.MCP})
	args = append(args, "--resume", claudeID, "--fork-session")

	var before []string
	if live {
		before = []string{fmt.Sprintf("scripts/patrol rollout tail %d", o.ID)}
	}

	script, err := p.sessions.ForkScript(name, s.Profile, p.paths.Root, args, before...)
	if err != nil {
		return err
	}

	_, err = p.createWorkspace(ctx, &cmux.NewWorkspace{Name: fmt.Sprintf("%s rollout #%d", o.MRs[0].Key, o.ID), Cwd: p.paths.Root,
		Command: "zsh " + shellQuote(script), Focus: true})

	return err
}

func (p *Releaser) createWorkspace(ctx context.Context, w *cmux.NewWorkspace) (string, error) {
	if p.create != nil {
		return p.create(ctx, w)
	}

	return cmux.Create(ctx, w)
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// recordCardRollouts records a deploy a card item names once its env runs a release holding the merge, for deploys
// patrol did not see start; the planner is told once that patrol checks it.
func (p *Releaser) recordCardRollouts(ctx context.Context) error {
	cards, err := p.cards.Load(ctx)
	if err != nil {
		return err
	}

	for i := range cards {
		c := &cards[i]

		for _, item := range c.Rollouts {
			err = p.recordCardRollout(ctx, c, &item)
			if err != nil {
				return err
			}
		}
	}

	return nil
}

// recordCardRollout records the deploy one card item names; a failed look at the env only shows a problem.
func (p *Releaser) recordCardRollout(ctx context.Context, c *card.Card, item *card.RolloutItem) error {
	row, ok := mergedRow(c, *item)
	if !ok || !p.watched(item.Env) {
		return nil
	}

	mark := "rollout:" + c.Key + ":" + item.Env + ":" + item.Service + ":" + row.MergeSHA
	if _, seen, _ := p.host.MarkTime(ctx, mark); seen {
		return nil
	}

	tag, err := p.deployed(ctx, item.Env, item.Service, &row)
	if err != nil {
		p.host.Failf(ctx, "rollout:"+c.Key, "  rollout %s %s %s: %v", c.Key, item.Env, item.Service, err)

		return nil
	}

	if tag == "" {
		return nil
	}

	d := rollouts.Deploy{Repo: row.Repo, Service: item.Service, Env: item.Env, Ref: tag}

	id, err := p.rollouts.Open(ctx, &d, []rollouts.MR{{Key: c.Key, URL: row.URL, Signals: item.Text}}, time.Now())
	if err != nil {
		return err
	}

	text := fmt.Sprintf("rollout: %s %s runs %s with %s; patrol asks the user which checks to run, preselecting %s (rollout #%d): "+
		"patrol closes its Next item once the rollout passes",
		item.Env, item.Service, tag, row.URL, strings.Join(p.cfg.rolloutChecks(row.Repo, tag), ", "), id)

	err = p.noteRollout(ctx, c.Key, mark, tag, text)
	if err != nil {
		return err
	}

	p.host.Sayf("  %s %s", c.Key, text)

	return nil
}

// noteRollout stores the rollout-opened notice as an info event, which the task page shows and no planner gets.
func (p *Releaser) noteRollout(ctx context.Context, key, mark, tag, text string) error {
	err := p.watcher.Notify(ctx, key, text, false)
	if err != nil {
		return err
	}

	return p.host.SetMark(ctx, mark, tag)
}

// openRollout records a deploy of the MR's service that patrol saw start, linking the card's item for env if any.
func (p *Releaser) openRollout(ctx context.Context, key, url, env, ref, sha, jobURL string) {
	if !p.watched(env) {
		return
	}

	cards, err := p.cards.Load(ctx)
	if err != nil {
		p.host.Failf(ctx, "rollout:"+key, "  rollout %s: %v", key, err)

		return
	}

	c, r, ok := cardRow(cards, key, url)
	if !ok {
		return
	}

	mr := rollouts.MR{Key: key, URL: url}

	if item, ok := rolloutItem(c, &r, env); ok {
		mr.Signals = item.Text
	}

	d := rollouts.Deploy{Repo: r.Repo, Service: path.Base(r.Repo), Env: env, Ref: ref, SHA: sha, JobURL: jobURL}

	if p.cfg.refKind(r.Repo, ref) == refBranch {
		if imgs, serr := p.specTags(ctx, env, d.Service); serr == nil {
			d.Base = strings.Join(tags(imgs), ",")
		}
	}

	if _, err = p.rollouts.Open(ctx, &d, []rollouts.MR{mr}, time.Now()); err != nil {
		p.host.Failf(ctx, "rollout:"+key, "  rollout %s: %v", key, err)
	}

	p.host.PollRollouts()
}

// cardRow is the card of key and its worktree or done row of the MR url.
func cardRow(cards []card.Card, key, url string) (*card.Card, card.Row, bool) {
	for i := range cards {
		c := &cards[i]

		if c.Key != key {
			continue
		}

		for _, r := range slices.Concat(c.Worktrees, c.Done) {
			if r.URL == url {
				return c, r, true
			}
		}
	}

	return nil, card.Row{}, false
}

// failRollout stops the deploy of a ref whose job failed; the planner hears of the failure from the deploy note.
func (p *Releaser) failRollout(ctx context.Context, env, ref string) {
	list, err := p.rollouts.List(ctx)
	if err != nil {
		p.host.Failf(ctx, "rollout", "  rollout: %v", err)

		return
	}

	for _, o := range list {
		if o.Env == env && o.Ref == ref && o.Status == rollouts.Deploying {
			if err = p.rollouts.Stall(ctx, o.ID, rollouts.Error, "the deploy job failed", time.Now(), true); err != nil {
				p.host.Failf(ctx, "rollout", "  rollout: %v", err)
			}
		}
	}
}

// followDeploys schedules the checks of a deploy once all its pods serve the ref, and stops one that never does.
func (p *Releaser) followDeploys(ctx context.Context, now time.Time) error {
	list, err := p.rollouts.List(ctx)
	if err != nil {
		return err
	}

	var errs []error

	for _, o := range list {
		if isActive(o) {
			errs = append(errs, p.followDeploy(ctx, o, list, now))
		}
	}

	return errors.Join(errs...)
}

func isActive(o *rollouts.Rollout) bool {
	return o.Status == rollouts.Deploying || o.Status == rollouts.Choosing || o.Status == rollouts.Running
}

// endReleasedPicks ends each waiting stage tag pick whose version, or a newer one, prod already runs, and drops its Next item.
func (p *Releaser) endReleasedPicks(ctx context.Context, now time.Time, running map[string]map[string][]Runs) error {
	list, err := p.rollouts.List(ctx)
	if err != nil {
		return err
	}

	var errs []error

	for _, o := range list {
		if o.Status != rollouts.Choosing || o.Env != p.kube.Envs.Stage || p.cfg.refKind(o.Repo, o.Ref) != refTag {
			continue
		}

		tag := p.releasedTag(o.Repo, o.Ref, running[o.Service][p.kube.Envs.Prod])
		if tag == "" {
			continue
		}

		why := "prod already runs " + tag

		// Items first: a failure leaves the pick waiting for the next pass.
		if err := p.closeItems(ctx, o, taskitem.StateDropped, why); err != nil {
			errs = append(errs, err)

			continue
		}

		if err := p.rollouts.Overtaken(ctx, o.ID, why, now); err != nil {
			errs = append(errs, err)

			continue
		}

		p.host.Sayf("  rollout #%d %s %s %s: %s", o.ID, o.Env, o.Service, o.Ref, why)
	}

	return errors.Join(errs...)
}

// releasedTag is a settled release tag of repo's project among runs no older than ref, else "".
func (p *Releaser) releasedTag(repo, ref string, runs []Runs) string {
	t := p.cfg.Release.For(repo)

	want := t.Version(ref)
	if want == nil {
		return ""
	}

	for _, r := range runs {
		tag := cmp.Or(r.Tag, r.Version)
		if v := t.Version(tag); !r.Rolling && v != nil && slices.Compare(v, want) >= 0 {
			return tag
		}
	}

	return ""
}

// followDeploy moves one deploying, choosing or running rollout on by what its env serves; a failed look only shows a problem.
func (p *Releaser) followDeploy(ctx context.Context, o *rollouts.Rollout, list []*rollouts.Rollout, now time.Time) error {
	imgs, err := p.serving(ctx, o.Env, o.Service)
	if err != nil {
		p.host.Failf(ctx, "rollout:"+o.Service, "  rollout #%d: %v", o.ID, err)

		return nil
	}

	by := p.cfg.displacedBy(o, tags(imgs), list)
	text := fmt.Sprintf("%s %s serves %s instead of %s: redeploy the branch", o.Env, o.Service, by, o.Ref)

	if o.Status != rollouts.Deploying {
		if by != "" {
			return p.displaced(ctx, o, by, text, now)
		}

		if t := p.cfg.replacedTag(o, tags(imgs), list); t != "" {
			return p.overtaken(ctx, o, t, now)
		}

		return nil
	}

	switch {
	case by != "":
		return p.displaced(ctx, o, by, text, now)
	case slices.ContainsFunc(imgs, func(i image) bool { return p.cfg.servesDeploy(i, o) }):
		return p.awaitChoice(ctx, o, now)
	case now.Sub(time.Unix(o.DeployAt, 0)) > p.cfg.RolloutStuck:
		why := fmt.Sprintf("not serving %s after %s", p.cfg.deployWant(o), p.cfg.RolloutStuck)

		return p.rollouts.Stall(ctx, o.ID, rollouts.Off, why, now, false)
	}

	return nil
}

// awaitChoice has a deploy that serves its ref wait for the user's pick of checks and supersedes the older ones.
func (p *Releaser) awaitChoice(ctx context.Context, o *rollouts.Rollout, now time.Time) error {
	if err := p.rollouts.Wait(ctx, o.ID); err != nil {
		return err
	}

	return p.rollouts.Supersede(ctx, o.Env, o.Service, o.ID, now)
}

// deployWant is the ref a deploy waits to serve, a branch with its commit.
func (c *Config) deployWant(o *rollouts.Rollout) string {
	want := o.Ref
	if c.refKind(o.Repo, o.Ref) == refBranch && o.SHA != "" {
		want += "@" + o.SHA[:min(rolloutSHALen, len(o.SHA))]
	}

	return want
}

// displacedBy is the ready tag that replaced a branch deploy: one serving instead of the branch, new since the
// deploy opened; "" while the branch serves, nothing new is ready, or a newer recorded deploy will supersede it.
func (c *Config) displacedBy(o *rollouts.Rollout, tags []string, list []*rollouts.Rollout) string {
	if !c.displaceable(o, tags) {
		return ""
	}

	if slices.ContainsFunc(tags, func(t string) bool { return servesRef(t, o.Ref) }) {
		return ""
	}

	if newerDeploy(o, list) || o.Base == "" || !isActive(o) {
		return ""
	}

	base := strings.Split(o.Base, ",")

	for _, t := range tags {
		if !slices.Contains(base, t) {
			return t
		}
	}

	return ""
}

// replacedTag is the ready release tag serving instead of a served tag deploy's ref, "" if a recorded deploy may.
func (c *Config) replacedTag(o *rollouts.Rollout, tags []string, list []*rollouts.Rollout) string {
	if o.Status != rollouts.Running && o.Status != rollouts.Choosing || c.refKind(o.Repo, o.Ref) != refTag || len(tags) == 0 ||
		newerDeploy(o, list) {
		return ""
	}

	if slices.ContainsFunc(tags, func(t string) bool { return servesRef(t, o.Ref) }) {
		return ""
	}

	i := slices.IndexFunc(tags, func(t string) bool { return c.refKind(o.Repo, t) == refTag })
	if i < 0 {
		return ""
	}

	return tags[i]
}

// overtaken ends a tag deploy another tag replaced: superseded when that tag holds the ref or every MR is held, else off.
func (p *Releaser) overtaken(ctx context.Context, o *rollouts.Rollout, tag string, now time.Time) error {
	R, err := p.paths.Repo(o.Repo)

	var (
		in   bool
		held string
	)

	if err == nil {
		in, err = contains(ctx, R, o.Ref, tag)
	}

	if err == nil && !in {
		held, err = p.heldMRs(ctx, o, tag)
	}

	switch {
	case err != nil:
		p.host.Failf(ctx, "rollout:"+o.Service, "  rollout #%d: %v", o.ID, err)

		return nil
	case in:
		return p.rollouts.Overtaken(ctx, o.ID, fmt.Sprintf("superseded by %s, which contains %s", tag, o.Ref), now)
	case held != "":
		return p.rollouts.Overtaken(ctx, o.ID, fmt.Sprintf("superseded by %s: %s", tag, held), now)
	}

	return p.rollouts.Stall(ctx, o.ID, rollouts.Off, fmt.Sprintf("replaced by %s, which lacks %s", tag, o.Ref), now, false)
}

// heldMRs says what holds each MR of o, the replacing tag or an unfailed finished rollout of the env; "" if one is not held.
func (p *Releaser) heldMRs(ctx context.Context, o *rollouts.Rollout, tag string) (string, error) {
	cards, err := p.cards.Load(ctx)
	if err != nil {
		return "", err
	}

	list, err := p.rollouts.List(ctx)
	if err != nil {
		return "", err
	}

	held := make([]string, 0, len(o.MRs))

	for _, m := range o.MRs {
		in, err := p.mergedIn(ctx, cards, m, tag)
		if err != nil {
			return "", err
		}

		if in {
			held = append(held, "it contains the merged "+m.Key)

			continue
		}

		i := slices.IndexFunc(list, func(x *rollouts.Rollout) bool {
			return x.ID != o.ID && x.Env == o.Env && x.Status == rollouts.Done && !x.Failed() &&
				slices.ContainsFunc(x.MRs, func(y rollouts.MR) bool { return y.URL == m.URL })
		})
		if i < 0 {
			return "", nil
		}

		held = append(held, fmt.Sprintf("rollout #%d rolled out %s", list[i].ID, m.Key))
	}

	return strings.Join(held, ", "), nil
}

// mergedIn tells whether tag holds the merge commit of m's merged card row.
func (p *Releaser) mergedIn(ctx context.Context, cards []card.Card, m rollouts.MR, tag string) (bool, error) {
	_, row, ok := cardRow(cards, m.Key, m.URL)
	if !ok || row.State != card.Merged || row.MergeSHA == "" {
		return false, nil
	}

	R, err := p.paths.Repo(row.Repo)
	if err != nil {
		return false, err
	}

	return contains(ctx, R, row.MergeSHA, tag)
}

// displaced ends a branch deploy another tag replaced: superseded when that tag holds a commit of its merged MR,
// else off with text.
func (p *Releaser) displaced(ctx context.Context, o *rollouts.Rollout, tag, text string, now time.Time) error {
	cards, err := p.cards.Load(ctx)
	if err != nil {
		p.host.Failf(ctx, "rollout:"+o.Service, "  rollout #%d: %v", o.ID, err)

		return nil
	}

	for _, m := range o.MRs {
		in, err := p.mergedIn(ctx, cards, m, tag)
		if err != nil {
			p.host.Failf(ctx, "rollout:"+o.Service, "  rollout #%d: %v", o.ID, err)

			return nil
		}

		if in {
			return p.rollouts.Overtaken(ctx, o.ID, fmt.Sprintf("superseded by %s, which contains the merged %s", tag, m.Key), now)
		}
	}

	return p.rollouts.Displace(ctx, o.ID, text, now)
}

// contains tells whether tag holds rev, after fetching the tags of origin into repoDir.
func contains(ctx context.Context, repoDir, rev, tag string) (bool, error) {
	if _, err := proc.Git(ctx, repoDir, "fetch", "-q", "--tags", "origin"); err != nil {
		return false, err
	}

	_, err := proc.Git(ctx, repoDir, "merge-base", "--is-ancestor", rev, tag)

	switch {
	case err == nil:
		return true, nil
	case proc.ExitCode(err) == 1:
		return false, nil
	}

	return false, err
}

// displaceable is a branch deploy whose checks have not started, with ready tags to compare.
func (c *Config) displaceable(o *rollouts.Rollout, tags []string) bool {
	return c.refKind(o.Repo, o.Ref) == refBranch && len(tags) > 0 && (o.Status != rollouts.Running || o.Started() == nil)
}

// newerDeploy tells that a later deploy of the same service and env is still recorded as active.
func newerDeploy(o *rollouts.Rollout, list []*rollouts.Rollout) bool {
	return slices.ContainsFunc(list, func(x *rollouts.Rollout) bool {
		return x.ID > o.ID && x.Env == o.Env && x.Service == o.Service && isActive(x)
	})
}

// servesRef: a release image is tagged with the tag itself, a branch image with the branch slug and a suffix.
func servesRef(tag, ref string) bool {
	slug := strings.Trim(refSlug.ReplaceAllString(strings.ToLower(ref), "-"), "-")

	return tag == ref || strings.HasPrefix(tag, slug+"-") || tag == slug
}

// image is a container image tag with the commit its pods were built from, if labelled.
type image struct{ Tag, Commit string }

// servesDeploy: a branch tag can repeat across builds, so the pod's commit tells a redeploy from the old pods.
func (c *Config) servesDeploy(img image, o *rollouts.Rollout) bool {
	if !servesRef(img.Tag, o.Ref) {
		return false
	}

	if c.refKind(o.Repo, o.Ref) == refBranch && o.SHA != "" && img.Commit != "" {
		return strings.HasPrefix(o.SHA, img.Commit)
	}

	return true
}

func tags(imgs []image) []string {
	out := make([]string, 0, len(imgs))
	for _, i := range imgs {
		out = append(out, i.Tag)
	}

	return out
}

// serving lists the image tags of the service's workloads in env whose pods all run the current spec and are ready.
func (p *Releaser) serving(ctx context.Context, env, service string) ([]image, error) {
	return p.imageTags(ctx, env, service, readyImageTags)
}

// specTags lists the image tags the service's workloads in env are set to run, ready or not.
func (p *Releaser) specTags(ctx context.Context, env, service string) ([]image, error) {
	return p.imageTags(kubectlFailing(ctx), env, service, specImageTags)
}

func (p *Releaser) imageTags(ctx context.Context, env, service string, read func([]byte, string) ([]image, error)) ([]image, error) {
	var (
		imgs []image
		errs []error
	)

	for _, cl := range p.kube.Watched(env) {
		for _, ns := range cl.Namespaces {
			out, err := proc.Output(ctx, "kubectl", "--context", cl.Context, "-n", ns, "get",
				"rs", "-l", p.kube.Selector(service), "-o", "json")
			if err != nil {
				errs = append(errs, fmt.Errorf("kubectl %s %s: %w", cl.Context, ns, err))

				continue
			}

			found, err := read(out, p.cfg.Labels.Commit)
			if err != nil {
				return nil, err
			}

			imgs = append(imgs, found...)
		}
	}

	if len(imgs) == 0 && len(errs) > 0 {
		return nil, errors.Join(errs...)
	}

	return imgs, nil
}

func readyImageTags(out []byte, commitLabel string) ([]image, error) {
	return imageTags(out, commitLabel, true)
}

// specImageTags lists the container image tags of every live ReplicaSet, whatever its readiness.
func specImageTags(out []byte, commitLabel string) ([]image, error) {
	return imageTags(out, commitLabel, false)
}

func imageTags(out []byte, commitLabel string, readyOnly bool) ([]image, error) {
	found, err := workloads(out)
	if err != nil {
		return nil, err
	}

	var imgs []image

	for _, w := range found {
		if readyOnly && !w.Settled {
			continue
		}

		for _, t := range w.Live {
			commit := ""
			if commitLabel != "" {
				commit = t.Labels[commitLabel]
			}

			for _, c := range t.Containers {
				imgs = append(imgs, image{Tag: c.Image[strings.LastIndex(c.Image, ":")+1:], Commit: commit})
			}
		}
	}

	return imgs, nil
}

// endStaleChecks ends the sessions of checks that ran past the timeout, or died without a verdict, and retries them.
func (p *Releaser) endStaleChecks(ctx context.Context, now time.Time) error {
	stale, err := p.rollouts.Stale(ctx, now)
	if err != nil {
		return err
	}

	var errs []error

	for _, c := range stale {
		o, err := p.rollouts.Get(ctx, c.RolloutID)
		if err != nil {
			errs = append(errs, err)

			continue
		}

		s, err := p.sessions.Get(ctx, o.Session())
		if err != nil {
			errs = append(errs, err)

			continue
		}

		alive := s != nil && s.Alive()
		if alive && now.Sub(time.Unix(c.StartedAt, 0)) < p.cfg.RolloutTimeout {
			continue
		}

		why := "the check session ended without a verdict"

		if alive {
			why = "the check ran past " + p.cfg.RolloutTimeout.String()
			errs = append(errs, p.sessions.Stop(ctx, s.Name))
		}

		errs = append(errs, p.rollouts.Retry(ctx, c.RolloutID, c.Name, why, now))
	}

	return errors.Join(errs...)
}

// startDueChecks starts the checks past due, a few at a time.
func (p *Releaser) startDueChecks(ctx context.Context, now time.Time) error {
	running, err := p.rollouts.Stale(ctx, now.Add(time.Second))
	if err != nil {
		return err
	}

	due, err := p.rollouts.Due(ctx, now)
	if err != nil {
		return err
	}

	p.dropHeld(due)

	var errs []error

	for i, c := range due {
		if len(running) >= p.cfg.RolloutParallel {
			p.holdChecks(due[i:], len(running))

			break
		}

		o, err := p.rollouts.Get(ctx, c.RolloutID)
		if err != nil {
			errs = append(errs, err)

			continue
		}

		if err = p.startCheck(ctx, o, &c, now); err != nil {
			errs = append(errs, err)

			continue
		}

		running = append(running, c)
	}

	return errors.Join(errs...)
}

// dropHeld forgets the held checks that are no longer due, cancelled or superseded.
func (p *Releaser) dropHeld(due []rollouts.Check) {
	keep := map[string]bool{}
	for _, c := range due {
		keep[fmt.Sprintf("%d/%s", c.RolloutID, c.Name)] = true
	}

	p.heldMu.Lock()
	defer p.heldMu.Unlock()

	maps.DeleteFunc(p.held, func(k string, _ int) bool { return !keep[k] })
}

// holdChecks logs the due checks that wait for a free slot, once per check.
func (p *Releaser) holdChecks(waiting []rollouts.Check, running int) {
	p.heldMu.Lock()
	defer p.heldMu.Unlock()

	if p.held == nil {
		p.held = map[string]int{}
	}

	fresh := 0

	for _, c := range waiting {
		k := fmt.Sprintf("%d/%s", c.RolloutID, c.Name)
		if _, ok := p.held[k]; !ok {
			p.held[k] = running
			fresh++
		}
	}

	if fresh > 0 {
		p.host.Sayf("  rollout checks: %d due wait for %d running (limit %d)", fresh, running, p.cfg.RolloutParallel)
	}
}

// lateNote says how late a check starts and why, or "" when it starts on time.
func (p *Releaser) lateNote(o *rollouts.Rollout, c *rollouts.Check, now time.Time) string {
	k := fmt.Sprintf("%d/%s", c.RolloutID, c.Name)

	p.heldMu.Lock()
	running, held := p.held[k]
	delete(p.held, k)
	p.heldMu.Unlock()

	late := now.Sub(time.Unix(c.DueAt, 0)).Truncate(time.Minute)

	switch {
	case slices.ContainsFunc(o.Checks, func(x rollouts.Check) bool { return x.Name == c.Name && x.Text == "paused" }):
		if late < time.Minute {
			return " (requeued after a pause)"
		}

		return fmt.Sprintf(" (%s late: requeued after a pause)", late)
	case late < time.Minute:
		return ""
	case held:
		return fmt.Sprintf(" (%s late: waited for %d running checks)", late, running)
	default:
		return fmt.Sprintf(" (%s late: patrol was paused or not running)", late)
	}
}

func (p *Releaser) startCheck(ctx context.Context, o *rollouts.Rollout, c *rollouts.Check, now time.Time) error {
	name := c.Name
	note := p.lateNote(o, c, now)

	dir := p.paths.RunPath("rollout")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", dir, err)
	}

	claudeID := o.ClaudeID

	// Two claudes on one conversation would write over each other.
	chat, err := p.sessions.ChatOn(ctx, claudeID)
	if err != nil {
		return err
	}

	if chat != nil && chat.State == session.StateRunning {
		claudeID = ""
	}

	s := &session.Session{Name: o.Session(), Kind: session.KindRollout, Repo: o.Repo, Cwd: p.paths.Root, ClaudeID: claudeID,
		Profile: o.Profile}
	if len(o.MRs) > 0 {
		s.Task = o.MRs[0].Key
	}

	err = p.rollouts.Start(ctx, o.ID, name, now)
	if err != nil {
		return err
	}

	m := p.sessions.Models().AgentProfile(roles.Rollout).Model

	workspace, _ := cmux.BrowserWorkspace(ctx) // cmux reports the failure; the check runs without the workspace

	r, err := p.sessions.Resolve(&session.LaunchSpec{Role: roles.Rollout, Kind: roles.Session, Name: s.Name,
		Servers: m.MCP, Browser: s.Name, Cwd: s.Cwd, BrowserWorkspace: workspace})
	if err != nil {
		return errors.Join(err, p.rollouts.Retry(ctx, o.ID, name, "could not start: "+err.Error(), now))
	}

	args := claude.Launch(p.sessions.Roles(), "", claude.Headless, &claude.Params{Cause: roles.Session, Role: roles.Rollout, Model: m.Model,
		Effort: m.Effort, Name: s.Name, Settings: r.Settings, MCP: r.MCP, Browser: true, Stream: true})
	log := rollouts.LogPath(p.paths.Run, o.ID, name)

	if err := p.sessions.Detached(ctx, s, args, fmt.Sprintf("/rollout-check %d %s", o.ID, name), log, nil); err != nil {
		return errors.Join(err, p.rollouts.Retry(ctx, o.ID, name, "could not start: "+err.Error(), now))
	}

	p.host.Sayf("  rollout #%d %s %s %s: %s check started%s", o.ID, o.Env, o.Service, o.Ref, name, note)

	return nil
}

// routeVerdicts hands each new verdict on once to the task's journal and the running the planner, off and error also to
// the user as a banner. A verdict keeps the check's conversation for the deploy's later checks.
func (p *Releaser) routeVerdicts(ctx context.Context) error {
	list, err := p.rollouts.Unrouted(ctx)
	if err != nil {
		return err
	}

	var (
		errs  []error
		noted bool
	)

	for _, o := range list {
		for _, c := range o.Checks {
			if c.Verdict == "" || c.Routed {
				continue
			}

			n, err := p.route(ctx, o, &c)
			noted = noted || n

			errs = append(errs, err, p.rollouts.Routed(ctx, o.ID, c.Name))
		}

		if o.ClaudeID == "" {
			errs = append(errs, p.keepConversation(ctx, o))
		}
	}

	// The MRs run hands the notes to the HQs.
	if noted {
		p.host.PollMRs()
	}

	return errors.Join(errs...)
}

func (p *Releaser) keepConversation(ctx context.Context, o *rollouts.Rollout) error {
	s, err := p.sessions.Get(ctx, o.Session())
	if err != nil || s == nil || s.ClaudeID == "" {
		return err
	}

	return p.rollouts.Converse(ctx, o.ID, s.ClaudeID, s.Profile)
}

// liveCheck: a check of the deploy runs now.
func (p *Releaser) liveCheck(ctx context.Context, o *rollouts.Rollout) (bool, error) {
	if o.Started() == nil {
		return false, nil
	}

	s, err := p.sessions.Get(ctx, o.Session())

	return s != nil && s.Alive(), err
}

// rolloutClaudeID is the conversation of the deploy's checks and its profile, the running check's while it has none recorded.
func (p *Releaser) rolloutClaudeID(ctx context.Context, o *rollouts.Rollout) (id, profile string, err error) {
	if o.ClaudeID != "" {
		return o.ClaudeID, o.Profile, nil
	}

	s, err := p.sessions.Get(ctx, o.Session())
	if err != nil || s == nil {
		return "", "", err
	}

	return s.ClaudeID, s.Profile, nil
}

func (p *Releaser) route(ctx context.Context, o *rollouts.Rollout, c *rollouts.Check) (bool, error) {
	text := fmt.Sprintf("rollout: %s %s %s %s %s: %s", o.Env, o.Service, o.Ref, c.Name, c.Verdict, c.Text)
	p.host.Sayf("  #%d %s", o.ID, text)

	var (
		errs  []error
		noted bool
	)

	for _, m := range o.MRs {
		if _, err := os.Stat(p.cards.File(m.Key)); err == nil {
			errs = append(errs, p.tasks.Log(ctx, m.Key, "rollout", text))
		}

		if p.settlePart(ctx, o, c, m.URL, text) {
			continue
		}

		if p.host.Planner(ctx, m.Key) != "" {
			errs = append(errs, p.watcher.Notify(ctx, m.Key, text+fmt.Sprintf(" (rollout #%d)", o.ID), true))
			noted = true
		}
	}

	if c.Verdict == rollouts.Off || c.Verdict == rollouts.Error {
		title := fmt.Sprintf("%s %s %s: %s at %s", o.Service, o.Env, o.Ref, c.Verdict, c.Name)
		errs = append(errs, cmux.Notify(ctx, title, "", c.Text, p.host.Workspace()))
	}

	errs = append(errs, p.closeDecided(ctx, o))

	return noted, errors.Join(errs...)
}

// settlePart ends the rollout step of the part on MR url when the check settles it; a skip by the user settles only a
// prod tag rollout. False when no part took it.
func (p *Releaser) settlePart(ctx context.Context, o *rollouts.Rollout, c *rollouts.Check, url, text string) bool {
	if c.Name == rollouts.Choice && c.Verdict == rollouts.Skipped {
		return o.Env == p.kube.Envs.Prod && p.cfg.refKind(o.Repo, o.Ref) == refTag && p.host.RolloutSkipped(ctx, url, text)
	}

	settled, passed := p.rolloutSettled(o, c)

	return settled && p.host.RolloutEvent(ctx, url, passed, text)
}

// closeDecided closes the Next items of a rollout whose checks passed, and drops those of one the user skipped.
func (p *Releaser) closeDecided(ctx context.Context, o *rollouts.Rollout) error {
	switch decided, verdict := rolloutVerdict(o); {
	case decided && verdict == rollouts.OK:
		return p.closeItems(ctx, o, taskitem.StateDone, fmt.Sprintf("rollout #%d passed", o.ID))
	case decided && verdict == rollouts.Skipped:
		return p.closeItems(ctx, o, taskitem.StateDropped, fmt.Sprintf("rollout #%d skipped by the user", o.ID))
	}

	return nil
}

// closeLateItems closes the open rollout items of done tasks, those filed after the verdict included: the newest rollout
// that picks an item decides it.
func (p *Releaser) closeLateItems(ctx context.Context) error {
	cards, err := p.lateCards(ctx)
	if err != nil || len(cards) == 0 {
		return err
	}

	list, err := p.rollouts.List(ctx)
	if err != nil {
		return err
	}

	var errs []error

	decided := map[int64]bool{}

	for _, o := range list {
		for _, m := range o.MRs {
			c, row, ok := cardRow(cards, m.Key, m.URL)
			if !ok {
				continue
			}

			item, ok := rolloutItem(c, &row, o.Env)
			if !ok || decided[item.ID] {
				continue
			}

			decided[item.ID] = true
			one := *o
			one.MRs = []rollouts.MR{m}
			errs = append(errs, p.closeDecided(ctx, &one))
		}
	}

	return errors.Join(errs...)
}

// lateCards are the cards with open rollout items whose stage or Jira status is done.
func (p *Releaser) lateCards(ctx context.Context) ([]card.Card, error) {
	cards, err := p.cards.Load(ctx)
	if err != nil {
		return nil, err
	}

	st := p.cards.Tracker().Statuses

	var late []card.Card

	for i := range cards {
		c := &cards[i]
		if len(c.Rollouts) == 0 {
			continue
		}

		stage, err := p.tasks.Stage(ctx, c.Key)
		if err != nil {
			return nil, err
		}

		if stage == tasks.StageDone || st.IsDone(c.Status) {
			late = append(late, *c)
		}
	}

	return late, nil
}

// closeItems closes in state, by patrol, each MR's rollout item that names the rollout's env and service.
func (p *Releaser) closeItems(ctx context.Context, o *rollouts.Rollout, state, why string) error {
	var errs []error

	for _, m := range o.MRs {
		c, err := p.cards.Read(ctx, m.Key)
		if err != nil {
			continue
		}

		_, row, ok := cardRow([]card.Card{c}, m.Key, m.URL)
		if !ok {
			continue
		}

		item, ok := rolloutItem(&c, &row, o.Env)
		if !ok {
			continue
		}

		err = p.tasks.CloseItem(ctx, m.Key, item.ID, state, taskitem.ByPatrol, why)
		if err != nil && !errors.Is(err, taskitem.ErrNotOpen) {
			errs = append(errs, err)
		}
	}

	return errors.Join(errs...)
}

// rolloutSettled says the verdict settles the parts' rollout: the first that is not ok fails it, prod's last ok passes it.
func (p *Releaser) rolloutSettled(o *rollouts.Rollout, c *rollouts.Check) (settled, passed bool) {
	if c.Verdict != rollouts.OK && c.Verdict != rollouts.Skipped {
		return true, false
	}

	if o.Env != p.kube.Envs.Prod {
		return false, false
	}

	done := !slices.ContainsFunc(o.Checks, func(x rollouts.Check) bool {
		return x.Name != c.Name && x.Verdict != rollouts.OK && x.Verdict != rollouts.Skipped
	})

	return done, done
}

// rowPart is the row's branch without the `KEY-` prefix, "" for a branch that is the key itself.
func rowPart(key string, r *card.Row) string {
	if r.Branch == key {
		return ""
	}

	return strings.TrimPrefix(r.Branch, key+"-")
}

// rolloutItem is the card's item for the row's service in env: the one naming the row's part, else the first part-less.
func rolloutItem(c *card.Card, r *card.Row, env string) (card.RolloutItem, bool) {
	var plain *card.RolloutItem

	for i, it := range c.Rollouts {
		if it.Env != env || it.Service != path.Base(r.Repo) {
			continue
		}

		if it.Part != "" && it.Part == rowPart(c.Key, r) {
			return it, true
		}

		if it.Part == "" && plain == nil {
			plain = &c.Rollouts[i]
		}
	}

	if plain == nil {
		return card.RolloutItem{}, false
	}

	return *plain, true
}

// mergedRow is the merged row of the item's part, else the only merged row of the service's repo.
func mergedRow(c *card.Card, item card.RolloutItem) (card.Row, bool) {
	var found []card.Row

	for _, r := range c.Done {
		if r.State == card.Merged && r.MergeSHA != "" && path.Base(r.Repo) == item.Service {
			found = append(found, r)
		}
	}

	if item.Part == "" {
		if len(found) != 1 {
			return card.Row{}, false
		}

		return found[0], true
	}

	for _, r := range found {
		if rowPart(c.Key, &r) == item.Part {
			return r, true
		}
	}

	return card.Row{}, false
}

// deployed is the tag of the service's image in env when that release contains the row's merge commit, else "".
func (p *Releaser) deployed(ctx context.Context, env, service string, row *card.Row) (string, error) {
	R, err := p.paths.Repo(row.Repo)
	if err != nil {
		return "", err
	}

	if _, gerr := proc.Git(ctx, R, "fetch", "-q", "--tags", "origin"); gerr != nil {
		return "", gerr
	}

	out, err := proc.Git(ctx, R, "tag", "--contains", row.MergeSHA)
	if err != nil {
		return "", err
	}

	contained := strings.Fields(out)

	serving, err := p.serving(ctx, env, service)
	if err != nil {
		return "", err
	}

	for _, t := range tags(serving) {
		if slices.Contains(contained, t) {
			return t, nil
		}
	}

	return "", nil
}

package arearun

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"patrol/internal/agents"
	"patrol/internal/area"
	"patrol/internal/areabrief"
	"patrol/internal/bus"
	"patrol/internal/dashboard"
	"patrol/internal/features"
	"patrol/internal/jobrun"
	"patrol/internal/launch"
	"patrol/internal/leader"
	"patrol/internal/proc"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

// The outputs of a deep job run that ended fine, and why a leader's deep job waits.
const (
	DeepNoChange      = "no change"
	DeepQueued        = "queued"
	deepAlreadyQueued = "already queued"
	HeldIntakeOff     = "intake off"
)

// ZoneDelta is what changed in an agent's zone since its last deep pass: the paths diff from Base to Head, its issues
// that settled, the landed issues and the quality digest its brief asks for.
type ZoneDelta struct {
	First      bool
	Base, Head string
	Paths      []string
	Stat       string
	Settled    []string
	Landed     []string
	Quality    string
	// Reviews counts the inspector's reviews with new findings or author replies.
	Reviews int

	landed, quality bool
}

// RunDeepJob queues the agent's deep pass with its zone delta when it is due; byUser runs it now, past its interval and
// its hold. It runs none while stopping.
func (r *Runner) RunDeepJob(ctx context.Context, a *area.Area, byUser bool) error {
	if a.Deep == 0 || r.env.Stopping() {
		return nil
	}

	if !byUser {
		if rest, err := r.deepRests(ctx, a); err != nil || rest {
			return err
		}
	}

	return r.inDeepJob(ctx, a, func(jobRun int64, at time.Time) (string, error) {
		return r.queueDeep(ctx, a, jobRun, at, byUser)
	})
}

// inDeepJob records queue as a run of the agent's deep job, with its output or error.
func (r *Runner) inDeepJob(ctx context.Context, a *area.Area, queue func(jobRun int64, at time.Time) (string, error)) error {
	repo, started := jobrun.NewRepository(r.st.Runs().DB), time.Now()

	id, err := repo.Open(ctx, a.DeepJobID(), a.Agent, r.feat.Manifest().OwnerOfAgent(a.Agent), started)
	if err != nil {
		return err
	}

	output, qerr := queue(id, started)

	exit, errText := 0, ""
	if qerr != nil {
		exit, output, errText = 1, "", qerr.Error()
	}

	err = repo.End(context.WithoutCancel(ctx), id, exit, output, errText, time.Now(), time.Since(started))
	r.acts.SyncJobFaults(ctx)

	if qerr != nil {
		return fmt.Errorf("job %s: %w", a.DeepJobID(), qerr)
	}

	return err
}

// QueueAskedDeeps queues the deep passes the run's `deep` output asks for; a refused one is an error of the run.
func (r *Runner) QueueAskedDeeps(ctx context.Context, run *area.Run, o *area.Outcome) {
	if !slices.Contains(r.env.Sessions().Roles().OutputsOf(run.Area), features.OutputDeep) {
		return
	}

	for _, req := range run.Output.Deep {
		i := slices.IndexFunc(r.cfg().Areas, func(a area.Area) bool { return a.Agent == req.Agent })

		switch {
		case i < 0:
			o.Errors = append(o.Errors, fmt.Sprintf("deep %s: no such area agent", req.Agent))
		case r.cfg().Areas[i].Deep == 0:
			o.Errors = append(o.Errors, fmt.Sprintf("deep %s: it has no deep pass", req.Agent))
		default:
			a := &r.cfg().Areas[i]

			err := r.inDeepJob(ctx, a, func(jobRun int64, at time.Time) (string, error) {
				return r.queueAskedDeep(ctx, run.Area, a, req.Reason, jobRun, at, o)
			})
			if err != nil {
				o.Errors = append(o.Errors, fmt.Sprintf("deep %s: %v", req.Agent, err))
			}
		}
	}
}

// queueAskedDeep queues the deep pass asker wants of the agent, even with an empty delta, and notes it in o.
func (r *Runner) queueAskedDeep(ctx context.Context, asker string, a *area.Area, reason string, jobRun int64, at time.Time,
	o *area.Outcome) (string, error) {
	d, err := r.Delta(ctx, a, at)
	if err != nil {
		return "", err
	}

	asked := fmt.Sprintf("queued by %s: %s", asker, reason)
	body := fmt.Sprintf("Queued by %s: %s\n\n%s", asker, reason, d.Text())
	runs := r.st.Runs()

	_, queued, err := runs.QueueDeep(ctx, a.Agent, asker, body, reason, jobRun, d.Head)
	if err != nil {
		return "", err
	}

	if queued {
		o.Actions = append(o.Actions, fmt.Sprintf("deep pass of %s %s", a.Agent, asked))

		return asked, nil
	}

	waiting, err := runs.QueuedDeep(ctx, a.Agent)
	if err != nil {
		return "", err
	}

	whose := ""
	if len(waiting) > 0 {
		whose = " from " + waiting[0].Sender
	}

	o.Errors = append(o.Errors, fmt.Sprintf("deep %s: a request%s already waits", a.Agent, whose))

	return deepAlreadyQueued, nil
}

// deepRests says the agent's deep job has no timer run now: its feature is off, it is held, not due, or a pass waits.
func (r *Runner) deepRests(ctx context.Context, a *area.Area) (bool, error) {
	if r.feat.SwitchedBy(r.feat.Manifest().OwnerOfAgent(a.Agent)) != "" || r.DeepHeld(ctx, a.Agent) != "" {
		return true, nil
	}

	due, err := r.DeepJobDue(ctx, r.st.Runs(), a)
	if err != nil || time.Now().Before(due) {
		return true, err
	}

	return r.deepWaits(ctx, a.Agent)
}

// queueDeep collects the zone delta and queues the deep pass with it; a timer run with an empty delta queues none.
func (r *Runner) queueDeep(ctx context.Context, a *area.Area, jobRun int64, at time.Time, byUser bool) (string, error) {
	d, err := r.Delta(ctx, a, at)
	if err != nil {
		return "", err
	}

	if !byUser && d.Empty() {
		return DeepNoChange, nil
	}

	sender := patrolName
	if byUser {
		sender = bus.SubscriberUser
	}

	_, queued, err := r.st.Runs().QueueDeep(ctx, a.Agent, sender, d.Text(), "", jobRun, d.Head)

	switch {
	case err != nil:
		return "", err
	case !queued:
		return deepAlreadyQueued, nil
	}

	return DeepQueued, nil
}

// DeepJobDue is when the agent's deep job is due: its interval after the later of its own last run and the last deep
// run, both read through runs' pool.
func (r *Runner) DeepJobDue(ctx context.Context, runs *area.Runs, a *area.Area) (time.Time, error) {
	job, err := r.acts.Scripts(runs.DB).LastStart(ctx, a.DeepJobID())
	if err != nil {
		return time.Time{}, err
	}

	run, err := runs.LastStart(ctx, a.Agent, area.KindDeep)
	if err != nil {
		return time.Time{}, err
	}

	return time.Unix(max(job, run), 0).Add(a.Deep), nil
}

// deepWaits says a deep request of the agent is queued or its deep run is open.
func (r *Runner) deepWaits(ctx context.Context, agent string) (bool, error) {
	runs := r.st.Runs()

	if asked, err := runs.DeepAsked(ctx, agent); err != nil || asked {
		return asked, err
	}

	open, err := runs.Open(ctx)

	return slices.ContainsFunc(open, func(r area.Run) bool { return r.Area == agent && r.Kind == area.KindDeep }), err
}

// DeepHeld is why the agent's deep job waits: `intake off` for a leader whose intake is off, else "".
func (r *Runner) DeepHeld(ctx context.Context, agent string) string {
	if leader.IsLeader(agent) && !r.feat.IntakeOn(ctx, agent) {
		return HeldIntakeOff
	}

	return ""
}

// Delta reads what changed in the agent's zone since its last deep pass, as of at.
func (r *Runner) Delta(ctx context.Context, a *area.Area, at time.Time) (ZoneDelta, error) {
	runs := r.st.Runs()

	last, ok, err := runs.LastDeep(ctx, a.Agent)
	if err != nil {
		return ZoneDelta{}, err
	}

	head, err := proc.Git(ctx, r.env.Paths().Root, "rev-parse", "HEAD")
	if err != nil {
		return ZoneDelta{}, err
	}

	d := ZoneDelta{First: last.Head == "", Base: last.Head, Head: strings.TrimSpace(head), Paths: a.Paths,
		landed: slices.Contains(a.BriefDeep, agents.BriefLanded), quality: slices.Contains(a.BriefDeep, agents.BriefQuality)}

	if !d.First && len(a.Paths) > 0 {
		stat, serr := proc.Git(ctx, r.env.Paths().Root, append([]string{"diff", "--stat", d.Base + ".." + d.Head, "--"}, a.Paths...)...)
		if serr != nil {
			return ZoneDelta{}, serr
		}

		d.Stat = strings.TrimSpace(stat)
	}

	since := last.Started
	if !ok {
		since = at.Add(-r.cfg().FirstRecheck).Unix()
	}

	if serr := r.settledSince(ctx, a.Agent, since, &d); serr != nil {
		return ZoneDelta{}, serr
	}

	if a.Agent == leader.Inspector {
		reviewed, rerr := r.st.Tracker().ReviewedSince(ctx, since)
		if rerr != nil {
			return ZoneDelta{}, rerr
		}

		d.Reviews = len(reviewed)
	}

	if d.quality {
		q, qerr := runs.Quality(ctx, at.Add(-r.cfg().QualityWindow).Unix(), at.Unix())
		if qerr != nil {
			return ZoneDelta{}, qerr
		}

		d.Quality = q.Render()
	}

	return d, nil
}

// settledSince fills the agent's issues that settled since the unix time and, when its brief asks, every issue landed since.
func (r *Runner) settledSince(ctx context.Context, agent string, since int64, d *ZoneDelta) error {
	list, err := r.st.Tracker().List(ctx, tracker.Filter{Kinds: []tracker.Kind{tracker.KindIssue}, States: tracker.SettledStates()})
	if err != nil {
		return err
	}

	for i := range list {
		x := &list[i]
		if x.Closed < since {
			continue
		}

		if x.Origin == tracker.OriginArea+agent {
			d.Settled = append(d.Settled, fmt.Sprintf("#%d %s, %s", x.ID, x.Title, x.State))
		}

		if d.landed && x.State == tracker.StateDone && x.SHA != "" {
			d.Landed = append(d.Landed, fmt.Sprintf("#%d %s, landed %s", x.ID, x.Title, x.SHA))
		}
	}

	return nil
}

// Empty says nothing changed since a pass that read the zone: no diff, settled or landed issue, review news or digest.
func (d *ZoneDelta) Empty() bool {
	return !d.First && d.Stat == "" && len(d.Settled) == 0 && len(d.Landed) == 0 && d.Reviews == 0 && d.Quality == ""
}

// Text is the delta as the deep run's brief reads it.
func (d *ZoneDelta) Text() string {
	var b strings.Builder

	switch {
	case d.First:
		b.WriteString("This is your first deep pass: read your zone whole.\n")
	case len(d.Paths) == 0:
		fmt.Fprintf(&b, "The last pass read HEAD %s; now it is %s.\n", d.Base, d.Head)
	case d.Stat == "":
		fmt.Fprintf(&b, "Your paths have not changed since the last pass at %s.\n", d.Base)
	default:
		fmt.Fprintf(&b, "Your paths changed since the last pass; read `git diff %s..%s -- %s`:\n%s\n", d.Base, d.Head,
			strings.Join(d.Paths, " "), areabrief.Clip(d.Stat, areabrief.DiffStatMax))
	}

	if len(d.Settled) > 0 {
		fmt.Fprintf(&b, "Your issues settled since the last pass:\n- %s\n", strings.Join(d.Settled, "\n- "))
	}

	if d.Reviews > 0 {
		fmt.Fprintf(&b, "Reviews with new findings or author replies since the last pass: %d.\n", d.Reviews)
	}

	if d.landed {
		if len(d.Landed) == 0 {
			b.WriteString("No issue landed since the last pass.\n")
		} else {
			fmt.Fprintf(&b, "Landed since the last pass:\n- %s\n", strings.Join(d.Landed, "\n- "))
		}
	}

	if d.quality {
		if d.Quality == "" {
			b.WriteString("\nThe last 30 days hold no run, closed issue, note or message of any agent: answer `clean` and file nothing.\n")
		} else {
			fmt.Fprintf(&b, "\nQuality digest of the last 30 days, per agent:\n%s", d.Quality)
		}
	}

	return b.String()
}

// DeepJobRow is the page row of the agent's deep job, its last run linked to the area run that took its request.
func (r *Runner) DeepJobRow(ctx context.Context, scripts *jobrun.Scripts, runs *area.Runs, a *area.Area) (web.Job, error) {
	latest, err := scripts.Latest(ctx, []string{a.DeepJobID()})
	if err != nil {
		return web.Job{}, err
	}

	var run *jobrun.Run

	if len(latest) > 0 {
		run = &latest[0]

		takers, terr := bus.DeepTakers(ctx, runs.DB, []int64{run.ID})
		if terr != nil {
			return web.Job{}, terr
		}

		run.AreaRun = takers[run.ID]
	}

	queued, err := runs.QueuedDeep(ctx, a.Agent)
	if err != nil {
		return web.Job{}, err
	}

	row := dashboard.DeepJobRow(r.feat.Manifest(), a.Agent, a.DeepFeature, a.Deep, run, r.DeepHeld(ctx, a.Agent), queued)
	if row.AreaRun > 0 {
		row.Can, err = r.deepCan(ctx, runs, row.AreaRun)
	}

	return row, err
}

// deepCan is what the page offers on the deep run id once it ended: fresh with a report, continue while its
// conversation is on disk.
func (r *Runner) deepCan(ctx context.Context, runs *area.Runs, id int64) (web.Cans, error) {
	run, ok, err := runs.ByID(ctx, id)
	if err != nil || !ok || run.Ended == 0 {
		return nil, err
	}

	l, ok, err := launch.New(runs.DB).Latest(ctx, SessionName(&run))
	if err != nil {
		return nil, err
	}

	if ok {
		_, ok = r.env.Sessions().LaunchConversation(&l)
	}

	return web.Cans{web.CanContinue: ok, web.CanFresh: run.Output.Report != ""}, nil
}

// DeepJobOwner is the agent whose deep job has the id.
func (r *Runner) DeepJobOwner(id string) (*area.Area, bool) {
	for i := range r.cfg().Areas {
		if a := &r.cfg().Areas[i]; a.Deep > 0 && a.DeepJobID() == id {
			return a, true
		}
	}

	return nil, false
}

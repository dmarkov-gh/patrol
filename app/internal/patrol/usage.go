package patrol

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"patrol/internal/bus"
	"patrol/internal/checks"
	"patrol/internal/dashboard"
	"patrol/internal/session"
	"patrol/internal/usage"
	"patrol/internal/web"
)

// The states of an account on the page: under its threshold, past it, or refusing every session.
const (
	accountOK       = "ok"
	accountNear     = "near"
	accountRejected = "rejected"

	accountAlert = "usage:"
)

func (p *Patrol) accounts() *usage.Accounts { return &usage.Accounts{DB: p.db, Now: time.Now} }

// accountOf is the account the profile's dir is logged into now, the profile's name without sessions.
func (p *Patrol) accountOf(profile string) string {
	if p.sessions == nil {
		return profile
	}

	return p.sessions.Account(profile)
}

// NoteLimits stores a session's final limits under account (empty: the profile's current one) and feeds the usage checks.
func (p *Patrol) NoteLimits(ctx context.Context, profile, account string, l usage.Limits) {
	if p.db == nil || profile == "" {
		return
	}

	account = cmp.Or(account, p.accountOf(profile))
	if err := p.accounts().Record(ctx, account, l); err != nil {
		p.board.Errorf(ctx, "usage", "  usage: record %s: %v", account, err)

		return
	}

	if p.reg == nil {
		return
	}

	now := time.Now()
	if err := errors.Join(p.feedUsage(ctx, now), p.applyChecks(ctx, now)); err != nil {
		p.board.Errorf(ctx, "usage", "  usage: %v", err)
	}
}

// noteStatusline stores the statuslines' windows under the account each named profile's dir is logged into now.
func (p *Patrol) noteStatusline(ctx context.Context, byDir map[string]usage.Limits) {
	if p.db == nil || p.sessions == nil {
		return
	}

	for _, np := range p.sessions.NamedProfiles() {
		l, ok := byDir[np.Dir]
		if !ok {
			continue
		}

		if err := p.accounts().Record(ctx, usage.ReadAccount(np.Dir), l); err != nil {
			p.board.Errorf(ctx, "usage", "  usage: record %s: %v", np.Name, err)

			return
		}
	}
}

// usageVerdict is whether the usage check holds, with the account, window, percent and reset time that make it.
func usageVerdict(k *checks.Check, acc *usage.Account, now time.Time) (down bool, out string) {
	if k.Threshold == 0 {
		if acc.RejectedUntil <= now.Unix() {
			return false, summary(acc, now)
		}

		w := rejectedWindow(acc)

		return true, fmt.Sprintf("%s %s rejected, resets %s", k.Profile, w.Name, clock(acc.RejectedUntil))
	}

	for _, w := range acc.Windows {
		if w.Percent >= float64(k.Threshold) && (w.ResetsAt == 0 || w.ResetsAt > now.Unix()) {
			out = fmt.Sprintf("%s %s %.0f%%", k.Profile, w.Name, w.Percent)
			if w.ResetsAt > 0 {
				out += ", resets " + clock(w.ResetsAt)
			}

			return true, out
		}
	}

	return false, summary(acc, now)
}

// rejectedWindow is the window that refused the account, else the fullest one.
func rejectedWindow(acc *usage.Account) usage.Window {
	var top usage.Window

	for _, w := range acc.Windows {
		if w.Status == usage.StatusRejected {
			return w
		}

		if w.Percent >= top.Percent {
			top = w
		}
	}

	return top
}

// summary is the account's current windows in one line, "no usage seen" without any.
func summary(acc *usage.Account, now time.Time) string {
	var parts []string

	for _, w := range acc.Windows {
		if w.ResetsAt == 0 || w.ResetsAt > now.Unix() {
			parts = append(parts, fmt.Sprintf("%s %.0f%%", w.Name, w.Percent))
		}
	}

	return cmp.Or(strings.Join(parts, ", "), "no usage seen")
}

func clock(unix int64) string { return time.Unix(unix, 0).Format("15:04") }

// feedUsage feeds each usage check from the accounts' latest windows and publishes them; a check that crosses its line
// raises one alert, and the account's return below it one note.
func (p *Patrol) feedUsage(ctx context.Context, now time.Time) error {
	if p.db == nil || p.checks == nil {
		return nil
	}

	latest, err := p.accounts().Latest(ctx)
	if err != nil {
		return err
	}

	byKey := map[string]*usage.Account{}
	for i := range latest {
		byKey[latest[i].Key] = &latest[i]
	}

	byProfile := map[string]*usage.Account{}

	downs := map[string][]string{}
	profiles := map[string]bool{}

	for _, name := range p.checks.Names() {
		k := (*p.checks)[name]
		if k.Type != checks.TypeUsage {
			continue
		}

		key := p.accountOf(k.Profile)

		acc := byKey[key]
		if acc == nil {
			acc = &usage.Account{Key: key}
		}

		byProfile[k.Profile] = acc

		down, out := usageVerdict(&k, acc, now)
		p.reg.Feed(name, !down, out, now)

		profiles[k.Profile] = true

		if down {
			downs[k.Profile] = append(downs[k.Profile], k.Name+": "+out)
		}
	}

	rows := p.accountRows(ctx, slices.Sorted(maps.Keys(profiles)), byProfile, downs, now)
	p.alertAccounts(ctx, rows)

	return nil
}

// accountRows are the accounts as the board shows them.
func (p *Patrol) accountRows(ctx context.Context, profiles []string, byProfile map[string]*usage.Account,
	downs map[string][]string, now time.Time,
) []web.AccountUsage {
	held := p.heldByFeature(ctx)
	rows := make([]web.AccountUsage, 0, len(profiles))

	for _, profile := range profiles {
		row := windowsRow(profile, byProfile[profile], now)
		row.Account = p.accountOf(profile)
		row.Threshold = p.usageThreshold(profile)
		row.Holder = strings.Join(downs[profile], "; ")

		switch {
		case row.RejectedUntil > 0:
			row.State = accountRejected
		case row.Holder != "":
			row.State = accountNear
		default:
			row.State = accountOK
		}

		if row.RejectedUntil > 0 {
			for feature, steps := range held {
				if p.featureProfile(feature) == profile {
					row.Held = append(row.Held, web.HeldWork{Feature: feature, Steps: steps})
				}
			}

			slices.SortFunc(row.Held, func(a, b web.HeldWork) int { return cmp.Compare(a.Feature, b.Feature) })
		}

		rows = append(rows, row)
	}

	return rows
}

// windowsRow is the account's reported windows and, while it lasts, its rejection.
func windowsRow(profile string, acc *usage.Account, now time.Time) web.AccountUsage {
	row := web.AccountUsage{Profile: profile, Windows: []web.AccountWindow{}}
	if acc == nil {
		return row
	}

	for _, w := range acc.Windows {
		row.Windows = append(row.Windows, web.AccountWindow{
			Name: w.Name, Percent: w.Percent, ResetsAt: w.ResetsAt, Status: w.Status,
			Reset: w.ResetsAt > 0 && w.ResetsAt <= now.Unix(), SeenAt: w.SeenAt,
		})
	}

	if acc.RejectedUntil > now.Unix() {
		row.RejectedUntil = acc.RejectedUntil
	}

	return row
}

// heldByFeature counts the steps waiting for a limit to reset, by the feature their items run under.
func (p *Patrol) heldByFeature(ctx context.Context) map[string]int {
	out := map[string]int{}

	if p.runner == nil {
		return out
	}

	for kind, n := range p.runner.LimitHeld(ctx) {
		out[p.manifest.OfItem(kind)] += n
	}

	return out
}

// featureProfile is the profile of the first usage check the feature or, depth first, its needs list, "" for none.
func (p *Patrol) featureProfile(feature string) string {
	if p.checks == nil {
		return ""
	}

	return p.needProfile(feature, map[string]bool{})
}

func (p *Patrol) needProfile(feature string, seen map[string]bool) string {
	if seen[feature] {
		return ""
	}

	seen[feature] = true

	f := p.cfg.Features[feature]
	for _, name := range slices.Concat(f.Live, f.Ready) {
		if k, ok := (*p.checks)[name]; ok && k.Type == checks.TypeUsage {
			return k.Profile
		}
	}

	for _, need := range f.Needs {
		if profile := p.needProfile(need, seen); profile != "" {
			return profile
		}
	}

	return ""
}

// usageThreshold is the lowest percent the profile's usage checks hold new work at, zero for none.
func (p *Patrol) usageThreshold(profile string) int {
	out := 0

	for _, name := range p.checks.Names() {
		k := (*p.checks)[name]
		if k.Type == checks.TypeUsage && k.Profile == profile && k.Threshold > 0 && (out == 0 || k.Threshold < out) {
			out = k.Threshold
		}
	}

	return out
}

// alertAccounts publishes the rows; an account crossing its threshold or rejected raises one alert, a clear one drops it.
func (p *Patrol) alertAccounts(ctx context.Context, rows []web.AccountUsage) {
	prev := map[string]string{}

	p.board.View(func(n *dashboard.Board) {
		for i := range n.Accounts {
			prev[n.Accounts[i].Profile] = n.Accounts[i].State
		}
	})

	for i := range rows {
		r := &rows[i]
		was := cmp.Or(prev[r.Profile], accountOK)

		switch {
		case r.State == was:
		case r.State == accountRejected || r.State == accountNear && was == accountOK:
			p.raiseUsage(ctx, r)
		case r.State == accountOK:
			p.board.Dismiss(accountAlert + r.Profile)
		}
	}

	same := false

	p.board.View(func(n *dashboard.Board) { same = reflect.DeepEqual(n.Accounts, rows) })

	if !same {
		p.board.Update(func(n *dashboard.Board) { n.Accounts = rows })
	}
}

func (p *Patrol) raiseUsage(ctx context.Context, r *web.AccountUsage) {
	text := fmt.Sprintf("%s account: %s", r.Profile, r.Holder)
	if r.State == accountRejected {
		text += "; steps and runs wait for the reset"
	} else {
		text += "; nothing new starts by itself"
	}

	p.board.Alertf(ctx, accountAlert+r.Profile, "  usage: %s", text)
}

// usageHeld is why the profile's usage checks hold new work: their down output, "" while none does.
func (p *Patrol) usageHeld(profile string) string {
	var out []string

	sts := p.reg.Statuses()
	for i := range sts {
		if sts[i].Type == checks.TypeUsage && sts[i].Profile == profile && sts[i].State == checks.Down {
			out = append(out, sts[i].Output)
		}
	}

	return strings.Join(out, "; ")
}

// limitRejected is when the profile's rejected limit lifts and true while it is rejected.
func (p *Patrol) limitRejected(ctx context.Context, profile string) (time.Time, bool) {
	if p.db == nil {
		return time.Time{}, false
	}

	until, ok, err := p.accounts().Rejected(ctx, p.accountOf(profile))
	if err != nil {
		return time.Time{}, false
	}

	return until, ok
}

// deliveryHeld is why a due open delivery waits for the usage limit, "" while it does not.
func (p *Patrol) deliveryHeld(ctx context.Context, o *bus.OpenRow) string {
	if o.Recipient == bus.SubscriberUser || o.NotBefore > time.Now().Unix() ||
		o.Conversation != "" && o.Conversation != "open" {
		return ""
	}

	switch {
	case o.Channel == bus.ChannelRun && o.Transport == bus.TransportQueued && p.reg != nil:
		return p.usageHeld(p.agentProfile(o.Recipient))
	case o.Channel == bus.ChannelSession && p.sessions != nil &&
		(o.Transport == bus.TransportQueued || o.Transport == bus.TransportDelivered):
		profile := p.sessions.ProfileOf(ctx, o.Recipient)
		if profile == "" {
			return ""
		}

		if until, rejected := p.limitRejected(ctx, profile); rejected {
			return fmt.Sprintf("%s rejected, resets %s", profile, clock(until.Unix()))
		}
	}

	return ""
}

// agentProfile is the profile of the agent's runs and chat.
func (p *Patrol) agentProfile(agent string) string {
	if p.sessions == nil {
		return session.RoutePatrol
	}

	return p.sessions.AgentProfile(agent)
}

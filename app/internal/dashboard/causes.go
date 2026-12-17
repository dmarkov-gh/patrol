package dashboard

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/diskuse"
	"patrol/internal/dispatch"
	"patrol/internal/features"
	"patrol/internal/web"
)

// The kinds of a cause and its fix.
const (
	causeCheck   = "check"
	causeDisk    = "disk"
	causeProblem = "problem"
	causePublish = "publish"
	causeAction  = "action"
	causeJob     = "job"
	causeError   = "error"
	causePin     = "pin"

	pageDeliveries = "deliveries"

	fixNone    = "none"
	fixCheck   = "check"
	fixPanel   = "panel"
	fixRefresh = "refresh"
	fixRow     = "row"
	fixUnpin   = "unpin"

	checkPrefix = "check:"
	jobError    = "error"
)

// keyedCause is a cause with the key its group sorts by.
type keyedCause struct {
	key   string
	cause web.Cause
}

// causesOf lists the board's failures once each, under its root cause: a down check holds features, whose network
// jobs and `check:NAME` problem follow from it. It reads the Board because the sidebar publishes without a Dashboard.
func causesOf(b *Board, jobs []web.Job) []web.Cause {
	claimed := map[string]bool{}

	causes := checkCauses(b, jobs, claimed)
	causes = append(causes, diskCauses(b)...)
	causes = append(causes, busCauses(b)...)
	causes = append(causes, pinCauses(b)...)

	rest := problemCauses(b, claimed)
	rest = append(rest, failureCauses(b, jobs, claimed)...)

	return append(append([]web.Cause{}, causes...), sortedCauses(rest)...)
}

// Cause is the board's cause under key, the page's key of a cause: its ID, else Kind:What.
func (b *Keeper) Cause(key string) (web.Cause, bool) {
	var (
		found web.Cause
		ok    bool
	)

	b.View(func(board *Board) {
		list := causesOf(board, jobRows(board))

		for i := range list {
			if c := &list[i]; c.ID == key || c.ID == "" && c.Kind+":"+c.What == key {
				found, ok = *c, true

				return
			}
		}
	})

	return found, ok
}

// journalCause is a cause the publish pass journals as a `patrol.error`.
type journalCause struct {
	key, text, rule string
	overdue         bool
}

// journaledCauses are the unclaimed jobs, the `check:` problems no check cause claimed, the disk classes over budget
// that await no clean and the failed actions; the other kinds are journaled where they fail, and a check's followers stay out.
func journaledCauses(b *Board, jobs []web.Job) []journalCause {
	claimed := map[string]bool{}

	checkCauses(b, jobs, claimed)

	problems := problemCauses(b, claimed)

	var out []journalCause

	for i := range problems {
		if c := &problems[i]; strings.HasPrefix(c.key, checkPrefix) {
			out = append(out, journalCause{key: c.key, text: causeLine(&c.cause)})
		}
	}

	disk := diskCauses(b)

	for i := range disk {
		if slices.ContainsFunc(b.Disk, func(d web.DiskClass) bool { return d.AwaitsClean && d.Name == disk[i].What }) {
			continue
		}

		out = append(out, journalCause{key: disk[i].Journal, text: causeLine(&disk[i])})
	}

	overdue := map[string]bool{}

	for i := range jobs {
		if jobs[i].State == jobOverdue {
			overdue[causeJob+":"+jobs[i].Name] = true
		}
	}

	failures := failureCauses(b, jobs, claimed)

	for i := range failures {
		if c := &failures[i]; c.cause.Kind == causeJob || c.cause.Kind == causeAction {
			out = append(out, journalCause{key: c.key, text: causeLine(&c.cause), rule: ruleOfCause(&c.cause),
				overdue: c.cause.Kind == causeJob && overdue[c.key]})
		}
	}

	return out
}

func sortedCauses(list []keyedCause) []web.Cause {
	slices.SortStableFunc(list, func(x, y keyedCause) int { return cmp.Compare(x.key, y.key) })

	out := make([]web.Cause, len(list))
	for i := range list {
		out[i] = list[i].cause
	}

	return out
}

// checkCauses is one cause per check that holds a feature, the biggest first. A check of the os feature raises none.
// claimed gets the keys of the problems and jobs that follow from a cause.
func checkCauses(b *Board, jobs []web.Job, claimed map[string]bool) []web.Cause {
	var causes []web.Cause

	for _, name := range holders(b.Features) {
		check := checkNamed(b.Checks, name)
		if machine := b.man.OwnerOfJob(dispatch.JobAwake); machine != "" && slices.Contains(check.Features, machine) {
			continue
		}

		causes = append(causes, checkCause(b, jobs, &check, claimed))
	}

	slices.SortStableFunc(causes, func(x, y web.Cause) int {
		return cmp.Or(cmp.Compare(len(y.Items), len(x.Items)), cmp.Compare(x.What, y.What))
	})

	return causes
}

func checkCause(b *Board, jobs []web.Job, check *web.CheckRow, claimed map[string]bool) web.Cause {
	name := check.Name
	c := web.Cause{Kind: causeCheck, Feature: checkFeature(b.man, name), What: causeCheck + " " + name,
		Why: cmp.Or(firstLine(check.Output), check.State, "down"), Since: check.Since, Fix: web.CauseFix{Kind: fixCheck, Name: name}}
	c.Verdict = checkVerdict(&c, check.Type)
	held := map[string]bool{}

	for i := range b.Features {
		if f := &b.Features[i]; f.Holder == name {
			held[f.Name] = true
			c.Items = append(c.Items, web.CauseItem{Kind: "feature", Name: f.Name})
		}
	}

	for i := range jobs {
		if j := &jobs[i]; j.Net && held[j.Feature] && (j.State == jobError || j.State == jobOverdue || j.State == stateHeld) {
			claimed[causeJob+":"+j.Name] = true
			c.Items = append(c.Items, web.CauseItem{Kind: causeJob, Name: j.Name, Why: firstLine(j.Error)})
		}
	}

	if p := b.Problems[checkPrefix+name]; p != nil {
		claimed[checkPrefix+name] = true
		c.Items = append(c.Items, web.CauseItem{Kind: causeProblem, Name: checkPrefix + name, Why: firstLine(p.Text)})
	}

	return c
}

// errorsFeature is the feature that owns patrol's error events, the fallback owner of a cause.
func errorsFeature(man *features.Manifest) string { return man.OwnerOfEvent(EventError) }

// checkFeature is the feature that lists the check, else errors; never a feature the check holds.
func checkFeature(man *features.Manifest, name string) string {
	return cmp.Or(man.OwnerOfCheck(name), errorsFeature(man))
}

// refreshFix is the fix of a failing job: run it again, none for a job without a refresh.
func refreshFix(j *web.Job) web.CauseFix {
	if j.NoRefresh {
		return web.CauseFix{Kind: fixNone}
	}

	return web.CauseFix{Kind: fixRefresh, Name: j.Name}
}

// holders are the checks that hold a feature back, once each; a feature asleep has none.
func holders(rows []web.FeatureRow) []string {
	var names []string

	for i := range rows {
		if f := &rows[i]; f.Holder != "" && !f.Asleep && !slices.Contains(names, f.Holder) {
			names = append(names, f.Holder)
		}
	}

	return names
}

func checkNamed(rows []web.CheckRow, name string) web.CheckRow {
	if i := slices.IndexFunc(rows, func(r web.CheckRow) bool { return r.Name == name }); i >= 0 {
		return rows[i]
	}

	return web.CheckRow{Name: name}
}

// diskCauses are the classes past budget, report-only ones aside, and a free share between stop and warn.
func diskCauses(b *Board) []web.Cause {
	var causes []web.Cause

	for i := range b.Disk {
		d := &b.Disk[i]
		if d.ReportOnly || d.Bytes <= d.Budget {
			continue
		}

		c := web.Cause{Kind: causeDisk, Feature: cmp.Or(b.man.OwnerOfPage(causeDisk), errorsFeature(b.man)),
			What: d.Name, Why: diskuse.Size(d.Bytes).String() + " of " + diskuse.Size(d.Budget).String(),
			Fix: web.CauseFix{Kind: fixPanel, Name: causeDisk}, Journal: causeDisk + ":" + d.Name}
		c.Fix.How = playbookFix(b.playbook, causeLine(&c)).How

		causes = append(causes, c)
	}

	if f := b.DiskFree; f != nil && f.Percent < f.Warn && f.Percent >= f.Stop {
		causes = append(causes, web.Cause{Kind: causeDisk, Feature: cmp.Or(b.man.OwnerOfPage(causeDisk), errorsFeature(b.man)),
			What: "free", Why: strconv.Itoa(f.Percent) + "% free, below " + strconv.Itoa(f.Warn) + "%",
			Fix: web.CauseFix{Kind: fixPanel, Name: causeDisk}, Journal: causeDisk + ":free"})
	}

	return causes
}

// busCauses are the failed delivery and subscription rows, one cause each, which Retry or Cancel ends.
func busCauses(b *Board) []web.Cause {
	causes := make([]web.Cause, 0, len(b.BusFailures))

	for i := range b.BusFailures {
		f := &b.BusFailures[i]

		text := "Retry queues it again, Cancel ends it"
		if f.Table == "subscription" {
			text = "Retry reopens it, Cancel ends it"
		}

		causes = append(causes, web.Cause{Kind: f.Table, Feature: b.man.OwnerOfPage(pageDeliveries), What: f.What, Why: f.Why, Since: f.At,
			Fix:     web.CauseFix{Kind: fixRow, Name: f.Table, ID: f.ID},
			Verdict: &web.Verdict{Kind: VerdictUser, Source: SourceRule, Text: text}})
	}

	return causes
}

// pinCauses are the pins whose target is gone, one cause each, which Unpin ends; no mechanic run follows them.
func pinCauses(b *Board) []web.Cause {
	causes := make([]web.Cause, 0, len(b.BrokenPins))

	for i := range b.BrokenPins {
		p := &b.BrokenPins[i]
		id := strconv.FormatInt(p.ID, 10)

		causes = append(causes, web.Cause{Kind: causePin, Feature: p.Feature, What: "Pin · " + p.Route + ": can't load", Why: p.Why,
			Fix: web.CauseFix{Kind: fixUnpin, ID: p.ID},
			Verdict: &web.Verdict{Kind: VerdictUser, Source: SourceRule, Text: "its target is gone; Unpin removes it",
				Action: &web.VerdictAction{Kind: ActionUnpin, Name: id, Does: "removes the pin"}}})
	}

	return causes
}

// problemCauses are the problems but alerts that no check cause claimed, keyed by problem key.
func problemCauses(b *Board, claimed map[string]bool) []keyedCause {
	var out []keyedCause

	for _, k := range sortedKeys(b.Problems) {
		p := b.Problems[k]
		if claimed[k] || p.Alert {
			continue
		}

		fix := playbookFix(b.playbook, p.Text)

		out = append(out, keyedCause{key: k, cause: web.Cause{ID: k, Kind: causeProblem, Feature: problemFeature(b, k, fix), What: k,
			Why: firstLine(p.Text), Since: p.At, Fix: fix, Journal: k}})
	}

	return out
}

// problemFeature is the feature that raised a problem: a check's or panel fix's owner, else errors.
func problemFeature(b *Board, key string, fix web.CauseFix) string {
	switch name, isCheck := strings.CutPrefix(key, checkPrefix); {
	case isCheck:
		return checkFeature(b.man, name)
	case fix.Kind == fixPanel:
		return cmp.Or(b.man.OwnerOfPage(fix.Name), errorsFeature(b.man))
	}

	return errorsFeature(b.man)
}

// failureCauses are the publish error, the failed commands and the jobs no cause claimed.
func failureCauses(b *Board, jobs []web.Job, claimed map[string]bool) []keyedCause {
	var out []keyedCause

	none := web.CauseFix{Kind: fixNone}

	if b.PublishError != "" {
		out = append(out, keyedCause{key: causePublish,
			cause: web.Cause{Kind: causePublish, Feature: cmp.Or(b.man.OwnerOfJob(causePublish), errorsFeature(b.man)), What: causePublish,
				Why: firstLine(b.PublishError), Fix: none, Journal: causePublish}})
	}

	for _, k := range sortedKeys(b.Actions) {
		if a := b.Actions[k]; a.State == ActionFailed && !a.Refused && b.Problems["command:"+k] == nil {
			out = append(out, keyedCause{key: causeAction + ":" + k, cause: web.Cause{Kind: causeAction, Feature: errorsFeature(b.man),
				What: a.Cmd + " " + k, Why: cmp.Or(firstLine(a.Error), ActionFailed), Since: a.At, Fix: none,
				Journal: causeAction + ":" + k}})
		}
	}

	for i := range jobs {
		if j := &jobs[i]; jobFailing(b, j) && !claimed[causeJob+":"+j.Name] {
			out = append(out, keyedCause{key: causeJob + ":" + j.Name,
				cause: web.Cause{Kind: causeJob, Feature: cmp.Or(j.Feature, errorsFeature(b.man)), What: j.Label, Why: firstLine(j.Error),
					Since: j.Ran, Fix: refreshFix(j), Journal: causeJob + ":" + j.Name, Verdict: jobVerdict(j)}})
		}
	}

	return append(out, jobFaultCauses(b, claimed, out)...)
}

// jobFaultCauses is one cause per agent job whose latest run is a fault, none for a job another cause already holds.
func jobFaultCauses(b *Board, claimed map[string]bool, have []keyedCause) []keyedCause {
	var out []keyedCause

	for i := range b.JobFaults {
		f := &b.JobFaults[i]
		key := causeJob + ":" + f.Job

		if b.Problems[key] != nil || claimed[key] || slices.ContainsFunc(have, func(c keyedCause) bool { return c.key == key }) {
			continue
		}

		row := web.Job{Name: f.Job, State: jobError, Every: f.Every}
		out = append(out, keyedCause{key: key,
			cause: web.Cause{Kind: causeJob, Feature: cmp.Or(f.Feature, errorsFeature(b.man)), What: f.Label, Why: f.Why, Since: f.At,
				Fix: refreshFix(&row), Journal: key, Verdict: jobVerdict(&row)}})
	}

	return out
}

// jobFailing says a job is an error or stuck; an overdue one is a cause only once stuck.
func jobFailing(b *Board, j *web.Job) bool {
	s := b.Jobs[j.Name]

	return !s.Paused && (j.State == jobError || j.State == jobOverdue && s.stuck)
}

// causeLine is `what: why`, or what alone.
func causeLine(c *web.Cause) string {
	if c.Why == "" {
		return c.What
	}

	return c.What + ": " + c.Why
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")

	return strings.TrimSpace(line)
}

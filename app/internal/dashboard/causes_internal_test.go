package dashboard

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"patrol/internal/checks"
	"patrol/internal/dispatch"
	"patrol/internal/features"
	"patrol/internal/web"
)

func causeKinds(list []web.Cause) []string {
	kinds := make([]string, len(list))
	for i := range list {
		kinds[i] = list[i].Kind + ":" + list[i].What
	}

	return kinds
}

func TestCausesCheckClaimsFeaturesAndJobs(t *testing.T) {
	t.Parallel()

	b := &Board{
		man:    testMan,
		Checks: []web.CheckRow{{Name: "work-net", State: "down", Since: 5, Output: "dial tcp\nsecond line"}},
		Features: []web.FeatureRow{{Name: "jira", Holder: "work-net"}, {Name: "gitlab", Holder: "work-net"},
			{Name: "rollouts", Holder: "work-net"}, {Name: "tasks", Holder: "work-net"}, {Name: "reviews", Holder: "work-net"},
			{Name: "issues", Live: true, Ready: true}},
		jobs:     testJobs(),
		Jobs:     map[string]*JobState{dispatch.JobJiraTasks: {Error: "boom"}, dispatch.JobMRFlows: {Overdue: true}, dispatch.JobReviewMRs: {}, dispatch.JobSessionUpkeep: {Error: "own"}},
		Problems: map[string]*Problem{"check:work-net": {Text: "check work-net: down"}},
	}

	got := causesOf(b, jobRows(b))

	if want := []string{"check:check work-net", "job:Sessions"}; !reflect.DeepEqual(causeKinds(got), want) {
		t.Fatalf("causes %v, want %v", causeKinds(got), want)
	}

	c := got[0]
	if c.Why != "dial tcp" || c.Since != 5 || c.Fix != (web.CauseFix{Kind: "check", Name: "work-net"}) {
		t.Errorf("cause %+v", c)
	}

	items := map[string]bool{}
	for _, it := range c.Items {
		items[it.Kind+":"+it.Name] = true
	}

	for _, want := range []string{"feature:jira", "feature:gitlab", "feature:rollouts", "feature:tasks", "feature:reviews", "job:jira",
		"job:mrs", "job:reviews", "problem:check:work-net"} {
		if !items[want] {
			t.Errorf("items %v lack %s", c.Items, want)
		}
	}

	if len(c.Items) != 9 {
		t.Errorf("%d items, want 9: %+v", len(c.Items), c.Items)
	}
}

func journalKeys(list []journalCause) []string {
	keys := make([]string, len(list))
	for i := range list {
		keys[i] = list[i].key
	}

	return keys
}

func TestCausesCarryJournalKey(t *testing.T) {
	t.Parallel()

	b := &Board{
		man:          testMan,
		Checks:       []web.CheckRow{{Name: "work-net", State: "down", Since: 5}},
		Features:     []web.FeatureRow{{Name: "tasks", Holder: "work-net"}},
		Disk:         []web.DiskClass{{Name: "logs", Bytes: 9, Budget: 1}},
		Actions:      map[string]Action{"mr": {Cmd: "merge", State: ActionFailed, Error: "conflict"}},
		PublishError: "cmux gone",
		jobs:         testJobs(),
		Jobs:         map[string]*JobState{dispatch.JobSessionUpkeep: {Error: "own"}},
		Problems:     map[string]*Problem{"feed": {Text: "disk full"}},
	}

	got := map[string]string{}
	for _, c := range causesOf(b, jobRows(b)) {
		got[c.Kind] = c.Journal
	}

	want := map[string]string{causeCheck: "", causeDisk: "disk:logs", causeAction: "action:mr", causeProblem: "feed",
		causePublish: "publish", causeJob: "job:sessions"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("journal keys %v, want %v", got, want)
	}
}

func TestJournaledCausesUnclaimedJob(t *testing.T) {
	t.Parallel()

	b := &Board{
		man:      testMan,
		Features: []web.FeatureRow{{Name: "tasks", Live: true, Ready: true}},
		jobs:     testJobs(),
		Jobs:     map[string]*JobState{dispatch.JobJiraTasks: {Error: "boom"}, dispatch.JobSessionUpkeep: {Error: "own"}, dispatch.JobReviewMRs: {Error: "x", Paused: true}},
	}

	got := journaledCauses(b, jobRows(b))

	if want := []string{"job:sessions", "job:jira"}; !reflect.DeepEqual(journalKeys(got), want) {
		t.Fatalf("keys %v, want %v", journalKeys(got), want)
	}

	if got[1].text != "Jira: boom" {
		t.Errorf("text %q", got[1].text)
	}
}

func TestJournaledCausesSkipCheckFollowers(t *testing.T) {
	t.Parallel()

	b := &Board{
		man:    testMan,
		Checks: []web.CheckRow{{Name: "work-net", State: "down", Since: 5}},
		Features: []web.FeatureRow{{Name: "jira", Holder: "work-net"}, {Name: "gitlab", Holder: "work-net"},
			{Name: "tasks", Holder: "work-net"}, {Name: "reviews", Holder: "work-net"}},
		jobs:     testJobs(),
		Jobs:     map[string]*JobState{dispatch.JobJiraTasks: {Error: "boom"}, dispatch.JobMRFlows: {Overdue: true}},
		Problems: map[string]*Problem{"check:work-net": {Text: "check work-net: down"}},
	}

	if got := journaledCauses(b, jobRows(b)); len(got) != 0 {
		t.Errorf("journaled %v, want none", got)
	}
}

func TestJournaledCausesUnclaimedCheckProblem(t *testing.T) {
	t.Parallel()

	b := &Board{
		man:          testMan,
		Checks:       []web.CheckRow{{Name: "warn", State: "down"}},
		Disk:         []web.DiskClass{{Name: "logs", Bytes: 9, Budget: 1}},
		Actions:      map[string]Action{"mr": {Cmd: "merge", State: ActionFailed, Error: "conflict"}},
		PublishError: "cmux gone",
		Problems: map[string]*Problem{"check:warn": {Text: "check warn: down"},
			"feed": {Text: "disk full"}},
	}

	got := journaledCauses(b, jobRows(b))

	if want := []string{"check:warn", "disk:logs", "action:mr"}; !reflect.DeepEqual(journalKeys(got), want) || got[0].text != "check:warn: check warn: down" {
		t.Errorf("journaled %+v, want only %v", got, want)
	}
}

func TestJournaledCausesDiskAndAction(t *testing.T) {
	t.Parallel()

	b := &Board{
		man: testMan,
		Disk: []web.DiskClass{{Name: "logs", Bytes: 9, Budget: 1}, {Name: "make", Bytes: 1, Budget: 2},
			{Name: "transcripts", Bytes: 9, Budget: 1, ReportOnly: true}, {Name: "gomod", Bytes: 9, Budget: 1, AwaitsClean: true}},
		Actions: map[string]Action{"mr": {Cmd: "merge", State: ActionFailed, Error: "conflict\nmore"}, "ok": {Cmd: "merge", State: ActionDone}},
	}

	got := journaledCauses(b, jobRows(b))

	if want := []string{"disk:logs", "action:mr"}; !reflect.DeepEqual(journalKeys(got), want) {
		t.Fatalf("keys %v, want %v", journalKeys(got), want)
	}

	if got[0].text != "logs: 9 of 1" || got[1].text != "merge mr: conflict" {
		t.Errorf("texts %q %q", got[0].text, got[1].text)
	}

	var disks []string

	for _, c := range causesOf(b, jobRows(b)) {
		if c.Kind == causeDisk {
			disks = append(disks, c.What)
		}

		if c.Kind == causeDisk && c.Journal != "disk:"+c.What || c.Kind == causeAction && c.Journal != "action:mr" {
			t.Errorf("cause %+v lacks its journal key", c)
		}
	}

	if want := []string{"logs"}; !reflect.DeepEqual(disks, want) {
		t.Errorf("disk causes %v, want %v", disks, want)
	}
}

func TestCausesDiskFreeWarn(t *testing.T) {
	t.Parallel()

	for pct, want := range map[int]bool{29: true, 33: false, 40: false, 24: false} {
		got := diskCauses(&Board{man: testMan, DiskFree: &DiskFree{Percent: pct, Warn: 33, Stop: 25}})

		has := len(got) == 1 && got[0].Journal == "disk:free" && got[0].Why == strconv.Itoa(pct)+"% free, below 33%"
		if has != want || !want && len(got) > 0 {
			t.Errorf("%d%% free: %+v, want a free cause %v", pct, got, want)
		}
	}
}

func TestFailureCausesSkipsActionWithCommandProblem(t *testing.T) {
	t.Parallel()

	b := &Board{
		man:      testMan,
		Actions:  map[string]Action{"mr": {Cmd: "merge", State: ActionFailed, Error: "conflict"}},
		Problems: map[string]*Problem{"command:mr": {Text: "merge mr: conflict"}},
	}

	if got := failureCauses(b, nil, map[string]bool{}); len(got) != 0 {
		t.Errorf("failure causes %+v, want none", got)
	}

	for _, j := range journaledCauses(b, jobRows(b)) {
		if j.key == "action:mr" {
			t.Errorf("journaled %+v", j)
		}
	}
}

func TestFailureCausesSkipRefusedAction(t *testing.T) {
	t.Parallel()

	b := &Board{man: testMan, Actions: map[string]Action{
		"agent": {Cmd: "agent-sketch", State: ActionFailed, Error: "the agent has a run open", Refused: true},
		"mr":    {Cmd: "merge", State: ActionFailed, Error: "conflict"},
	}}

	got := failureCauses(b, nil, map[string]bool{})
	if len(got) != 1 || got[0].key != "action:mr" {
		t.Errorf("failure causes %+v, want action:mr only", got)
	}

	if keys := journalKeys(journaledCauses(b, jobRows(b))); !reflect.DeepEqual(keys, []string{"action:mr"}) {
		t.Errorf("journaled %v, want [action:mr]", keys)
	}
}

func TestCausesLeaveLocalJobUnclaimed(t *testing.T) {
	t.Parallel()

	b := &Board{
		man:      testMan,
		Checks:   []web.CheckRow{{Name: "docker", State: "down", Since: 5}},
		Features: []web.FeatureRow{{Name: "docker", Holder: "docker"}},
		jobs:     testJobs(),
		Jobs:     map[string]*JobState{dispatch.JobPower: {Error: "boom"}},
	}

	got := causesOf(b, jobRows(b))

	if want := []string{"check:check docker", "job:Power"}; !reflect.DeepEqual(causeKinds(got), want) {
		t.Fatalf("causes %v, want %v", causeKinds(got), want)
	}

	if len(got[0].Items) != 1 || got[0].Items[0].Kind != "feature" {
		t.Errorf("check cause items %+v, want the feature alone", got[0].Items)
	}
}

const jiraEmailCmdTimeout = "jira email_cmd: no answer in 30s (password manager locked?)"

func TestCausesJiraEmailCmdTimeout(t *testing.T) {
	t.Parallel()

	b := &Board{
		man:      testMan,
		Features: []web.FeatureRow{{Name: "jira", Live: true, Ready: true}},
		jobs:     testJobs(),
		Jobs:     map[string]*JobState{dispatch.JobJiraTasks: {Error: jiraEmailCmdTimeout}},
	}

	got := causesOf(b, jobRows(b))

	if want := []string{"job:Jira"}; !reflect.DeepEqual(causeKinds(got), want) {
		t.Fatalf("causes %v, want %v", causeKinds(got), want)
	}

	if got[0].Why != jiraEmailCmdTimeout {
		t.Errorf("why %q, want %q", got[0].Why, jiraEmailCmdTimeout)
	}
}

func TestCausesJiraJobClaimedByCheck(t *testing.T) {
	t.Parallel()

	b := &Board{
		man:      testMan,
		Checks:   []web.CheckRow{{Name: "work-net", State: "down", Since: 5}},
		Features: []web.FeatureRow{{Name: "jira", Holder: "work-net"}},
		jobs:     testJobs(),
		Jobs:     map[string]*JobState{dispatch.JobJiraTasks: {Error: jiraEmailCmdTimeout}},
	}

	got := causesOf(b, jobRows(b))

	if want := []string{"check:check work-net"}; !reflect.DeepEqual(causeKinds(got), want) {
		t.Fatalf("causes %v, want %v", causeKinds(got), want)
	}

	found := false

	for _, it := range got[0].Items {
		found = found || it.Kind == "job" && it.Name == dispatch.JobJiraTasks
	}

	if !found {
		t.Errorf("items %+v lack the jira job", got[0].Items)
	}
}

func TestCheckCausesSkipsAsleep(t *testing.T) {
	t.Parallel()

	b := &Board{
		man:      testMan,
		Checks:   []web.CheckRow{{Name: "kind", State: "down", Resting: 5}, {Name: "work-net", State: "down"}},
		Features: []web.FeatureRow{{Name: "kind", Live: true, Asleep: true}, {Name: "tasks", Holder: "work-net"}},
	}

	got := causesOf(b, jobRows(b))
	if want := []string{"check:check work-net"}; !reflect.DeepEqual(causeKinds(got), want) {
		t.Fatalf("causes %v, want %v: no cause for kind asleep, one for the held feature", causeKinds(got), want)
	}

	b.Features = b.Features[:1]
	b.Checks = b.Checks[:1]

	if got = causesOf(b, jobRows(b)); len(got) != 0 {
		t.Errorf("only an asleep feature: causes %v, want none", causeKinds(got))
	}
}

func TestCausesNeedHolderIsRoot(t *testing.T) {
	t.Parallel()

	b := &Board{
		man:      testMan,
		Checks:   []web.CheckRow{{Name: "work-net", State: "down"}},
		Features: []web.FeatureRow{{Name: "tasks", Holder: "work-net"}, {Name: "reviews", Holder: "work-net"}},
	}

	got := causesOf(b, jobRows(b))
	if len(got) != 1 || got[0].What != "check work-net" || len(got[0].Items) != 2 || got[0].Why != "down" {
		t.Errorf("causes %+v, want one cause of work-net holding both features", got)
	}
}

func TestCausesUnlockedRaiseNone(t *testing.T) {
	t.Parallel()

	b := &Board{
		man:    testMan,
		Checks: []web.CheckRow{{Name: "unlocked", State: "down", Features: []string{"os"}}, {Name: "work-net", State: "down"}},
		Features: []web.FeatureRow{
			{Name: "os", Holder: "unlocked"}, {Name: "tasks", Holder: "unlocked"}, {Name: "reviews", Holder: "unlocked"},
		},
	}

	if got := causesOf(b, jobRows(b)); len(got) != 0 {
		t.Errorf("unlocked: %+v", got)
	}

	b.Features = []web.FeatureRow{{Name: "tasks", Holder: "work-net"}}

	if got := causesOf(b, jobRows(b)); len(got) != 1 || got[0].What != "check work-net" {
		t.Errorf("work-net: %+v, want its one cause", got)
	}
}

func TestCausesDiskPastBudget(t *testing.T) {
	t.Parallel()

	const gb = int64(1) << 30

	b := &Board{man: testMan, Disk: []web.DiskClass{{Name: "lanes", Bytes: 6 * gb, Budget: 5 * gb}, {Name: "make", Bytes: gb, Budget: 2 * gb},
		{Name: "transcripts", Bytes: 18 * gb, Budget: 15 * gb, ReportOnly: true}}}

	got := causesOf(b, jobRows(b))
	if len(got) != 1 || got[0].Kind != "disk" || got[0].What != "lanes" || got[0].Why != "6G of 5G" ||
		got[0].Fix != (web.CauseFix{Kind: "panel", Name: "disk"}) {
		t.Errorf("causes %+v, want only lanes past budget with fix panel disk", got)
	}
}

func TestCheckVerdict(t *testing.T) {
	t.Parallel()

	const (
		timed    = "patrol five_hour 90%, resets 20:30"
		rejected = "work five_hour rejected, resets 11:05"
		untimed  = "patrol five_hour 90%"
	)

	fine := func(text string) web.Verdict {
		return web.Verdict{Kind: VerdictFine, Source: SourceRule, Text: text}
	}

	for _, tc := range []struct {
		name, typ, why, group string
		want                  web.Verdict
	}{
		{"usage-patrol", checks.TypeUsage, timed, groupFine,
			fine(timed + "; nothing to fix, the features come back by themselves after the reset at 20:30")},
		{"limit-work", checks.TypeUsage, rejected, groupFine,
			fine(rejected + "; nothing to fix, the features come back by themselves after the reset at 11:05")},
		{"usage-patrol", checks.TypeUsage, untimed, groupFine,
			fine(untimed + "; nothing to fix, the features come back once a usage read shows the limit clear")},
		{"usage-x", checks.TypeTCP, timed, groupFix,
			web.Verdict{Kind: VerdictUser, Source: SourceRule, Text: timed + "; fix its cause, then Run check re-tests it"}},
	} {
		b := &Board{
			man:      testMan,
			Checks:   []web.CheckRow{{Name: tc.name, Type: tc.typ, State: "down", Output: tc.why}},
			Features: []web.FeatureRow{{Name: "tasks", Holder: tc.name}},
		}
		d := &web.Dashboard{Causes: causesOf(b, jobRows(b))}

		LinkMechanic(testMan, d, nil, nil)

		if len(d.Causes) != 1 || d.Causes[0].Verdict == nil || !reflect.DeepEqual(*d.Causes[0].Verdict, tc.want) || d.Causes[0].Group != tc.group {
			t.Errorf("%s %q: causes %+v, want verdict %+v in group %s", tc.name, tc.why, d.Causes, tc.want, tc.group)
		}
	}
}

func TestBusFailureCauses(t *testing.T) {
	t.Parallel()

	b := &Board{man: testMan, BusFailures: []BusFailure{
		{Table: "delivery", ID: 7, At: 9, What: "delivery 7 to keeper", Why: "not read after 3 attempts"},
		{Table: "subscription", ID: 3, At: 5, What: "subscription 3 of keeper", Why: "boom"},
	}}

	got := causesOf(b, jobRows(b))
	if len(got) != 2 {
		t.Fatalf("causes %+v, want one per failed row", got)
	}

	want := []web.Cause{
		{Kind: "delivery", Feature: "bus", What: "delivery 7 to keeper", Why: "not read after 3 attempts", Since: 9,
			Fix: web.CauseFix{Kind: "row", Name: "delivery", ID: 7}},
		{Kind: "subscription", Feature: "bus", What: "subscription 3 of keeper", Why: "boom", Since: 5,
			Fix: web.CauseFix{Kind: "row", Name: "subscription", ID: 3}},
	}

	texts := []string{"Retry queues it again, Cancel ends it", "Retry reopens it, Cancel ends it"}

	for i := range want {
		c := got[i]
		if c.Verdict == nil || c.Verdict.Source != SourceRule || c.Verdict.Kind != VerdictUser || c.Verdict.Text != texts[i] {
			t.Errorf("cause %d verdict %+v; want the user's, by rule, saying %q", i, c.Verdict, texts[i])
		}

		c.Verdict = nil

		if !reflect.DeepEqual(c, want[i]) {
			t.Errorf("cause %d is %+v; want %+v", i, c, want[i])
		}
	}

	b.BusFailures = nil

	if got = causesOf(b, jobRows(b)); len(got) != 0 {
		t.Errorf("causes %+v once the failures are gone; want none", got)
	}
}

func TestPinCauses(t *testing.T) {
	t.Parallel()

	b := &Board{man: testMan, BrokenPins: []BrokenPin{{ID: 7, Route: "patrol/feature/gone", Why: "feature gone is gone", Feature: "pins"}}}

	got := causesOf(b, jobRows(b))
	if len(got) != 1 {
		t.Fatalf("causes %+v, want one per broken pin", got)
	}

	c := got[0]
	want := web.Cause{Kind: "pin", Feature: "pins", What: "Pin · patrol/feature/gone: can't load", Why: "feature gone is gone",
		Fix: web.CauseFix{Kind: "unpin", ID: 7}, Verdict: &web.Verdict{Kind: VerdictUser, Source: SourceRule,
			Text:   "its target is gone; Unpin removes it",
			Action: &web.VerdictAction{Kind: ActionUnpin, Name: "7", Does: "removes the pin"}}}

	if !reflect.DeepEqual(c, want) {
		t.Errorf("cause is %+v; want %+v", c, want)
	}

	if j := journaledCauses(b, jobRows(b)); len(j) != 0 {
		t.Errorf("journaled %+v; a broken pin raises no patrol.error", j)
	}

	b.BrokenPins = nil

	if got = causesOf(b, jobRows(b)); len(got) != 0 {
		t.Errorf("causes %+v with no broken pins; want none", got)
	}
}

func TestSetBrokenPinsRepeat(t *testing.T) {
	t.Parallel()

	b := NewKeeper("", testMan, nil)

	updates := 0

	b.OnChange(func(...features.Topic) { updates++ })

	list := []BrokenPin{{ID: 1, Route: "patrol/critters/gone", Why: "member gone is gone"}}

	b.SetBrokenPins(list)
	b.SetBrokenPins([]BrokenPin{list[0]})

	if updates != 1 {
		t.Fatalf("updates = %d after the same list twice, want 1", updates)
	}

	b.SetBrokenPins(nil)

	if updates != 2 {
		t.Fatalf("updates = %d after the list changed, want 2", updates)
	}
}

func TestCausesCarryPlaybookFix(t *testing.T) {
	t.Parallel()

	b := &Board{
		man:      testMan,
		playbook: usePlaybook(t, playbookYAML("pipe 3 broke\nsecond line")),
		Problems: map[string]*Problem{"a": {Text: "pipe 9 broke\nsecond line"}, "c": {Text: "pipe 1 broke\nsecond line"}, "b": {Text: "other"}},
		Disk:     []web.DiskClass{{Name: "lanes", Bytes: 2, Budget: 1}},
	}

	byWhat := map[string]web.Cause{}
	for _, c := range causesOf(b, jobRows(b)) {
		byWhat[c.What] = c
	}

	want := web.CauseFix{Kind: "check", Name: "docker", How: "restart it"}
	if byWhat["a"].Fix != want || byWhat["c"].Fix != want {
		t.Errorf("problem fixes %+v %+v, want %+v", byWhat["a"].Fix, byWhat["c"].Fix, want)
	}

	if byWhat["b"].Fix != (web.CauseFix{Kind: "none"}) {
		t.Errorf("unknown problem fix %+v", byWhat["b"].Fix)
	}

	if byWhat["lanes"].Fix != (web.CauseFix{Kind: "panel", Name: "disk"}) {
		t.Errorf("disk fix %+v", byWhat["lanes"].Fix)
	}
}

func TestCausesEachFailureOnce(t *testing.T) {
	t.Parallel()

	b := &Board{
		man:          testMan,
		PublishError: "write failed\nmore",
		Problems:     map[string]*Problem{"b": {Text: "bee"}, "a": {Text: "ay"}},
		Actions:      map[string]Action{"A-1": {Cmd: "ship", State: ActionFailed, Error: "no"}, "A-2": {Cmd: "ship", State: ActionDone}},
		jobs:         testJobs(),
		Jobs:         map[string]*JobState{"plugins": {Error: "own"}, dispatch.JobSessionUpkeep: {Overdue: true, stuck: true}, "launches": {}},
		Disk:         []web.DiskClass{{Name: "lanes", Bytes: 2, Budget: 1}},
	}

	got := causesOf(b, jobRows(b))
	want := []string{"disk:lanes", "problem:a", "action:ship A-1", "problem:b", "job:Plugins", "job:Sessions", "publish:publish"}

	if !reflect.DeepEqual(causeKinds(got), want) {
		t.Errorf("causes %v\nwant %v", causeKinds(got), want)
	}

	for i := range got {
		if got[i].Kind == "publish" && got[i].Why != "write failed" {
			t.Errorf("publish why %q", got[i].Why)
		}
	}
}

func TestOverdueNotStuckNoCause(t *testing.T) {
	t.Parallel()

	b := &Board{man: testMan, jobs: testJobs(), Jobs: map[string]*JobState{dispatch.JobSessionUpkeep: {Overdue: true}, "plugins": {Error: "own"}}}

	if got, want := journalKeys(journaledCauses(b, jobRows(b))), []string{"job:plugins"}; !reflect.DeepEqual(got, want) {
		t.Errorf("journaled %v, want %v", got, want)
	}

	if got, want := causeKinds(causesOf(b, jobRows(b))), []string{"job:Plugins"}; !reflect.DeepEqual(got, want) {
		t.Errorf("causes %v, want %v", got, want)
	}

	b.Jobs[dispatch.JobSessionUpkeep].stuck = true

	if got, want := journalKeys(journaledCauses(b, jobRows(b))), []string{"job:sessions", "job:plugins"}; !reflect.DeepEqual(got, want) {
		t.Errorf("stuck journaled %v, want %v", got, want)
	}
}

func TestJournaledCausesOverdueFlag(t *testing.T) {
	t.Parallel()

	b := &Board{man: testMan, jobs: testJobs(), Jobs: map[string]*JobState{dispatch.JobSessionUpkeep: {Overdue: true, stuck: true}, "plugins": {Error: "own"}}}

	got := map[string]bool{}

	for _, c := range journaledCauses(b, jobRows(b)) {
		got[c.key] = c.overdue
	}

	if want := map[string]bool{"job:sessions": true, "job:plugins": false}; !reflect.DeepEqual(got, want) {
		t.Errorf("overdue flags %v, want %v", got, want)
	}
}

func TestKeeperCauseByKey(t *testing.T) {
	t.Parallel()

	k := newKeeper(filepath.Join(t.TempDir(), "patrol.json"))
	k.Update(func(b *Board) {
		b.Problems = map[string]*Problem{"pipe-7": {Text: "pipe broke", At: 9}}
		b.Jobs = map[string]*JobState{"plugins": {Error: "own"}}
	})

	if c, ok := k.Cause("pipe-7"); !ok || c.ID != "pipe-7" || c.Why != "pipe broke" {
		t.Errorf("by id: %+v %t", c, ok)
	}

	if c, ok := k.Cause("job:Plugins"); !ok || c.Kind != "job" || c.Why != "own" {
		t.Errorf("by kind and what: %+v %t", c, ok)
	}

	if c, ok := k.Cause("nope"); ok {
		t.Errorf("unknown key found %+v", c)
	}
}

func TestSidebarGarageEmpty(t *testing.T) {
	t.Parallel()

	b := &Board{man: testMan, Checks: []web.CheckRow{{Name: "work-net", State: "down", Output: "dial tcp"}},
		Features: []web.FeatureRow{{Name: "tasks", Holder: "work-net"}}, Problems: map[string]*Problem{"a": {}}}

	for _, board := range []*Board{{man: testMan}, b} {
		data, err := json.Marshal(sidebarOf(board))
		if err != nil {
			t.Fatal(err)
		}

		for _, key := range []string{`"garage"`, `"cause"`, `"causes"`} {
			if strings.Contains(string(data), key) {
				t.Errorf("sidebar %s holds %s, which only the publish sets", data, key)
			}
		}
	}
}

func TestCausesFeatureBySender(t *testing.T) {
	t.Parallel()

	const gb = int64(1) << 30

	b := &Board{
		man:      testMan,
		Checks:   []web.CheckRow{{Name: "work-net", State: "down", Since: 5}},
		Features: []web.FeatureRow{{Name: "gitlab", Holder: "work-net"}},
		Disk:     []web.DiskClass{{Name: "lanes", Bytes: 6 * gb, Budget: 5 * gb}},
		jobs:     testJobs(),
		Jobs:     map[string]*JobState{dispatch.JobSessionUpkeep: {Error: "boom"}},
		Problems: map[string]*Problem{"check:other": {Text: "o"}, "misc": {Text: "m"}},
		Actions:  map[string]Action{"stop": {State: ActionFailed, Cmd: "session-stop"}},

		BusFailures:  []BusFailure{{Table: "delivery", ID: 7, What: "delivery 7 to keeper"}},
		PublishError: "push failed",
	}

	byKind := map[string]string{}
	for _, c := range causesOf(b, jobRows(b)) {
		byKind[c.Kind+":"+c.What] = c.Feature
	}

	want := map[string]string{
		"check:check work-net":          testMan.OwnerOfCheck("work-net"),
		"disk:lanes":                    testMan.OwnerOfPage("disk"),
		"delivery:delivery 7 to keeper": "bus",
		"problem:check:other":           "errors",
		"problem:misc":                  "errors",
		"publish:publish":               testMan.OwnerOfJob("publish"),
		"action:session-stop stop":      "errors",
		"job:Sessions":                  "sessions",
	}

	if !reflect.DeepEqual(byKind, want) {
		t.Errorf("features %v, want %v", byKind, want)
	}

	if want["check:check work-net"] != "work-net" {
		t.Errorf("check work-net is owned by %q, want %q, not a feature it holds", want["check:check work-net"], "work-net")
	}
}

func TestCausesJobRefreshFix(t *testing.T) {
	t.Parallel()

	b := &Board{man: testMan, jobs: testJobs(), Jobs: map[string]*JobState{dispatch.JobSessionUpkeep: {Error: "boom"}}}

	got := causesOf(b, jobRows(b))
	if len(got) != 1 || got[0].Fix != (web.CauseFix{Kind: fixRefresh, Name: dispatch.JobSessionUpkeep}) {
		t.Fatalf("causes %+v, want the sessions job with fix refresh", got)
	}

	if fix := refreshFix(&web.Job{Name: "web", NoRefresh: true}); fix != (web.CauseFix{Kind: fixNone}) {
		t.Errorf("a NoRefresh job has fix %+v, want none", fix)
	}
}

func TestFailureCausesRepeatedTimeout(t *testing.T) {
	t.Parallel()

	fault := JobFault{Job: "keeper/check", Label: "check", Owner: "keeper", Every: "1h", Why: "timeout: killed at its timeout", At: 90}

	b := &Board{man: testMan, JobFaults: []JobFault{fault}}

	got := failureCauses(b, nil, map[string]bool{})
	if len(got) != 1 || got[0].key != "job:keeper/check" || got[0].cause.Journal != "job:keeper/check" ||
		got[0].cause.Fix != (web.CauseFix{Kind: fixRefresh, Name: "keeper/check"}) || got[0].cause.Since != 90 {
		t.Fatalf("failure causes %+v, want job:keeper/check with a refresh fix", got)
	}

	if keys := journalKeys(journaledCauses(b, nil)); !reflect.DeepEqual(keys, []string{"job:keeper/check"}) {
		t.Errorf("journaled %v, want [job:keeper/check]", keys)
	}

	b.Problems = map[string]*Problem{"job:keeper/check": {Text: "job keeper/check: launch"}}
	if got := failureCauses(b, nil, map[string]bool{}); len(got) != 0 {
		t.Errorf("a job with a problem has causes %+v, want none here", got)
	}

	b = &Board{man: testMan}
	if got := failureCauses(b, nil, map[string]bool{}); len(got) != 0 {
		t.Errorf("no faults give causes %+v", got)
	}
}

func TestPlaybookMakeDiskRow(t *testing.T) {
	t.Parallel()

	b := &Board{man: testMan, Disk: []web.DiskClass{{Name: "make", Bytes: 3300 << 20, Budget: 2 << 30}}}

	got := diskCauses(b)
	if len(got) != 1 || got[0].What != "make" || got[0].Fix.Kind != fixPanel || got[0].Fix.Name != causeDisk ||
		!strings.Contains(got[0].Fix.How, "a copy goes when its build ends") {
		t.Errorf("make disk row %+v, want the shipped how and the disk panel fix", got)
	}
}

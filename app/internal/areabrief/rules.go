package areabrief

import (
	"cmp"
	_ "embed"
	"fmt"
	"slices"
	"strings"

	"patrol/internal/agents"
	"patrol/internal/area"
	"patrol/internal/bus"
	"patrol/internal/expert"
	"patrol/internal/features"
	"patrol/internal/flow"
	"patrol/internal/instruction"
	"patrol/internal/roles"
	"patrol/internal/tracker"
)

const (
	AreaRules = "Read-only but for your own folder, named below: read files, run read-only commands and search the web; " +
		"never edit anything else, commit, build or start a server; " + PlainRule + AskRule +
		"patrol carries out what you answer.\n"
	// PlainRule lets a role without Edit and Write append its notes by redirect.
	PlainRule = expert.PlainRule + ", and a redirect only to write a folder you own, by absolute path; " +
		expert.IssueShowRule + " "
	AskRule = "A question outside what you know may go to `scripts/patrol ask AGENT [--issue ID] 'QUESTION'`, the sage or " +
		"another agent from `scripts/patrol area list`, the question one quoted argument without a backtick or `$`, run alone with the Bash " +
		"timeout at 600000. "
	// DesignerRules is AreaRules for the designer: Bash for inspection, no web search, no ask.
	DesignerRules = "Read-only but for your own folder, named below: read files and inspect with Bash, " +
		"no web search; never edit anything else, commit, build or start a server. patrol carries out what you answer.\n"
	FindingHead  = "File only what passes three checks. Evidence: " + expert.Evidence + ". Overlap: no open issue below "
	FindingFind  = "or from `scripts/patrol issue find WORD…` "
	refusalsRule = " For an issue about gate refusals, put their `scripts/patrol audit` ids in `refusals` and never copy " +
		"or shorten the commands in `body`: patrol attaches them."
	AutomationRule = "- Repeated work: when you do the same manual reading or reaction again, or patrol could do it in code, " +
		"file an `issues` entry for the code patrol should have (a rule in `app/internal/dashboard/verdicts.go`, a patrol " +
		"command, a cheaper query), and in a deep pass a job for a check patrol can run; name what it replaces and how often.\n"
	instructionsHead = "- `instructions`: `target` one of the ids below, `text` one or two lines, `detail` optional, `repos` the " +
		"paths under REPOS the target names (see its `repos`); it waits for the user's approval. A target outside this list is " +
		"another agent's: send that agent a message, and a step leaves it in `notes`.\n"
	asksHead = "Keep in your `notes.md` what you need to remember. A fix describable in code is an issue; an entry of `asks` is " +
		"an action of the user, or a decision only the user can make on which your next step waits, never what code, docs, " +
		"the user's earlier words or another agent answers: `text` what and why in your session's language, `command` the " +
		"exact command, `dir` where it runs from, `waits` the ids of the issues that cannot go on until the answer, not every " +
		"issue the text mentions; one that repeats an open ask of yours is refused; to replace an open ask of yours, set " +
		"`replaces` to its id from \"Your open asks\" and patrol closes the old one. A decision has no `command` and carries " +
		"2 to 4 `options`, each a lower-case `key` (`take-a`, never `A`) and a `label`, and `pick`, the key you recommend; you " +
		"hold one open decision ask, so join a new question into it with `replaces`. A decision about a landed change sets " +
		"`landed`, its issue id, and `url`, the page to look at. Notes or a plan that leave something until the user has seen " +
		"or decided it come with that ask in the same run, or, when an issue must land first, a subscription of your own " +
		"whose run files it: `item` that issue, `kind` `item.state`, `match` `to` `[\"landed\", \"wontfix\"]` (patrol's " +
		"\"settled\" message of an issue outside a plan starts no run). An ask about how the page looks sets `look` " +
		"and carries `shots` (paths in your run's dir) or the `url` of a page you keep up until the answer, else patrol " +
		"refuses it: check it yourself"
	asksTail = ". When a message says an ask or issue of yours settled, update " +
		"`notes.md`, verify the result yourself where needed and file a new ask if it is not done.\n"
	AsksRule = asksHead + " or `patrol ask designer`" + asksTail + CheckRule
	// designerAsksRule is AsksRule without the commands the designer's row lacks.
	designerAsksRule = asksHead + asksTail + checkBody + ".\n"
	CheckRule        = checkBody + "; read patrol.db facts with `scripts/patrol record`.\n"
	checkBody        = "- `checks`: a message naming a check of an issue is answered here, its `replies` entry `closed` with `text` " +
		"`see checks`: run its command yourself, " +
		"read-only, then give its `id`, `result` `passed` or `failed` (`title` and `body` of the follow-up issue to file), `later` " +
		"with `at` (RFC3339) when it is too early to run (a window still open, a delay not reached): the check stays open and patrol " +
		"messages you about it at `at`, so file no subscription of your own, or `user` only when the check is the user's by nature " +
		"(it needs the page, the sidebar, a click, a device or the user's credential) and not for lack of access; `text` what you ran " +
		"and saw; a `user` result asks the user with that text. On a lack of access (patrol.db, a gate refusal, a missing command) file an " +
		"issue for that access as your run allows and answer `later` with an `at`, so the check stays open"
	resultRule = "- `result`: `findings` when you return any of these, else `clean`; `report` one line on what you checked and found.\n"
	jobRules   = "- `jobs`: a check worth running unattended every %s: `name` in lowercase and dashes, `why`, `script` a " +
		"zsh script for `%s/NAME` that starts with `cd ${0:A:h:h:h:h}`, exits 0 when all is well and else prints the facts " +
		"on stdout and exits 1. It lands as an issue the user reviews.\n"
	sendRules = "- `messages`: a message to another agent: `to` an agent (%s) or a task `KEY` for its planner, which reads it at " +
		"its next start, `text` what it needs; at most %d per run, none to yourself. Step agents take instructions, not " +
		"messages; a reply to a message stays in `replies`.\n"
	// RenovatorRules is AreaRules for the renovator, which also writes docs and takes no redirect.
	RenovatorRules = "Read-only but for your own folder and the docs, both named below: never edit anything else, commit, " +
		"build or start a server; " + expert.PlainRule + ", and no redirect; " + expert.IssueShowRule + " " + AskRule +
		"patrol carries out what you answer.\n"
	subscribeRules = "- `subscribe`: a message you ask of yourself: `text` what to do then, and either a filter of journal events " +
		"(`kind`, a name or `prefix.*`, never `say*` or `timer`; `item`, `task`, `match` payload keys with the string values, " +
		"any of which the event may have) with `delay`, a Go duration like `24h`, after the event, or `at`, a future " +
		"RFC 3339 time, with no filter. It closes after its first message; `standing: true` keeps it open for every " +
		"event, one message for a repeated event, and never on a time subscription. `expires`, a future RFC 3339 time, " +
		"closes it unfired. Events you caused yourself never reach it.\n" +
		"- `unsubscribe`: ids of your open subscriptions below to close before they fire; only your own.\n"
	DiffStatMax  = 4000
	NotesMax     = 12000
	NotesSide    = NotesMax / 2 // each end of a longer notes.md
	NotesCompact = "Before you answer, read the whole file and rewrite it within the limit: keep standing rules and open " +
		"items, merge or drop settled ones; patrol commits it after each run, so earlier text stays in the `_work` git " +
		"history.\n"
	reportMax = 2000
)

// ReplyFormat tells what a reply to each kind of message holds; patrol refuses one that does not fit.
func ReplyFormat() string {
	return "`replies` takes one entry per message, keyed by its number (`100` for `Q100`), with a `verdict`. " +
		"A message that expects an answer takes `answered` (`text` the reply, in the message's language, a multi-line reply allowed, " +
		"no retelling of the question), `refused` (`text` why you do not act on it), `forwarded` (`to` an agent with the area role " +
		"other than you, `text` what you add) or `closed` (`text` why nothing is owed); " +
		"one with `options` takes `answered` with `answer.option`, one of those keys (`answer.text` too when it allows free text), " +
		"and its `text` is optional; a message that expects an ack takes only `read` (`text` empty: handled). " +
		"An entry may also carry these blocks:\n" + bus.ReplyBrief() + "\n" +
		"Every message needs an entry; one left without comes back to your next run once, then fails."
}

func MessageAnswer() string {
	return "Reply to the messages below from what you know of your zone and what you read now; " + ReplyFormat() + " `report` one line."
}

func MessageRules() string { return QuietMessage(AsksRule) }

// QuietMessage is the rules of a message run that files only its plans' items, closed by asks.
func QuietMessage(asks string) string {
	return MessageAnswer() + messageFiles() + "\n" + asks
}

func messageFiles() string {
	return " A message run files no instruction or job, and in `issues` only ready items of your own plans, each also with " +
		issueKind() + " and `title` one imperative line; patrol refuses any other."
}

func RenovatorMessage() string {
	return MessageAnswer() + messageFiles() + " File with no `approve` the items these messages add or unblock, and update the " +
		"plans to what was said.\n" + AsksRule
}

func MechanicMessage() string {
	return MessageAnswer() + " Give each error its own entry in `replies`, its `text` the verdict: why it is no failure, or a " +
		"bug filed in `issues` (" + issueKind() + ", `title` one imperative line, `body` what happened, where it shows with " +
		"`path:line` and what done looks like, in your session's language; the event is the evidence), or an action only the " +
		"user can take, in `asks`. File nothing an open issue from `scripts/patrol issue find WORD…` covers. Go rules in " +
		"`app/internal/dashboard/verdicts.go` already answer a failed job, a delivery out of attempts and a down check; " +
		"never edit them, and file an issue proposing a rule for a kind you keep seeing. For an issue about gate refusals, " +
		"put their `scripts/patrol audit` ids in `refusals` and never copy the commands in `body`: patrol attaches them.\n" + AsksRule
}

// RenovatorDeep is the renovator's finding rules.
func RenovatorDeep(man *features.Manifest) string {
	return "Write each idea into a plan, then file its new items by the plan rules, each also with " + issueKind() +
		" and `title` one imperative line. A filed issue goes to work after its groom without the user's approval, so file it " +
		"with no `approve`; a real choice for the user goes into `asks`. File nothing an open issue below covers.\n" +
		SettingsRule(man, agents.RulesRenovator) + AsksRule +
		"- `result`: `findings` when you return any of these, else `clean`; `report` one line on what you checked and filed.\n"
}

// issueKind names the required `kind` of an `issues` entry and its values.
func issueKind() string {
	all := tracker.Categories()
	names := make([]string, len(all))

	for i, c := range all {
		names[i] = "`" + string(c) + "`"
	}

	return "`kind` (required, one of " + strings.Join(names, ", ") + ")"
}

func findingTail() string {
	return "covers it; if one does, say so in `report`. Scope: one issue per file or code path.\n" + issuesRule()
}

func issuesRule() string {
	return "- `issues`: a change to this repo; " + issueKind() + ", `title` one imperative line, `body` what happened, where " +
		"it shows with `path:line`, and what done looks like, both in your session's language; `level` its queue level only " +
		"as an instruction you read says, else leave it: the steward sets or changes it."
}

// LeaderIssuesRule is the `issues` rule of a leader's chat, whose LeaderRules hold no finding rules.
func LeaderIssuesRule() string {
	return issuesRule() + refusalsRule + "\n"
}

// InstructionRules is the instructions rule with a line per target of the agent, its id, `repos` and what it does; empty
// for an agent without a target.
func InstructionRules(targets []features.Target) string {
	if len(targets) == 0 {
		return ""
	}

	var b strings.Builder

	b.WriteString(instructionsHead)

	for i := range targets {
		fmt.Fprintf(&b, "  - `%s` (repos %s): %s\n", targets[i].ID, targets[i].Repos, targets[i].Does)
	}

	return b.String()
}

// Findings is the finding rules after head, the instructions rule only for an agent with targets to propose into.
func Findings(man *features.Manifest, head string, a *area.Area, targets []features.Target) string {
	rule := InstructionRules(targets)

	refusals, asks := refusalsRule, AsksRule
	if a.Rules == agents.RulesDesigner {
		refusals, asks = "", designerAsksRule
	}

	return head + findingTail() + refusals + "\n" + AutomationRule + rule + SettingsRule(man, a.Agent) + asks + resultRule
}

// settingsOwner takes the settings of the features without an Expert.
const settingsOwner = "treasurer"

// SettingsRule is the rule of the `settings` block with the keys and the marked switches of the agent's features, each
// with its doc; empty for an agent without one.
func SettingsRule(man *features.Manifest, agent string) string {
	var (
		docs     []string
		keys     = map[string][]string{}
		owns     = func(feature string) bool { return cmp.Or(man.ExpertOf(feature), settingsOwner) == agent }
		switches = slices.DeleteFunc(man.AdvisedSwitches(), func(s features.AdvisedSwitch) bool { return !owns(s.Feature) })
	)

	for _, k := range man.Settings() {
		if !owns(k.Feature) {
			continue
		}

		if keys[k.Doc] == nil {
			docs = append(docs, k.Doc)
		}

		keys[k.Doc] = append(keys[k.Doc], "`"+k.Key+"`")
	}

	if len(docs) == 0 && len(switches) == 0 {
		return ""
	}

	measure := "; measure with `scripts/patrol machine --since 24h` and `scripts/patrol checks wall`"
	if agent == agents.RulesDesigner {
		measure = " and take the figure from what you can read"
	}

	var b strings.Builder

	b.WriteString("- `settings`: better values of your features' `config.yml` settings, never an issue. Propose in one answer " +
		"all the changes your figures support, when the Mac is overloaded, checks or tasks are slow, or headroom is unused. " +
		"Compare `config.yml` with `config.example.yml`" + measure + ". `key` one of those below; `value` a number or " +
		"duration above 0, or `true` or `false`; `why`, `reading` (the command and its figure), `expect` (the gain) and " +
		"`risk`, one short line each; `read_after` a Go duration like `24h`. patrol writes the file and the user decides " +
		"each.\n")

	for _, d := range docs {
		fmt.Fprintf(&b, "  - %s: %s\n", strings.Join(keys[d], ", "), d)
	}

	for _, s := range switches {
		fmt.Fprintf(&b, "  - `%s`, a switch outside `config.yml`, `value` `%s`, set only by the user's own command: %s\n", s.Key,
			strings.Join(s.Values, "` or `"), s.Doc)
	}

	return b.String()
}

// AreaReader is the reader of an area run of kind run, over every repo.
func AreaReader(a *area.Area, run string) *instruction.Reader {
	return &instruction.Reader{Agent: a.Agent, Run: run, AllRepos: true}
}

// RuleSet is the rules, the finding rules and the message-run rules the agent's prompt opens with.
func RuleSet(man *features.Manifest, a *area.Area, targets []features.Target) (rules, finding, message string) {
	rules, finding, message = AreaRules, Findings(man, FindingHead+FindingFind, a, targets), MessageRules()

	switch a.Rules {
	case agents.RulesDesigner:
		rules, finding, message = DesignerRules, Findings(man, FindingHead, a, targets), QuietMessage(designerAsksRule)
	case agents.RulesRenovator:
		rules, finding, message = RenovatorRules, RenovatorDeep(man), RenovatorMessage()
	}

	if a.Agent == Mechanic {
		message = MechanicMessage()
	}

	return rules, finding, message
}

// docWritesLine names the doc files the agent writes itself, "" for none; patrol commits them after the run.
func docWritesLine(tb *roles.Table, agent string) string {
	files := tb.WritesOf(agent)
	if len(files) == 0 {
		return ""
	}

	return "You write `" + strings.Join(files, "`, `") + "` yourself; patrol commits it after the run. Any other doc " +
		"changes by a proposal, or `patrol area say OWNER`.\n"
}

// ExpertClause names the features the agent is expert of, "" when it is expert of none.
func ExpertClause(man *features.Manifest, agent string) string {
	list := man.ExpertFeatures(agent)
	if len(list) == 0 {
		return ""
	}

	return " Expert of " + strings.Join(list, ", ") + "."
}

// AreaGrants is the grant block of a run of a, its run output bounded by the area row; mayPropose says a has a target.
func AreaGrants(tb *roles.Table, a *area.Area, mayPropose bool) string {
	row := tb.For(a.Agent, roles.Area)
	row.Outputs = a.BoundOutputs(row.Outputs, mayPropose)

	return tb.Brief(row)
}

const (
	LeaderRules = "Read-only but for your own folder, named below: read files, run read-only commands; never edit anything " +
		"else, commit, build or start a server; " + PlainRule + AskRule +
		"patrol carries out what you answer.\n" +
		"- `actions`: per item, `item` its id: `retry` with `step` and `text` what the step should know, `close` with " +
		"`text` why it is wontfix, `comment` with `text` for the user and `reply` the comment id it answers, or `ask` with " +
		"`text` the question patrol puts to the sage, whose answer comes back as a message. An item patrol hands you with " +
		"a reason ending \"" + flow.AskSage + "\" takes `ask` or `close`: patrol turns any other action on it into an ask " +
		"until the sage has answered on it.\n" +
		"- `ask-off` with `instruction` its id, `text` why and `repo` for a repo instruction: asks the user to turn off an " +
		"instruction you read as marked [may ask off] once its work is done. It stays in your instructions, `off-asked`, " +
		"until the user decides; never ask it again.\n" +
		"- A request for an action of the user (a command, a deploy, a credential, a device, any action outside the item's " +
		"page buttons and open asks) is always an `asks` entry, never only a `comment`: its `text` names the item as `#ID` " +
		"and what you do after the answer. patrol refuses a `comment` without `reply` that holds a fenced code block.\n" +
		AsksRule
	stewardRules = "- A comment on an issue the lead kept the card of goes to the sage instead until the sage has " +
		"answered on it.\n" +
		"- `retry` takes `files`, the repo-relative files outside the plan its decision adds: required, `[]` for none, " +
		"on a `retry` `code` of a `code asks` issue; patrol refuses a `retry` `code` that adds a protected or risky one, " +
		"which goes to `plan` (or `groom` when no plan runs) with it in `files`, and that step is told to name it.\n" +
		"- `reject` with `item` an issue, `proposal` its id and `text` why: cancels a waiting proposal of that issue for its " +
		"worktree, and patrol removes its file from the branch without a code step. The user has no button for it: never " +
		"send them to one.\n" +
		"- `accept` with `item` an issue and `text` why: takes the issue as it stands, so review and design are no longer " +
		"required; the standing findings go to a child issue, the user taps Land, then the full checks run on the final " +
		"tree.\n" +
		"- `drop-dep` with `item` a waiting issue, `dep` its dep that is wontfix, merged, missing or closes a dep cycle, " +
		"and `text` why: " +
		"removes that dep from the issue's groom, which then waits only on its other deps or becomes groomed; an issue " +
		"without a groom loses it from its wait and returns to new for a groom when none is left. No `retry` is needed " +
		"after the last dep's drop: patrol takes the groomed issue itself and refuses a `retry` on it of any step " +
		"but `groom` and `triage`.\n" +
		"- `ask-user` with `item` an issue whose step asks, `text` the question and `options` each a `key`, the short answer " +
		"the step reads (`take-a`, never `A`), and a `label`, your pick marked in it: puts the question to the user, and " +
		"the answer reruns the step; patrol adds Drop. " +
		"A `comment` without `reply` on such an issue is refused.\n" +
		"- `level` with `item` an open issue, `level` its new queue level and `text` why: raises or lowers it, breakage " +
		"included; patrol refuses it on a level the user set. Set a level only as your instructions say; with none that " +
		"does, leave it.\n" +
		"- `merge` with `item` the issue to close, `into` the first of its group and `text` the theme: merges one small " +
		"groomed untaken issue into another, which holds 4 at most; patrol refuses a pair no group could hold.\n"
)

func AnswerRules() string { return "- " + ReplyFormat() + " `report` one line.\n" }

// stewardCall is the steward's On call and Deep pass sections, which its triage step does not load.
//
//go:embed steward.md
var stewardCall string

const (
	uncheckedRunHead = "Landed issues you have not checked. Put into `landed_checked` each id whose lines this run checked; " +
		"the others come back on the next pass:\n"
	uncheckedChatHead = "Landed issues you have not checked:\n"
)

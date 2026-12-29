package contract

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
)

const (
	keyType     = "type"
	keyCheck    = "check"
	keyCause    = "cause"
	keyRepo     = "repo"
	keyTarget   = "target"
	keyPath     = "path"
	keyResult   = "result"
	keyReport   = "report"
	keyAskOff   = "ask_off"
	keyNotes    = "patrol_notes"
	keyReason   = "reason"
	keyText     = "text"
	keyMinimum  = "minimum"
	keyTo       = "to"
	typeBoolean = "boolean"
	typeInteger = "integer"
	typeString  = "string"
)

// PathPattern is the schema pattern of a plan or fix row's path: no `*`, `?` or trailing slash.
const PathPattern = `^[^*?]*[^*?/]$`

// PathDescription says what PathPattern and the folder check ask of a row's path.
const PathDescription = "One file, never a folder or a glob; a removed folder lists each of its files."

// UnrunNoCI is the cause of an `unrun` entry that goes into the review report and files no issue.
const UnrunNoCI = "no MR CI job runs it"

// MaxInstructionText is the most characters (Unicode code points) of an instruction's text.
const MaxInstructionText = 500

type obj = map[string]any

func str() obj { return obj{keyType: typeString} }

func strs() obj { return list(str()) }

func list(item obj) obj { return obj{keyType: "array", "items": item} }

// object requires every property but the optional ones.
func object(props obj, optional ...string) obj {
	required := slices.DeleteFunc(slices.Sorted(maps.Keys(props)), func(k string) bool { return slices.Contains(optional, k) })

	return obj{keyType: "object", "required": required, "properties": props}
}

func enum[T ~string](v ...T) obj { return obj{"enum": v} }

// Schema is the JSON schema of a reviewer's answer in a mode; targets are those the reviewer may propose into, none:
// no instructions.
func Schema(mode Mode, targets []string) string {
	checks := enum(Checks(mode)...)

	const keyLine, keyFix, keyShot, keyRouted, keyInstruction = "line", "fix", "shot", "routed", "instruction"

	finding := obj{
		keyCheck: checks, "severity": enum(severities(mode)...), keyPath: str(), keyLine: obj{keyType: typeInteger},
		keyText: str(), keyFix: str(), "confidence": obj{keyType: typeInteger, keyMinimum: 0, "maximum": maxConfidence},
		"verified": obj{keyType: typeBoolean}, keyShot: str(),
	}
	optional := []string{keyPath, keyLine, keyFix, keyShot}

	if mode == ModePart {
		finding[keyRouted], finding[keyInstruction] = str(), obj{keyType: typeInteger}

		optional = append(optional, keyRouted, keyInstruction)
	}

	props := obj{
		keyResult:  enum(VerdictApprove, VerdictNeedWork),
		keyReport:  str(),
		"ok":       list(object(obj{keyCheck: checks, "read": str()})),
		"findings": list(object(finding, optional...)),
	}

	extra := obj{keyAskOff: AskOffSchema(), keyNotes: NotesSchema()}

	if mode == ModeIssue || mode == ModePart || mode == ModeDesign {
		extra["handoff"] = HandoffSchema()
	}

	if (mode == ModePart || mode == ModeMR) && len(targets) > 0 {
		extra["instructions"] = InstructionsSchema(targets)
	}

	switch mode {
	case ModeIssue, ModePart:
		extra["removed"] = strs()
		extra["unrun"] = unrunSchema()
	case ModeMR:
		unrun := unrunSchema()
		unrun["description"] = "Only a check no MR CI job runs belongs here, with the cause `" + UnrunNoCI + "`."
		extra["unrun"] = unrun
	case ModeDesign:
		extra["rules"], extra["shots"], extra["page_checks"] = strs(), strs(), PageChecksSchema()
	case ModeRefute:
	}

	maps.Copy(props, extra)

	raw, _ := json.Marshal(object(props, slices.Collect(maps.Keys(extra))...)) //nolint:errchkjson // literal

	return string(raw)
}

func unrunSchema() obj {
	return list(object(obj{keyRepo: str(), keyCheck: str(), keyCause: str()}))
}

// RefuteSchema is the JSON schema of a refute pass's answer: clean when it refuted every finding.
func RefuteSchema() string {
	raw, _ := json.Marshal(object(obj{ //nolint:errchkjson // literal
		keyResult: enum("clean", "findings"), keyReport: str(),
		"refuted": list(object(obj{"n": obj{keyType: typeInteger, keyMinimum: 1}, "reason": str()})),
		keyAskOff: AskOffSchema(), keyNotes: NotesSchema(),
	}, keyAskOff, keyNotes))

	return string(raw)
}

// AskOffSchema is the optional list of instructions to ask the user to turn off: id, reason and a repo instruction's repo.
func AskOffSchema() map[string]any {
	return list(object(obj{"instruction": obj{keyType: typeInteger}, keyReason: str(), keyRepo: str()}, keyRepo))
}

// InstructionsSchema is the optional list of instructions a step proposes: the target, one of targets, with the repos
// under REPOS it needs, the text and a detail.
func InstructionsSchema(targets []string) map[string]any {
	text := obj{keyType: typeString, "maxLength": MaxInstructionText}

	return list(object(obj{keyTarget: enum(targets...), "repos": strs(), keyText: text, "detail": str()}, "repos", "detail"))
}

// NotesSchema is the optional list of bugs in patrol itself a step met: a kind and a text.
func NotesSchema() map[string]any {
	return list(object(obj{"kind": enum("bug"), keyText: str()}))
}

// PageChecksSchema is the list of results of the card's page lines, one per line by its number.
func PageChecksSchema() map[string]any {
	return list(object(obj{"n": obj{keyType: typeInteger, keyMinimum: 1}, "saw": str(), "passed": obj{keyType: typeBoolean}}))
}

// HandoffSchema is the JSON schema of the optional handoff of a step's answer.
func HandoffSchema() map[string]any {
	return object(obj{"reads": strs(), "decisions": strs(), "state": str(), "left": strs()}, "reads", "decisions", "state", "left")
}

// ExpectSchema is the JSON schema of the optional gain an issue promises.
func ExpectSchema() map[string]any {
	return object(obj{"figure": str(), "from": str(), keyTo: str(), "days": obj{keyType: typeInteger, keyMinimum: 1}})
}

// PlanSchema is the JSON schema of a Plan.
func PlanSchema() map[string]any {
	path := func(pattern string) obj {
		return obj{keyType: typeString, "pattern": pattern, "description": PathDescription}
	}
	// a rename's target may be empty on any other row
	to := "^(" + strings.Trim(PathPattern, "^$") + ")?$"

	return object(obj{
		keyCause: str(),
		"files": list(object(obj{
			keyPath: path(PathPattern), "op": enum(ops()...), keyTo: path(to), "change": str(), "serves": str(),
		}, keyTo, "serves")),
		"signatures": strs(),
		"tests":      list(object(obj{"name": str(), "covers": str()})),
		"no_tests":   str(), "not_doing": strs(), "options": strs(), "design_checks": strs(),
	}, "signatures", "not_doing", "options", "design_checks")
}

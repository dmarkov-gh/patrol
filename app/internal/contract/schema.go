package contract

import (
	"encoding/json"
	"maps"
	"slices"
)

const (
	keyType     = "type"
	keyCheck    = "check"
	keyCause    = "cause"
	keyRepo     = "repo"
	keyPath     = "path"
	keyResult   = "result"
	keyReport   = "report"
	keyAskOff   = "ask_off"
	keyNotes    = "patrol_notes"
	keyReason   = "reason"
	keyText     = "text"
	keyMinimum  = "minimum"
	typeInteger = "integer"
	typeString  = "string"
)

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

// Schema is the JSON schema of a reviewer's answer in a mode.
func Schema(mode Mode) string {
	checks := enum(Checks(mode)...)

	props := obj{
		keyResult: enum(VerdictApprove, VerdictNeedWork),
		keyReport: str(),
		"ok":      list(object(obj{keyCheck: checks, "read": str()})),
		"findings": list(object(obj{
			keyCheck: checks, "severity": enum(severities(mode)...), keyPath: str(), "line": obj{keyType: typeInteger},
			keyText: str(), "fix": str(), "confidence": obj{keyType: typeInteger, keyMinimum: 0, "maximum": maxConfidence},
			"verified": obj{keyType: "boolean"}, "shot": str(),
		}, keyPath, "line", "fix", "shot")),
	}

	extra := obj{keyAskOff: AskOffSchema(), keyNotes: NotesSchema()}

	if mode == ModeIssue || mode == ModePart || mode == ModeDesign {
		extra["handoff"] = HandoffSchema()
	}

	if mode == ModePart || mode == ModeMR {
		extra["instructions"] = InstructionsSchema()
	}

	switch mode {
	case ModeIssue, ModePart:
		extra["removed"] = strs()
		extra["unrun"] = unrunSchema()
	case ModeMR:
		extra["unrun"] = unrunSchema()
	case ModeDesign:
		extra["rules"], extra["shots"] = strs(), strs()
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

// InstructionsSchema is the optional list of instructions a step proposes, each for one repo under REPOS.
func InstructionsSchema() map[string]any {
	text := obj{keyType: typeString, "maxLength": MaxInstructionText}

	return list(object(obj{keyRepo: str(), keyText: text, "detail": str()}, "detail"))
}

// NotesSchema is the optional list of bugs in patrol itself a step met: a kind and a text.
func NotesSchema() map[string]any {
	return list(object(obj{"kind": enum("bug"), keyText: str()}))
}

// HandoffSchema is the JSON schema of the optional handoff of a step's answer.
func HandoffSchema() map[string]any {
	return object(obj{"reads": strs(), "decisions": strs(), "state": str(), "left": strs()}, "reads", "decisions", "state", "left")
}

// PlanSchema is the JSON schema of a Plan.
func PlanSchema() map[string]any {
	return object(obj{
		keyCause: str(),
		"files": list(object(obj{
			keyPath: str(), "op": enum(ops()...), "to": str(), "change": str(), "serves": str(),
		}, "to", "serves")),
		"signatures": strs(),
		"tests":      list(object(obj{"name": str(), "covers": str()})),
		"no_tests":   str(), "not_doing": strs(), "options": strs(), "design_checks": strs(),
	}, "signatures", "not_doing", "options", "design_checks")
}

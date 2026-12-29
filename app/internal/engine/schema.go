package engine

import (
	"encoding/json"
	"maps"

	"patrol/internal/contract"
	"patrol/internal/tracker"
)

// JSON schema words and answer keys.
const (
	jType     = "type"
	jString   = "string"
	jArray    = "array"
	jObject   = "object"
	jInteger  = "integer"
	jBoolean  = "boolean"
	jEnum     = "enum"
	jItems    = "items"
	jRequired = "required"
	jProps    = "properties"
	jPattern  = "pattern"
	jDesc     = "description"

	keyResult   = "result"
	keyReport   = "report"
	keyIssue    = "issue"
	keyLevel    = "level"
	keyUnsure   = "unsure"
	keyApprove  = "approve"
	keyKind     = "kind"
	keyParts    = "parts"
	keyGroom    = "groom"
	keyRelated  = "related"
	keyWhy      = "why"
	keyAskOff   = "ask_off"
	keyNotes    = "patrol_notes"
	keyPath     = "path"
	keyChange   = "change"
	keyCause    = "cause"
	keyRemoved  = "removed"
	keyRules    = "rules"
	keyShots    = "shots"
	keyDoneWhen = "done_when"
	keyFix      = "fix"
	keySize     = "size"
	keyInto     = "into"
	keyTitle    = "title"
	keyBody     = "body"
	keyDeps     = "deps"
	keyVerified = "verified"
	keyPlan     = "plan"
	keySubject  = "subject"
	keyThread   = "thread"
	keyLog      = "log"
	keyCheck    = "check"
	keySent     = "sent"
	keyGot      = "got"
	keyVerdict  = "verdict"
	keyText     = "text"
	keyBy       = "by"
	keyName     = "name"
	keyCovers   = "covers"
	keyBind     = "bind"
	keyStepAsks = "step_asks"

	keyCardAfter = "card_after"
	keyAfter     = "after"
	keyBlocks    = "blocks"
	keyCommand   = "command"
	keyDir       = "dir"

	keyInstructions = "instructions"
	keyHandoff      = "handoff"
)

// noSchema is the schema of an answer that could not be encoded.
const noSchema = "{}"

type obj = map[string]any

func str() obj { return obj{jType: jString} }

func strs() obj { return obj{jType: jArray, jItems: str()} }

func object(required []string, props obj) obj {
	return obj{jType: jObject, jRequired: required, jProps: props}
}

func fixes() obj {
	file := obj{jType: jString, jPattern: contract.PathPattern, jDesc: contract.PathDescription}

	return obj{jType: jArray, jItems: object([]string{keyPath, keyChange}, obj{keyPath: file, keyChange: str()})}
}

// stepAsks is the checks and actions of the user, each bound to a step of an issue's flow; delay is a Go duration, `on`
// is the journal event an after:land or after:reload check waits for.
func stepAsks() obj {
	on := object([]string{keyKind}, obj{keyKind: str(), "match": obj{jType: jObject, "additionalProperties": strs()},
		"count": obj{jType: jInteger}})

	return obj{jType: jArray, jItems: object([]string{keyText, keyBind}, obj{
		keyText: str(), keyCommand: str(), keyDir: str(), "delay": str(), keyBind: obj{jEnum: tracker.Binds()}, "on": on,
		"look": obj{jType: jBoolean}, "url": str(), keyShots: strs(),
	})}
}

func ids() obj { return obj{jType: jArray, jItems: obj{jType: jInteger}} }

// parts are a split's issues, each a title, a body, deps and the extra fields.
func parts(extra obj) obj {
	props := obj{keyTitle: str(), keyBody: str(), keyDeps: ids(), keyAfter: ids(), keyBlocks: ids()}
	maps.Copy(props, extra)

	return obj{jType: jArray, jItems: object([]string{keyTitle, keyBody, keyDeps}, props)}
}

// doneLines are a groom's done_when lines, each with how it is checked.
func doneLines() obj {
	return obj{jType: jArray, jItems: object([]string{keyText, keyBy}, obj{
		keyText: str(), keyBy: obj{jEnum: []string{tracker.ByTest, tracker.ByPage, tracker.ByCode}}, "test": str(),
		"route": obj{jType: jString, jPattern: "^#/"}, "state": str(),
		"layout": obj{jEnum: []string{tracker.LayoutLookout, tracker.LayoutBridge}},
		"steps":  str(), "see": str(), "new": obj{jType: jBoolean},
	})}
}

// groomSchema is the lead's card of an issue.
func groomSchema() obj {
	return object([]string{keyCause, keyFix, keyDoneWhen, keySize}, obj{
		keyCause: str(), keyFix: fixes(), keyDoneWhen: doneLines(),
		keySize:    obj{jEnum: []string{tracker.SizeS, tracker.SizeM, tracker.SizeL}},
		"ui_major": obj{jType: jBoolean}, "mockup_only": obj{jType: jBoolean}, "redraw": obj{jType: jBoolean}, "asks": strs(),
		keyStepAsks: stepAsks(), "title": str(), "staffing": staffing(),
		"signatures": strs(), "tests": obj{jType: jArray, jItems: object([]string{keyName, keyCovers},
			obj{keyName: str(), keyCovers: str()})},
		"not_doing": strs(), "caused_by": str(), "missed_by": obj{jEnum: tracker.Misses()},
	})
}

// asides are the bugs and security holes outside its own work a step files as issues.
func asides() obj {
	return obj{jType: jArray, jItems: object([]string{keyKind, keyTitle, keyBody}, obj{
		keyKind: obj{jEnum: []string{"bug", "security"}}, keyTitle: str(), keyBody: str(),
	})}
}

func staffing() obj {
	models, efforts := obj{jEnum: tracker.Models()}, obj{jEnum: tracker.EffortLevels()}

	return obj{jType: jObject, jProps: obj{
		keyPlan: obj{jType: jBoolean}, tracker.RoleArchitect: models, tracker.RoleCoder: models,
		"review": obj{jEnum: append([]string{tracker.ReviewNone}, tracker.Models()...)},
		"effort": obj{jType: jObject, jProps: obj{tracker.RoleArchitect: efforts, tracker.RoleCoder: efforts,
			tracker.RoleReviewer: efforts}},
		"rounds": obj{jType: jInteger}, "design": obj{jEnum: []string{tracker.DesignNone, tracker.DesignCheck, tracker.DesignMockup}},
		"experts": strs(), "reload": obj{jType: jBoolean},
	}}
}

// levelSchema is a level of levels, any string for none.
func levelSchema(levels []string) obj {
	if len(levels) == 0 {
		return str()
	}

	return obj{jEnum: levels}
}

// fields are the answer fields a step returns beyond result and report.
func fields(step string) obj {
	switch step {
	case tracker.StepGroom:
		return obj{keyInto: obj{jType: jInteger}, keyDeps: ids(), keyVerified: ids(), keyApprove: approvals(),
			keyParts: parts(obj{keyGroom: groomSchema()}), keyGroom: groomSchema(), keyBlocks: ids(), "issues": asides(),
			keyUnsure: obj{jType: jBoolean}, "expect": contract.ExpectSchema()}
	case tracker.StepPlan:
		return obj{keyPlan: contract.PlanSchema()}
	case tracker.StepCode:
		return obj{keySubject: str(), "lines": strs(), "changed_note": str(), "unmet": strs(),
			"design_lines": strs(), keyRemoved: strs(), "needs": strs(),
			"extra_files": obj{jType: jArray, jItems: object([]string{keyPath, keyWhy}, obj{keyPath: str(), keyWhy: str()})},
			"user_action": object([]string{keyText}, obj{keyText: str(), keyCommand: str(), keyDir: str()})}
	case tracker.StepTest:
		return obj{keyLog: str(), "checks": obj{jType: jArray, jItems: object([]string{keyCheck, keySent, keyGot, keyVerdict},
			obj{keyCheck: str(), keySent: str(), keyGot: str(), keyVerdict: str()})}}
	case tracker.StepMockup:
		return obj{keyShots: strs(), keyRules: strs(), keyStepAsks: stepAsks()}
	case tracker.StepEdit, tracker.StepAnswerEdit:
		return obj{"texts": obj{jType: jArray, jItems: object([]string{"n", keyText},
			obj{"n": obj{jType: jInteger}, keyText: str(), keyFix: str()})}}
	case tracker.StepDraft:
		return obj{keySubject: str(), "description": str(), "gaps": strs(),
			"replies": obj{jType: jArray, jItems: object([]string{keyThread, keyBody}, obj{keyThread: str(), keyBody: str()})}}
	}

	return obj{}
}

// withStepAsks adds the optional step_asks to a review schema; a schema it cannot read stays as it is.
func withStepAsks(schema string) string {
	var s obj
	if json.Unmarshal([]byte(schema), &s) != nil {
		return schema
	}

	props, ok := s[jProps].(map[string]any)
	if !ok {
		return schema
	}

	props[keyStepAsks] = stepAsks()

	raw, err := json.Marshal(s)
	if err != nil {
		return schema
	}

	return string(raw)
}

// Schema is the JSON schema of the final answer of a step of an item of kind; targets are those the step's agent may
// propose instructions into, none: the answer has no instructions.
func Schema(kind tracker.Kind, step string, targets []string) string {
	if mode, ok := ReviewMode(kind, step); ok {
		if step == tracker.StepDesign {
			return withStepAsks(contract.Schema(mode, targets))
		}

		return contract.Schema(mode, targets)
	}

	if step == tracker.StepRefute {
		return contract.RefuteSchema()
	}

	props := fields(step)
	if kind == tracker.KindPart && step == tracker.StepCode && len(targets) > 0 {
		props[keyInstructions] = contract.InstructionsSchema(targets)
	}

	if kind == tracker.KindIssue && step == tracker.StepPlan {
		props[keyStepAsks] = stepAsks()
	}

	if kind == tracker.KindIssue && step == tracker.StepCode {
		props["page_checks"] = contract.PageChecksSchema()
	}

	if step == tracker.StepGroom || step == tracker.StepPlan || step == tracker.StepCode {
		props[keyHandoff] = contract.HandoffSchema()
	}

	props[keyResult] = obj{jEnum: Results(step)}
	props[keyReport] = str()
	props[keyAskOff] = contract.AskOffSchema()
	props[keyNotes] = contract.NotesSchema()

	raw, err := json.Marshal(object([]string{keyResult, keyReport}, props))
	if err != nil {
		return noSchema
	}

	return string(raw)
}

// TriagedSchema is a triage run's decisions on the new issues handed to it, each a triage answer with its issue; levels
// are the names a level takes, targets those the triaging agent may propose into.
func TriagedSchema(levels, targets []string) map[string]any {
	props := obj{
		keyIssue: obj{jType: jInteger}, keyResult: obj{jEnum: Results(tracker.StepTriage)}, keyReport: str(),
		keyInto: obj{jType: jInteger}, keyDeps: ids(), keyVerified: ids(), keyRelated: ids(), keyTitle: str(),
		keyLevel: levelSchema(levels), keyUnsure: obj{jType: jBoolean}, keyApprove: approvals(),
		keyCardAfter: ids(), keyParts: parts(obj{keyLevel: levelSchema(levels), keyCardAfter: ids()}),
	}

	if len(targets) > 0 {
		props[keyInstructions] = contract.InstructionsSchema(targets)
	}

	return obj{jType: jArray, jItems: object([]string{keyIssue, keyResult, keyReport}, props)}
}

// approvals are a step's approvals to add, each BIND:BY.
func approvals() obj {
	return obj{jType: jArray, jItems: obj{jType: jString, jPattern: "^(after:groom|before:[a-z]+):[a-z-]+$"}}
}

// LeveledSchema is a triage run's levels for the groomed issues.
func LeveledSchema(levels []string) map[string]any {
	return obj{jType: jArray, jItems: object([]string{keyIssue, keyLevel, keyWhy}, obj{
		keyIssue: obj{jType: jInteger}, keyLevel: levelSchema(levels), keyWhy: str(),
	})}
}

package area

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"unicode/utf8"

	"patrol/internal/bus"
	"patrol/internal/claude"
	"patrol/internal/contract"
	"patrol/internal/engine"
	"patrol/internal/features"
	"patrol/internal/leader"
	"patrol/internal/tracker"
)

// Renovator is the roadmap area's agent.
const Renovator = "renovator"

const (
	keyResult      = "result"
	keyText        = "text"
	keyTitle       = "title"
	keyAt          = "at"
	keyBody        = "body"
	keyItem        = "item"
	keyLevel       = "level"
	keyKind        = "kind"
	keyRepo        = "repo"
	keyInstruction = "instruction"
	keyTo          = "to"
	keyReplies     = "replies"
	keyTriage      = "triage"
	keyLevels      = "levels"
	keyVerdict     = "verdict"
	keyReport      = "report"
	keyAgent       = "agent"
	keyReason      = "reason"
	keyWhy         = "why"
	keyKey         = "key"
	keyName        = "name"
	keyLabel       = "label"
	keyCommand     = "command"
	keyDir         = "dir"
	keyExpect      = "expect"
	jNoExtra       = "additionalProperties"
	jMaxLength     = "maxLength"

	jType     = "type"
	jString   = "string"
	jObject   = "object"
	jID       = "id"
	jProps    = "properties"
	jRequired = "required"
	jItems    = "items"
	jEnum     = "enum"
	jArray    = "array"
	jInt      = "integer"
	jBool     = "boolean"
	jShots    = "shots"
)

// Unfit is a message that owes a reply and Why its run's output holds none that fits.
type Unfit struct {
	Message Message
	Why     error
}

// Schema is the JSON schema of an agent run's Output with the blocks outputs names; without actions the run may ask an
// instruction off. targets are the ids of the targets the agent proposes into, the enum of its instructions' `target`.
func Schema(agent string, outputs, targets []string, levels ...string) string {
	type m = map[string]any

	str := m{jType: jString}
	enum := func(v ...string) m { return m{jEnum: v} }
	object := func(props m, req ...string) m { return m{jType: jObject, jRequired: req, jProps: props} }
	strs := m{jType: jArray, jItems: str}
	list := func(props m, optional m) m {
		req := make([]string, 0, len(props))
		for k := range props {
			req = append(req, k)
		}

		slices.Sort(req)

		maps.Copy(props, optional)

		return m{jType: jArray, jItems: object(props, req...)}
	}

	level := str
	if len(levels) > 0 {
		level = enum(levels...)
	}

	out := m{
		keyResult: enum(ResClean, ResFindings, ResAnswer), keyReport: str, "answer": str,
		"checks": list(m{jID: m{jType: jInt}, keyResult: enum(CheckPassed, CheckFailed, CheckUser, CheckLater), keyText: str},
			m{keyAt: str, keyTitle: str, keyBody: str, keyCommand: str, keyDir: str}),
	}
	ints := m{jType: jArray, jItems: m{jType: jInt}}

	kinds := make([]string, 0, len(tracker.Categories()))
	for _, c := range tracker.Categories() {
		kinds = append(kinds, string(c))
	}

	blocks := m{
		features.OutputIssues: list(
			m{keyKind: enum(kinds...), keyTitle: str, keyBody: str},
			m{jShots: strs, keyItem: str, "after": strs, keyLevel: level, "approve": strs, "refusals": ints, keyExpect: contract.ExpectSchema()}),
		features.OutputAsks: list(m{keyText: str}, m{keyCommand: str, keyDir: str, "look": m{jType: jBool}, "url": str,
			jShots: strs, "waits": ints, "replaces": m{jType: jInt}, "options": list(m{keyKey: str, keyLabel: str}, nil),
			"pick": str, "landed": m{jType: jInt}}),
		features.OutputJobs:         list(m{keyName: str, keyWhy: str, "script": str}, nil),
		features.OutputMessages:     list(m{keyTo: str, keyText: str}, nil),
		features.OutputInstructions: contract.InstructionsSchema(targets),
		features.OutputSubscribe: list(m{keyText: str}, m{keyKind: str, keyItem: m{jType: jInt}, "task": str, "delay": str,
			keyAt: str, "expires": str, "match": m{jType: jObject, jNoExtra: strs}, "standing": m{jType: jBool}}),
		features.OutputBroken:        ints,
		features.OutputLandedChecked: ints,
		features.OutputDeep:          list(m{keyAgent: str, keyReason: str}, nil),
		features.OutputSettings: list(m{keyKey: str, "value": str, keyWhy: str, "reading": str, keyExpect: str, "risk": str,
			"read_after": str}, nil),
		features.OutputDeputyRechecked: list(m{keyItem: m{jType: jInt}, "right": m{jType: jBool}, "widened": m{jType: jBool}, keyWhy: str},
			m{keyTitle: str, keyBody: str, "add": strs, "drop": strs}),
		features.OutputFindingClasses: list(m{keyKey: str}, m{keyName: str, "refs": ints, keyTitle: str, keyBody: str, keyWhy: str}),
		features.OutputTasks: list(m{keyTitle: m{jType: jString, jMaxLength: contract.MaxInstructionText},
			keyWhy:     m{jType: jString, jMaxLength: contract.MaxInstructionText},
			"requests": m{jType: jArray, jItems: m{jType: jInt}, "minItems": 1}}, nil),
	}

	for name, block := range blocks {
		if slices.Contains(outputs, name) {
			out[name] = block
		}
	}

	if slices.Contains(outputs, features.OutputTriage) {
		out[keyTriage], out[keyLevels] = engine.TriagedSchema(levels, targets), engine.LeveledSchema(levels)
	}

	if slices.Contains(outputs, features.OutputSubscribe) {
		out["unsubscribe"] = ints
	}

	reply := bus.ReplySchema()
	reply[keyVerdict] = enum(bus.VerdictAnswered, bus.VerdictRefused, bus.VerdictForwarded, bus.VerdictClosed, bus.VerdictRead)
	reply[keyText], reply[keyTo] = str, str
	out[keyReplies] = m{jType: jObject, jNoExtra: object(reply, keyVerdict)}

	if slices.Contains(outputs, features.OutputActions) {
		out[features.OutputActions] = m{jType: jArray, jItems: actionSchema(agent, level)}
	} else {
		out["ask_off"] = list(m{keyInstruction: m{jType: jInt}, keyReason: str}, m{keyRepo: str})
	}

	raw, _ := json.Marshal(object(out, keyResult, keyReport)) //nolint:errchkjson // literal

	return string(raw)
}

// actionSchema is a leader's action: an item's steps it may rerun, and the foreman's own actions.
func actionSchema(agent string, level map[string]any) map[string]any {
	type m = map[string]any

	str, flag := m{jType: jString}, m{jType: jBool}
	do := []string{DoRetry, DoClose, DoComment, DoAsk, DoAskOff}
	steps := []string{tracker.StepTriage, tracker.StepGroom, tracker.StepPlan, tracker.StepMockup, tracker.StepCode,
		tracker.StepChecks, tracker.StepReview, tracker.StepDesign}
	props := m{keyItem: m{jType: jInt}, keyText: str, "reply": m{jType: jInt}, keyInstruction: m{jType: jInt}, keyRepo: str}

	switch agent {
	case leader.Foreman:
		do = append(do, DoThreads, DoHold, DoUnhold, DoRebase)
		steps = []string{tracker.StepPlan, tracker.StepCode, tracker.StepChecks, tracker.StepReview, tracker.StepTest,
			tracker.StepDraft, tracker.StepTeamReview}
		thread := m{jType: jObject, jRequired: []string{jID},
			jProps: m{jID: str, "fix": flag, "question": flag, "note": str}}
		props[DoThreads] = m{jType: jObject, jRequired: []string{DoThreads},
			jProps: m{DoThreads: m{jType: jArray, jItems: thread}}}
		props["task"] = str
	case leader.Inspector:
		steps = []string{tracker.StepReview, tracker.StepRefute}
	case leader.Steward:
		do = append(do, DoReject, DoAccept, DoDropDep, DoDep, DoAskUser, DoLevel, DoMerge)
		props["proposal"], props["dep"], props[keyLevel] = m{jType: jInt}, m{jType: jInt}, level
		props["into"] = m{jType: jInt}
		key, label := keyKey, keyLabel
		props["options"] = m{jType: jArray, jItems: m{jType: jObject, jRequired: []string{key, label},
			jProps: m{key: str, label: str}}}
		props["files"] = m{jType: jArray, jItems: str}
	}

	props["do"], props["step"] = m{jEnum: do}, m{jEnum: steps}

	return m{jType: jObject, jRequired: []string{"do", keyText}, jProps: props}
}

// ErrAnswer is an answer that does not fit its agent's schema.
var ErrAnswer = errors.New("answer refused")

// Check decodes raw as agent's answer with the blocks outputs names, against the schema a run of it gets: an unknown
// field, a block outside outputs, a missing `result` or `report` and a value outside an enum are refused by field.
func Check(agent string, outputs, targets []string, raw []byte, levels ...string) (Output, error) {
	var schema, value any

	_ = json.Unmarshal([]byte(Schema(agent, outputs, targets, levels...)), &schema)

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()

	if err := dec.Decode(&value); err != nil {
		return Output{}, fmt.Errorf("%w: not JSON: %w", ErrAnswer, err)
	}

	if err := fits("", schema, value); err != nil {
		return Output{}, fmt.Errorf("%w: %w", ErrAnswer, err)
	}

	var out Output

	strict := json.NewDecoder(bytes.NewReader(raw))
	strict.DisallowUnknownFields()

	if err := strict.Decode(&out); err != nil {
		return Output{}, fmt.Errorf("%w: %w", ErrAnswer, err)
	}

	return out, nil
}

// fits checks value at path against the schema node, the subset of JSON Schema that Schema writes.
func fits(path string, node, value any) error {
	s, _ := node.(map[string]any)
	where := cmp.Or(path, "the answer")

	if enum, ok := s[jEnum].([]any); ok && !slices.Contains(enum, value) {
		return fmt.Errorf("%s: %v is not one of %v", where, value, enum)
	}

	switch s[jType] {
	case jString:
		text, ok := value.(string)
		if !ok {
			return fmt.Errorf("%s: want a string", where)
		}

		if limit, has := s[jMaxLength].(float64); has && len([]rune(text)) > int(limit) {
			return fmt.Errorf("%s: over %d characters", where, int(limit))
		}
	case jInt:
		if n, ok := value.(json.Number); !ok || isFloat(n) {
			return fmt.Errorf("%s: want an integer", where)
		}
	case jBool:
		if _, ok := value.(bool); !ok {
			return fmt.Errorf("%s: want true or false", where)
		}
	case jArray:
		return fitsArray(path, where, s, value)
	case jObject:
		return fitsObject(path, where, s, value)
	}

	return nil
}

func isFloat(n json.Number) bool {
	_, err := n.Int64()

	return err != nil
}

func fitsArray(path, where string, s map[string]any, value any) error {
	list, ok := value.([]any)
	if !ok {
		return fmt.Errorf("%s: want a list", where)
	}

	for i, v := range list {
		if err := fits(fmt.Sprintf("%s[%d]", path, i), s[jItems], v); err != nil {
			return err
		}
	}

	return nil
}

func fitsObject(path, where string, s map[string]any, value any) error {
	obj, ok := value.(map[string]any)
	if !ok {
		return fmt.Errorf("%s: want an object", where)
	}

	required, _ := s[jRequired].([]any)
	for _, key := range required {
		if _, has := obj[key.(string)]; !has {
			return fmt.Errorf("%s: `%s` is missing", where, key)
		}
	}

	props, _ := s[jProps].(map[string]any)

	for _, key := range slices.Sorted(maps.Keys(obj)) {
		sub := strings.TrimPrefix(path+"."+key, ".")

		switch {
		case props[key] != nil:
			if err := fits(sub, props[key], obj[key]); err != nil {
				return err
			}
		case s[jNoExtra] != nil:
			if err := fits(sub, s[jNoExtra], obj[key]); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%s: `%s` is not a field of this answer", where, key)
		}
	}

	return nil
}

// Started is whether the log holds claude's init line.
func Started(log string) bool {
	data, err := os.ReadFile(log)

	return err == nil && bytes.Contains(data, []byte(`"type":"system"`))
}

// AuthFailed is whether the log holds a claude authentication error.
func AuthFailed(log string) bool {
	data, err := os.ReadFile(log)
	if err != nil {
		return false
	}

	markers := []string{"authentication_error", "Invalid API key", "Please run /login", "OAuth token has expired"}

	return slices.ContainsFunc(markers, func(m string) bool { return bytes.Contains(data, []byte(m)) })
}

const logTailMax = 200

// LogTail is the last non-empty line of the log cut to 200 bytes, empty when the log is empty or unreadable.
func LogTail(log string) string {
	data, err := os.ReadFile(log)
	if err != nil {
		return ""
	}

	for _, line := range slices.Backward(bytes.Split(data, []byte("\n"))) {
		if s := strings.TrimSpace(string(line)); s != "" {
			return s[:min(len(s), logTailMax)]
		}
	}

	return ""
}

const errorTextMax = 300

// lastLineResult is the log's last non-empty line when it is a result record.
func lastLineResult(log string) (claude.Record, bool) {
	data, err := os.ReadFile(log)
	if err != nil {
		return claude.Record{}, false
	}

	data = bytes.TrimSpace(data)
	r, ok := claude.ParseLine(data[bytes.LastIndexByte(data, '\n')+1:])

	return r, ok && r.Type == keyResult
}

// ResultReason describes the result record the log ends in: its subtype, is_error and error text; false when it ends in none.
func ResultReason(log string) (string, bool) {
	r, ok := lastLineResult(log)
	if !ok {
		return "", false
	}

	text := strings.Join(strings.Fields(r.ErrorText()), " ")
	if len(text) > errorTextMax {
		cut := errorTextMax
		for !utf8.RuneStart(text[cut]) {
			cut--
		}

		text = text[:cut]
	}

	return fmt.Sprintf("claude result %s, is_error %t: %s", r.Subtype, r.IsError, text), true
}

// APIFailed is whether the log ends in a result record of an API error.
func APIFailed(log string) bool {
	r, ok := lastLineResult(log)

	return ok && r.APIFailed()
}

// Result is what a run's log ends with: its Output and the tokens it took; false when it holds no answer.
func Result(log string) (Output, int, bool) {
	data, err := os.ReadFile(log)
	if err != nil {
		return Output{}, 0, false
	}

	_, r, ok := claude.LastResult(data)
	if !ok {
		return Output{}, 0, false
	}

	tokens := r.Usage.Spent()

	raw := []byte(r.Structured)
	if len(raw) == 0 || string(raw) == "null" {
		raw = fenced(r.Result)
	}

	var out Output
	if json.Unmarshal(raw, &out) != nil || out.Result == "" {
		return Output{}, tokens, false
	}

	return out, tokens, true
}

func fenced(text string) []byte {
	if i := strings.Index(text, "```"); i >= 0 {
		text = text[i+3:]
		if j := strings.LastIndex(text, "```"); j >= 0 {
			text = text[:j]
		}

		text = strings.TrimPrefix(strings.TrimSpace(text), "json")
	}

	return []byte(strings.TrimSpace(text))
}

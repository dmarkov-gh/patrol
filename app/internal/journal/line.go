package journal

import (
	"encoding/json"
	"strconv"
	"strings"
)

const lineMax = 80

// Line is the event as one short line for a terminal sidebar; a kind it does not know reads as its text or its words.
func Line(e *Event) string {
	line := Text(e)
	if r := []rune(line); len(r) > lineMax {
		return string(r[:lineMax-1]) + "…"
	}

	return line
}

// Text is the event's wording on one line, uncapped.
func Text(e *Event) string { return strings.Join(strings.Fields(lineOf(e)), " ") }

func lineOf(e *Event) string {
	switch e.Kind {
	case SessionBusy:
		return "working"
	case SessionIdle:
		return "idle"
	case SessionRunning:
		return "started"
	case SessionEnded:
		return "ended"
	case CallAllowed, CallPassed:
		return "› " + e.Text
	case CallDenied:
		return "✕ " + e.Text
	case CallAnswered:
		return "‹ " + e.Text
	case Say:
		return e.Actor + " → " + e.Session + ": " + e.Text
	}

	return payloadLine(e)
}

// payloadLine is the line of a kind told by its payload, else its text, else its words.
func payloadLine(e *Event) string {
	var p map[string]any

	_ = json.Unmarshal(e.Payload, &p)

	word := func(k string) string {
		s, _ := p[k].(string)

		return s
	}

	switch {
	case e.Kind == "item.state":
		return "#" + strconv.FormatInt(e.Item, 10) + " " + word("from") + " → " + word("to")
	case e.Text != "":
		return e.Text
	default:
		return strings.ReplaceAll(e.Kind, ".", " ")
	}
}

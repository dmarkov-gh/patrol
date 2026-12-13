package pins

import (
	"cmp"
	"fmt"
	"strings"

	"patrol/sdk"
	"patrol/sdk/area"
	"patrol/sdk/session"
)

const (
	stateReady   = "ready"
	stateDown    = "down"
	stateWorking = "working"

	// areaRun is the first word of an area run's session name, `area:AGENT:RUN`.
	areaRun      = "area"
	areaRunParts = 3
)

// memberBody is a member's critter and nick, the work it does now, then its role and section.
func memberBody(a *area.Agent, sessions []session.Session) sdk.PinBody {
	body := sdk.PinBody{Head: sdk.PinHead{Title: cmp.Or(a.Nick, a.Name)},
		Parts: []sdk.PinPart{sdk.PinCritter(a.Kind, cmp.Or(a.Tool, a.Name))}}

	if state := workOf(a.Name, sessions); state != "" {
		body.Parts = append(body.Parts, sdk.PinLine(sdk.PinSpan{Text: state, Tone: sdk.ToneWork}))
	}

	body.Parts = append(body.Parts, sdk.PinText(a.Name+" · "+sectionOf(a)))

	return body
}

// workOf is `working · KEY` of the member's first running session, "" while it has none.
func workOf(member string, sessions []session.Session) string {
	for i := range sessions {
		s := &sessions[i]
		if s.State != session.StateRunning {
			continue
		}

		item, role, step := sdk.StepOf(s.Name)

		parts := strings.Split(s.Name, ":")
		if len(parts) == areaRunParts && parts[0] == areaRun {
			role = parts[1]
		}

		if role != member && string(s.Kind) != member {
			continue
		}

		switch {
		case s.Task != "":
			return stateWorking + " · " + s.Task
		case step:
			return fmt.Sprintf("%s · #%d", stateWorking, item)
		}

		return stateWorking
	}

	return ""
}

// sectionOf is the title of the Team section that lists the agent.
func sectionOf(a *area.Agent) string {
	titles := map[string]string{"you": "You", pagePatrol: "Patrol", pageTasks: "Tasks", pageReviews: "Reviews", "rollouts": "Deploys",
		"leaders": "Leaders", "areas": "Area agents", "steward": "Issues"}

	return cmp.Or(titles[a.Department], a.Department)
}

// featureBody is a feature's name and state word.
func featureBody(name string, ready bool) sdk.PinBody {
	state, tone := stateDown, sdk.ToneFail
	if ready {
		state, tone = stateReady, sdk.ToneDone
	}

	return sdk.PinBody{Tone: tone, Head: sdk.PinHead{Title: name}, Parts: []sdk.PinPart{sdk.PinLine(sdk.PinSpan{Text: state, Tone: tone})}}
}

// pageBody is a page's icon and title.
func pageBody(title string) sdk.PinBody {
	return sdk.PinBody{Head: sdk.PinHead{Icon: sdk.IconFileText, Title: title}}
}

// recordBody is a record's ref, title and state.
func recordBody(table, id, state string) sdk.PinBody {
	body := sdk.PinBody{Head: sdk.PinHead{Title: table}, Parts: []sdk.PinPart{sdk.PinRecordLink(table, id, state)}}

	if state != "" {
		body.Parts = append(body.Parts, sdk.PinText(state))
	}

	return body
}

// failBody is the pin of a build that failed with why.
func failBody(why string) sdk.PinBody {
	return sdk.PinBody{Tone: sdk.ToneFail, Parts: []sdk.PinPart{sdk.PinFail(why)}}
}

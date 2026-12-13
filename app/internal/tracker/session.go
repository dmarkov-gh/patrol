package tracker

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const (
	stepSession = "item"
	stepParts   = 4
)

const (
	// NoTaskPrefix starts the key of a card without a Jira issue.
	NoTaskPrefix = "NOTASK-"
	// JiraKey matches a Jira issue key, without a group.
	JiraKey = `[A-Z][A-Z0-9]+-\d+`
	// TaskKey matches a task key in one group.
	TaskKey = `(` + JiraKey + `|` + NoTaskPrefix + `[a-z0-9-]+)`
)

// The kinds of a session name.
const (
	SessionStep         = "step"
	SessionPlanner      = "planner"
	SessionResearchChat = "research-chat"
	SessionAgentChat    = "agent-chat"
	SessionReviewChat   = "review-chat"
	SessionChat         = "chat"
	SessionRollout      = "rollout"
	SessionAsk          = "ask"
	SessionArea         = "area"
)

const (
	chatPrefix       = "chat-"
	agentChatPrefix  = "chat-agent-"
	reviewChatPrefix = "chat-review-"
	rolloutPrefix    = "rollout:"
	askPrefix        = "ask:"
	areaPrefix       = "area:"
)

var sessionKey = regexp.MustCompile(`^` + TaskKey + `$`)

// Session is a parsed session name: Item, Role and Step of a step; Agent of an agent chat, ask or area run; Key of a
// planner or research chat.
type Session struct {
	Kind  string
	Item  int64
	Role  string
	Step  int64
	Agent string
	Key   string
	Name  string
}

// ParseSession is the one parser of session names `item:ID:ROLE:N`, `KEY`, `chat-KEY`, `chat-agent-NAME`,
// `chat-review-ID`, `chat-…`, `rollout:…`, `ask:AGENT[:N]` and `area:AGENT[:N]`; false for any other name.
func ParseSession(name string) (Session, bool) {
	s := Session{Name: name}

	if strings.HasPrefix(name, stepSession+":") {
		n, ok := ParseStepSession(name)
		if !ok {
			return Session{}, false
		}

		s.Kind, s.Item, s.Role, s.Step = SessionStep, n.Item, n.Role, n.Step

		return s, true
	}

	if chat, ok := strings.CutPrefix(name, chatPrefix); ok {
		parseChat(&s, chat)

		return s, true
	}

	for _, p := range []struct{ prefix, kind string }{{askPrefix, SessionAsk}, {areaPrefix, SessionArea}} {
		if rest, ok := strings.CutPrefix(name, p.prefix); ok {
			s.Kind = p.kind
			s.Agent, _, _ = strings.Cut(rest, ":")

			return s, true
		}
	}

	switch {
	case strings.HasPrefix(name, rolloutPrefix):
		s.Kind = SessionRollout
	case sessionKey.MatchString(name):
		s.Kind, s.Key = SessionPlanner, name
	default:
		return Session{}, false
	}

	return s, true
}

// parseChat classifies the rest of a `chat-…` name.
func parseChat(s *Session, rest string) {
	switch agent, isAgent := strings.CutPrefix(s.Name, agentChatPrefix); {
	case isAgent && agent != "":
		s.Kind, s.Agent = SessionAgentChat, agent
	case isReviewChat(s.Name):
		s.Kind = SessionReviewChat
	case sessionKey.MatchString(rest):
		s.Kind, s.Key = SessionResearchChat, rest
	default:
		s.Kind = SessionChat
	}
}

func isReviewChat(name string) bool {
	id, ok := strings.CutPrefix(name, reviewChatPrefix)

	return ok && id != "" && strings.Trim(id, "0123456789") == ""
}

// StepName is a step's session name `item:ID:ROLE:N`, N its step id.
type StepName struct {
	Item int64
	Role string
	Step int64
}

func StepSession(item int64, role string, step int64) string {
	return fmt.Sprintf("%s:%d:%s:%d", stepSession, item, role, step)
}

// ParseStepSession splits a step session name; false for any other name.
func ParseStepSession(name string) (StepName, bool) {
	parts := strings.Split(name, ":")
	if len(parts) != stepParts || parts[0] != stepSession || parts[2] == "" {
		return StepName{}, false
	}

	item, ok := positive(parts[1])
	step, ok2 := positive(parts[3])

	return StepName{Item: item, Role: parts[2], Step: step}, ok && ok2
}

func positive(s string) (int64, bool) {
	n, err := strconv.ParseInt(s, 10, 64)

	return n, err == nil && n > 0 && strings.Trim(s, "0123456789") == ""
}

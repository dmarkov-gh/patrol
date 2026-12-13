package tracker

import (
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	ReviewNone   = "none"
	ReviewSonnet = "sonnet"
	ReviewOpus   = "opus"

	DesignNone   = "none"
	DesignCheck  = "check"
	DesignMockup = "mockup"

	LandAuto = "auto"
	LandTap  = "tap"

	ShipAuto = "auto"
	ShipTap  = "tap"

	LevelReview  = "review"
	LevelComment = "comment"
	LevelApprove = "approve"

	roundsS = 1
	roundsM = 2
	roundsL = 3

	claudeMD    = "CLAUDE.md"
	WorkerBrief = ".claude/worker/brief.md" // a part coder's brief, read at each code step, not loaded by a session
)

// Shape is how far an item's flow runs: the lead's staffing over floors its kind, size and files set.
type Shape struct {
	Plan      bool    `json:"plan"`
	Architect string  `json:"architect,omitempty"`
	Coder     string  `json:"coder,omitempty"`
	Review    string  `json:"review"`
	Effort    Efforts `json:"effort,omitzero"` // empty: the agent's configured effort
	Rounds    int     `json:"rounds"`          // review rounds with blockers before the steward
	Design    string  `json:"design"`
	Land      string  `json:"land"` // tap: the change holds protected files and lands on the user's tap
	// Reload is the lead's call that the change needs patrol reloaded at once, so the user lands it.
	Reload bool `json:"reload,omitempty"`

	MockupOnly bool `json:"mockup_only,omitempty"` // the approved mockup settles the issue: no code, checks, review or design

	Pull bool `json:"pull,omitempty"` // an issue's: it lands a pull request, so patrol and not a coder runs its code step

	Ship       string `json:"ship,omitempty"` // a part's: tap waits for the user's Ship
	TeamReview bool   `json:"team_review,omitempty"`
	Make       bool   `json:"make,omitempty"`
	Rollout    bool   `json:"rollout,omitempty"`
	Test       bool   `json:"test,omitempty"`  // a part's: the test step runs after review
	Level      string `json:"level,omitempty"` // a review's: what patrol does with its findings
}

type Efforts struct {
	Architect string `json:"architect,omitempty"`
	Coder     string `json:"coder,omitempty"`
	Reviewer  string `json:"reviewer,omitempty"`
}

// Staffing is what the lead asks of the flow; a field left empty takes the default its size gives.
type Staffing struct {
	Plan      *bool    `json:"plan,omitempty"`
	Architect string   `json:"architect,omitempty"`
	Coder     string   `json:"coder,omitempty"`
	Review    string   `json:"review,omitempty"`
	Effort    Efforts  `json:"effort,omitzero"`
	Rounds    int      `json:"rounds,omitempty"`
	Design    string   `json:"design,omitempty"`
	Experts   []string `json:"experts,omitempty"` // the agents the steps should ask on their topic
	Reload    bool     `json:"reload,omitempty"`
}

// Tier is the model and effort the shape gives a role's step; a zero Tier takes the agent's configured one.
func (s *Shape) Tier(role string) Tier {
	switch role {
	case RoleArchitect:
		return Tier{Model: s.Architect, Effort: s.Effort.Architect}
	case RoleCoder:
		return Tier{Model: s.Coder, Effort: s.Effort.Coder}
	case RoleReviewer:
		if s.Level == LevelApprove {
			return Tier{Model: ReviewOpus, Effort: s.Effort.Reviewer}
		}

		if s.Review == ReviewNone {
			return Tier{}
		}

		return Tier{Model: s.Review, Effort: s.Effort.Reviewer}
	}

	return Tier{}
}

var designRank = rank(DesignNone, DesignCheck, DesignMockup) //nolint:gochecknoglobals // read-only order

func rank(levels ...string) map[string]int {
	out := make(map[string]int, len(levels))
	for i, l := range levels {
		out[l] = i
	}

	return out
}

func higher(rank map[string]int, a, b string) string {
	if _, ok := rank[b]; ok && rank[b] > rank[a] {
		return b
	}

	return a
}

func isUI(p string) bool { return strings.HasPrefix(p, "ui/") }

var testName = regexp.MustCompile(`(^|[-.])test(s|ing)?([-.]|$)`)

// DesignPath tells a file whose change the page may show: ui/index.html and a .ts, .tsx or .css file under ui/src but
// the tygo output and test files and helpers, which a basename word test, tests or testing marks.
func DesignPath(p string) bool {
	if p == "ui/index.html" {
		return true
	}

	if !strings.HasPrefix(p, "ui/src/") || strings.HasPrefix(p, "ui/src/api/") || testName.MatchString(path.Base(p)) {
		return false
	}

	switch path.Ext(p) {
	case ".ts", ".tsx", ".css":
		return true
	}

	return false
}

// Protected tells a path agents may only propose: a session started in the worktree would load it. It ignores letter
// case, as the file system may, and reads a name git quoted.
func Protected(p string) bool {
	if strings.HasPrefix(p, `"`) {
		if name, err := strconv.Unquote(p); err == nil && protectedName(name) {
			return true
		}
	}

	return protectedName(p)
}

func protectedName(p string) bool {
	if strings.EqualFold(p, WorkerBrief) {
		return false
	}

	top, _, _ := strings.Cut(p, "/")

	return strings.EqualFold(path.Base(p), claudeMD) || strings.EqualFold(top, ".claude") || strings.EqualFold(top, "local")
}

// Risky tells a path of the policy itself: its change needs the stronger reviewer and lands on the user's tap. It
// ignores letter case, as the file system may.
func Risky(p string) bool {
	runes := []rune(p)

	for _, prefix := range []string{
		"app/internal/gate/", "app/internal/store/", "app/internal/sandboxset/",
		".claude/worker/", "scripts/", ".claude/hooks/", ".claude/settings",
	} {
		if len(runes) >= len(prefix) && strings.EqualFold(string(runes[:len(prefix)]), prefix) {
			return true
		}
	}

	return strings.EqualFold(p, claudeMD)
}

// ReloadPaths are what a reload rebuilds or reinstalls: the binary, the page and the sidebar.
func ReloadPaths() []string { return []string{"app", "ui", "cmux"} }

// NeedsReload tells a path a reload rebuilds: one of ReloadPaths or a file under one.
func NeedsReload(p string) bool {
	return slices.ContainsFunc(ReloadPaths(), func(r string) bool { return p == r || strings.HasPrefix(p, r+"/") })
}

func prose(p string) bool {
	return strings.HasSuffix(p, ".md") && !strings.HasPrefix(p, ".claude/worker/")
}

// DeriveShape is the flow staff asks for within bounds, never below the floors: the strong reviewer for security, protected
// and policy files even over the ceiling, a review of any code, a design check of the page, the user's tap for protected and
// risky files.
func DeriveShape(kind Category, size string, files []string, uiMajor bool, staff *Staffing, bounds Bounds) Shape {
	if staff == nil {
		staff = &Staffing{}
	}

	strong := ReviewSonnet
	if size == SizeL {
		strong = ReviewOpus
	}

	sh := Shape{Plan: planOf(size, files, staff.Plan), Architect: bounds.model(RoleArchitect, strong, staff.Architect),
		Coder: bounds.model(RoleCoder, strong, staff.Coder), Design: DesignNone, Land: LandAuto,
		Effort: Efforts{Architect: bounds.effort(RoleArchitect, staff.Effort.Architect),
			Coder: bounds.effort(RoleCoder, staff.Effort.Coder)}}

	sh.Review = reviewer(kind, size, files, staff.Review, bounds)
	if sh.Review != ReviewNone {
		sh.Effort.Reviewer = bounds.effort(RoleReviewer, staff.Effort.Reviewer)
	}

	sh.Rounds = roundsOf(size, staff.Rounds, sh.Review)

	switch {
	case uiMajor:
		sh.Design = DesignMockup
	case slices.ContainsFunc(files, DesignPath):
		sh.Design = DesignCheck
	}

	sh.Design = higher(designRank, sh.Design, staff.Design)

	if slices.ContainsFunc(files, Protected) || slices.ContainsFunc(files, Risky) || staff.Reload {
		sh.Land = LandTap
	}

	sh.Reload = staff.Reload

	return sh
}

// mockupOnlyShape is sh cut to an issue whose approved mockup is the whole result.
func mockupOnlyShape(sh Shape) Shape { //nolint:gocritic // copy is intended: sh is the derived shape the result edits
	sh.MockupOnly = true
	sh.Plan = false
	sh.Review = ReviewNone
	sh.Rounds = 0
	sh.Effort.Reviewer = ""
	sh.Design = DesignMockup
	sh.Land = LandAuto
	sh.Reload = false

	return sh
}

// reviewer is the review asked, else the size's, within the reviewer's bound and never below the files' floor.
func reviewer(kind Category, size string, files []string, asked string, bounds Bounds) string {
	r := reviewOf(kind, size, files)
	if _, ok := modelRank[asked]; ok || asked == ReviewNone {
		r = asked
	}

	floor := reviewFloor(kind, files)

	r = atLeast(r, floor)
	if r == ReviewNone {
		return r
	}

	return atLeast(bounds.model(RoleReviewer, r, ""), floor)
}

func atLeast(r, floor string) string {
	switch {
	case floor == ReviewNone:
		return r
	case r == ReviewNone || modelRank[r] < modelRank[floor]:
		return floor
	}

	return r
}

func roundsOf(size string, asked int, review string) int {
	switch {
	case review == ReviewNone:
		return 0
	case asked >= roundsS && asked <= roundsL:
		return asked
	case size == SizeS:
		return roundsS
	case size == SizeM:
		return roundsM
	}

	return roundsL
}

const planFiles = 4

// planOf is the asked plan, else one for L, and always one the files' floor needs.
func planOf(size string, files []string, asked *bool) bool {
	if asked != nil {
		return *asked || planFloor(files)
	}

	return size == SizeL || planFloor(files)
}

// planFloor: a change across many source files, or source in app/ and ui/, gets a plan whatever the lead asks.
func planFloor(files []string) bool {
	files = slices.DeleteFunc(slices.Clone(files), func(p string) bool { return !source(p) })
	app := slices.ContainsFunc(files, func(p string) bool { return strings.HasPrefix(p, "app/") })

	return len(files) >= planFiles || app && slices.ContainsFunc(files, isUI)
}

// source tells a file that is not a test, not under testdata/ and not prose.
func source(p string) bool {
	test := slices.ContainsFunc([]string{"_test.go", ".test.ts", ".test.tsx"},
		func(s string) bool { return strings.HasSuffix(p, s) })

	return !test && !strings.Contains("/"+p, "/testdata/") && !prose(p)
}

// reviewFloor is the least review the files take, whatever the lead asks.
func reviewFloor(kind Category, files []string) string {
	switch {
	case kind == CategorySecurity || slices.ContainsFunc(files, Risky) ||
		slices.ContainsFunc(files, func(p string) bool { return Protected(p) && !prose(p) }):
		return ReviewOpus
	case slices.ContainsFunc(files, func(p string) bool { return !prose(p) }):
		return ReviewSonnet
	}

	return ReviewNone
}

func reviewOf(kind Category, size string, files []string) string {
	switch {
	case kind == CategorySecurity || slices.ContainsFunc(files, Risky):
		return ReviewOpus
	case len(files) > 0 && !slices.ContainsFunc(files, func(p string) bool { return !prose(p) }):
		return ReviewNone
	case size == SizeL:
		return ReviewOpus
	}

	return ReviewSonnet
}

// DerivePartShape is a part's flow from its spec: a plan unless S, a review of at least sonnet and opus for L, rounds
// by size, a team review unless the spec turns it off, a test step when the spec lists test checks; Make and
// Rollout are on until the runner finds the repo has no tasks.make.after_review target or deploys nothing.
func DerivePartShape(spec *PartSpec, shipAuto bool, bounds Bounds) Shape {
	architect, review := ReviewSonnet, ReviewSonnet
	if spec.Size == SizeL {
		architect, review = ReviewOpus, ReviewOpus
	}

	sh := Shape{Plan: spec.Size != SizeS, Architect: bounds.model(RoleArchitect, architect, ""),
		Coder: bounds.model(RoleCoder, ReviewSonnet, ""), Review: atLeast(bounds.model(RoleReviewer, review, ""), ReviewSonnet),
		Design: DesignNone, Ship: ShipTap, TeamReview: spec.TeamReview == nil || *spec.TeamReview, Make: true, Rollout: true,
		Test: len(spec.Test) > 0,
		Effort: Efforts{Architect: bounds.effort(RoleArchitect, ""), Coder: bounds.effort(RoleCoder, ""),
			Reviewer: bounds.effort(RoleReviewer, "")}}

	sh.Rounds = roundsOf(spec.Size, 0, sh.Review)

	if shipAuto {
		sh.Ship = ShipAuto
	}

	return sh
}

// PartReviewer is the reviewer a part's diff takes: opus once it touches a protected file.
func PartReviewer(sh *Shape, changed []string) Tier {
	t := sh.Tier(RoleReviewer)
	if slices.ContainsFunc(changed, Protected) {
		t.Model = ReviewOpus
	}

	return t
}

package issueflow

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/flow"
	"patrol/internal/tracker"
)

const (
	noShots = "No screenshots: "
	// noPairs is noShots beside the designer's own shots.
	noPairs = "No Before and After: "

	resultShot = "result-done-when-"
	mockupShot = "mockup-done-when-"
)

// PairLine is a done_when page line a sweep shoots.
type PairLine struct {
	N       int    `json:"n"` // its number in the list, from 1
	Address string `json:"address"`
	Layout  string `json:"layout,omitempty"`
	New     bool   `json:"new,omitempty"`    // main's page lacks the view
	Clicks  bool   `json:"clicks,omitempty"` // only steps reach the state
}

// PairReport is what a sweep shot of main's page and the change's, kept in PairsFile.
type PairReport struct {
	Shots  []string `json:"shots"`  // file names in PairsDir
	Same   int      `json:"same"`   // pairs whose sides are equal
	Left   int      `json:"left"`   // views past the limit
	Clicks int      `json:"clicks"` // page lines only clicks reach
	Failed []string `json:"failed"` // `ADDRESS WIDTH: why`
	Unread int      `json:"unread"` // routes the comparison could not read
}

// PairsFile is the report of the pairs beside preview-diff.txt at diffReport.
func PairsFile(diffReport string) string {
	return filepath.Join(filepath.Dir(diffReport), "preview-pairs.json")
}

// PairsDir holds the shots of the pairs beside diffReport.
func PairsDir(diffReport string) string { return filepath.Join(filepath.Dir(diffReport), "pairs") }

// ReadPairs is the pairs report beside diffReport, nil when none was written.
func ReadPairs(diffReport string) (*PairReport, error) {
	raw, err := os.ReadFile(PairsFile(diffReport))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil //nolint:nilnil // a sweep without a pairs report shot nothing
	}

	if err != nil {
		return nil, fmt.Errorf("pairs report: %w", err)
	}

	var rep PairReport
	if err = json.Unmarshal(raw, &rep); err != nil {
		return nil, fmt.Errorf("pairs report: %w", err)
	}

	return &rep, nil
}

// WritePairs writes the pairs report beside diffReport.
func WritePairs(diffReport string, rep *PairReport) error {
	raw, err := json.Marshal(rep)
	if err == nil {
		err = os.WriteFile(PairsFile(diffReport), raw, 0o600)
	}

	if err != nil {
		return fmt.Errorf("pairs report: %w", err)
	}

	return nil
}

// EncodePairLines is lines as `preview diff --pairs` takes them, `[]` for none.
func EncodePairLines(lines []PairLine) (string, error) {
	raw, err := json.Marshal(append([]PairLine{}, lines...))
	if err != nil {
		return "", fmt.Errorf("encode the page lines: %w", err)
	}

	return string(raw), nil
}

// pairKey changes with lines.
func pairKey(lines []PairLine) string {
	raw, _ := EncodePairLines(lines) // plain fields always encode
	sum := sha256.Sum256([]byte(raw))

	return " " + hex.EncodeToString(sum[:])
}

// pairLines are the page lines of the issue's groom in force.
func (r *Runner) pairLines(ctx context.Context, id int64) []PairLine {
	var g tracker.Groom
	if err := r.t.LatestInto(ctx, id, tracker.DocGroom, &g); err != nil {
		if !errors.Is(err, tracker.ErrNoDoc) {
			r.sayf("read the page lines of #%d: %v", id, err)
		}

		return nil
	}

	var out []PairLine

	for k := range g.DoneWhen {
		if l := &g.DoneWhen[k]; l.By == tracker.ByPage {
			out = append(out, PairLine{N: k + 1, Address: l.Address(), Layout: l.Layout, New: l.New, Clicks: l.Steps != ""})
		}
	}

	return out
}

// addPairs keeps the pairs of the sweep of tree as shots of an ending design step and notes on end why it has none.
func (r *Runner) addPairs(ctx context.Context, st *tracker.Step, end *tracker.End, tree string) {
	if st.Step != tracker.StepDesign {
		return
	}

	own := len(end.Output.Shots) > 0

	rep, err := r.keepPairs(ctx, st, tree)
	if err != nil {
		r.sayf("#%d: keep the pairs: %v", st.Item, err)

		end.Output.ShotsNote = pairsPrefix(own) + "patrol could not keep them"

		return
	}

	end.Output.ShotsNote = pairsNote(rep, own)
}

// keepPairs copies the shots of the sweep of tree into the step's, each new view's result with its mockup.
func (r *Runner) keepPairs(ctx context.Context, st *tracker.Step, tree string) (*PairReport, error) {
	file, err := r.sweptFile(ctx, st.Item, tree)
	if err != nil || file == "" {
		return nil, err
	}

	rep, err := ReadPairs(file)
	if err != nil || rep == nil || len(rep.Shots) == 0 {
		return rep, err
	}

	mockups, dir, err := r.lineMockups(ctx, st.Item, rep.Shots)
	if err != nil {
		return nil, err
	}

	arts, err := r.t.Artifacts(ctx, st.Item)
	if err != nil {
		return nil, err
	}

	kept := func(name string) bool {
		return slices.ContainsFunc(arts, func(a tracker.Artifact) bool { return a.Step == st.ID && filepath.Base(a.Path) == name })
	}

	if err := r.addShots(ctx, st, dir, slices.DeleteFunc(mockups, kept)); err != nil {
		return nil, err
	}

	return rep, r.addShots(ctx, st, PairsDir(file), slices.DeleteFunc(slices.Clone(rep.Shots), kept))
}

// PairResult names the shot of the new view of done_when line n, its width and extension aside.
func PairResult(n int) string { return resultShot + strconv.Itoa(n) }

// lineMockups are the mockup shots of the results among shots, and their dir: those of the last ended mockup step whose
// line had the text it has now.
func (r *Runner) lineMockups(ctx context.Context, id int64, shots []string) (names []string, dir string, err error) {
	steps, err := r.t.AllSteps(ctx, id)
	if err != nil {
		return nil, "", err
	}

	mockup := flow.LastEnded(steps, tracker.StepMockup)
	if mockup == nil {
		return nil, "", nil
	}

	docs, err := r.t.Docs(ctx, id, tracker.DocGroom)
	if err != nil {
		return nil, "", err
	}

	var was, now tracker.Groom

	for _, d := range docs {
		now = tracker.Groom{}
		if err = json.Unmarshal(d.Body, &now); err != nil {
			return nil, "", fmt.Errorf("groom v%d of #%d: %w", d.Version, id, err)
		}

		if d.At <= mockup.Started {
			was = now
		}
	}

	for _, shot := range shots {
		rest, ok := strings.CutPrefix(shot, resultShot)
		if !ok {
			continue
		}

		num, _, _ := strings.Cut(rest, "-")

		n, _ := strconv.Atoi(num)
		if n > 0 && n <= min(len(was.DoneWhen), len(now.DoneWhen)) && was.DoneWhen[n-1].Text == now.DoneWhen[n-1].Text {
			names = append(names, mockupShot+rest)
		}
	}

	return names, r.ShotsDir(mockup), nil
}

func pairsPrefix(own bool) string {
	if own {
		return noPairs
	}

	return noShots
}

// pairsNote is why rep has no pair, or how many views it left out, "" for neither; own says the designer has shots.
func pairsNote(rep *PairReport, own bool) string {
	switch {
	case rep == nil:
		return pairsPrefix(own) + "the comparison with main did not run"
	case len(rep.Shots) > 0 && rep.Left > 0:
		return fmt.Sprintf("%d more %s, not shot", rep.Left, plural(rep.Left, "view differs", "views differ"))
	case len(rep.Shots) > 0:
		return ""
	case len(rep.Failed) > 0:
		n := failedViews(rep.Failed)

		return pairsPrefix(own) + fmt.Sprintf("%d %s could not be shot", n, plural(n, "view", "views"))
	case rep.Left > 0:
		return pairsPrefix(own) + fmt.Sprintf("the views shot look the same, %d more %s", rep.Left, plural(rep.Left, "differs", "differ"))
	case rep.Unread > 0:
		return pairsPrefix(own) + fmt.Sprintf("%d %s could not be compared with main", rep.Unread, plural(rep.Unread, "view", "views"))
	case rep.Clicks > 0:
		return pairsPrefix(own) + "the changed states open only by clicks"
	}

	return pairsPrefix(own) + "main and the change draw the same pages"
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}

	return many
}

// failedViews counts the addresses of failed.
func failedViews(failed []string) int {
	seen := map[string]bool{}

	for _, f := range failed {
		address, _, _ := strings.Cut(f, " ")
		seen[address] = true
	}

	return len(seen)
}

// pairsPrompt names to the designer the shots the sweep took and those it could not; "" without a report.
func (r *Runner) pairsPrompt(id int64, sw *Sweep) string {
	if sw == nil || sw.File == "" {
		return ""
	}

	rep, err := ReadPairs(sw.File)
	if err != nil {
		r.sayf("#%d: %v", id, err)
	}

	if rep == nil {
		return ""
	}

	var b strings.Builder

	if len(rep.Shots) > 0 {
		b.WriteString("Shots patrol took of main's page and the change's in " + PairsDir(sw.File) + " and adds to this step " +
			"itself; neither retake them nor list them in `shots`:\n- " + strings.Join(rep.Shots, "\n- ") + "\n")
	}

	if rep.Left > 0 {
		fmt.Fprintf(&b, "Changed views past patrol's limit, not shot: %d.\n", rep.Left)
	}

	if len(rep.Failed) > 0 {
		b.WriteString("Shots patrol failed to take:\n- " + strings.Join(rep.Failed, "\n- ") + "\n")
	}

	if rep.Clicks > 0 {
		fmt.Fprintf(&b, "Page lines whose state only their steps reach, so patrol shot none of them: %d.\n", rep.Clicks)
	}

	return b.String()
}

package web

import (
	"encoding/json"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"patrol/internal/agents"
	"patrol/internal/contract"
	"patrol/internal/journal"
	"patrol/internal/tracker"
)

func feedItem(over func(v *tracker.ItemView)) *tracker.ItemView {
	v := &tracker.ItemView{}
	v.ID, v.Created, v.Kind, v.Origin, v.Title = 7, 1000, tracker.KindIssue, tracker.AuthorUser, "line one"
	over(v)

	return v
}

func withEvents(kind tracker.Kind, es ...journal.Event) *tracker.ItemView {
	return feedItem(func(v *tracker.ItemView) { v.Kind, v.Events = kind, es })
}

func feedEvent(seq int64, kind, payload, text string) journal.Event {
	return journal.Event{Seq: seq, At: 300 + seq, Kind: kind, Actor: "patrol", Text: text, Payload: json.RawMessage(payload)}
}

func feedLine(what, text string, tone Tone, note string) *FeedLine {
	return &FeedLine{TS: 301, Who: "patrol", What: what, Text: text, Tone: tone, Note: note}
}

func verdictEvent(state string) *tracker.ItemView {
	return withEvents(tracker.KindIssue, feedEvent(1, tracker.EventDeputyVerdict, `{"approver":"sage","state":"`+state+`"}`, ""))
}

func artOf(id, step int64, kind, path string) tracker.Artifact {
	return tracker.Artifact{ID: id, Item: 7, Step: step, Kind: kind, Path: path}
}

func shotFile(id int64, name, caption string) Attachment {
	return Attachment{Kind: AttachmentKindImage, URL: "/patrol/api/issue/7/file/" + strconv.FormatInt(id, 10), Name: name, Caption: caption}
}

// viewShot is a step shot of the page's first row with files.
func viewShot(id int64, name, caption, view string, width int) Attachment {
	f := shotFile(id, name, caption)
	f.View, f.Width, f.Row = view, width, 1

	return f
}

func feedStepOf(id int64, step, result string, out *tracker.Output) tracker.Step {
	return tracker.Step{ID: id, Item: 7, Attempt: 1, Step: step, Round: 1, Role: "coder", Started: 100, Ended: 200, Result: result, Output: *out}
}

func entryAt(p *BanterPage, key string) *BanterEntry {
	for i := range p.Entries {
		if p.Entries[i].Key == key {
			return &p.Entries[i]
		}
	}

	return &BanterEntry{}
}

func rowAt(p *BanterPage, key string) *FeedComment { return entryAt(p, key).Row }

func lineAt(p *BanterPage, key string) *FeedLine { return entryAt(p, key).Line }

func TestLandAskPairsOrReason(t *testing.T) {
	t.Parallel()

	const note = "No screenshots: main and the change draw the same pages"

	groom := func(path string) json.RawMessage {
		raw, err := json.Marshal(tracker.Groom{Fix: []tracker.Fix{{Path: path, Change: "edit"}}})
		if err != nil {
			t.Fatal(err)
		}

		return raw
	}

	old := artOf(1, 1, tracker.ArtShot, "a/before-old-390.png")
	pair := []tracker.Artifact{old, artOf(2, 2, tracker.ArtShot, "a/before-page-390.png"), artOf(3, 2, tracker.ArtShot, "a/after-page-390.png")}

	for name, c := range map[string]struct {
		rounds int
		note   string
		arts   []tracker.Artifact
		path   string
		files  int
		want   string
	}{
		"the last round's pairs":            {2, "", pair, "ui/src/a.tsx", 2, ""},
		"the last round's note alone":       {2, note, []tracker.Artifact{old}, "ui/src/a.tsx", 0, note},
		"no design step":                    {0, "", nil, "ui/src/a.tsx", 0, noDesignNote},
		"no design step, no change of page": {0, "", nil, "app/internal/runner/land.go", 0, ""},
	} {
		p, err := IssueBanter(feedItem(func(v *tracker.ItemView) {
			for n := range c.rounds {
				v.Steps = append(v.Steps, feedStepOf(int64(n+1), tracker.StepDesign, tracker.ResDone, &tracker.Output{}))
			}

			if c.rounds > 0 {
				v.Steps[c.rounds-1].Output.ShotsNote = c.note
			}

			v.Steps = append(v.Steps, feedStepOf(9, tracker.StepReview, tracker.ResClean, &tracker.Output{}))
			v.Artifacts = c.arts
			v.Docs = map[string]json.RawMessage{tracker.DocGroom: groom(c.path)}
			v.Asks = []tracker.Ask{{ID: 5, Item: 7, Step: 9, At: 1100, Question: "Land it?",
				Options: []tracker.Option{{Key: "A", Label: "Land", Action: tracker.ActLand}}}}
		}), nil, nil, "", DefaultLimits().Window)
		if err != nil {
			t.Fatal(err)
		}

		got := FeedComment{}
		if p.Shots != nil {
			got = *p.Shots
		}

		if len(got.Files) != c.files || got.Note != c.want {
			t.Errorf("%s: %d files, note %q, want %d, %q", name, len(got.Files), got.Note, c.files, c.want)
		}
	}
}

func TestIssueBanterRows(t *testing.T) { //nolint:maintidx // one table of cases
	t.Parallel()

	ask := func(over func(a *tracker.Ask)) tracker.Ask {
		a := tracker.Ask{ID: 5, Item: 7, At: 1100, Question: "Land it?", Options: []tracker.Option{{Key: "A", Label: "Land", Action: tracker.ActLand}},
			Answered: 1200, AnswerKey: "A", AnswerText: "go"}
		over(&a)

		return a
	}
	comment := func(kind tracker.CommentKind, refs ...int64) *tracker.ItemView {
		return feedItem(func(v *tracker.ItemView) {
			v.Comments = []tracker.Comment{{ID: 1, Item: 7, At: 1100, Author: "steward", Body: "same cause", Kind: kind, Refs: refs}}
		})
	}
	question := func(result, report, q string) *tracker.ItemView {
		return feedItem(func(v *tracker.ItemView) {
			v.Steps = []tracker.Step{feedStepOf(3, tracker.StepCode, result, &tracker.Output{Report: report})}
			v.Steps[0].Minutes = 1
			v.Asks = []tracker.Ask{ask(func(a *tracker.Ask) {
				a.Step, a.Question, a.Answered, a.AnswerKey = 3, q, 0, ""
				a.Options = []tracker.Option{{Key: "A", Label: "One"}, {Key: "B", Label: "Two"}}
			})}
		})
	}
	reviewer := func(n int) *tracker.ItemView {
		return feedItem(func(v *tracker.ItemView) {
			f := make([]contract.Finding, n)
			for i := range f {
				f[i] = contract.Finding{Severity: contract.SeverityBlocker, Text: "x"}
			}

			s := feedStepOf(2, tracker.StepReview, tracker.ResFindings, &tracker.Output{Findings: f})
			s.Round, s.Role = 2, "reviewer"
			v.Steps = []tracker.Step{s}
		})
	}
	failed := func(result string) *tracker.ItemView {
		return feedItem(func(v *tracker.ItemView) {
			v.Steps = []tracker.Step{feedStepOf(1, tracker.StepCode, result, &tracker.Output{})}
		})
	}
	call := func(payload string) *tracker.ItemView {
		return feedItem(func(v *tracker.ItemView) {
			v.Calls = []journal.Event{{Seq: 9, At: 300, Kind: tracker.EventExpert, Actor: "item:7:architect:2", Payload: json.RawMessage(payload)}}
		})
	}
	move := func(kind tracker.Kind, to, waiting string) *tracker.ItemView {
		return withEvents(kind, feedEvent(1, tracker.EventState, `{"from":"working","to":"`+to+`","waiting":`+waiting+`}`, ""))
	}
	waits := func(reason, ref string) *tracker.ItemView {
		return move(tracker.KindIssue, string(tracker.StateWaiting), `{"reason":"`+reason+`","ref":"`+ref+`"}`)
	}
	reviews := withEvents(tracker.KindReview,
		feedEvent(1, tracker.EventReview, `{"head":"a1","pipeline":"running","draft":true}`, ""),
		feedEvent(2, tracker.EventReview, `{"head":"a1","pipeline":"success","draft":false,"reviewer":"bob"}`, ""),
		feedEvent(3, tracker.EventReview, `{"head":"a2","pipeline":"success","replies":["hi"],"verdict":"approve","auto":true}`, ""),
		feedEvent(4, tracker.EventReview, `{"head":"a2","pipeline":"success","replies":["hi"],"verdict":"approve","auto":true}`, ""))
	extras := feedItem(func(v *tracker.ItemView) {
		v.Comments = []tracker.Comment{{ID: 1, Item: 7, At: 1100, Author: tracker.AuthorUser, Body: "see"}}
		mock, design, code := feedStepOf(1, tracker.StepMockup, "done", &tracker.Output{}), feedStepOf(2, tracker.StepDesign, "done", &tracker.Output{}),
			feedStepOf(3, tracker.StepCode, "done", &tracker.Output{})
		mock.Ended, design.Ended, code.Ended = 1050, 1060, 1070
		v.Steps = []tracker.Step{mock, design, code, feedStepOf(4, tracker.StepDesign, "done", &tracker.Output{})}
		v.Artifacts = []tracker.Artifact{artOf(1, 0, tracker.ArtShot, "u/f.png"), {ID: 2, Item: 7, Comment: 1, Kind: tracker.ArtShot, Path: "u/c.png"},
			artOf(3, 1, tracker.ArtMockup, "m.png"), artOf(4, 2, tracker.ArtShot, "d.png")}
		v.Asks = []tracker.Ask{ask(func(a *tracker.Ask) { a.Step, a.Answered, a.AnswerKey = 3, 0, "" })}
	})
	unlanded := feedItem(func(v *tracker.ItemView) {
		*v = *extras
		v.Asks = []tracker.Ask{ask(func(a *tracker.Ask) { a.Step, a.Answered, a.AnswerKey, a.Options = 3, 0, "", nil })}
	})
	verdict := func(over string) *tracker.ItemView {
		return feedItem(func(v *tracker.ItemView) {
			v.Calls = []journal.Event{{Seq: 9, At: 300, Kind: tracker.EventExpert, Actor: tracker.AuthorDeputy,
				Payload: json.RawMessage(`{"agent":"sage"` + over + `}`)}}
		})
	}
	judged := func(kind, answer string) *FeedComment {
		text := "asked by " + agents.Of(tracker.AuthorDeputy).Nick
		if answer != "" {
			text += "\n\n" + answer
		}

		return &FeedComment{ID: feedCall + 9, TS: 300, Who: "sage", Kind: kind, Text: text}
	}
	own := feedItem(func(v *tracker.ItemView) {
		v.Calls = []journal.Event{{Seq: 9, At: 300, Kind: tracker.EventExpert, Actor: tracker.AuthorDeputy,
			Payload: json.RawMessage(`{"agent":"deputy","model":"opus"}`)}}
	})
	told := func(seq int64, fields string) journal.Event {
		return feedEvent(seq, tracker.EventDeputyTold, `{`+fields+`}`, "")
	}
	longQuestion := strings.Repeat("q\n", 12) + "last"
	asleep := map[string][]string{"event: an asleep feature wakes": {"kind"}, "event: another feature asleep": {"docker"}}

	for name, c := range map[string]struct {
		v    *tracker.ItemView
		pick func(p *BanterPage) any
		want any
	}{
		"deputy: what it left or holds of an ask, and nothing else": {
			withEvents(tracker.KindIssue,
				told(1, `"ask":5,"act":"answer","outcome":"left","why":"`+tracker.ErrDeputy.Error()+`: guard is unsure"`),
				told(2, `"ask":5,"act":"answer","outcome":"held","why":"comment 4 has no answer"`),
				told(3, `"ask":5,"act":"answer","outcome":"did","why":"x"`),
				told(4, `"ask":5,"act":"answer","outcome":"would","why":"x"`),
				told(5, `"ask":0,"act":"retry","outcome":"left","why":"x"`),
				told(6, `"ask":0,"act":"idle","outcome":"left","why":"x"`),
				told(7, `"ask":5,"act":"answer","outcome":"left","why":"`+tracker.WhyTaken+`"`),
				told(8, `"ask":5,"key":"ask:5:take","state":"dropped"`)),
			func(p *BanterPage) any {
				var out []string

				for i := range p.Entries {
					if l := p.Entries[i].Line; l != nil {
						out = append(out, l.What+": "+l.Text)
					}
				}

				slices.Sort(out)

				return out
			},
			[]string{"left the question to you: comment 4 has no answer", "left the question to you: guard is unsure"},
		},
		"filed: the body, the user's uploads, the issue and step that filed it": {
			feedItem(func(v *tracker.ItemView) {
				v.Body, v.FiledBy, v.FiledStep = "line one\nline two", 5, tracker.StepGroom
				v.Artifacts = []tracker.Artifact{artOf(1, 0, tracker.ArtShot, "u/a.png"), artOf(2, 0, tracker.ArtDoc, "u/spec.md"), artOf(3, 0, tracker.ArtLog, "u/x.log")}
			}),
			func(p *BanterPage) any { return p.Filed },
			&FeedComment{ID: -7, TS: 1000, Who: tracker.AuthorUser, Kind: kindFiled, Text: "line one\nline two", View: 1,
				Files: []Attachment{shotFile(1, "You · Screenshot 1", ""), {Kind: AttachmentKindDoc, URL: "/patrol/api/issue/7/file/2", Name: "spec.md"}},
				Meta:  &FeedMeta{FiledBy: 5, FiledStep: tracker.StepGroom}},
		},
		"filed: a split part's falls back to the title without meta": {
			feedItem(func(v *tracker.ItemView) { v.FiledBy, v.Parent = 5, 5 }),
			func(p *BanterPage) any { return p.Filed },
			&FeedComment{ID: -7, TS: 1000, Who: tracker.AuthorUser, Kind: kindFiled, Text: "line one"},
		},
		"filed: from a phone": {
			feedItem(func(v *tracker.ItemView) { v.FromPhone = true }),
			func(p *BanterPage) any { return p.Filed.Meta }, &FeedMeta{FromPhone: true},
		},
		"comment: from a phone": {
			feedItem(func(v *tracker.ItemView) {
				v.Comments = []tracker.Comment{{ID: 1, Item: 7, At: 1100, Author: tracker.AuthorUser, Body: "look", FromPhone: true}}
			}),
			func(p *BanterPage) any { return rowAt(p, "comment:1").Meta }, &FeedMeta{FromPhone: true},
		},
		"comment: merged names its source": {comment(tracker.CmtMerged, 9), func(p *BanterPage) any { return rowAt(p, "comment:1") },
			&FeedComment{ID: 1, TS: 1100, Who: "steward", Kind: "merged", Text: "same cause", Meta: &FeedMeta{From: 9}}},
		"comment: split names its parts": {comment(tracker.CmtSplit, 8, 9), func(p *BanterPage) any { return rowAt(p, "comment:1") },
			&FeedComment{ID: 1, TS: 1100, Who: "steward", Kind: "split", Text: "same cause", Meta: &FeedMeta{Into: []int64{8, 9}}}},
		"comment: dep names the dep": {comment(tracker.CmtDep, 11), func(p *BanterPage) any { return rowAt(p, "comment:1") },
			&FeedComment{ID: 1, TS: 1100, Who: "steward", Kind: "dep", Text: "same cause", Meta: &FeedMeta{Dep: 11}}},
		"comment: a kindless one is plain with its uploads": {
			feedItem(func(v *tracker.ItemView) {
				v.Comments = []tracker.Comment{{ID: 1, Item: 7, At: 1100, Author: tracker.AuthorUser, Body: "look"}}
				v.Artifacts = []tracker.Artifact{{ID: 4, Item: 7, Comment: 1, Kind: tracker.ArtShot, Path: "x.png"}}
			}),
			func(p *BanterPage) any { return rowAt(p, "comment:1") },
			&FeedComment{ID: 1, TS: 1100, Who: tracker.AuthorUser, Kind: kindComment, Text: "look", View: 1, Files: []Attachment{shotFile(4, "You · Screenshot 1", "")}},
		},
		"ask: the question and its option labels, signed by the steward": {
			feedItem(func(v *tracker.ItemView) { v.Asks = []tracker.Ask{ask(func(*tracker.Ask) {})} }),
			func(p *BanterPage) any { return rowAt(p, "ask:5") },
			&FeedComment{ID: feedAsk + 5, TS: 1100, Who: tracker.RoleSteward, Kind: kindAsked, Text: "Land it?\nLand"},
		},
		"ask: a part's is the foreman's": {
			feedItem(func(v *tracker.ItemView) {
				v.Kind, v.Asks = tracker.KindPart, []tracker.Ask{ask(func(*tracker.Ask) {})}
			}),
			func(p *BanterPage) any { return rowAt(p, "ask:5").Who }, tracker.RoleForeman,
		},
		"ask: a review's is the inspector's": {
			feedItem(func(v *tracker.ItemView) {
				v.Kind, v.Asks = tracker.KindReview, []tracker.Ask{ask(func(*tracker.Ask) {})}
			}),
			func(p *BanterPage) any { return rowAt(p, "ask:5").Who }, tracker.RoleInspector,
		},
		"answer: key, label and wait, the text and the answer's uploads": {
			feedItem(func(v *tracker.ItemView) {
				v.Asks = []tracker.Ask{ask(func(*tracker.Ask) {})}
				v.Artifacts = []tracker.Artifact{{ID: 6, Item: 7, Ask: 5, Kind: tracker.ArtShot, Path: "y.png"}}
			}),
			func(p *BanterPage) any { return rowAt(p, "ask-reply:5") },
			&FeedComment{ID: feedAnswer + 5, TS: 1200, Who: tracker.AuthorUser, Kind: kindAnswered, Text: "A — Land · waited 1m\ngo", View: 1,
				Files: []Attachment{shotFile(6, "You · Screenshot 1", "")}},
		},
		"answer: the deputy's is signed deputy with its grounds, its uploads too": {
			feedItem(func(v *tracker.ItemView) {
				v.Asks = []tracker.Ask{ask(func(a *tracker.Ask) { a.By, a.Basis = tracker.AuthorDeputy, []string{"guard"} })}
				v.Artifacts = []tracker.Artifact{{ID: 6, Item: 7, Ask: 5, Kind: tracker.ArtShot, Path: "y.png"}}
			}),
			func(p *BanterPage) any { return rowAt(p, "ask-reply:5") },
			&FeedComment{ID: feedAnswer + 5, TS: 1200, Who: tracker.AuthorDeputy, Kind: kindAnswered,
				Text: "A — Land · waited 1m · on " + agents.Of("guard").Nick + "'s verdict\ngo", View: 1,
				Files: []Attachment{shotFile(6, agents.Of(tracker.AuthorDeputy).Nick+" · Screenshot 1", "")}},
		},
		"call: a passed verdict shows the pick, the reason and a reply's note": {
			verdict(`,"verdict":{"result":"passed","pick":"Rework","reason":"a test is missing","note":"add it","decides":"no"}`),
			func(p *BanterPage) any { return rowAt(p, "call:9") }, judged(kindAnswered, "**Rework** a test is missing\nadd it"),
		},
		"call: an unsure verdict says why": {
			verdict(`,"verdict":{"result":"unsure","reason":"two readings","decides":"no"}`),
			func(p *BanterPage) any { return rowAt(p, "call:9") }, judged(kindAnswered, "**unsure** two readings"),
		},
		"call: a run with no parsed answer names its reason": {
			verdict(`,"verdict":{"result":"unsure","why":"it ran over 5m0s"}`),
			func(p *BanterPage) any { return rowAt(p, "call:9") }, judged(kindNoAnswer, "No answer: it ran over 5m0s"),
		},
		"call: a verdict on an open ask is hidden": {
			verdict(`,"verdict":{"hidden":true,"result":"","decides":""}`),
			func(p *BanterPage) any { return rowAt(p, "call:9") }, judged(kindJudged, "hidden until you answer"),
		},
		"call: a verdict on an ask closed unanswered stays hidden": {
			verdict(`,"verdict":{"hidden":true,"closed":true}`),
			func(p *BanterPage) any { return rowAt(p, "call:9") }, judged(kindJudged, "hidden: the ask closed without your answer"),
		},
		"call: the deputy's without a verdict is not one with no answer": {
			verdict(""), func(p *BanterPage) any { return rowAt(p, "call:9") }, judged(kindJudged, ""),
		},
		"call: the deputy's own names no asker": {
			own, func(p *BanterPage) any { return rowAt(p, "call:9") },
			&FeedComment{ID: feedCall + 9, TS: 300, Who: "deputy", Kind: kindJudged, Text: "opus", Model: "opus"},
		},
		"answer: none for a closed ask": {
			feedItem(func(v *tracker.ItemView) {
				v.Asks = []tracker.Ask{ask(func(a *tracker.Ask) { a.AnswerKey = tracker.AnswerClosed })}
			}),
			func(p *BanterPage) any { return rowAt(p, "ask-reply:5") }, (*FeedComment)(nil),
		},
		"action: none for an open one": {
			feedItem(func(v *tracker.ItemView) {
				v.Actions = []tracker.Action{{ID: 4, At: 1100, Text: "Prune", State: "open"}}
			}),
			func(p *BanterPage) any { return rowAt(p, "action:4") }, (*FeedComment)(nil),
		},
		"action: a settled one is asked": {
			feedItem(func(v *tracker.ItemView) {
				v.Actions = []tracker.Action{{ID: 5, At: 1100, AnsweredAt: 1160, Text: "Prune", State: "done", Answer: "pruned"}}
			}),
			func(p *BanterPage) any { return rowAt(p, "action:5") },
			&FeedComment{ID: feedAsk + 5, TS: 1100, Who: tracker.RoleSteward, Kind: kindAsked, Text: "Prune"},
		},
		"action: and answered with its state and wait": {
			feedItem(func(v *tracker.ItemView) {
				v.Actions = []tracker.Action{{ID: 5, At: 1100, AnsweredAt: 1160, Text: "Prune", State: "done", Answer: "pruned"}}
			}),
			func(p *BanterPage) any { return rowAt(p, "action-reply:5") },
			&FeedComment{ID: feedAnswer + 5, TS: 1160, Who: tracker.AuthorUser, Kind: kindAnswered, Text: "done · waited 1m\npruned"},
		},
		"action: the answer lists its files": {
			feedItem(func(v *tracker.ItemView) {
				v.Actions = []tracker.Action{{ID: 5, At: 1100, AnsweredAt: 1160, Text: "Prune", State: "done"}}
				v.Artifacts = []tracker.Artifact{{ID: 1, Ask: 5, Kind: tracker.ArtDoc, Path: "/w/n.md", Label: "n.md"}}
			}),
			func(p *BanterPage) any { return len(rowAt(p, "action-reply:5").Files) }, 1,
		},
		"step: result, tokens, minutes and model, anchored": {
			feedItem(func(v *tracker.ItemView) {
				s := feedStepOf(1, tracker.StepPlan, tracker.ResPlan, &tracker.Output{})
				s.Role, s.Tokens, s.Minutes, s.Model, s.Effort = "architect", 60000, 3, "opus", "high"
				v.Steps = []tracker.Step{s}
			}),
			func(p *BanterPage) any { return rowAt(p, "step:1") },
			&FeedComment{ID: feedStep + 1, TS: 200, Who: "architect", Kind: tracker.StepPlan, Text: "plan · 60k tokens · 3m · opus high", Model: "opus", Anchor: "step-1"},
		},
		"step: the report the ask quotes is left to the ask": {question(tracker.ResQuestion, "Which way?", "Which way?"),
			func(p *BanterPage) any { return rowAt(p, "step:3").Text }, "question · 1m"},
		"step: the ask on it lists its options": {question(tracker.ResQuestion, "Which way?", "Which way?"),
			func(p *BanterPage) any { return rowAt(p, "ask:5").Text }, "Which way?\nOne · Two"},
		"step: a report the ask does not quote stays": {question(tracker.ResBlocked, "Blocked by the lock", "Ship it?"),
			func(p *BanterPage) any { return rowAt(p, "step:3").Text }, "blocked · 1m\nBlocked by the lock"},
		"step: the commands patrol ran": {
			feedItem(func(v *tracker.ItemView) {
				v.Steps = []tracker.Step{feedStepOf(1, tracker.StepChecks, tracker.ResFailed, &tracker.Output{Report: "failed: make -C /w app-test", Runs: []tracker.CheckRun{
					{Cmd: "make -C /w app-vet", Result: tracker.ResPassed, Seconds: 4}, {Cmd: "make -C /w app-test", Result: tracker.ResFailed, Seconds: 95},
					{Cmd: "make -C /w app-lint", Result: tracker.ResSkipped}, {Cmd: "go test", Result: tracker.ResPassed, Seconds: 120}}})}
			}),
			func(p *BanterPage) any { return rowAt(p, "step:1").Text },
			"failed\nfailed: make -C /w app-test\nmake app-vet 4s · make app-test failed 1m35s · make app-lint skipped · go test 2m",
		},
		"step: one blocker on round 2": {reviewer(1), func(p *BanterPage) any { return rowAt(p, "step:2").Text }, "round 2 · findings · 1 blocker"},
		"step: two blockers":           {reviewer(2), func(p *BanterPage) any { return rowAt(p, "step:2").Text }, "round 2 · findings · 2 blockers"},
		"step: stopped is fail":        {failed(tracker.ResStopped), func(p *BanterPage) any { return rowAt(p, "step:1").Tone }, ToneFail},
		"step: failed is fail":         {failed(tracker.ResFailed), func(p *BanterPage) any { return rowAt(p, "step:1").Tone }, ToneFail},
		"step: lost is fail":           {failed(tracker.ResLost), func(p *BanterPage) any { return rowAt(p, "step:1").Tone }, ToneFail},
		"step: done is plain":          {failed(tracker.ResDone), func(p *BanterPage) any { return rowAt(p, "step:1").Tone }, Tone("")},
		"step: before shots first, after shots last": {
			feedItem(func(v *tracker.ItemView) {
				s := feedStepOf(1, tracker.StepDesign, tracker.ResDone, &tracker.Output{})
				s.Role = "designer"
				v.Steps = []tracker.Step{s}
				v.Artifacts = []tracker.Artifact{artOf(1, 1, tracker.ArtShot, "a/after-page.png"), artOf(2, 1, tracker.ArtShot, "a/other.png"),
					artOf(3, 1, tracker.ArtShot, "a/Before_page.png")}
			}),
			func(p *BanterPage) any { return rowAt(p, "step:1").Files },
			[]Attachment{viewShot(3, "Before · page.png", "Before", "page", 0),
				viewShot(2, agents.Of("designer").Nick+" · other.png", "", "other", 0), viewShot(1, "After · page.png", "After", "page", 0)},
		},
		"step: a mockup and its result are one view": {
			feedItem(func(v *tracker.ItemView) {
				v.Steps = []tracker.Step{feedStepOf(1, tracker.StepDesign, tracker.ResDone, &tracker.Output{})}
				v.Artifacts = []tracker.Artifact{artOf(1, 1, tracker.ArtShot, "a/result-done-when-6-390.png"),
					artOf(2, 1, tracker.ArtShot, "a/mockup-done-when-6-390.png")}
			}),
			func(p *BanterPage) any { return rowAt(p, "step:1").Files },
			[]Attachment{viewShot(2, "Mockup · done-when-6-390.png", "Mockup", "done-when-6", 390),
				viewShot(1, "Result · done-when-6-390.png", "Result", "done-when-6", 390)},
		},
		"step: variant shots by letter between before and the others": {
			feedItem(func(v *tracker.ItemView) {
				s := feedStepOf(1, tracker.StepMockup, tracker.ResQuestion, &tracker.Output{})
				s.Role = "designer"
				v.Steps = []tracker.Step{s}
				v.Artifacts = []tracker.Artifact{artOf(1, 1, tracker.ArtMockup, "a/variant-b-desk-1488.png"), artOf(2, 1, tracker.ArtMockup, "a/other.png"),
					artOf(3, 1, tracker.ArtMockup, "a/variant-a-1488-desk.png"), artOf(4, 1, tracker.ArtMockup, "a/before-desk_1488.png"),
					artOf(5, 1, tracker.ArtMockup, "a/variant-b-430.png")}
			}),
			func(p *BanterPage) any { return rowAt(p, "step:1").Files },
			[]Attachment{viewShot(4, "Before · desk_1488.png", "Before", "desk", 1488),
				viewShot(3, "Variant A · 1488-desk.png", "Variant A", "desk", 1488),
				viewShot(1, "Variant B · desk-1488.png", "Variant B", "desk", 1488),
				viewShot(5, "Variant B · 430.png", "Variant B", "", 430),
				viewShot(2, agents.Of("designer").Nick+" · other.png", "", "other", 0)},
		},
		"call: who asked, the question and the typed answer": {
			call(`{"agent":"sage","caller":{"agent":"architect"},"question":"which way?","tokens":80000,"minutes":4,"model":"fable",
				"answer":{"result":"answer","answer":"split the hook","why":["a.go:3"],"flip":"a test","risks":["slower start"]}}`),
			func(p *BanterPage) any { return rowAt(p, "call:9") },
			&FeedComment{ID: feedCall + 9, TS: 300, Who: "sage", Kind: kindAnswered, Model: "fable",
				Text: "asked by " + agents.Of("architect").Nick + " · 80k tokens · 4m · fable\n\nwhich way?\n\n**answer** split the hook\n- a.go:3\nWould change it: a test\nRisks:\n- slower start"},
		},
		"call: no answer, the question cut to 12 lines": {
			call(`{"agent":"sage","question":` + strings.ReplaceAll(`"`+longQuestion+`"`, "\n", `\n`) + `,"end":"timeout"}`),
			func(p *BanterPage) any { return rowAt(p, "call:9") },
			&FeedComment{ID: feedCall + 9, TS: 300, Who: "sage", Kind: "gave no answer",
				Text: "asked by item:7:architect:2\n\n" + strings.Repeat("q\n", 12) + "…\n\nNo answer: timeout"},
		},
		"event: a wait for the user with its ref": {waits(tracker.WaitUserAction, "REF-1"), func(p *BanterPage) any { return lineAt(p, "event:1") },
			feedLine("waits for", "you: REF-1", ToneYou, "working → waiting")},
		"event: each dep with #": {waits(tracker.WaitDep, "4, #5"), func(p *BanterPage) any { return lineAt(p, "event:1").Text }, "#4 #5"},
		"event: a Next dep":      {waits(tracker.WaitDep, "#4 next:7"), func(p *BanterPage) any { return lineAt(p, "event:1").Text }, "#4 Next #7"},
		"event: granted files": {withEvents(tracker.KindPart, feedEvent(1, tracker.EventGranted, `{"files":["a.go","b.go"]}`, "")),
			func(p *BanterPage) any { return lineAt(p, "event:1").Text }, "a.go · b.go"},
		"event: a feature":       {waits(tracker.WaitFeature, ""), func(p *BanterPage) any { return lineAt(p, "event:1").Text }, "a feature"},
		"event: a named feature": {waits(tracker.WaitFeature, "kind"), func(p *BanterPage) any { return lineAt(p, "event:1").Text }, "kind"},
		"event: an asleep feature wakes": {waits(tracker.WaitFeature, "kind"), func(p *BanterPage) any { return lineAt(p, "event:1") },
			feedLine("wakes", "kind", "", "working → waiting")},
		"event: another feature asleep": {waits(tracker.WaitFeature, "kind"), func(p *BanterPage) any { return lineAt(p, "event:1") },
			feedLine("waits for", "kind", "", "working → waiting")},
		"event: the devkube":    {waits(tracker.WaitDevkube, ""), func(p *BanterPage) any { return lineAt(p, "event:1").Text }, "the devkube"},
		"event: the MR":         {waits(tracker.WaitMR, ""), func(p *BanterPage) any { return lineAt(p, "event:1").Text }, "the MR"},
		"event: the author":     {waits(tracker.WaitAuthor, ""), func(p *BanterPage) any { return lineAt(p, "event:1").Text }, "the author"},
		"event: a reload":       {waits(tracker.WaitReload, ""), func(p *BanterPage) any { return lineAt(p, "event:1").Text }, "a reload"},
		"event: another reason": {waits("some_thing", "x"), func(p *BanterPage) any { return lineAt(p, "event:1").Text }, "some thing x"},
		"event: asking waits for the user": {move(tracker.KindIssue, "asking", `{}`), func(p *BanterPage) any { return lineAt(p, "event:1") },
			feedLine("waits for", "you", ToneYou, "working → asking")},
		"event: back to work":  {move(tracker.KindIssue, "working", `{}`), func(p *BanterPage) any { return lineAt(p, "event:1").What }, "back to work"},
		"event: done":          {move(tracker.KindIssue, "done", `{}`), func(p *BanterPage) any { return lineAt(p, "event:1").What }, "closed as done"},
		"event: won't fix":     {move(tracker.KindIssue, "wontfix", `{}`), func(p *BanterPage) any { return lineAt(p, "event:1").What }, "closed as won't fix"},
		"event: landed":        {move(tracker.KindIssue, "landed", `{}`), func(p *BanterPage) any { return lineAt(p, "event:1").What }, "landed"},
		"event: another state": {move(tracker.KindIssue, "groomed", `{}`), func(p *BanterPage) any { return lineAt(p, "event:1").What }, "moved to groomed"},
		"event: merged into": {withEvents(tracker.KindIssue, feedEvent(1, tracker.EventState, `{"into":9}`, "")),
			func(p *BanterPage) any { return lineAt(p, "event:1") }, feedLine("merged", "into #9", "", "")},
		"event: an issue's problem names the steward": {withEvents(tracker.KindIssue, feedEvent(1, tracker.EventProblem, `{}`, "needs you: user comment")),
			func(p *BanterPage) any { return lineAt(p, "event:1") }, feedLine("problem", "needs steward: user comment", ToneFail, "")},
		"event: a part's problem names the foreman": {withEvents(tracker.KindPart, feedEvent(1, tracker.EventProblem, `{}`, "needs you: user comment")),
			func(p *BanterPage) any { return lineAt(p, "event:1").Text }, "needs foreman: user comment"},
		"event: a part's groom": {withEvents(tracker.KindPart, feedEvent(1, tracker.EventGroomed, `{"version":1,"size":"S"}`, "")),
			func(p *BanterPage) any { return lineAt(p, "event:1") }, feedLine("groomed", "v1 · size S", "", "")},
		"event: no groom line on an issue": {withEvents(tracker.KindIssue, feedEvent(1, tracker.EventGroomed, `{"version":1}`, "")),
			func(p *BanterPage) any { return lineAt(p, "event:1") }, (*FeedLine)(nil)},
		"event: no groom doc line on an issue": {withEvents(tracker.KindIssue, feedEvent(1, tracker.EventDoc, `{"kind":"groom","version":2}`, "")),
			func(p *BanterPage) any { return lineAt(p, "event:1") }, (*FeedLine)(nil)},
		"event: another doc is written": {withEvents(tracker.KindIssue, feedEvent(1, tracker.EventDoc, `{"kind":"plan","version":1}`, "")),
			func(p *BanterPage) any { return lineAt(p, "event:1") }, feedLine("wrote", "plan v1", "", "")},
		"event: an error's first line": {withEvents(tracker.KindIssue, feedEvent(1, eventError, `{}`, "steward #7: land failed\nsecond line")),
			func(p *BanterPage) any { return lineAt(p, "event:1") }, feedLine("error", "steward #7: land failed", ToneFail, "")},
		"event: a GitLab MR as !N": {withEvents(tracker.KindPart, feedEvent(1, tracker.EventMR, `{"mr":"https://h/g/svc/-/merge_requests/12"}`, "")),
			func(p *BanterPage) any { return lineAt(p, "event:1") }, feedLine("linked MR", "!12", "", "")},
		"event: another MR link as is": {withEvents(tracker.KindPart, feedEvent(1, tracker.EventMR, `{"mr":"https://h/pull/3"}`, "")),
			func(p *BanterPage) any { return lineAt(p, "event:1").Text }, "https://h/pull/3"},
		"event: a rerun": {withEvents(tracker.KindIssue, feedEvent(1, tracker.EventRetried, `{"step":"code"}`, "")),
			func(p *BanterPage) any { return lineAt(p, "event:1") }, feedLine("reran", "code", "", "")},
		"event: a skip to Land with its findings issue": {withEvents(tracker.KindIssue, feedEvent(1, tracker.EventAccepted, `{"child":12}`, "")),
			func(p *BanterPage) any { return lineAt(p, "event:1") }, feedLine("skipped to Land", "findings in #12", ToneDone, "")},
		"event: the deputy took the question": {verdictEvent("asked"), func(p *BanterPage) any { return lineAt(p, "event:1") },
			feedLine("took the question", "and asked "+agents.Of(tracker.RoleSage).Nick, "", "")},
		"event: no line for an ended run":   {verdictEvent("ended"), func(p *BanterPage) any { return lineAt(p, "event:1") }, (*FeedLine)(nil)},
		"event: no line for a compared one": {verdictEvent("compared"), func(p *BanterPage) any { return lineAt(p, "event:1") }, (*FeedLine)(nil)},
		"event: no line for a freed one":    {verdictEvent("freed"), func(p *BanterPage) any { return lineAt(p, "event:1") }, (*FeedLine)(nil)},
		"event: a rebase": {withEvents(tracker.KindIssue, feedEvent(1, tracker.EventRebased, `{}`, "onto abc")),
			func(p *BanterPage) any { return lineAt(p, "event:1") }, feedLine("rebased", "onto abc", "", "")},
		"event: another kind by its name": {withEvents(tracker.KindIssue, feedEvent(1, "item.settled", `{}`, "")),
			func(p *BanterPage) any { return lineAt(p, "event:1") }, feedLine("settled", "", "", "")},
		"review: the first facts": {reviews, func(p *BanterPage) any { return lineAt(p, "event:1") },
			feedLine("review", "pipeline running · draft · new head", "", "")},
		"review: what changed since": {reviews, func(p *BanterPage) any { return lineAt(p, "event:2").Text },
			"pipeline success · ready · reviewer bob"},
		"review: a verdict, an approve and a reply": {reviews, func(p *BanterPage) any { return lineAt(p, "event:3").Text },
			"verdict approve · approved automatically · new head · author replied"},
		"review: a repeat draws nothing": {reviews, func(p *BanterPage) any { return lineAt(p, "event:4") }, (*FeedLine)(nil)},
		"page: the filing's files, then each row's oldest first, with each row's place": {extras,
			func(p *BanterPage) any {
				urls := make([]string, 0, len(p.Files))
				for _, f := range p.Files {
					urls = append(urls, f.URL[len(f.URL)-1:])
				}

				return []any{urls, p.Filed.View, rowAt(p, "step:1").View, rowAt(p, "step:2").View,
					rowAt(p, "comment:1").View}
			},
			[]any{[]string{"1", "3", "4", "2"}, 1, 2, 3, 4},
		},
		"page: a step's shots carry their row, uploads none": {extras,
			func(p *BanterPage) any {
				rows := make([]int, 0, len(p.Files))
				for _, f := range p.Files {
					rows = append(rows, f.Row)
				}

				return rows
			},
			[]int{0, 2, 3, 0},
		},
		"page: an ask to land on a step without files shows the newest design's": {extras,
			func(p *BanterPage) any { return p.Shots.ID }, int64(feedStep + 2)},
		"page: an ask offering no land shows its own step": {unlanded,
			func(p *BanterPage) any { return p.Shots.ID }, int64(feedStep + 3)},
		"page: no shots without an open ask": {comment(""), func(p *BanterPage) any { return p.Shots }, (*FeedComment)(nil)},
	} {
		p, err := IssueBanter(c.v, nil, nil, "", DefaultLimits().Window, asleep[name]...)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		if got := c.pick(p); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\n got %#v\nwant %#v", name, got, c.want)
		}
	}
}

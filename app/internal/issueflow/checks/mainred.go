package checks

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"patrol/internal/tracker"
)

var (
	scriptFail = regexp.MustCompile(`(?m)^FAIL (\S+) \(([^,]+)s, exit (-?\d+)\)$`)
	makeStar   = regexp.MustCompile(`make(?:\[\d+\])?: \*{3} .*`)
)

// blockLines is how many lines of one ui-check script's error a main-red body keeps, from each end.
const blockLines = 20

// mainRedSection is the failure part of a main-red issue's body: the failed command and make target with its exit and
// error, the failed tests, the saved files, and each command of the run. What it cannot single out it says so.
func mainRedSection(f *failedRun, runs []tracker.CheckRun) string {
	var detail string
	if f != nil {
		detail = failureDetail(f)
	}

	return redSection(f, detail, runs)
}

// mainRerunSection is mainRedSection with main's rerun of the red names in place of the branch run's failures.
func mainRerunSection(f *failedRun, red mainFailed, runs []tracker.CheckRun) string {
	var b strings.Builder

	for _, name := range red.names {
		full, _ := goFailure(red.out, nil, name)
		fmt.Fprintf(&b, "\nFailed on main, `%s`:\n```\n%s\n```\n", name, cutBlock(full))
	}

	return redSection(f, b.String(), runs)
}

func redSection(f *failedRun, detail string, runs []tracker.CheckRun) string {
	var b strings.Builder

	if f == nil {
		b.WriteString("No failed command was kept: read the run's event for the commands.\n")
		b.WriteString(detail)
	} else {
		fmt.Fprintf(&b, "Failed command: `%s` (make target %s), exit %d.\n", f.cmd, lastWord(f.cmd), f.exit)

		if line := makeStar.FindString(f.tail); line != "" {
			fmt.Fprintf(&b, "make: `%s`\n", line)
		}

		b.WriteString(detail)
		b.WriteString(savedLines(f))
	}

	b.WriteString(runsLines(runs))

	return strings.TrimRight(b.String(), "\n") + "\n"
}

// lastWord is the last word of a make command's text, its target.
func lastWord(cmd string) string {
	f := strings.Fields(cmd)
	if len(f) == 0 {
		return "?"
	}

	return f[len(f)-1]
}

// failureDetail names the failed tests and scripts with their errors, or says it could not.
func failureDetail(f *failedRun) string {
	var b strings.Builder

	if len(f.events) > 0 {
		if report, _ := failureReport(f.events); report != "" {
			b.WriteString("\n" + report + "\n")
		}
	}

	if len(f.unfinished) > 0 {
		fmt.Fprintf(&b, "\nPackages that started and have no result: %s\n", strings.Join(f.unfinished, ", "))
	}

	out := ansiCode.ReplaceAllString(f.full, "")
	blocks := scriptBlocks(out)

	for _, bl := range blocks {
		fmt.Fprintf(&b, "\nScript `%s` failed (exit %s, %ss):\n```\n%s\n```\n", bl.script, bl.exit, bl.took, bl.text)
	}

	for _, t := range failedUITests(f.vitest) {
		fmt.Fprintf(&b, "\nFailed vitest test `%s` in %s:\n```\n%s\n```\n", t.Name, t.File, t.Error)
	}

	if b.Len() == 0 {
		b.WriteString("\nNo failed test or script error could be singled out of the output; its tail:\n```\n" +
			tailLines(ansiCode.ReplaceAllString(dropPassLines(f.tail), ""), checkTailLines) + "\n```\n")
	}

	return b.String()
}

type scriptBlock struct{ script, took, exit, text string }

// scriptBlocks are the `FAIL SCRIPT (Ns, exit C)` blocks of ui-check's output; a long one keeps its first and last lines.
func scriptBlocks(out string) []scriptBlock {
	at := scriptFail.FindAllStringSubmatchIndex(out, -1)
	blocks := make([]scriptBlock, 0, len(at))

	for k, m := range at {
		end := len(out)
		if k+1 < len(at) {
			end = at[k+1][0]
		}

		text := out[m[1]:end]
		if cut, _, ok := strings.Cut(text, "\nfailed steps:"); ok {
			text = cut
		}

		blocks = append(blocks, scriptBlock{script: out[m[2]:m[3]], took: out[m[4]:m[5]], exit: out[m[6]:m[7]],
			text: cutBlock(strings.TrimSpace(text))})
	}

	return blocks
}

// cutBlock keeps the first and last blockLines lines of a long text.
func cutBlock(text string) string {
	lines := strings.Split(text, "\n")
	if len(lines) <= 2*blockLines {
		return text
	}

	return strings.Join(lines[:blockLines], "\n") + fmt.Sprintf("\n… %d lines cut …\n", len(lines)-2*blockLines) +
		strings.Join(lines[len(lines)-blockLines:], "\n")
}

// uiFailure is a failed vitest test of a file.
type uiFailure struct{ File, Name, Error string }

// failedUITests are the failed tests, and a file's own errors as tests with no name, of the vitest reporter's JSON.
func failedUITests(vitest []byte) []uiFailure {
	var files []tracker.FileTime
	if json.Unmarshal(vitest, &files) != nil {
		return nil
	}

	var out []uiFailure

	for _, f := range files {
		for _, t := range f.Failures {
			out = append(out, uiFailure{File: f.File, Name: t.Name, Error: t.Error})
		}

		for _, e := range f.Errors {
			out = append(out, uiFailure{File: f.File, Name: "(module error)", Error: e})
		}
	}

	return out
}

// savedLines names the saved files of a failed command.
func savedLines(f *failedRun) string {
	var b strings.Builder

	b.WriteString("\n")

	if f.saved.log != "" {
		fmt.Fprintf(&b, "The whole output is saved at `%s`.\n", f.saved.log)
	}

	if f.saved.json != "" {
		fmt.Fprintf(&b, "The test JSON is saved at `%s`.\n", f.saved.json)
	}

	if f.saved.err != "" {
		fmt.Fprintf(&b, "Saving the output failed: %s.\n", f.saved.err)
	}

	return b.String()
}

// runsLines lists each command of the run with its result, seconds and red files.
func runsLines(runs []tracker.CheckRun) string {
	if len(runs) == 0 {
		return ""
	}

	var b strings.Builder

	b.WriteString("\nCommands of the run:\n")

	for k := range runs {
		fmt.Fprintf(&b, "- `%s`: %s, %ds", runs[k].Cmd, runs[k].Result, runs[k].Seconds)

		if len(runs[k].Red) > 0 {
			fmt.Fprintf(&b, "; red files: %s", strings.Join(runs[k].Red, ", "))
		}

		b.WriteString("\n")
	}

	return b.String()
}

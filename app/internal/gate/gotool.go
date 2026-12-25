package gate

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// goTargets are the paths `go [-C DIR] fmt|mod|work|clean|get|build|test` writes; go reads -C only as the first flag
// before the subcommand or right after it, and the words after -args are the test binary's.
func goTargets(args []word) []string {
	dir := "."
	i := 0

	if d, j, ok := goChdir(args, 0, dir); ok {
		dir, i = d, j+1
	}

	for i < len(args) && strings.HasPrefix(args[i].Text, "-") {
		i++
	}

	if i >= len(args) {
		return nil
	}

	sub, rest := args[i].Text, args[i+1:]

	if d, j, ok := goChdir(rest, 0, dir); ok {
		dir, rest = d, rest[j+1:]
	}

	if sub == "mod" || sub == "work" {
		if d, j, ok := goChdir(rest, 1, dir); ok {
			dir, rest = d, append([]word{rest[0]}, rest[j+1:]...)
		}
	}

	if k := slices.IndexFunc(rest, func(w word) bool { return w.Text == "-args" || w.Text == "--args" }); k >= 0 {
		rest = rest[:k]
	}

	out := goSubTargets(sub, rest, dir)

	if slices.Contains([]string{"build", "test", "mod", "get", "list", "vet"}, sub) {
		out = append(out, goModfiles(rest, dir)...)
	}

	return out
}

// goModfiles are the files of -modfile=F and -modfile F (also with --), which go rewrites on a module change.
func goModfiles(args []word, dir string) []string {
	var out []string

	for i := 0; i < len(args); i++ {
		name, v, eq := strings.Cut(strings.TrimLeft(args[i].Text, "-"), "=")
		if !strings.HasPrefix(args[i].Text, "-") || name != "modfile" {
			continue
		}

		if !eq {
			if i+1 >= len(args) {
				out = append(out, unnamedTarget)

				continue
			}

			i++
			v = args[i].Text
		}

		out = append(out, joinBase(dir, v))
	}

	return out
}

func goSubTargets(sub string, rest []word, dir string) []string {
	switch sub {
	case "generate", "run":
		return []string{unnamedTarget}
	case "fmt":
		return fmtOperands(rest, dir)
	case "get", "clean":
		return []string{dir}
	case "mod":
		return goModTargets(rest, dir)
	case "work":
		return goWorkTargets(rest, dir)
	case "build":
		if o := goOutput(rest, dir); len(o) > 0 {
			return o
		}

		return []string{dir}
	case "test":
		return goTestTargets(rest, dir)
	}

	return nil
}

// goChdir reads a -C DIR option (-C, --C, with a space or =) at args[i]: the dir joined onto dir and the last index used.
func goChdir(args []word, i int, dir string) (newDir string, last int, ok bool) {
	if i >= len(args) {
		return dir, i, false
	}

	name, v, eq := strings.Cut(args[i].Text, "=")
	if name != "-C" && name != "--C" {
		return dir, i, false
	}

	if eq {
		return joinBase(dir, v), i, true
	}

	if i+1 < len(args) {
		return joinBase(dir, args[i+1].Text), i + 1, true
	}

	return dir, i, false
}

// goTestTargets are what go test writes: a -c or -o binary, the profile and trace files and the -outputdir.
func goTestTargets(args []word, dir string) []string {
	var out []string

	outDir, compile, profiles := dir, false, []string{}
	needBinary := false

	for i := 0; i < len(args); i++ {
		name, v, eq := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(args[i].Text, "-"), "-"), "test."), "=")
		if !strings.HasPrefix(args[i].Text, "-") {
			continue
		}

		switch name {
		case "c":
			compile = !eq || v != "false"
		case "outputdir", "coverprofile", "cpuprofile", "memprofile", "blockprofile", "mutexprofile", "trace":
			if !eq && i+1 < len(args) {
				i++
				v = args[i].Text
			}

			if name != "coverprofile" && name != "trace" && name != "outputdir" {
				needBinary = true // go test keeps the test binary in the cwd
			}

			if name == "outputdir" {
				outDir = joinBase(dir, v)
				out = append(out, outDir)
			} else {
				profiles = append(profiles, v)
			}
		}
	}

	for _, p := range profiles {
		out = append(out, joinBase(outDir, p))
	}

	out = append(out, goOutput(args, dir)...)

	if (compile || needBinary) && len(goOutput(args, dir)) == 0 {
		out = append(out, dir)
	}

	return out
}

// goModTargets are what `go mod init|tidy|edit|vendor` writes: the dir, an edit's file operands, a vendor's -o dir;
// tidy -diff writes nothing.
func goModTargets(args []word, dir string) []string {
	if len(args) == 0 || args[0].Text == "tidy" && goDiffOnly(args[1:]) {
		return nil
	}

	out := []string{dir}

	switch args[0].Text {
	case "init", "tidy":
	case "edit":
		valueFlags := []string{"go", "toolchain", "godebug", "require", "droprequire", "exclude", "dropexclude", "replace",
			"dropreplace", "retract", "dropretract", "tool", "droptool", "module"}

		for i := 1; i < len(args); i++ {
			t := args[i].Text
			if strings.HasPrefix(t, "-") {
				if name := strings.TrimLeft(t, "-"); slices.Contains(valueFlags, name) {
					i++
				}

				continue
			}

			out = append(out, joinBase(dir, t))
		}
	case "vendor":
		out = append(out, goOutput(args[1:], dir)...)
	default:
		return nil
	}

	return out
}

// goDiffOnly is the value of the last -diff or --diff flag.
func goDiffOnly(args []word) bool {
	on := false

	for _, a := range args {
		name, v, eq := strings.Cut(a.Text, "=")
		if name != "-diff" && name != "--diff" {
			continue
		}

		on = !eq
		if eq {
			on, _ = strconv.ParseBool(v)
		}
	}

	return on
}

// goWorkTargets are the dir and the path operands of `go work init|use|edit|sync|vendor`.
func goWorkTargets(args []word, dir string) []string {
	if len(args) == 0 || !slices.Contains([]string{"init", "use", "edit", "sync", "vendor"}, args[0].Text) {
		return nil
	}

	out := []string{dir}

	if args[0].Text == "sync" {
		out = append(out, unnamedTarget)
	}

	for _, a := range args[1:] {
		if !strings.HasPrefix(a.Text, "-") {
			out = append(out, joinBase(dir, a.Text))
		}
	}

	if args[0].Text == "edit" {
		out = append(out, goWorkEditPaths(args[1:], dir)...)
	}

	return out
}

// goWorkEditPaths are the dirs `go work edit` -use and -replace name; a bare module path is no dir.
func goWorkEditPaths(args []word, dir string) []string {
	var out []string

	for i, a := range args {
		name, v, eq := strings.Cut(strings.TrimLeft(a.Text, "-"), "=")
		if !strings.HasPrefix(a.Text, "-") || (name != "use" && name != "replace") {
			continue
		}

		if !eq && i+1 < len(args) {
			v = args[i+1].Text
		}

		if name == "replace" {
			_, v, _ = strings.Cut(v, "=")
			if !strings.ContainsRune(v, '/') && !strings.HasPrefix(v, ".") {
				continue
			}
		}

		if v != "" {
			out = append(out, joinBase(dir, v))
		}
	}

	return out
}

// goOutput is the -o value of go build, test or mod vendor (-o, --o, with a space or =), joined onto the -C dir when relative.
func goOutput(args []word, dir string) []string {
	var out []string

	for i, a := range args {
		name, v, eq := strings.Cut(a.Text, "=")
		if name != "-o" && name != "--o" {
			continue
		}

		if !eq && i+1 < len(args) {
			v, eq = args[i+1].Text, true
		}

		if eq {
			out = append(out, joinBase(dir, v))
		}
	}

	return out
}

// fmtOperands are the absolute package operands of go fmt, else the dir it runs in.
func fmtOperands(args []word, dir string) []string {
	var out []string

	rel := true // no operand: the -C dir itself

	for _, a := range args {
		switch {
		case strings.HasPrefix(a.Text, "-"):
		case filepath.IsAbs(a.Text):
			out, rel = append(out, strings.TrimSuffix(a.Text, "/...")), false
		default:
			out, rel = append(out, dir), false
		}
	}

	if rel {
		out = append(out, dir)
	}

	return out
}

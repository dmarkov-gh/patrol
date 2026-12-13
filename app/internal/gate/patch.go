package gate

import (
	"path/filepath"
	"slices"
	"strings"
)

// patchGit says a git apply or am (not a check-only apply) writes the tree at the returned dir.
func patchGit(args []word, base string) (string, bool) {
	j := 0

	for ; j < len(args) && strings.HasPrefix(args[j].Text, "-"); j++ {
		if args[j].Text == "-C" && j+1 < len(args) {
			j++
			base = joinBase(base, args[j].Text)
		}
	}

	if j >= len(args) || (args[j].Text != "apply" && args[j].Text != "am") {
		return base, false
	}

	if args[j].Text == "am" {
		return base, !slices.ContainsFunc(args[j+1:], func(a word) bool {
			return slices.Contains([]string{"--abort", "--skip", "--quit", "--show-current-patch"}, a.Text) ||
				strings.HasPrefix(a.Text, "--show-current-patch=")
		})
	}

	return base, !checkOnly(args[j+1:])
}

// checkOnly says a git apply only reports.
func checkOnly(args []word) bool {
	has := func(fs ...string) bool {
		return slices.ContainsFunc(args, func(a word) bool { return slices.Contains(fs, a.Text) })
	}

	return has("--check", "--stat", "--numstat", "--summary") && !has("--apply")
}

// patchCmd says a patch run writes the tree at the returned dir.
func patchCmd(args []word, base string) (string, bool) {
	for i := 0; i < len(args); i++ {
		t := args[i].Text

		switch {
		case t == "--":
			return base, true
		case strings.HasPrefix(t, "--"):
			spec, v, eq, ok := resolveLong(t, patchLong())
			if !ok {
				continue
			}

			if spec.name == "--dry-run" || spec.name == "--check" {
				return base, false
			}

			if spec.kind == 'b' {
				continue
			}

			if !eq && i+1 < len(args) {
				i++
				v, eq = args[i].Text, true
			}

			if spec.kind == 'd' && eq {
				base = joinBase(base, v)
			}
		case strings.HasPrefix(t, "-") && t != "-":
			if patchCheckFlag(t) {
				return base, false
			}

			var (
				l byte
				v string
			)

			l, v, i = patchShort(args, i)
			if l == 'd' {
				base = joinBase(base, v)
			}
		}
	}

	return base, true
}

// patchCheckFlag says a short cluster holds -C before any option that takes a value.
func patchCheckFlag(t string) bool {
	for k := 1; k < len(t) && strings.IndexByte("BdDFgioprVxYz", t[k]) < 0; k++ {
		if t[k] == 'C' {
			return true
		}
	}

	return false
}

// patchLong are the long options of patch, writers first.
func patchLong() []longSpec {
	specs := make([]longSpec, 0, 48) //nolint:mnd // the table below
	specs = append(specs, longSpec{"--output", 'f'}, longSpec{"--reject-file", 'f'}, longSpec{"--prefix", 'p'},
		longSpec{"--basename-prefix", 'p'}, longSpec{"--directory", 'd'})

	for _, o := range []string{
		"--strip", "--input", "--fuzz", "--define", "--ifdef", "--suffix", "--version-control", "--reject-format", "--quoting-style",
		"--read-only", "--get", "--debug",
	} {
		specs = append(specs, longSpec{o, 'v'})
	}

	for _, o := range []string{
		"--reverse", "--forward", "--remove-empty-files", "--ignore-whitespace", "--binary", "--normal", "--context", "--ed",
		"--unified", "--merge", "--backup", "--backup-if-mismatch", "--no-backup-if-mismatch", "--dry-run", "--check", "--force",
		"--batch", "--set-time", "--set-utc", "--silent", "--quiet", "--verbose", "--posix", "--follow-symlinks",
		"--help", "--version",
	} {
		specs = append(specs, longSpec{o, 'b'})
	}

	return specs
}

// patchShort is the first option in a patch short cluster at args[i] that takes a value (the rest of the word, else the
// next word), its value and the last word index used; letter 0 when there is none.
func patchShort(args []word, i int) (letter byte, val string, last int) {
	t := args[i].Text

	for k := 1; k < len(t); k++ {
		if strings.IndexByte("BdDFgioprVxYz", t[k]) < 0 {
			continue
		}

		if v := t[k+1:]; v != "" {
			return t[k], v, i
		}

		if i+1 < len(args) {
			return t[k], args[i+1].Text, i + 1
		}

		return 0, "", i
	}

	return 0, "", i
}

// patchFiles are the files patch writes.
func patchFiles(args []word) []string {
	var out []string

	operand := false

	for i := 0; i < len(args); i++ {
		t := args[i].Text

		switch {
		case t == "--":
			if !operand && i+1 < len(args) {
				out = append(out, args[i+1].Text)
			}

			return out
		case strings.HasPrefix(t, "--"):
			spec, v, eq, ok := resolveLong(t, patchLong())
			if !ok || spec.kind == 'b' {
				continue
			}

			if !eq && i+1 < len(args) {
				i++
				v, eq = args[i].Text, true
			}

			switch {
			case !eq:
			case spec.kind == 'f':
				out = append(out, v)
			case spec.kind == 'p':
				out = append(out, v+"x")
			}
		case strings.HasPrefix(t, "-"):
			var (
				l byte
				v string
			)

			l, v, i = patchShort(args, i)

			switch l {
			case 'o', 'r':
				out = append(out, v)
			case 'B', 'Y':
				out = append(out, v+"x")
			}
		case !operand:
			operand = true

			out = append(out, t)
		}
	}

	return slices.DeleteFunc(out, func(s string) bool { return s == "-" })
}

func joinBase(base, p string) string {
	if filepath.IsAbs(p) {
		return p
	}

	return filepath.Join(base, p)
}

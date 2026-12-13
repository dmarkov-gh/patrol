package gate

import (
	"path/filepath"
	"slices"
	"strings"
)

// curlFileOpts are the long options, besides --output, whose value is a file curl writes.
func curlFileOpts() []string {
	return []string{
		"--dump-header", "--cookie-jar", "--trace", "--trace-ascii", "--stderr", "--etag-save", "--libcurl", "--hsts", "--alt-svc",
		"--ssl-sessions",
	}
}

// longSpec is a long option of a getopt_long tool; kind: f file value, p file-prefix value, d dir value, v other value,
// w write-out value, x config or variable value, n flag that writes into the cwd, b other flag.
type longSpec struct {
	name string
	kind byte
}

// resolveLong reads a --name[=value] word as getopt_long does: the option named exactly, else the first one it
// abbreviates; list writers first, so an ambiguous prefix reads as a writer.
func resolveLong(t string, specs []longSpec) (spec longSpec, val string, eq, ok bool) {
	name, val, eq := strings.Cut(t, "=")
	if len(name) <= len("--") || !strings.HasPrefix(name, "--") {
		return longSpec{}, "", false, false
	}

	for _, c := range specs {
		if c.name == name {
			return c, val, eq, true
		}
	}

	for _, c := range specs {
		if strings.HasPrefix(c.name, name) {
			return c, val, eq, true
		}
	}

	return longSpec{}, "", false, false
}

// optName is the option word before any =.
func optName(t string) string {
	name, _, _ := strings.Cut(t, "=")

	return name
}

// longValue is the value of the long option at args[i] when it is full or an abbreviation of it: attached after =, else the next word.
func longValue(args []word, i int, full string) (v string, sep, ok bool) {
	name, v, eq := strings.Cut(args[i].Text, "=")

	switch {
	case !abbrevOf(name, full):
		return "", false, false
	case eq:
		return v, false, true
	case i+1 < len(args):
		return args[i+1].Text, true, true
	}

	return "", false, false
}

// abbrevOf says name is full or a prefix of it, past the bare --.
func abbrevOf(name, full string) bool { return len(name) > len("--") && strings.HasPrefix(full, name) }

func curlLong() []longSpec {
	specs := []longSpec{
		{"--output", 'f'}, {"--output-dir", 'd'}, {"--remote-name", 'n'}, {"--remote-name-all", 'n'}, {"--write-out", 'w'},
		{"--config", 'x'}, {"--variable", 'x'},
	}

	for _, o := range curlFileOpts() {
		specs = append(specs, longSpec{o, 'f'})
	}

	return append(specs, longSpec{"--cookie", 'v'}, longSpec{"--ssl", 'b'})
}

// curlOutputs are the files curl writes; a relative extra one is targeted as given and joined onto --output-dir.
func curlOutputs(args []word) []string { //nolint:gocyclo // one option table
	var out, extra []string

	dir := ""

	for i := 0; i < len(args); i++ {
		t := args[i].Text

		switch {
		case strings.HasPrefix(t, "--"):
			extra = append(extra, expandWrites(t)...)

			spec, v, eq, ok := resolveLong(t, curlLong())
			if !ok || spec.kind == 'b' {
				continue
			}

			if spec.kind == 'n' {
				out = append(out, ".")

				continue
			}

			if !eq && i+1 < len(args) {
				i++
				v, eq = args[i].Text, true
			}

			switch {
			case !eq || spec.kind == 'v':
			case spec.name == "--output-dir":
				dir = v
			case spec.name == "--output":
				out = append(out, v)
			case spec.kind == 'w':
				extra = append(extra, writeOutFiles(v)...)
			case spec.kind == 'x':
				extra = append(extra, configWrites(spec.name, v)...)
			default:
				extra = append(extra, v)
			}
		case strings.HasPrefix(t, "-"):
			var o, e []string

			o, e, i = curlCluster(args, i)
			out = append(out, o...)
			extra = append(extra, e...)
		}
	}

	out = slices.DeleteFunc(out, func(s string) bool { return s == "-" })
	extra = slices.DeleteFunc(extra, func(s string) bool { return s == "-" || s == "%" })

	if dir != "" {
		for i, s := range out {
			if !filepath.IsAbs(s) {
				out[i] = filepath.Join(dir, s)
			}
		}

		for _, s := range extra {
			if !filepath.IsAbs(s) {
				out = append(out, filepath.Join(dir, s))
			}
		}
	}

	return append(out, extra...)
}

// expandWrites: a --expand-* option makes curl read a variable or file that can hold any output option.
func expandWrites(opt string) []string {
	if strings.HasPrefix(opt, "--expand") {
		return []string{unnamedTarget}
	}

	return nil
}

// configWrites: a --config file or a --variable name@FILE holds options the walk cannot see.
func configWrites(name, v string) []string {
	if name == "--config" || strings.Contains(v, "@") {
		return []string{unnamedTarget}
	}

	return nil
}

// writeOutFiles are the %output{FILE} files of a --write-out value; @FILE is unnamed.
func writeOutFiles(v string) []string {
	var out []string

	if strings.HasPrefix(v, "@") {
		out = append(out, unnamedTarget)
	}

	for {
		_, rest, found := strings.Cut(v, "%output{")
		if !found {
			return out
		}

		f, after, closed := strings.Cut(rest, "}")
		if !closed {
			f = rest
		}

		out, v = append(out, strings.TrimPrefix(f, ">>")), after
	}
}

// curlCluster is the files of the short options in args[i] (-o, -O; extra: -D, -c, -w; refused: -K) and the last word index it used.
func curlCluster(args []word, i int) (out, extra []string, last int) {
	t := args[i].Text

	for k, r := range t[1:] {
		rest := t[k+2:]

		if r == 'O' {
			out = append(out, ".")
		}

		if !strings.ContainsRune("AbcCdDeEFHKmoPQrTuUwXxyYzt", r) {
			continue
		}

		v := rest

		if rest == "" && i+1 < len(args) {
			i++ // the next word is the value
			v = args[i].Text
		}

		switch {
		case v == "":
		case r == 'o':
			out = append(out, v)
		case r == 'D' || r == 'c':
			extra = append(extra, v)
		case r == 'w':
			extra = append(extra, writeOutFiles(v)...)
		}

		if r == 'K' {
			extra = append(extra, unnamedTarget)
		}

		break // the rest of the word is this option's value
	}

	return out, extra, i
}

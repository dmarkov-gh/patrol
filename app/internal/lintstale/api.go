package lintstale

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// module hashes each in-module package's API once: what an importer's lint sees of its non-test files.
type module struct {
	root, path string
	apis       map[string]*api // by import path
}

type api struct{ name, sum string }

// source is one parsed non-test file.
type source struct {
	src     []byte
	fset    *token.FileSet
	file    *ast.File
	imports map[string]string // by the name the file uses
}

// decl is a package-level declaration: its text and the nodes whose names it reaches.
type decl struct {
	in   *source
	text string
	walk []ast.Node
}

// walker gathers one API: the exported declarations and what they reach by name.
type walker struct {
	names map[string][]*decl
	queue []*decl
	seen  map[*decl]bool
	refs  map[string]bool // imported paths
}

func newModule(root string) (*module, error) {
	m := &module{root: root, apis: map[string]*api{}}

	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return nil, fmt.Errorf("lintstale: %w", err)
	}

	for line := range strings.Lines(string(data)) {
		if f := strings.Fields(line); len(f) > 1 && f[0] == "module" {
			m.path = strings.Trim(f[1], `"`)
		}
	}

	return m, nil
}

func (m *module) local(imp string) bool { return imp == m.path || strings.HasPrefix(imp, m.path+"/") }

// imports are the in-module paths a file imports.
func (m *module) imports(data []byte) []string {
	// a file that does not parse fails the lint itself
	f, _ := parser.ParseFile(token.NewFileSet(), "", data, parser.ImportsOnly)
	if f == nil {
		return nil
	}

	var out []string

	for _, spec := range f.Imports {
		if p, err := strconv.Unquote(spec.Path.Value); err == nil && m.local(p) {
			out = append(out, p)
		}
	}

	return out
}

func (m *module) api(imp string) *api {
	if a, ok := m.apis[imp]; ok {
		return a
	}

	a := &api{name: path.Base(imp)}
	m.apis[imp] = a // ends an import cycle

	w := &walker{names: map[string][]*decl{}, seen: map[*decl]bool{}, refs: map[string]bool{}}
	texts := m.read(w, a, filepath.Join(m.root, strings.TrimPrefix(imp, m.path)))

	for len(w.queue) > 0 {
		d := w.queue[0]
		w.queue = w.queue[1:]

		texts = append(texts, d.text)

		for _, n := range d.walk {
			w.inspect(d.in, n)
		}
	}

	slices.Sort(texts)

	h := sha256.New()
	for _, t := range texts {
		fmt.Fprintf(h, "%d\x00%s", len(t), t)
	}

	refs := make([]string, 0, len(w.refs))
	for p := range w.refs {
		refs = append(refs, p)
	}

	slices.Sort(refs)

	for _, p := range refs {
		sum := ""
		if m.local(p) {
			sum = m.api(p).sum
		}

		fmt.Fprintf(h, "%s\x00%s\x00", p, sum)
	}

	a.sum = hex.EncodeToString(h.Sum(nil))

	return a
}

// read indexes dir's declarations into w, queues the exported ones and returns the texts outside any declaration.
func (m *module) read(w *walker, a *api, dir string) (texts []string) {
	files, _ := filepath.Glob(filepath.Join(dir, "*.go"))

	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}

		data, err := os.ReadFile(name)
		if err != nil {
			continue
		}

		s := &source{src: data, fset: token.NewFileSet(), imports: map[string]string{}}

		s.file, err = parser.ParseFile(s.fset, name, data, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			texts = append(texts, string(data))

			continue
		}

		a.name = s.file.Name.Name
		texts = append(texts, deprecated(s.file.Doc))

		m.importNames(w, s)

		for _, d := range s.file.Decls {
			w.index(s, d)
		}
	}

	return texts
}

func (m *module) importNames(w *walker, s *source) {
	for _, spec := range s.file.Imports {
		p, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}

		var name string

		switch {
		case spec.Name != nil:
			name = spec.Name.Name
		case m.local(p):
			name = m.api(p).name
		default:
			name = path.Base(p)
			if v, ok := strings.CutPrefix(name, "v"); ok && v != "" && strings.Trim(v, "0123456789") == "" {
				name = path.Base(path.Dir(p))
			}

			name, _, _ = strings.Cut(name, ".")
		}

		if name == "." {
			w.refs[p] = true
		}

		s.imports[name] = p
	}
}

func (w *walker) index(s *source, d ast.Decl) {
	switch d := d.(type) {
	case *ast.FuncDecl:
		w.indexFunc(s, d)
	case *ast.GenDecl:
		if d.Tok == token.CONST {
			w.indexConsts(s, d)

			return
		}

		for _, spec := range d.Specs {
			w.indexSpec(s, d, spec) // an import spec is neither value nor type
		}
	}
}

func (w *walker) indexFunc(s *source, fn *ast.FuncDecl) {
	d := &decl{in: s, walk: []ast.Node{fn.Type}}
	d.text = "func " + s.tokens(fn.Name.Pos(), fn.Type.End()) + deprecated(fn.Doc)

	if fn.Recv != nil && len(fn.Recv.List) > 0 {
		recv := fn.Recv.List[0].Type
		d.text = "(" + s.tokens(recv.Pos(), recv.End()) + ") " + d.text
	} else {
		w.names[fn.Name.Name] = append(w.names[fn.Name.Name], d)
	}

	if fn.Name.IsExported() {
		w.add(d)
	}
}

// indexConsts takes the whole block, as iota counts its lines.
func (w *walker) indexConsts(s *source, gd *ast.GenDecl) {
	d := &decl{in: s, text: s.tokens(gd.Pos(), gd.End()) + s.deprecatedIn(gd.Doc, gd)}

	var names []*ast.Ident

	for _, spec := range gd.Specs {
		if v, ok := spec.(*ast.ValueSpec); ok {
			names = append(names, v.Names...)
			d.walk = append(d.walk, values(v)...)
		}
	}

	w.name(d, names)
}

func (w *walker) indexSpec(s *source, gd *ast.GenDecl, spec ast.Spec) {
	d := &decl{in: s, text: gd.Tok.String() + " " + s.tokens(spec.Pos(), spec.End()) + deprecated(gd.Doc)}

	switch spec := spec.(type) {
	case *ast.ValueSpec:
		d.text += s.deprecatedIn(spec.Doc, spec)
		d.walk = values(spec)
		w.name(d, spec.Names)
	case *ast.TypeSpec:
		d.text += s.deprecatedIn(spec.Doc, spec)
		d.walk = []ast.Node{spec.Type}

		if spec.TypeParams != nil {
			d.walk = append(d.walk, spec.TypeParams)
		}

		w.name(d, []*ast.Ident{spec.Name})
	}
}

func values(v *ast.ValueSpec) []ast.Node {
	var out []ast.Node

	if v.Type != nil {
		out = append(out, v.Type)
	}

	for _, e := range v.Values {
		out = append(out, e)
	}

	return out
}

func (w *walker) name(d *decl, names []*ast.Ident) {
	for _, n := range names {
		w.names[n.Name] = append(w.names[n.Name], d)
	}

	if slices.ContainsFunc(names, (*ast.Ident).IsExported) {
		w.add(d)
	}
}

func (w *walker) add(d *decl) {
	if !w.seen[d] {
		w.seen[d] = true
		w.queue = append(w.queue, d)
	}
}

// inspect queues what n names, skipping field and parameter names.
func (w *walker) inspect(s *source, n ast.Node) {
	ast.Inspect(n, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Field:
			w.inspect(s, n.Type)

			return false
		case *ast.SelectorExpr:
			if x, ok := n.X.(*ast.Ident); ok && s.imports[x.Name] != "" {
				w.refs[s.imports[x.Name]] = true
			} else {
				w.inspect(s, n.X)
			}

			return false
		case *ast.Ident:
			for _, d := range w.names[n.Name] {
				w.add(d)
			}
		}

		return true
	})
}

// tokens are the code in [from, to) without comments and layout.
func (s *source) tokens(from, to token.Pos) string {
	src := s.src[s.fset.Position(from).Offset:s.fset.Position(to).Offset]
	fset := token.NewFileSet()

	var (
		sc  scanner.Scanner
		out []string
	)

	sc.Init(fset.AddFile("", fset.Base(), len(src)), src, nil, 0)

	// a separator before a closing bracket or the end is layout
	trim := func() {
		for len(out) > 0 && (out[len(out)-1] == ";" || out[len(out)-1] == ",") {
			out = out[:len(out)-1]
		}
	}

	for {
		_, tok, lit := sc.Scan()

		switch tok { //nolint:exhaustive // the tokens that drop a separator
		case token.EOF:
			trim()

			return strings.Join(out, " ")
		case token.RPAREN, token.RBRACE, token.RBRACK:
			trim()
		}

		if tok == token.SEMICOLON || lit == "" {
			lit = tok.String()
		}

		out = append(out, lit)
	}
}

// deprecatedIn are the Deprecated: lines of doc and of the comments inside n.
func (s *source) deprecatedIn(doc *ast.CommentGroup, n ast.Node) string {
	out := []string{deprecated(doc)}

	for _, c := range s.file.Comments {
		if c.Pos() >= n.Pos() && c.End() <= n.End() {
			out = append(out, deprecated(c))
		}
	}

	return strings.Join(out, "")
}

func deprecated(doc *ast.CommentGroup) string {
	var out bytes.Buffer

	for line := range strings.Lines(doc.Text()) {
		if strings.HasPrefix(line, "Deprecated:") {
			out.WriteString("\n" + line)
		}
	}

	return out.String()
}

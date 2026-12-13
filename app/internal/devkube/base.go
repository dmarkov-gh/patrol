package devkube

import (
	"bytes"
	"context"
	"crypto/sha1" //nolint:gosec // the id of a git object
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"path/filepath"
	"strings"

	"patrol/internal/proc"
)

// Base looks up the file rel in a commit patrol trusts: its bytes, link when it is a symlink (the bytes then are its
// target), and ok=false when the commit lacks the file or an object on the way fails its hash.
type Base func(rel string) (data []byte, link, ok bool)

var errObject = errors.New("git object does not match its id")

const (
	modeTree = "40000"
	modeLink = "120000"
	sha1Hex  = 40
	sha256Hx = 64

	hexPerByte = 2
)

type treeEntry struct{ mode, name, oid string }

type gitObjects struct {
	root  string
	trees map[string][]treeEntry
}

// GitBase reads the commit sha from the object store of root. It re-hashes every object it reads, so refs, grafts,
// replace objects and a rewritten object file cannot stand in for the commit; an error means sha is not that commit.
func GitBase(ctx context.Context, root, sha string) (Base, error) {
	g := &gitObjects{root: root, trees: map[string][]treeEntry{}}

	body, err := g.object(ctx, "commit", sha)
	if err != nil {
		return nil, err
	}

	line, _, _ := strings.Cut(string(body), "\n")

	tree, ok := strings.CutPrefix(line, "tree ")
	if !ok || !validOID(tree, len(sha)) {
		return nil, fmt.Errorf("commit %s: no tree: %w", sha, errObject)
	}

	return func(rel string) ([]byte, bool, bool) { return g.lookup(ctx, tree, rel) }, nil
}

func validOID(oid string, n int) bool {
	if len(oid) != n || n != sha1Hex && n != sha256Hx {
		return false
	}

	for _, c := range oid {
		if c < '0' || c > '9' && c < 'a' || c > 'f' {
			return false
		}
	}

	return true
}

func objectID(typ string, body []byte, n int) string {
	var h hash.Hash

	if n == sha1Hex {
		h = sha1.New() //nolint:gosec // the id of a git object
	} else {
		h = sha256.New()
	}

	fmt.Fprintf(h, "%s %d\x00", typ, len(body))
	h.Write(body)

	return hex.EncodeToString(h.Sum(nil))
}

// object is the body of the object oid of type typ, verified against oid.
func (g *gitObjects) object(ctx context.Context, typ, oid string) ([]byte, error) {
	if !validOID(oid, len(oid)) {
		return nil, fmt.Errorf("%s id %q: %w", typ, oid, errObject)
	}

	if err := proc.CheckConfig(ctx, g.root); err != nil {
		return nil, fmt.Errorf("git config of %s: %w", g.root, err)
	}

	body, err := proc.OutputEnv(ctx, proc.GitEnviron(), "git", proc.GitArgs(ctx, g.root, "cat-file", typ, oid)...)
	if err != nil {
		return nil, fmt.Errorf("read %s %s: %w", typ, oid, err)
	}

	if objectID(typ, body, len(oid)) != oid {
		return nil, fmt.Errorf("%s %s: %w", typ, oid, errObject)
	}

	return body, nil
}

func (g *gitObjects) tree(ctx context.Context, oid string) ([]treeEntry, error) {
	if entries, ok := g.trees[oid]; ok {
		return entries, nil
	}

	body, err := g.object(ctx, "tree", oid)
	if err != nil {
		return nil, err
	}

	entries, err := parseTree(body, len(oid)/hexPerByte)
	if err != nil {
		return nil, fmt.Errorf("tree %s: %w", oid, err)
	}

	g.trees[oid] = entries

	return entries, nil
}

// parseTree reads `mode name\x00` followed by a raw id of rawLen bytes, per entry.
func parseTree(body []byte, rawLen int) ([]treeEntry, error) {
	var entries []treeEntry

	for len(body) > 0 {
		sp := bytes.IndexByte(body, ' ')
		nul := bytes.IndexByte(body, 0)

		if sp < 0 || nul < sp || len(body) < nul+1+rawLen {
			return nil, errObject
		}

		entries = append(entries, treeEntry{
			mode: string(body[:sp]),
			name: string(body[sp+1 : nul]),
			oid:  hex.EncodeToString(body[nul+1 : nul+1+rawLen]),
		})

		body = body[nul+1+rawLen:]
	}

	return entries, nil
}

func (g *gitObjects) entry(ctx context.Context, tree, name string) (treeEntry, bool) {
	entries, err := g.tree(ctx, tree)
	if err != nil {
		return treeEntry{}, false
	}

	for _, e := range entries {
		if e.name == name {
			return e, true
		}
	}

	return treeEntry{}, false
}

func (g *gitObjects) lookup(ctx context.Context, tree, rel string) (data []byte, link, ok bool) {
	parts := strings.Split(filepath.ToSlash(rel), "/")

	for _, p := range parts[:len(parts)-1] {
		e, found := g.entry(ctx, tree, p)
		if !found || e.mode != modeTree {
			return nil, false, false
		}

		tree = e.oid
	}

	e, found := g.entry(ctx, tree, parts[len(parts)-1])
	if !found || e.mode != modeLink && e.mode != "100644" && e.mode != "100755" {
		return nil, false, false
	}

	data, err := g.object(ctx, "blob", e.oid)
	if err != nil {
		return nil, false, false
	}

	return data, e.mode == modeLink, true
}

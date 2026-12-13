package proc

import (
	"bytes"
	"crypto/sha1" //nolint:gosec // git's own index checksum
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io/fs"
	"path/filepath"
)

const (
	indexHeader   = 12
	indexStatPart = 40
	sha1Size      = 20
	sha256Size    = 32
	extSigSize    = 4
	extHeader     = 8
	flagsSize     = 2
	nameMask      = 0xfff
	extendedFlag  = 0x4000
	typeMask      = 0o170000
	gitlinkType   = 0o160000
	varintMore    = 0x80
	varintBits    = 7
	padTo         = 8
	extendedSince = 3
	compressedV   = 4
)

// indexGitlinks is gitlinks read from top's index file itself; ok false when only git can say (a split or sparse
// index, an unknown version).
func indexGitlinks(top string) (paths []string, ok bool) {
	gitDir, _, found := gitDirs(top)
	if !found {
		return nil, false
	}

	data, err := readFile(filepath.Join(gitDir, "index"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, true
	}

	if err != nil {
		return nil, false
	}

	for _, size := range []int{sha1Size, sha256Size} {
		if paths, ok = parseIndexGitlinks(data, size); ok {
			return paths, true
		}
	}

	return nil, false
}

// parseIndexGitlinks reads an index whose object ids are size bytes; ok only when its entries, extensions and
// checksum account for every byte.
func parseIndexGitlinks(data []byte, size int) ([]string, bool) {
	if len(data) < indexHeader+size || !bytes.Equal(data[:4], []byte("DIRC")) || !indexSum(data, size) {
		return nil, false
	}

	version := binary.BigEndian.Uint32(data[4:8])
	if version < 2 || version > compressedV {
		return nil, false
	}

	count := binary.BigEndian.Uint32(data[8:12])
	body := data[:len(data)-size]
	pos := indexHeader

	var (
		paths []string
		prev  []byte
	)

	for range count {
		fixed := indexStatPart + size + flagsSize
		if pos+fixed > len(body) {
			return nil, false
		}

		mode := binary.BigEndian.Uint32(body[pos+24 : pos+28])
		flags := binary.BigEndian.Uint16(body[pos+indexStatPart+size : pos+fixed])
		start := pos
		pos += fixed

		if flags&extendedFlag != 0 {
			if version < extendedSince {
				return nil, false
			}

			pos += flagsSize
		}

		head := pos - start

		var name []byte

		name, pos = entryName(body, pos, version, prev)
		if pos < 0 || (flags&nameMask != nameMask && int(flags&nameMask) != len(name)) {
			return nil, false
		}

		if version < compressedV {
			// NUL padding takes the entry to a multiple of 8, at least one NUL.
			pos = start + (head+len(name)+padTo)&^(padTo-1)
			if pos > len(body) {
				return nil, false
			}
		}

		if mode&typeMask == gitlinkType {
			paths = append(paths, string(name))
		}

		prev = name
	}

	return paths, extensionsEnd(body, pos)
}

// entryName is the entry's path at pos and the position after its NUL; pos -1 when it is cut.
func entryName(body []byte, pos int, version uint32, prev []byte) (name []byte, next int) {
	var prefix []byte

	if version == compressedV {
		strip, n := indexVarint(body[pos:])
		if n == 0 || strip > len(prev) {
			return nil, -1
		}

		prefix = prev[:len(prev)-strip]
		pos += n
	}

	end := bytes.IndexByte(body[pos:], 0)
	if end < 0 {
		return nil, -1
	}

	name = append(append([]byte{}, prefix...), body[pos:pos+end]...)

	return name, pos + end + 1
}

// indexVarint is git's offset varint and its length; length 0 when it is cut.
func indexVarint(b []byte) (val, n int) {
	if len(b) == 0 {
		return 0, 0
	}

	val = int(b[0] & (varintMore - 1))

	for i := 0; b[i]&varintMore != 0; {
		i++
		if i >= len(b) || i > padTo {
			return 0, 0
		}

		val = ((val + 1) << varintBits) | int(b[i]&(varintMore-1))

		if b[i]&varintMore == 0 {
			return val, i + 1
		}
	}

	return val, 1
}

// extensionsEnd says the extensions from pos fill body exactly and hide no entries: a split index ("link") or a
// sparse one ("sdir") keeps entries elsewhere.
func extensionsEnd(body []byte, pos int) bool {
	for pos < len(body) {
		if pos+extHeader > len(body) {
			return false
		}

		sig := string(body[pos : pos+extSigSize])
		if sig == "link" || sig == "sdir" {
			return false
		}

		pos += extHeader + int(binary.BigEndian.Uint32(body[pos+extSigSize:pos+extHeader]))
	}

	return pos == len(body)
}

// indexSum checks the trailing checksum; index.skipHash writes zeros.
func indexSum(data []byte, size int) bool {
	body, sum := data[:len(data)-size], data[len(data)-size:]
	if bytes.Equal(sum, make([]byte, size)) {
		return true
	}

	if size == sha1Size {
		got := sha1.Sum(body) //nolint:gosec // git's own index checksum

		return bytes.Equal(got[:], sum)
	}

	got := sha256.Sum256(body)

	return bytes.Equal(got[:], sum)
}

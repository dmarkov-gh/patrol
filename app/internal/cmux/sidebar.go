package cmux

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"patrol/internal/workerset"
)

var ErrSidebar = errors.New("sidebar")

const rootLine = "const ROOT = "

// SidebarPath is where cmux reads the patrol sidebar.
func SidebarPath(home string) string {
	return filepath.Join(home, ".config", "cmux", "sidebars", "patrol.js")
}

func marker(root string) string {
	return "// Installed by patrol from " + root + "/cmux/patrol.js; edit that file, patrol refreshes this copy.\n"
}

// RenderSidebar is the sidebar source with the checkout root in its one `const ROOT = ` line, the marker first.
func RenderSidebar(root string, src []byte) ([]byte, error) {
	if !workerset.SafeRoot(root) {
		return nil, fmt.Errorf("%w: root %q has characters outside [A-Za-z0-9._/+@_-]", ErrSidebar, root)
	}

	lines := strings.Split(string(src), "\n")
	at := -1

	for i, l := range lines {
		if strings.HasPrefix(l, rootLine) {
			if at >= 0 {
				return nil, fmt.Errorf("%w: several %q lines", ErrSidebar, rootLine)
			}

			at = i
		}
	}

	if at < 0 {
		return nil, fmt.Errorf("%w: no %q line", ErrSidebar, rootLine)
	}

	quoted, err := json.Marshal(root)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrSidebar, err)
	}

	lines[at] = rootLine + string(quoted) + ";"

	return []byte(marker(root) + strings.Join(lines, "\n")), nil
}

// InstallSidebar writes the rendered sidebar of the checkout over the one cmux reads; false when it was current.
// Without force it keeps a destination that is neither missing, a link to this checkout's patrol.js nor patrol's copy.
func InstallSidebar(home, root string, force bool) (bool, error) {
	return installSidebar(home, root, root, force)
}

// installSidebar is InstallSidebar reading cmux/patrol.js from the checkout from, with root's path and marker.
func installSidebar(home, root, from string, force bool) (bool, error) {
	src, err := os.ReadFile(filepath.Join(from, "cmux", "patrol.js"))
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrSidebar, err)
	}

	data, err := RenderSidebar(root, src)
	if err != nil {
		return false, err
	}

	dst := SidebarPath(home)

	if !force && !ownSidebar(dst, root) {
		return false, fmt.Errorf("%w: %s is not patrol's; rerun with --force to replace it", ErrSidebar, dst)
	}

	if holds(dst, data) {
		return false, nil
	}

	if err := writeSidebar(dst, data); err != nil {
		return false, err
	}

	return true, nil
}

// holds is true when dst is a regular file with exactly data.
func holds(dst string, data []byte) bool {
	fi, err := os.Lstat(dst)
	if err != nil || !fi.Mode().IsRegular() {
		return false
	}

	cur, err := os.ReadFile(dst)

	return err == nil && bytes.Equal(cur, data)
}

func writeSidebar(dst string, data []byte) error {
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("%w: %w", ErrSidebar, err)
	}

	tmp, err := os.CreateTemp(dir, "patrol.js.tmp-*")
	if err != nil {
		return fmt.Errorf("%w: %w", ErrSidebar, err)
	}

	defer os.Remove(tmp.Name())

	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}

	if err == nil {
		err = os.Chmod(tmp.Name(), 0o644)
	}

	if err == nil {
		err = os.Rename(tmp.Name(), dst)
	}

	if err != nil {
		return fmt.Errorf("%w: %w", ErrSidebar, err)
	}

	return nil
}

// ownSidebar is true when dst is missing, a link to this checkout's patrol.js, or a regular file with patrol's marker.
func ownSidebar(dst, root string) bool {
	fi, err := os.Lstat(dst)
	if errors.Is(err, os.ErrNotExist) {
		return true
	}

	if err != nil {
		return false
	}

	switch {
	case fi.Mode()&os.ModeSymlink != 0:
		got, gerr := filepath.EvalSymlinks(dst)
		want, werr := filepath.EvalSymlinks(filepath.Join(root, "cmux", "patrol.js"))

		return gerr == nil && werr == nil && got == want
	case fi.Mode().IsRegular():
		cur, err := os.ReadFile(dst)

		return err == nil && strings.HasPrefix(string(cur), marker(root))
	}

	return false
}

// RefreshSidebar reinstalls the sidebar from the checkout from when cmux's copy is a link to root's or carries its marker.
func RefreshSidebar(home, root, from string) (bool, error) {
	dst := SidebarPath(home)

	if _, err := os.Lstat(dst); err != nil || !ownSidebar(dst, root) {
		return false, nil //nolint:nilerr // no sidebar installed, nothing to refresh
	}

	return installSidebar(home, root, from, false)
}

// DemoSidebarPath is where cmux reads the demo sidebar, a link to the copy RenderDemo writes.
func DemoSidebarPath(home string) string {
	return filepath.Join(home, ".config", "cmux", "sidebars", "patrol-demo.js")
}

// RenderDemo is the rendered sidebar run on cmux/demo.js's fake cmux and board.
func RenderDemo(root string, src, demo []byte) ([]byte, error) {
	rendered, err := RenderSidebar(root, src)
	if err != nil {
		return nil, err
	}

	head, body, _ := strings.Cut(string(rendered), "\n")

	return []byte(head + "\n" + string(demo) + "\nconst demo = patrolDemo(signal);\n(function (data, cmux, clipboard, sidebar) {\n" + body +
		"\n})({ clock: () => data.clock(), workspaces: demo.data.workspaces, groups: demo.data.groups }, demo.cmux, demo.clipboard, " +
		"sidebar);\n"), nil
}

// InstallDemo writes root's own interactive demo sidebar to out and links cmux's demo path to it.
func InstallDemo(home, root, out string) (linked bool, err error) {
	sidebar, err := readCheckout(root, "patrol.js")
	if err != nil {
		return false, err
	}

	demo, err := readCheckout(root, "demo.js")
	if err != nil {
		return false, err
	}

	data, err := RenderDemo(root, sidebar, demo)
	if err != nil {
		return false, err
	}

	return linkDemo(home, out, data)
}

// InstallReplay writes the still replay of s, framed at width, to out and links cmux's demo path to it.
func InstallReplay(home, out string, s *Scene, width float64) (linked bool, err error) {
	data, err := RenderReplay(s, width)
	if err != nil {
		return false, err
	}

	return linkDemo(home, out, data)
}

func linkDemo(home, out string, data []byte) (linked bool, err error) {
	if werr := writeSidebar(out, data); werr != nil {
		return false, werr
	}

	dst := DemoSidebarPath(home)
	if got, lerr := os.Readlink(dst); lerr == nil && got == out {
		return false, nil
	}

	if err = os.MkdirAll(filepath.Dir(dst), 0o755); err == nil {
		_ = os.Remove(dst)
		err = os.Symlink(out, dst)
	}

	if err != nil {
		return false, fmt.Errorf("%w: link %s: %w; run `scripts/patrol sidebar demo` in your own terminal once", ErrSidebar, dst, err)
	}

	return true, nil
}

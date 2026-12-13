package devkube

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	relMark = "{rel}"
)

var (
	hostWord = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]*$`)
	hostEnv  = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*=[A-Za-z0-9_.,:/@+=-]*$`)
	hostArg  = regexp.MustCompile(`^[A-Za-z0-9_.,:/@+=-]+$`)

	hostLogin = regexp.MustCompile(`^[A-Za-z0-9_.@+-]+$`)
)

// Host is a UI repo that runs on another repo's devkube, keyed in Config.Hosts by the UI repo.
type Host struct {
	Repo     string   `yaml:"repo"      doc:"the repo whose Makefile makes the namespace"`
	Image    string   `yaml:"image"     doc:"the stub image tag"`
	Stub     []string `yaml:"stub"      doc:"files of the UI worktree copied into the stub dir"`
	StubDirs []string `yaml:"stub_dirs" doc:"empty dirs of the stub dir"`
	Builder  string   `yaml:"builder"   doc:"the node image install and watch run in"`
	Install  []string `yaml:"install"   doc:"argv after the builder image, run once per worktree"`
	Watch    []string `yaml:"watch"     doc:"argv after the builder image, run detached"`
	Env      []string `yaml:"env"       doc:"NAME=VALUE pairs of the watch container"`
	Name     string   `yaml:"name"      doc:"the watch container's name"`
	Ready    string   `yaml:"ready"     doc:"the file the first build writes under the worktree"`
	Sets     []string `yaml:"sets"      doc:"K=V chart values; {rel} is the UI worktree's path below its repo checkout"`
	Service  string   `yaml:"service"   doc:"the UI service a tester forwards"`
	Port     int      `yaml:"port"      doc:"the UI service's port"`
	Login    string   `yaml:"login"     doc:"the dev OAuth user a tester signs in as"`
}

// Validate refuses an entry whose paths leave the worktrees or whose values docker or make read as more than a value.
func (h *Host) Validate() error {
	for _, check := range []func() error{h.checkNames, h.checkTarget, h.checkLists} {
		if err := check(); err != nil {
			return err
		}
	}

	_, err := h.SetArgs("x")

	return err
}

// SetArgs is the `--set K=V` pairs of Sets with {rel} replaced by rel, each checked like a `devkube up --set`.
func (h *Host) SetArgs(rel string) ([]string, error) {
	var out []string

	for _, s := range h.Sets {
		v := strings.ReplaceAll(s, relMark, rel)

		if err := checkSet(v); err != nil {
			return nil, err
		}

		out = append(out, flagSet, v)
	}

	return out, nil
}

// CheckMount refuses a worktree path docker would read as more than one mount source.
func CheckMount(w string) error {
	if !filepath.IsAbs(w) || strings.ContainsAny(w, ":,\n") {
		return bad("mount path", w)
	}

	return nil
}

func (h *Host) checkNames() error {
	switch {
	case !filepath.IsLocal(h.Repo):
		return bad("hosts repo", h.Repo)
	case !image.MatchString(h.Image):
		return bad("hosts image", h.Image)
	case !image.MatchString(h.Builder):
		return bad("hosts builder", h.Builder)
	case !hostWord.MatchString(h.Name):
		return bad("hosts name", h.Name)
	case h.Login != "" && !hostLogin.MatchString(h.Login):
		return bad("hosts login", h.Login)
	}

	return nil
}

func (h *Host) checkTarget() error {
	switch {
	case !filepath.IsLocal(h.Ready):
		return bad("hosts ready", h.Ready)
	case !hostWord.MatchString(h.Service):
		return bad("hosts service", h.Service)
	case h.Port < 1 || h.Port > maxPort:
		return bad("hosts port", strconv.Itoa(h.Port))
	case len(h.Install) == 0 || len(h.Watch) == 0:
		return fmt.Errorf("%w: hosts %s: install and watch need a command", ErrArg, h.Repo)
	}

	return nil
}

func (h *Host) checkLists() error {
	for _, p := range slices.Concat(h.Stub, h.StubDirs) {
		if !filepath.IsLocal(p) {
			return bad("hosts stub path", p)
		}
	}

	for _, e := range h.Env {
		if !hostEnv.MatchString(e) {
			return bad("hosts env", e)
		}
	}

	for _, a := range slices.Concat(h.Install, h.Watch) {
		if !hostArg.MatchString(a) {
			return bad("hosts command word", a)
		}
	}

	return nil
}

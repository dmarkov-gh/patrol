// Package dockercli is the docker provider of the container runtime role: the argv of a host's containers and the
// shim that vets the docker calls of `patrol make`.
package dockercli

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"patrol/internal/devkube"
	"patrol/internal/standby"
)

const (
	dockerRun     = "run"
	dockerCreate  = "create"
	dockerExec    = "exec"
	dockerBuild   = "build"
	dockerBuildx  = "buildx"
	dockerImage   = "image"
	dockerNetwork = "network"
	dockerPs      = "ps"
	dockerKill    = "kill"
	dockerTop     = "top"
	flagEnv       = "--env"

	flagVolume    = "-v"
	flagVolumeL   = "--volume"
	flagMount     = "--mount"
	flagEnvFile   = "--env-file"
	flagLabelFile = "--label-file"
	flagCidfile   = "--cidfile"
	flagNetwork   = "--network"
	flagNet       = "--net"
	flagOutput    = "--output"
	flagOutputS   = "-o"
	flagIidfile   = "--iidfile"
	flagFilter    = "--filter"
	verbLs        = "ls"
	flagQuiet     = "-q"
	flagTTY       = "-t"
	flagTTYLong   = "--tty"
	flagPull      = "--pull"
	flagRm        = "--rm"
	flagDebug     = "--debug"
	parentDir     = ".."
	flagMetadata  = "--metadata-file"
	flagLabelS    = "-l"
	flagLabel     = "--label"
	hostNetwork   = "host"
	mountSource   = "source"
	mountSrc      = "src"
	volumeParts   = 3 // SRC:DST:opts
	verbRm        = "rm"
	verbInspect   = "inspect"
)

// dockerRunRefused are `docker run` flags that reach past the container: host namespaces, devices, capabilities,
// other containers' mounts.
func dockerRunRefused() []string {
	return []string{
		"--privileged", "--pid", "--userns", "--ipc", "--uts", "--cgroupns", "--cap-add", "--security-opt", "--device",
		"--volumes-from", "--gpus", "--runtime", "--sysctl", "--use-api-socket", "--volume-driver", "--device-cgroup-rule",
	}
}

// dockerExecSwitches are the flags without a value patrol make runs on `docker exec`.
func dockerExecSwitches() []string {
	return []string{"-d", "--detach", "-i", "--interactive", flagTTY, flagTTYLong}
}

// dockerExecValued are the flags of `docker exec` that take a value; `docker run` has them too.
func dockerExecValued() []string {
	return []string{"-e", flagEnv, "-u", "--user", "-w", "--workdir", flagEnvFile, "--detach-keys"}
}

// dockerLimitFlags take a value in both `docker run` and `docker build`.
func dockerLimitFlags() []string {
	return []string{
		flagLabel, "--platform", "--add-host", "--annotation", "--cgroup-parent", "--isolation", "--shm-size", "--ulimit",
		"-m", "--memory", "--memory-swap", "-c", "--cpu-shares", "--cpu-period", "--cpu-quota", "--cpuset-cpus",
		"--cpuset-mems",
	}
}

// dockerCommonSwitches take no value in both `docker run` and `docker build`.
func dockerCommonSwitches() []string {
	return []string{flagQuiet, "--quiet", flagRm, "--disable-content-trust", "--help"}
}

// dockerRunSwitches are the `docker run|create` flags without a value patrol make runs; an unlisted flag is refused.
func dockerRunSwitches() []string {
	return slices.Concat(dockerExecSwitches(), dockerCommonSwitches(), []string{
		"-P", "--publish-all", "--init", "--read-only", "--no-healthcheck", "--oom-kill-disable", "--sig-proxy",
	})
}

// dockerRunValueFlags are the `docker run|create` flags that take a value, and the refused ones.
func dockerRunValueFlags() map[string]bool {
	return flagSet(dockerRunRefused(), dockerExecValued(), dockerLimitFlags(), []string{
		flagVolume, flagVolumeL, flagMount, flagLabelFile, flagCidfile, flagNetwork, flagNet, "--name", "-p",
		"--publish", "--expose", "--entrypoint", flagLabelS, flagPull, "--hostname", "-h", "--dns", "--dns-search",
		"--dns-option", "--memory-reservation", "--cpus", "--tmpfs", "--log-driver", "--log-opt", "--restart",
		"--stop-signal", "--stop-timeout", "--health-cmd", "--health-interval", "--health-retries", "--health-timeout",
		"--health-start-period", "--group-add", "--cap-drop", "--mac-address", "--ip", "--ip6", "--link", "--storage-opt",
		"--oom-score-adj", "--pids-limit", "--blkio-weight", "--device-read-bps",
		"--device-write-bps", "--domainname", "--link-local-ip", "--network-alias", "--attach", "-a", "--kernel-memory",
		"--blkio-weight-device", "--cpu-count", "--cpu-percent", "--cpu-rt-period", "--cpu-rt-runtime",
		"--device-read-iops", "--device-write-iops", "--health-start-interval", "--io-maxbandwidth", "--io-maxiops",
		"--memory-swappiness", "--umask",
	})
}

func flagSet(lists ...[]string) map[string]bool {
	m := map[string]bool{}

	for _, f := range slices.Concat(lists...) {
		m[f] = true
	}

	return m
}

// dockerAllowed are the subcommands a Makefile may run; the rest either reach the host or are not vetted here.
func dockerAllowed() []string {
	return []string{
		dockerRun, dockerCreate, dockerBuild, dockerBuildx, dockerNetwork, "start", "pull", "image", "images", dockerPs, verbRm, "stop",
		dockerKill, "logs", verbInspect, "version", "info", "wait", dockerExec, "tag", "rmi", "port", dockerTop, "stats", "events", "history",
	}
}

// VetDocker refuses a docker call of `patrol make`, run in cwd, that reaches past the copy: a mount or build input
// outside copy and caches, a host namespace, a device, the docker socket, compose files or a build output on the host.
func VetDocker(args []string, copyDir, cwd string, caches []string) error {
	sub, rest, err := dockerSub(args)
	if err != nil {
		return err
	}

	if !slices.Contains(dockerAllowed(), sub) {
		return fmt.Errorf("%w: docker %s is not run by patrol make; use docker run", devkube.ErrArg, sub)
	}

	switch sub {
	case dockerRun, dockerCreate:
		return vetDockerRun(rest, copyDir, cwd, caches)
	case dockerExec:
		return vetDockerExec(rest, copyDir, cwd)
	case dockerBuild:
		return vetDockerBuild(rest, copyDir, cwd)
	case dockerBuildx:
		return vetVerb(sub, rest, copyDir, cwd, verbLs, verbInspect, "version")
	case dockerImage:
		return vetVerb(sub, rest, copyDir, cwd, verbLs, verbInspect, verbRm, "pull", "tag", "history")
	case dockerNetwork:
		if len(rest) > 0 && !slices.Contains([]string{verbLs, verbInspect, dockerCreate, verbRm}, rest[0]) {
			return fmt.Errorf("%w: docker network %s", devkube.ErrArg, rest[0])
		}
	}

	return nil
}

// vetVerb allows `docker sub build`, vetted as a build, and the listed verbs.
func vetVerb(sub string, args []string, copyDir, cwd string, verbs ...string) error {
	switch {
	case len(args) > 0 && args[0] == dockerBuild:
		return vetDockerBuild(args[1:], copyDir, cwd)
	case len(args) > 0 && slices.Contains(verbs, args[0]):
		return nil
	}

	return fmt.Errorf("%w: docker %s runs only build, %s", devkube.ErrArg, sub, strings.Join(verbs, ", "))
}

// dockerSub skips docker's debug and log level flags and refuses every other global one: they pick a daemon or config.
func dockerSub(args []string) (sub string, rest []string, err error) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") {
			return a, args[i+1:], nil
		}

		next, ok := globalFlag(a)
		if !ok {
			return "", nil, fmt.Errorf("%w: docker global flag %s", devkube.ErrArg, a)
		}

		if next {
			i++
		}
	}

	return "", nil, fmt.Errorf("%w: docker without a subcommand", devkube.ErrArg)
}

// globalFlag reads -D/--debug and -l/--log-level, glued ones too; next says the following word is the level.
func globalFlag(a string) (next, ok bool) {
	if strings.HasPrefix(a, "--") {
		name, _, inline := strings.Cut(a, "=")

		level := name == "--log-level"

		return level && !inline, level || name == flagDebug
	}

	for i := 1; i < len(a); i++ {
		switch a[i] {
		case 'D':
		case 'l':
			return i == len(a)-1, true
		case '=':
			return false, i > 1
		default:
			return false, false
		}
	}

	return false, len(a) > 1
}

// MakeLabel is the label `patrol make` puts on its containers.
const MakeLabel = standby.MakeLabelKey + "=1"

// makeRunLabelKey is the label key naming the `patrol make` run of a container.
const makeRunLabelKey = "patrol.make.run"

// LabelDocker puts the make labels and GIT_TERMINAL_PROMPT=0 right after run or create; any other call comes back as it is.
func LabelDocker(args []string, run string) []string {
	sub, rest, err := dockerSub(args)
	if err != nil || sub != dockerRun && sub != dockerCreate {
		return args
	}

	at := len(args) - len(rest)

	add := []string{flagLabel, MakeLabel, flagLabel, makeRunLabelKey + "=" + run, flagEnv, "GIT_TERMINAL_PROMPT=0"}

	return slices.Concat(args[:at], add, args[at:])
}

// NarrowGoPath turns a run|create mount of gopath into one of gomodcache at the matching container path.
func NarrowGoPath(args []string, gopath, gomodcache string) []string {
	n, ok := newGoNarrow(gopath, gomodcache)
	if !ok {
		return args
	}

	sub, rest, err := dockerSub(args)
	if err != nil || sub != dockerRun && sub != dockerCreate {
		return args
	}

	out := slices.Clone(args)
	n.rewrite(out, len(args)-len(rest))

	return out
}

// goNarrow holds the host GOPATH, its module cache and the cache's path under GOPATH, slash-separated.
type goNarrow struct{ gopath, gomod, rel string }

// rewrite narrows the flags of out from index i up to the image, in place.
func (n goNarrow) rewrite(out []string, i int) {
	rewriteValues(out, i, n.narrow)
}

// rewriteValues replaces the value of every valued flag of out from index i up to the image with edit's, in place.
func rewriteValues(out []string, i int, edit func(name, value string) string) {
	opts, _ := runOptions(out[i:])

	for _, o := range opts {
		if o.valueAt >= 0 {
			out[i+o.valueAt] = o.prefix + edit(o.name, o.value)
		}
	}
}

// newGoNarrow reports false unless both paths are set and gomodcache lies strictly under gopath.
func newGoNarrow(gopath, gomodcache string) (goNarrow, bool) {
	if gopath == "" || gomodcache == "" {
		return goNarrow{}, false
	}

	gopath, gomodcache = filepath.Clean(gopath), filepath.Clean(gomodcache)

	rel, err := filepath.Rel(gopath, gomodcache)
	if err != nil || rel == "." || rel == parentDir || strings.HasPrefix(rel, parentDir+string(filepath.Separator)) {
		return goNarrow{}, false
	}

	return goNarrow{gopath, gomodcache, filepath.ToSlash(rel)}, true
}

// narrow rewrites the value of a volume or mount flag; any other flag's value stays.
func (n goNarrow) narrow(name, value string) string {
	switch name {
	case flagVolume, flagVolumeL:
		return n.volume(value)
	case flagMount:
		return n.mount(value)
	}

	return value
}

// volume rewrites `SRC:DST[:opts]` when SRC is gopath.
func (n goNarrow) volume(value string) string {
	parts := strings.SplitN(value, ":", volumeParts)
	if len(parts) < 2 || filepath.Clean(parts[0]) != n.gopath {
		return value
	}

	parts[0], parts[1] = n.gomod, path.Join(parts[1], n.rel)

	return strings.Join(parts, ":")
}

// mount rewrites `--mount` options whose source is gopath.
func (n goNarrow) mount(value string) string {
	parts, err := mountFields(value)
	if err != nil || !slices.ContainsFunc(parts, n.isGoPathSource) {
		return value
	}

	for i, part := range parts {
		k, v, _ := strings.Cut(part, "=")

		switch strings.ToLower(k) {
		case mountSource, mountSrc:
			parts[i] = k + "=" + n.gomod
		case "target", "dst", "destination":
			parts[i] = k + "=" + path.Join(v, n.rel)
		}
	}

	return joinMount(parts)
}

func (n goNarrow) isGoPathSource(part string) bool {
	k, v, _ := strings.Cut(part, "=")

	return isMountSource(k) && filepath.Clean(v) == n.gopath
}

var errMountLines = errors.New("more than one line")

// mountFields reads a `--mount` value as docker does, as one CSV record.
func mountFields(value string) ([]string, error) {
	r := csv.NewReader(strings.NewReader(value))

	fields, err := r.Read()
	if err != nil {
		return nil, fmt.Errorf("csv: %w", err)
	}

	if _, err = r.Read(); !errors.Is(err, io.EOF) {
		return nil, errMountLines
	}

	return fields, nil
}

func joinMount(fields []string) string {
	var b strings.Builder

	w := csv.NewWriter(&b)
	_ = w.Write(fields) // a strings.Builder never fails
	w.Flush()

	return strings.TrimSuffix(b.String(), "\n")
}

func isMountSource(key string) bool {
	k := strings.ToLower(key)

	return k == mountSource || k == mountSrc
}

// volumeName is what docker takes for a volume name in `-v SRC:DST`; any other SRC is a path.
var volumeName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

// FreshVolumes puts prefix before the source of every named volume docker run and create mount; any other call comes
// back as it is.
func FreshVolumes(args []string, prefix string) []string {
	sub, rest, err := dockerSub(args)
	if err != nil || sub != dockerRun && sub != dockerCreate {
		return args
	}

	out := slices.Clone(args)

	rewriteValues(out, len(args)-len(rest), func(name, value string) string {
		switch name {
		case flagVolume, flagVolumeL:
			if src, dst, ok := strings.Cut(value, ":"); ok && volumeName.MatchString(src) {
				return prefix + src + ":" + dst
			}
		case flagMount:
			return freshMount(value, prefix)
		}

		return value
	})

	return out
}

// freshMount prefixes the named source of a `--mount` of type volume, docker's default; the last type wins.
func freshMount(value, prefix string) string {
	fields, err := mountFields(value)
	if err != nil {
		return value
	}

	if mountKind(fields) != dockerVolume {
		return value
	}

	changed := false

	for i, f := range fields {
		if k, v, _ := strings.Cut(f, "="); isMountSource(k) && volumeName.MatchString(v) {
			fields[i], changed = k+"="+prefix+v, true
		}
	}

	if !changed {
		return value
	}

	return joinMount(fields)
}

// DropTTY removes the tty request (`-t`, `--tty`, the `t` of `-it`) from the options of docker run, create and exec,
// for a caller without a terminal; any other call comes back as it is.
func DropTTY(args []string) []string {
	sub, rest, err := dockerSub(args)
	if err != nil || sub != dockerRun && sub != dockerCreate && sub != dockerExec {
		return args
	}

	return slices.Concat(args[:len(args)-len(rest)], dropTTYOptions(rest))
}

// dropTTYOptions drops the tty request from the flags before the image; the container's command stays as it is.
func dropTTYOptions(args []string) []string {
	opts, _ := runOptions(args)
	out := make([]string, 0, len(args))
	rest := 0

	for _, o := range opts {
		rest = max(o.at, o.valueAt) + 1

		if kept := dropTTYWord(args[o.at], &o); kept != "" {
			out = append(out, kept)
		}

		if o.valueAt > o.at {
			out = append(out, args[o.valueAt])
		}
	}

	return append(out, args[rest:]...)
}

// dropTTYWord strips the tty request from a flag word, `-it` becoming `-i`; "" when nothing is left.
func dropTTYWord(a string, o *runOption) string {
	switch {
	case a == flagTTYLong:
		return ""
	case strings.HasPrefix(a, "--"):
		return a
	case o.valued:
		return "-" + strings.ReplaceAll(o.switches, "t", "") + a[1+len(o.switches):]
	case strings.ContainsAny(a, "=0123456789"):
		return a
	}

	if kept := strings.ReplaceAll(a[1:], "t", ""); kept != "" {
		return "-" + kept
	}

	return ""
}

func vetDockerRun(args []string, copyDir, cwd string, caches []string) error {
	refused, switches := dockerRunRefused(), dockerRunSwitches()
	opts, _ := runOptions(args) // what follows the image is the container's command

	for _, o := range opts {
		if slices.Contains(refused, o.name) {
			return fmt.Errorf("%w: docker run %s reaches the host", devkube.ErrArg, o.name)
		}

		if !knownFlag(args[o.at], &o, switches) {
			return fmt.Errorf("%w: docker run %s is not a flag patrol make knows", devkube.ErrArg, args[o.at])
		}

		if !o.valued {
			continue
		}

		if o.valueAt < 0 {
			return fmt.Errorf("%w: docker run %s without a value", devkube.ErrArg, o.name)
		}

		if err := vetDockerRunValue(o.name, o.value, copyDir, cwd, caches); err != nil {
			return err
		}
	}

	return nil
}

// knownFlag reports whether every switch of the flag word is listed; a flag that takes a value is known by runFlag.
func knownFlag(word string, o *runOption, switches []string) bool {
	if strings.HasPrefix(word, "--") {
		return o.valued || slices.Contains(switches, o.name)
	}

	letters := o.switches
	if !o.valued {
		letters, _, _ = strings.Cut(word[1:], "=")
		if letters == "" {
			return false
		}
	}

	for _, r := range letters {
		if !slices.Contains(switches, "-"+string(r)) {
			return false
		}
	}

	return true
}

// vetDockerExec refuses `docker exec` flags outside the lists; the shim checks whose container it enters.
func vetDockerExec(args []string, copyDir, cwd string) error {
	switches := dockerExecSwitches()
	opts, at := flagOptions(args, flagSet(dockerExecValued()))

	for _, o := range opts {
		if !knownFlag(args[o.at], &o, switches) {
			return fmt.Errorf("%w: docker exec %s is not run by patrol make", devkube.ErrArg, args[o.at])
		}

		if o.valued && o.valueAt < 0 {
			return fmt.Errorf("%w: docker exec %s without a value", devkube.ErrArg, o.name)
		}

		if o.name == flagEnvFile {
			if err := vetMountSource(o.value, copyDir, cwd, nil); err != nil {
				return err
			}
		}
	}

	if at == len(args) {
		return fmt.Errorf("%w: docker exec without a container", devkube.ErrArg)
	}

	return nil
}

// execTarget is the container of a `docker exec` call.
func execTarget(args []string) (container string, ok bool) {
	sub, rest, err := dockerSub(args)
	if err != nil || sub != dockerExec {
		return "", false
	}

	_, at := flagOptions(rest, flagSet(dockerExecValued()))
	if at == len(rest) {
		return "", false
	}

	return rest[at], true
}

// runOption is one flag word of `docker run|create`.
type runOption struct {
	name, value string
	prefix      string // of the value's word, before an inline value
	switches    string // the switch letters before a short flag that takes a value
	at, valueAt int    // the words of the flag and of its value; valueAt is -1 without one
	valued      bool
}

// runOptions reads the flags before the image as docker does; image is the index of the first other word after them.
func runOptions(args []string) (opts []runOption, image int) {
	return flagOptions(args, dockerRunValueFlags())
}

// flagOptions is runOptions for a command whose flags taking a value are valued.
func flagOptions(args []string, valued map[string]bool) (opts []runOption, end int) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == flagsEnd {
			return opts, i + 1
		}

		if !strings.HasPrefix(a, "-") || a == "-" {
			return opts, i
		}

		o, inline := runFlag(a, valued)
		o.at, o.valueAt = i, -1

		switch {
		case !o.valued:
		case inline:
			o.valueAt, o.prefix = i, a[:len(a)-len(o.value)]
		case i+1 < len(args):
			i++
			o.valueAt, o.value = i, args[i]
		}

		opts = append(opts, o)
	}

	return opts, len(args)
}

// runFlag splits a flag word: `--x[=v]`, or short letters where the first one that takes a value ends them (`-itvX`,
// `-itv=X`).
func runFlag(a string, valued map[string]bool) (o runOption, inline bool) {
	if !strings.HasPrefix(a, "--") {
		for i := 1; i < len(a) && a[i] != '='; i++ {
			name := "-" + a[i:i+1]
			if !valued[name] {
				continue
			}

			value, eq := strings.CutPrefix(a[i+1:], "=")

			return runOption{name: name, value: value, switches: a[1:i], valued: true}, eq || value != ""
		}
	}

	name, value, inline := strings.Cut(a, "=")

	return runOption{name: name, value: value, valued: valued[name]}, inline
}

func vetDockerRunValue(name, value, copyDir, cwd string, caches []string) error {
	switch name {
	case flagVolume, flagVolumeL, flagMount:
		return vetVolume(name, value, copyDir, cwd, caches)
	case flagEnvFile, flagLabelFile, flagCidfile:
		return vetMountSource(value, copyDir, cwd, nil)
	case flagNetwork, flagNet:
		if isHostNetwork(value) {
			return fmt.Errorf("%w: docker run --network host", devkube.ErrArg)
		}
	}

	return nil
}

// isHostNetwork reports a `--network` value naming the host, as `host` or `name=host`; an unreadable one counts.
func isHostNetwork(value string) bool {
	fields, err := mountFields(value)
	if err != nil {
		return true
	}

	return slices.ContainsFunc(fields, func(f string) bool {
		k, v, long := strings.Cut(f, "=")
		if !long {
			v = k
		} else if !strings.EqualFold(strings.TrimSpace(k), "name") {
			return false
		}

		return strings.TrimSpace(v) == hostNetwork
	})
}

// vetVolume checks the host side of `-v SRC:DST` and `--mount source=SRC,…`; a named or anonymous volume has no host side.
func vetVolume(name, value, copyDir, cwd string, caches []string) error {
	if name == flagMount {
		return vetMount(value, copyDir, cwd, caches)
	}

	src, _, ok := strings.Cut(value, ":")
	if !ok || volumeName.MatchString(src) {
		return nil
	}

	return vetMountSource(src, copyDir, cwd, caches)
}

// vetMount refuses the volume driver keys, which can bind any host dir to a volume.
func vetMount(value, copyDir, cwd string, caches []string) error {
	fields, err := mountFields(value)
	if err != nil {
		return fmt.Errorf("%w: docker --mount %s: %w", devkube.ErrArg, value, err)
	}

	volume := mountKind(fields) == dockerVolume

	for _, f := range fields {
		k, v, _ := strings.Cut(f, "=")

		switch key := strings.ToLower(strings.TrimSpace(k)); {
		case key == "volume-opt" || key == "volume-driver":
			return fmt.Errorf("%w: docker --mount %s reaches the host", devkube.ErrArg, key)
		case !isMountSource(key) || volume && (v == "" || volumeName.MatchString(v)):
		default:
			if err := vetMountSource(v, copyDir, cwd, caches); err != nil {
				return err
			}
		}
	}

	return nil
}

// mountKind is the type of `--mount` fields: volume by default, the last type wins.
func mountKind(fields []string) string {
	kind := dockerVolume

	for _, f := range fields {
		if k, v, ok := strings.Cut(f, "="); ok && strings.EqualFold(strings.TrimSpace(k), "type") {
			kind = strings.ToLower(v)
		}
	}

	return kind
}

// vetMountSource accepts a host path inside copyDir or one of caches, symlinks resolved; a relative path starts at cwd.
func vetMountSource(src, copyDir, cwd string, caches []string) error {
	raw := src
	if !filepath.IsAbs(raw) {
		raw = cwd + string(filepath.Separator) + raw
	}

	var roots []string

	for _, root := range append([]string{copyDir}, caches...) {
		if root == "" {
			continue
		}

		if resolved, err := physical(root); err == nil {
			roots = append(roots, resolved)
		}
	}

	// As written for the OS, cleaned for docker's own filepath.Abs: `link/..` differs between them.
	for _, p := range []string{raw, filepath.Clean(raw)} {
		resolved, err := physical(p)
		if err != nil {
			return fmt.Errorf("%w: docker mounts %s: %w", devkube.ErrArg, src, err)
		}

		if !slices.ContainsFunc(roots, func(root string) bool {
			return resolved == root || strings.HasPrefix(resolved, root+string(filepath.Separator))
		}) {
			return fmt.Errorf("%w: docker mounts %s, outside the worktree copy and the caches", devkube.ErrArg, src)
		}
	}

	return nil
}

// physical is the absolute path p with its symlinks resolved in order; what does not exist stays as written, a dangling
// link is an error.
func physical(p string) (string, error) {
	cur := string(filepath.Separator)

	for part := range strings.SplitSeq(filepath.ToSlash(p), "/") {
		switch part {
		case "", ".":
			continue
		case parentDir:
			cur = filepath.Dir(cur)

			continue
		}

		cur = filepath.Join(cur, part)

		info, err := os.Lstat(cur)

		switch {
		case errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR):
		case err != nil:
			return "", fmt.Errorf("stat: %w", err)
		case info.Mode()&os.ModeSymlink != 0:
			if cur, err = filepath.EvalSymlinks(cur); err != nil {
				return "", fmt.Errorf("resolve: %w", err)
			}
		}
	}

	return cur, nil
}

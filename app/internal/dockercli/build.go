package dockercli

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/devkube"
)

const (
	flagFile      = "--file"
	flagFileS     = "-f"
	flagCacheFrom = "--cache-from"
	stdinArg      = "-"
	flagsEnd      = "--"
)

// dockerBuildValueFlags are the build flags `patrol make` runs that take a value.
func dockerBuildValueFlags() map[string]bool {
	return flagSet(dockerLimitFlags(), []string{
		flagFileS, flagFile, flagTTY, "--tag", flagOutputS, flagOutput, flagIidfile, flagMetadata, flagCacheFrom,
		"--build-arg", "--target", "--progress", "--attest", "--provenance", "--sbom", "--no-cache-filter",
	})
}

// dockerBuildSwitches are the build flags `patrol make` runs that take no value.
func dockerBuildSwitches() []string {
	return slices.Concat(dockerCommonSwitches(), []string{
		"-D", flagDebug, "--no-cache", flagPull, "--force-rm", "--squash", "--compress", "--check",
	})
}

// vetDockerBuild refuses a build that reads or writes past the copy: its context, Dockerfile and output files.
func vetDockerBuild(args []string, copyDir, cwd string) error {
	valued, switches := dockerBuildValueFlags(), dockerBuildSwitches()

	var contexts []string

	file := ""

	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == flagsEnd {
			contexts = append(contexts, args[i+1:]...)

			break
		}

		if a == stdinArg || !strings.HasPrefix(a, "-") {
			contexts = append(contexts, a)

			continue
		}

		o, inline := runFlag(a, valued)
		if !knownFlag(a, &o, switches) {
			return fmt.Errorf("%w: docker build %s", devkube.ErrArg, o.name)
		}

		if !o.valued {
			continue
		}

		if !inline {
			i++
			if i >= len(args) {
				return fmt.Errorf("%w: docker build %s without a value", devkube.ErrArg, o.name)
			}

			o.value = args[i]
		}

		if o.name == flagFileS || o.name == flagFile {
			file = o.value
		}

		if err := vetBuildValue(o.name, o.value, copyDir, cwd); err != nil {
			return err
		}
	}

	return vetBuildContext(contexts, file, copyDir, cwd)
}

func vetBuildValue(name, value, copyDir, cwd string) error {
	switch name {
	case flagFileS, flagFile:
		if value != "" && value != stdinArg {
			return vetMountSource(value, copyDir, cwd, nil)
		}
	case flagIidfile, flagMetadata:
		return vetMountSource(value, copyDir, cwd, nil)
	case flagOutputS, flagOutput:
		fields, err := mountFields(value)
		if err != nil {
			return fmt.Errorf("%w: docker build --output %s: %w", devkube.ErrArg, value, err)
		}

		if err := vetOutputFields(fields); err != nil {
			return err
		}

		for _, d := range buildDest(value, fields) {
			if err := vetMountSource(d, copyDir, cwd, nil); err != nil {
				return err
			}
		}
	case flagCacheFrom:
		return vetCacheFrom(value)
	}

	return nil
}

// vetBuildContext wants one local context and, without -f, its default Dockerfile inside the copy.
func vetBuildContext(contexts []string, file, copyDir, cwd string) error {
	if len(contexts) != 1 {
		return fmt.Errorf("%w: docker build takes one context", devkube.ErrArg)
	}

	c := contexts[0]
	if c == "" || c == stdinArg || strings.Contains(c, "://") || strings.HasPrefix(c, "git@") || strings.HasPrefix(c, "github.com/") {
		return fmt.Errorf("%w: docker build context %q is not a directory", devkube.ErrArg, c)
	}

	paths := []string{c}
	if file == "" {
		// Not filepath.Join: it would fold `link/..` before the links are resolved.
		paths = append(paths, c+"/Dockerfile", c+"/dockerfile")
	}

	for _, p := range paths {
		if err := vetMountSource(p, copyDir, cwd, nil); err != nil {
			return err
		}
	}

	return nil
}

// vetOutputFields refuses a build --output that pushes, or picks a docker context to load into.
func vetOutputFields(fields []string) error {
	for _, f := range fields {
		k, v, _ := strings.Cut(f, "=")

		var pushes bool

		switch strings.ToLower(strings.TrimSpace(k)) {
		case "type":
			pushes = strings.EqualFold(strings.TrimSpace(v), "registry")
		case "push":
			push, err := strconv.ParseBool(v)
			pushes = push || err != nil
		case "context":
			return fmt.Errorf("%w: docker build --output %s picks a docker context", devkube.ErrArg, f)
		}

		if pushes {
			return fmt.Errorf("%w: docker build --output %s pushes the image", devkube.ErrArg, f)
		}
	}

	return nil
}

// buildDest are the host paths a build --output may write: its dest= part, and a lone value without `type=`.
func buildDest(value string, fields []string) []string {
	var out []string

	for _, f := range fields {
		if k, v, ok := strings.Cut(f, "="); ok && strings.EqualFold(strings.TrimSpace(k), "dest") {
			out = append(out, v)
		}
	}

	if len(fields) == 1 && fields[0] == value && value != stdinArg && !strings.HasPrefix(value, "type=") {
		out = append(out, value)
	}

	return out
}

// vetCacheFrom refuses a cache read from a host dir.
func vetCacheFrom(value string) error {
	fields, err := mountFields(value)
	if err != nil {
		return fmt.Errorf("%w: docker build --cache-from %s: %w", devkube.ErrArg, value, err)
	}

	for _, f := range fields {
		k, v, _ := strings.Cut(f, "=")
		if strings.EqualFold(strings.TrimSpace(k), "type") && strings.EqualFold(strings.TrimSpace(v), "local") {
			return fmt.Errorf("%w: docker build --cache-from type=local", devkube.ErrArg)
		}
	}

	return nil
}

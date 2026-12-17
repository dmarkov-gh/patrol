package proc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// CacheKind names one set of host caches under HostCacheRoot.
type CacheKind string

const (
	// BuildCaches serve patrol's own builds and npm installs.
	BuildCaches CacheKind = "build"
	// ChecksCaches serve the commands that run worktree code: checks, testoverlap, localtest, profiles and vitest; its
	// `ui` dir holds the UI checks' green results, shared by every worktree.
	ChecksCaches CacheKind = "checks"
)

// HostCacheHome is the host cache root relative to the user's home; sandbox settings deny writes to it.
const HostCacheHome = "Library/Caches/patrol-host"

const hostCacheDirMode = 0o700

var errHostCache = errors.New("no host cache root")

// hostCacheKeys are the variables HostCacheVars sets; npm reads either case.
var hostCacheKeys = []string{ //nolint:gochecknoglobals // a constant list
	"GOCACHE", "GOMODCACHE", "npm_config_cache", "NPM_CONFIG_CACHE", "GOLANGCI_LINT_CACHE", "PATROL_UI_CACHE",
}

// HostCacheRoot is the absolute host cache root; an unresolved home is an error, never a fallback.
func HostCacheRoot() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("%w: %w", errHostCache, err)
	}

	if !filepath.IsAbs(home) {
		return "", fmt.Errorf("%w: home %q is not absolute", errHostCache, home)
	}

	return filepath.Join(home, HostCacheHome), nil
}

// HostCacheVars creates kind's dir and returns its cache variables, to append after an inherited env so they win.
func HostCacheVars(kind CacheKind) ([]string, error) {
	root, err := HostCacheRoot()
	if err != nil {
		return nil, err
	}

	dir := filepath.Join(root, string(kind))
	if err = os.MkdirAll(dir, hostCacheDirMode); err != nil {
		return nil, fmt.Errorf("%w: %w", errHostCache, err)
	}

	npm := filepath.Join(dir, "npm")

	return []string{
		"GOCACHE=" + filepath.Join(dir, "go-build"),
		"GOMODCACHE=" + filepath.Join(dir, "go-mod"),
		"npm_config_cache=" + npm,
		"NPM_CONFIG_CACHE=" + npm,
		"GOLANGCI_LINT_CACHE=" + filepath.Join(dir, "golangci-lint"),
		"PATROL_UI_CACHE=" + filepath.Join(dir, "ui"),
	}, nil
}

// UseHostCaches sets kind's cache variables in the process.
func UseHostCaches(kind CacheKind) error {
	vars, err := HostCacheVars(kind)
	if err != nil {
		return err
	}

	for _, kv := range vars {
		k, v, _ := strings.Cut(kv, "=")
		if err = os.Setenv(k, v); err != nil {
			return fmt.Errorf("%w: %w", errHostCache, err)
		}
	}

	return nil
}

// WithoutHostCaches is env without the cache variables valued under the host cache root.
func WithoutHostCaches(env []string) []string {
	root, err := HostCacheRoot()
	if err != nil {
		return env
	}

	return slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
		k, v, _ := strings.Cut(kv, "=")

		return slices.Contains(hostCacheKeys, k) && underRoot(root, v)
	})
}

// DefaultGoCaches is GOMODCACHE and GOCACHE as go resolves them without the host caches; empty when go fails.
func DefaultGoCaches(ctx context.Context) map[string]string {
	cmd := exec.CommandContext(ctx, "go", "env", "-json", "GOMODCACHE", "GOCACHE")
	cmd.Env = WithoutHostCaches(os.Environ())

	dirs := map[string]string{}
	if out, err := cmd.Output(); err != nil || json.Unmarshal(out, &dirs) != nil {
		return nil
	}

	maps.DeleteFunc(dirs, func(_, v string) bool { return v == "" })

	return dirs
}

// UnsetHostCaches unsets the process's cache variables valued under the host cache root.
func UnsetHostCaches() error {
	root, err := HostCacheRoot()
	if err != nil {
		return nil //nolint:nilerr // without a root no value can lie under it
	}

	for _, k := range hostCacheKeys {
		if v, ok := os.LookupEnv(k); ok && underRoot(root, v) {
			if err = os.Unsetenv(k); err != nil {
				return fmt.Errorf("%w: %w", errHostCache, err)
			}
		}
	}

	return nil
}

func underRoot(root, p string) bool {
	rel, err := filepath.Rel(root, filepath.Clean(p))

	return err == nil && filepath.IsLocal(rel)
}

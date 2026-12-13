package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

const (
	FileName    = "config.yml"
	ExampleName = "config.example.yml"
)

var ErrKeys = errors.New("config keys")

// File is the config of the checkout at root: its config.yml, else the one of the main checkout when root is a linked
// worktree; the path under root when neither exists.
func File(root string) string {
	path := filepath.Join(root, FileName)
	if _, err := os.Stat(path); err == nil {
		return path
	}

	if main := mainCheckout(root); main != "" {
		if site := filepath.Join(main, FileName); fileExists(site) {
			return site
		}
	}

	return path
}

func fileExists(path string) bool {
	_, err := os.Stat(path)

	return err == nil
}

// mainCheckout is the checkout a linked worktree at root belongs to, read from its .git file; "" for a main checkout.
func mainCheckout(root string) string {
	data, err := os.ReadFile(filepath.Join(root, ".git"))
	if err != nil {
		return ""
	}

	dir, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: ")
	if !ok {
		return ""
	}

	if !filepath.IsAbs(dir) {
		dir = filepath.Join(root, dir)
	}

	// <main>/.git/worktrees/<name>
	common := filepath.Dir(filepath.Dir(filepath.Clean(dir)))
	if filepath.Base(common) != ".git" || filepath.Base(filepath.Dir(filepath.Clean(dir))) != "worktrees" {
		return ""
	}

	return filepath.Dir(common)
}

// Load reads path for strict decoding.
func Load(path string) func() (*YAML, error) {
	return func() (*YAML, error) {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("failed to read file: %w", err)
		}

		y, err := Bytes(data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}

		y.Path = path

		return y, nil
	}
}

// Bytes is the strict loader over data.
func Bytes(data []byte) (*YAML, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}

	return &YAML{Data: data, Strict: true}, nil
}

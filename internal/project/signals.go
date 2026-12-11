// Package project detects a small, bounded set of project markers for model
// grounding. It never walks the tree or reads project files: one os.Stat per
// known marker in the current directory is the complete cost.
package project

import (
	"os"
	"path/filepath"
)

var markers = []string{
	".git",
	"go.mod",
	"package.json",
	"pyproject.toml",
	"requirements.txt",
	"Cargo.toml",
	"Makefile",
	"Dockerfile",
	"compose.yaml",
	"docker-compose.yml",
}

// Signals returns marker names present directly in cwd, in stable order.
// Missing, unreadable, or non-directory cwd values simply yield no signals.
func Signals(cwd string) []string {
	if cwd == "" {
		return nil
	}
	info, err := os.Stat(cwd)
	if err != nil || !info.IsDir() {
		return nil
	}

	out := make([]string, 0, 3)
	for _, marker := range markers {
		if _, err := os.Stat(filepath.Join(cwd, marker)); err == nil {
			out = append(out, marker)
		}
	}
	return out
}

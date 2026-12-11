// Package config loads ShellPilot's TOML configuration.
//
// Config is optional. A missing file yields defaults, which run the daemon with
// no model attached: it answers pings and offers silence, and never fails to
// start because the user has not configured a model yet.
package config

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
)

// Config is the on-disk configuration.
type Config struct {
	Daemon   DaemonConfig   `toml:"daemon"`
	Provider ProviderConfig `toml:"provider"`
	Feedback FeedbackConfig `toml:"feedback"`
}

type DaemonConfig struct {
	// Socket is the Unix socket path. Empty resolves to the default location.
	Socket string `toml:"socket"`
}

type ProviderConfig struct {
	// Type is "openai" (OpenAI-compatible) or "none".
	Type                  string `toml:"type"`
	BaseURL               string `toml:"base_url"`
	APIKey                string `toml:"api_key"`
	Model                 string `toml:"model"`
	ReasoningEffort       string `toml:"reasoning_effort"`
	IncludeRecentCommands bool   `toml:"include_recent_commands"`
}

// FeedbackConfig controls local-only aggregate product feedback. It is opt-in
// and never stores command text, paths, prompts, or model output.
type FeedbackConfig struct {
	Enabled bool   `toml:"enabled"`
	Path    string `toml:"path"`
}

// Default returns the built-in configuration.
func Default() Config {
	return Config{
		Daemon:   DaemonConfig{Socket: DefaultSocketPath()},
		Provider: ProviderConfig{Type: "none"},
		Feedback: FeedbackConfig{Path: DefaultFeedbackPath()},
	}
}

// DefaultDir is the OS user config directory plus shellpilot. On macOS this is
// ~/Library/Application Support/shellpilot; on Linux it is typically
// ~/.config/shellpilot.
func DefaultDir() string {
	base, err := os.UserConfigDir()
	if err != nil {
		base = os.TempDir()
	}
	return filepath.Join(base, "shellpilot")
}

// macOS/Linux Unix domain socket paths are capped near 104 bytes. Long usernames
// or deep config dirs can exceed that, so we fall back to the temp dir.
const maxUnixSocketPath = 100

// DefaultSocketPath returns the daemon's socket path, honoring $SHELLPILOT_SOCK
// so the adapter and a test daemon can agree on a path without a config file.
func DefaultSocketPath() string {
	if p := os.Getenv("SHELLPILOT_SOCK"); p != "" {
		return p
	}
	p := filepath.Join(DefaultDir(), "daemon.sock")
	if len(p) > maxUnixSocketPath {
		p = filepath.Join(os.TempDir(), "shellpilot.sock")
	}
	return p
}

// DefaultPath is the config file location.
func DefaultPath() string { return filepath.Join(DefaultDir(), "config.toml") }

// DefaultFeedbackPath is the aggregate-only feedback file location.
func DefaultFeedbackPath() string { return filepath.Join(DefaultDir(), "feedback.json") }

// Load reads the config at path, falling back to defaults when the file is
// absent. Environment variables override the API key so it need not live in the
// file: SHELLPILOT_API_KEY.
func Load(path string) (Config, error) {
	cfg := Default()
	if path == "" {
		path = DefaultPath()
	}
	data, err := os.ReadFile(path)
	switch {
	case os.IsNotExist(err):
		// No config: keep defaults.
	case err != nil:
		return cfg, err
	default:
		if err := toml.Unmarshal(data, &cfg); err != nil {
			return cfg, fmt.Errorf("parse %s: %w", path, err)
		}
	}
	if cfg.Daemon.Socket == "" {
		cfg.Daemon.Socket = DefaultSocketPath()
	}
	if cfg.Feedback.Path == "" {
		cfg.Feedback.Path = DefaultFeedbackPath()
	}
	if key := os.Getenv("SHELLPILOT_API_KEY"); key != "" {
		cfg.Provider.APIKey = key
	}
	return cfg, nil
}

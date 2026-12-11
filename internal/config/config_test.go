package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadMissingFileYieldsDefaults(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "nope.toml"))
	if err != nil {
		t.Fatalf("missing config should not error: %v", err)
	}
	if cfg.Provider.Type != "none" {
		t.Fatalf("default provider type = %q, want none", cfg.Provider.Type)
	}
	if cfg.Daemon.Socket == "" {
		t.Fatal("default socket path must be set")
	}
	if cfg.Feedback.Enabled || cfg.Feedback.Path == "" {
		t.Fatalf("feedback should default off with a path: %+v", cfg.Feedback)
	}
}

func TestLoadParsesTOML(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	os.WriteFile(path, []byte(`
[daemon]
socket = "/tmp/x.sock"

[provider]
type = "openai"
base_url = "https://example/v1"
model = "m"
reasoning_effort = "none"
include_recent_commands = true

[feedback]
enabled = true
path = "/tmp/feedback.json"
`), 0o600)

	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Daemon.Socket != "/tmp/x.sock" || cfg.Provider.Model != "m" ||
		cfg.Provider.ReasoningEffort != "none" || !cfg.Provider.IncludeRecentCommands ||
		!cfg.Feedback.Enabled ||
		cfg.Feedback.Path != "/tmp/feedback.json" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestAPIKeyEnvOverrides(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	os.WriteFile(path, []byte("[provider]\napi_key = \"filekey\"\n"), 0o600)
	t.Setenv("SHELLPILOT_API_KEY", "envkey")

	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Provider.APIKey != "envkey" {
		t.Fatalf("env should override file key, got %q", cfg.Provider.APIKey)
	}
}

func TestSocketPathRespectsEnv(t *testing.T) {
	t.Setenv("SHELLPILOT_SOCK", "/custom/path.sock")
	if got := DefaultSocketPath(); got != "/custom/path.sock" {
		t.Fatalf("got %q", got)
	}
}

func TestSocketPathStaysWithinLimit(t *testing.T) {
	os.Unsetenv("SHELLPILOT_SOCK")
	if got := DefaultSocketPath(); len(got) > maxUnixSocketPath {
		t.Fatalf("socket path too long (%d): %s", len(got), got)
	}
	if strings.Contains(DefaultSocketPath(), "\x00") {
		t.Fatal("socket path contains NUL")
	}
}

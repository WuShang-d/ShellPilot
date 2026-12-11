// Command shellpilotd is the ShellPilot core daemon.
//
// It listens on a Unix socket and answers prediction requests from shell
// adapters. With no configuration it still starts and answers pings; it simply
// has no model attached and offers no suggestions. That is intentional: the
// shell adapter must never be able to tell the difference between "daemon down"
// and "daemon up but silent", because both degrade to a plain shell.
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/WuShang-d/ShellPilot/internal/config"
	"github.com/WuShang-d/ShellPilot/internal/daemon"
	"github.com/WuShang-d/ShellPilot/internal/feedback"
	"github.com/WuShang-d/ShellPilot/internal/predict"
	"github.com/WuShang-d/ShellPilot/internal/provider"
)

func main() {
	var (
		cfgPath    = flag.String("config", "", "path to config.toml (default: OS user config directory)")
		socket     = flag.String("socket", "", "override Unix socket path")
		foreground = flag.Bool("foreground", false, "run in the foreground (the only mode in this build)")
	)
	flag.Parse()
	_ = foreground

	logger := log.New(os.Stderr, "shellpilotd: ", log.LstdFlags)

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		logger.Fatalf("config: %v", err)
	}
	if *socket != "" {
		cfg.Daemon.Socket = *socket
	}

	prov := buildProvider(cfg.Provider, logger)
	engine := &predict.Engine{
		Provider: prov,
		OnProviderError: func(err error) {
			logger.Printf("provider: %v", err)
		},
	}

	var feedbackStore *feedback.Store
	if cfg.Feedback.Enabled {
		feedbackStore, err = feedback.New(cfg.Feedback.Path)
		if err != nil {
			// Feedback is optional and must never prevent the assistant from running.
			logger.Printf("feedback disabled: %v", err)
			feedbackStore = nil
		}
	}

	ln, err := daemon.ListenUnix(cfg.Daemon.Socket)
	if err != nil {
		logger.Fatalf("listen: %v", err)
	}
	logger.Printf("listening on %s (provider=%s, feedback=%t)", cfg.Daemon.Socket, providerName(cfg.Provider), feedbackStore != nil)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	srv := &daemon.Server{Engine: engine, Feedback: feedbackStore, Log: logger}
	if err := srv.Serve(ctx, ln); err != nil {
		logger.Fatalf("serve: %v", err)
	}
	logger.Printf("stopped")
}

func buildProvider(cfg config.ProviderConfig, logger *log.Logger) provider.Provider {
	switch cfg.Type {
	case "openai", "openai-compatible":
		if cfg.BaseURL == "" || cfg.Model == "" {
			logger.Printf("provider type %q needs base_url and model; running without a model", cfg.Type)
			return provider.Unconfigured{}
		}
		return &provider.OpenAIChat{
			BaseURL: cfg.BaseURL, APIKey: cfg.APIKey, Model: cfg.Model,
			ReasoningEffort:       cfg.ReasoningEffort,
			IncludeRecentCommands: cfg.IncludeRecentCommands,
		}
	case "", "none":
		return provider.Unconfigured{}
	default:
		logger.Printf("unknown provider type %q; running without a model", cfg.Type)
		return provider.Unconfigured{}
	}
}

func providerName(cfg config.ProviderConfig) string {
	if cfg.Type == "" {
		return "none"
	}
	return cfg.Type
}

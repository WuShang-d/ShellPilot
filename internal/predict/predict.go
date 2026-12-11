// Package predict is the layer that decides what, if anything, to suggest.
//
// It is intentionally not a model client. It first tries cheap, deterministic
// rules; only when those cannot answer does it ask a provider. Either way the
// contract is the same: an empty suggestion means "stay silent", and any failure
// degrades to silence rather than surfacing an error to the shell.
//
// Both the rules and the provider return a full command line. This engine turns
// it into the part the user has not typed, because the shell adapter renders the
// suggestion after the cursor and cannot replace the line in the MVP.
package predict

import (
	"context"
	"strings"
	"time"

	"github.com/WuShang-d/ShellPilot/internal/project"
	"github.com/WuShang-d/ShellPilot/internal/protocol"
	"github.com/WuShang-d/ShellPilot/internal/provider"
	"github.com/WuShang-d/ShellPilot/internal/safety"
)

// Engine combines rule-based and model-based prediction.
type Engine struct {
	Provider provider.Provider
	// LLMDeadline bounds how long the engine waits on a model. Zero uses a
	// default. The shell must never wait longer than this for a suggestion.
	LLMDeadline time.Duration
	// OnProviderError, if set, observes provider failures for logging. It does
	// not affect the returned suggestion.
	OnProviderError func(error)
}

const defaultLLMDeadline = 8 * time.Second

// Suggest returns at most one suggestion, already reduced to the suffix that
// extends the user's current input. It never returns an error: failures and
// timeouts become an empty suggestion.
func (e *Engine) Suggest(ctx context.Context, req protocol.Request) protocol.Response {
	full, source := e.propose(ctx, req)
	if full == "" {
		return protocol.Response{Source: protocol.SourceNone}
	}
	suffix, ok := suffixOf(req.Buffer, full)
	if !ok || suffix == "" {
		return protocol.Response{Source: protocol.SourceNone}
	}
	return protocol.Response{Suggestion: suffix, Source: source}
}

// propose returns a full command line and where it came from, or ("", none).
func (e *Engine) propose(ctx context.Context, req protocol.Request) (string, protocol.Source) {
	if s := rule(req); s != "" {
		return s, protocol.SourceRule
	}
	if s := e.askProvider(ctx, req); s != "" {
		return s, protocol.SourceLLM
	}
	return "", protocol.SourceNone
}

func (e *Engine) askProvider(ctx context.Context, req protocol.Request) string {
	if e.Provider == nil {
		return ""
	}
	deadline := e.LLMDeadline
	if deadline == 0 {
		deadline = defaultLLMDeadline
	}
	ctx, cancel := context.WithTimeout(ctx, deadline)
	defer cancel()

	lastCommand, _ := safety.Command(req.LastCommand)
	s, err := e.Provider.Suggest(ctx, provider.Request{
		Shell:          req.Shell,
		Buffer:         req.Buffer,
		Cwd:            req.Cwd,
		LastCommand:    lastCommand,
		LastExit:       req.LastExit,
		RecentCommands: safety.Commands(req.RecentCommands),
		ProjectSignals: project.Signals(req.Cwd),
	})
	if err != nil {
		// An unconfigured provider is the expected pre-setup state, not a fault.
		if e.OnProviderError != nil && !strings.Contains(err.Error(), "no model provider") {
			e.OnProviderError(err)
		}
		return ""
	}
	return s
}

// rule is the L1 (local) layer: deterministic, zero-latency predictions for
// high-frequency, unambiguous cases. It returns a full command line, and only
// fires when it is confident. It expands against real usage, never speculation.
//
// The one rule MVP ships: complete a bare "git" to "git status".
func rule(req protocol.Request) string {
	if req.Buffer == "git" {
		return "git status"
	}
	return ""
}

// suffixOf returns the part of suggestion that extends the user's input, and
// whether suggestion extends it at all. A suggestion that rewrites the line
// (does not start with it) cannot be shown inline in the MVP, so it is treated
// as no suggestion.
func suffixOf(buffer, suggestion string) (string, bool) {
	if suggestion == "" {
		return "", false
	}
	if !strings.HasPrefix(suggestion, buffer) {
		return "", false
	}
	return suggestion[len(buffer):], true
}

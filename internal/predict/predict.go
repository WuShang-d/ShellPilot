// Package predict is the layer that decides what, if anything, to suggest.
//
// It is intentionally not a model client. It first tries cheap, deterministic
// rules; only when those cannot answer does it ask a provider. Either way the
// contract is the same: an empty suggestion means "stay silent", and any failure
// degrades to silence rather than surfacing an error to the shell.
package predict

import (
	"context"
	"strings"
	"time"

	"github.com/WuShang-d/ShellPilot/internal/protocol"
	"github.com/WuShang-d/ShellPilot/internal/provider"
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

// Suggest returns at most one suggestion. It never returns an error: failures
// and timeouts become an empty suggestion.
func (e *Engine) Suggest(ctx context.Context, req protocol.Request) protocol.Response {
	if s := rule(req); s != "" {
		return protocol.Response{Suggestion: s, Source: protocol.SourceRule}
	}
	if e.Provider == nil {
		return protocol.Response{Source: protocol.SourceNone}
	}

	deadline := e.LLMDeadline
	if deadline == 0 {
		deadline = defaultLLMDeadline
	}
	ctx, cancel := context.WithTimeout(ctx, deadline)
	defer cancel()

	s, err := e.Provider.Suggest(ctx, provider.Request{
		Buffer:      req.Buffer,
		Cwd:         req.Cwd,
		LastCommand: req.LastCommand,
		LastExit:    req.LastExit,
	})
	if err != nil {
		// An unconfigured provider is the expected pre-setup state, not a fault.
		if e.OnProviderError != nil && !strings.Contains(err.Error(), "no model provider") {
			e.OnProviderError(err)
		}
		return protocol.Response{Source: protocol.SourceNone}
	}
	if s == "" {
		return protocol.Response{Source: protocol.SourceNone}
	}
	return protocol.Response{Suggestion: s, Source: protocol.SourceLLM}
}

// rule is the L1 (local) layer: deterministic, zero-latency predictions for
// high-frequency, unambiguous cases. It only fires when it is confident, and is
// expanded gradually against real usage rather than speculation.
//
// The one rule MVP ships: complete a bare "git" subcommand to the most common
// subcommands, because it is unambiguous and safe. Everything else falls through
// to the provider (or to silence).
func rule(req protocol.Request) string {
	buf := req.Buffer
	fields := strings.Fields(buf)
	if len(fields) != 1 || fields[0] != "git" {
		return ""
	}
	// "git" typed with nothing after it: suggest "status", the most common
	// first command. Only when it is genuinely a bare "git" (no trailing space
	// meaning the user may be about to type a subcommand themselves).
	if strings.HasSuffix(buf, " ") {
		return ""
	}
	return "status"
}

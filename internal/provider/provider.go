// Package provider is the single seam between ShellPilot and language models.
//
// It exposes one tiny interface on purpose. Everything the rest of the code
// needs from a model is "given this context, propose at most one next command".
// Model routing, retries, streaming and multi-provider selection are deliberately
// out of scope for the MVP; a provider that fails simply yields no suggestion.
package provider

import (
	"context"
	"errors"
)

// Request is the context a provider may use to propose the next command.
// Fields the caller could not safely observe are empty, never fabricated.
type Request struct {
	Shell          string
	Buffer         string // what the user has typed so far
	Cwd            string
	LastCommand    string
	LastExit       int
	RecentCommands []string
	ProjectSignals []string
}

// Provider proposes the next command for a request.
//
// Returning ("", nil) is a valid, common answer: it means "no confident
// suggestion". Callers must treat that as silence, not as an error. An error
// means the provider could not be reached or failed; callers degrade to silence.
type Provider interface {
	Suggest(ctx context.Context, req Request) (string, error)
}

// ErrNoProvider is returned by Unconfigured when a prediction would need a
// model but none is configured. Callers treat it as silence.
var ErrNoProvider = errors.New("no model provider configured")

// Unconfigured always reports ErrNoProvider. It is the default when the user
// has not set up a model, so the daemon runs and silently offers nothing
// instead of failing to start.
type Unconfigured struct{}

func (Unconfigured) Suggest(context.Context, Request) (string, error) {
	return "", ErrNoProvider
}

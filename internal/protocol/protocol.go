// Package protocol defines the wire format between a shell adapter and the
// ShellPilot daemon.
//
// Transport: a Unix domain socket. One connection carries exactly one request
// and one response, then closes. A request is a single JSON object on one line;
// a response is a single JSON object on one line.
//
// One-shot connections are deliberate. The adapter can cancel an in-flight
// prediction by simply closing the connection, and the daemon never has to
// track per-client session state. The Zsh adapter depends on this: its fd
// handler closes the socket to drop a stale request (see
// docs/research/zle-feasibility-experiment.md).
package protocol

// Kind identifies what the adapter is asking for.
type Kind string

const (
	// KindPing checks that the daemon is up. Used by the adapter on shell start
	// and by the daemon's own health checks.
	KindPing Kind = "ping"
	// KindPredict asks for an inline next-command suggestion. An empty
	// Suggestion in the response means "stay silent", which is a normal answer.
	KindPredict Kind = "predict"
)

// Request is one adapter -> daemon message.
type Request struct {
	ID   string `json:"id"`
	Kind Kind   `json:"kind"`

	// Context for KindPredict. Adapters fill only what they can cheaply and
	// safely observe; absent fields are zero values, never guessed.
	Shell       string `json:"shell,omitempty"`
	Buffer      string `json:"buffer,omitempty"`
	Cwd         string `json:"cwd,omitempty"`
	LastCommand string `json:"last_command,omitempty"`
	LastExit    int    `json:"last_exit,omitempty"`
}

// Source records where a suggestion came from, for debugging and for deciding
// whether to show provenance in the UI.
type Source string

const (
	SourceNone Source = "none" // no suggestion offered
	SourceRule Source = "rule" // local/rule-based prediction
	SourceLLM  Source = "llm"  // language model
)

// Response is one daemon -> adapter message.
type Response struct {
	ID    string `json:"id"`
	Kind  Kind   `json:"kind"`
	Error string `json:"error,omitempty"`

	// Suggestion is the text to display after the cursor for KindPredict: only
	// the part of a command that extends what the user has typed (never the
	// whole line). Empty means nothing to show.
	Suggestion string `json:"suggestion,omitempty"`
	Source     Source `json:"source,omitempty"`
}

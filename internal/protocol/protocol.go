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
	// KindStats returns local aggregate feedback when it is enabled.
	KindStats Kind = "stats"
)

// Outcome describes what happened to the previously shown suggestion.
type Outcome string

const (
	OutcomeNone     Outcome = ""
	OutcomeAccepted Outcome = "accepted"
	OutcomeIgnored  Outcome = "ignored"
)

// Request is one adapter -> daemon message.
type Request struct {
	ID   string `json:"id"`
	Kind Kind   `json:"kind"`

	// Context for KindPredict. Adapters fill only what they can cheaply and
	// safely observe; absent fields are zero values, never guessed.
	Shell          string   `json:"shell,omitempty"`
	SessionID      string   `json:"session_id,omitempty"`
	Sequence       uint64   `json:"sequence,omitempty"`
	Buffer         string   `json:"buffer,omitempty"`
	Cwd            string   `json:"cwd,omitempty"`
	LastCommand    string   `json:"last_command,omitempty"`
	LastExit       int      `json:"last_exit,omitempty"`
	RecentCommands []string `json:"recent_commands,omitempty"`

	// Previous* carries an outcome without opening another process from a ZLE
	// widget. The adapter attaches it to the next prediction request.
	PreviousSuggestionID string  `json:"previous_suggestion_id,omitempty"`
	PreviousOutcome      Outcome `json:"previous_outcome,omitempty"`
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
	Suggestion string         `json:"suggestion,omitempty"`
	Source     Source         `json:"source,omitempty"`
	Stats      *FeedbackStats `json:"stats,omitempty"`
}

// FeedbackStats is deliberately aggregate-only. No command, path, prompt, or
// generated text is part of this wire format or the persisted feedback file.
type FeedbackStats struct {
	Enabled               bool   `json:"enabled"`
	Shown                 uint64 `json:"shown"`
	Accepted              uint64 `json:"accepted"`
	Ignored               uint64 `json:"ignored"`
	Unresolved            uint64 `json:"unresolved"`
	RuleShown             uint64 `json:"rule_shown"`
	LLMShown              uint64 `json:"llm_shown"`
	LatencySamples        uint64 `json:"latency_samples"`
	MedianLatencyMS       int64  `json:"median_latency_ms"`
	MedianLatencyOverflow bool   `json:"median_latency_overflow"`
}

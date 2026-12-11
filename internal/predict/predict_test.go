package predict

import (
	"context"
	"errors"
	"testing"

	"github.com/WuShang-d/ShellPilot/internal/protocol"
	"github.com/WuShang-d/ShellPilot/internal/provider"
)

type fakeProvider struct {
	suggestion string
	err        error
	called     bool
}

func (f *fakeProvider) Suggest(context.Context, provider.Request) (string, error) {
	f.called = true
	return f.suggestion, f.err
}

func TestRuleAnswersBareGitWithoutCallingProvider(t *testing.T) {
	fp := &fakeProvider{suggestion: "should-not-be-used"}
	e := &Engine{Provider: fp}

	resp := e.Suggest(context.Background(), protocol.Request{Buffer: "git"})
	if resp.Suggestion != "status" || resp.Source != protocol.SourceRule {
		t.Fatalf("want rule suggestion 'status', got %+v", resp)
	}
	if fp.called {
		t.Fatal("provider must not be called when a rule answers")
	}
}

func TestRuleStaysSilentOnTrailingSpace(t *testing.T) {
	fp := &fakeProvider{suggestion: "log"}
	e := &Engine{Provider: fp}

	resp := e.Suggest(context.Background(), protocol.Request{Buffer: "git "})
	// A trailing space means the user is likely typing a subcommand themselves;
	// fall through to the provider, which here offers "log".
	if resp.Suggestion != "log" || resp.Source != protocol.SourceLLM {
		t.Fatalf("want provider suggestion 'log', got %+v", resp)
	}
}

func TestProviderFailureDegradesToSilence(t *testing.T) {
	e := &Engine{Provider: &fakeProvider{err: errors.New("boom")}}
	resp := e.Suggest(context.Background(), protocol.Request{Buffer: "ls"})
	if resp.Suggestion != "" || resp.Source != protocol.SourceNone {
		t.Fatalf("want silence on provider error, got %+v", resp)
	}
}

func TestNilProviderIsSilentNotError(t *testing.T) {
	e := &Engine{}
	resp := e.Suggest(context.Background(), protocol.Request{Buffer: "ls"})
	if resp.Suggestion != "" || resp.Source != protocol.SourceNone {
		t.Fatalf("want silence with nil provider, got %+v", resp)
	}
}

func TestProviderEmptySuggestionIsSilence(t *testing.T) {
	e := &Engine{Provider: &fakeProvider{suggestion: ""}}
	resp := e.Suggest(context.Background(), protocol.Request{Buffer: "ls -"})
	if resp.Suggestion != "" {
		t.Fatalf("want no suggestion, got %+v", resp)
	}
}

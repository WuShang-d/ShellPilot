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
	if resp.Suggestion != " status" || resp.Source != protocol.SourceRule {
		t.Fatalf("want rule suffix ' status', got %+v", resp)
	}
	if fp.called {
		t.Fatal("provider must not be called when a rule answers")
	}
}

func TestModelFullCommandBecomesSuffix(t *testing.T) {
	// A model that returns the whole command line should be reduced to the part
	// that extends the user's input, so it renders as "git st" + suffix.
	fp := &fakeProvider{suggestion: "git status"}
	e := &Engine{Provider: fp}

	resp := e.Suggest(context.Background(), protocol.Request{Buffer: "git st"})
	if resp.Suggestion != "atus" || resp.Source != protocol.SourceLLM {
		t.Fatalf("want suffix 'atus', got %+v", resp)
	}
}

func TestRewordingModelReplyIsSilent(t *testing.T) {
	// A model suggestion that does not extend the input cannot be shown inline;
	// it must not be spliced onto the cursor.
	fp := &fakeProvider{suggestion: "git log --oneline"}
	e := &Engine{Provider: fp}

	resp := e.Suggest(context.Background(), protocol.Request{Buffer: "git st"})
	if resp.Suggestion != "" || resp.Source != protocol.SourceNone {
		t.Fatalf("want silence on non-extending reply, got %+v", resp)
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

func TestExactMatchSuggestsNothing(t *testing.T) {
	// Model returns exactly what the user typed: nothing left to add.
	e := &Engine{Provider: &fakeProvider{suggestion: "git status"}}
	resp := e.Suggest(context.Background(), protocol.Request{Buffer: "git status"})
	if resp.Suggestion != "" {
		t.Fatalf("want nothing when suggestion equals buffer, got %+v", resp)
	}
}

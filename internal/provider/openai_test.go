package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOpenAIChatParsesSuggestion(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer secret" {
			t.Errorf("missing/invalid auth header: %q", got)
		}
		var body struct {
			Model           string `json:"model"`
			ReasoningEffort string `json:"reasoning_effort"`
			Messages        []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		if body.Model != "test-model" || body.ReasoningEffort != "none" {
			t.Errorf("model/reasoning = %q/%q", body.Model, body.ReasoningEffort)
		}
		var prompt promptContext
		if err := json.Unmarshal([]byte(body.Messages[1].Content), &prompt); err != nil {
			t.Errorf("user context is not JSON: %v", err)
		}
		if prompt.TypedPrefix != "git st" || prompt.Shell != "zsh" || len(prompt.ProjectSignals) != 1 {
			t.Errorf("unexpected prompt context: %+v", prompt)
		}
		w.Header().Set("Content-Type", "application/json")
		fenced := "```\ngit status\n```"
		resp, _ := json.Marshal(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]string{"content": fenced}},
			},
		})
		w.Write(resp)
	}))
	defer srv.Close()

	p := &OpenAIChat{
		BaseURL: srv.URL, APIKey: "secret", Model: "test-model", ReasoningEffort: "none",
		IncludeRecentCommands: true, Client: srv.Client(),
	}
	got, err := p.Suggest(context.Background(), Request{
		Shell: "zsh", Buffer: "git st", Cwd: "/tmp",
		RecentCommands: []string{"git status"}, ProjectSignals: []string{".git"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got != "git status" {
		t.Fatalf("sanitize failed: %q", got)
	}
}

func TestBuildBodyOmitsRecentCommandsByDefault(t *testing.T) {
	p := &OpenAIChat{}
	body, err := p.buildBody(Request{Buffer: "git", RecentCommands: []string{"secret command"}})
	if err != nil {
		t.Fatal(err)
	}
	messages := body["messages"].([]map[string]string)
	var prompt promptContext
	if err := json.Unmarshal([]byte(messages[1]["content"]), &prompt); err != nil {
		t.Fatal(err)
	}
	if len(prompt.RecentCommands) != 0 {
		t.Fatalf("recent commands should be opt-in, got %v", prompt.RecentCommands)
	}
}

func TestBuildBodyKeepsZeroExitOnlyWithLastCommand(t *testing.T) {
	p := &OpenAIChat{}
	body, _ := p.buildBody(Request{Buffer: "g", LastCommand: "true", LastExit: 0})
	messages := body["messages"].([]map[string]string)
	var withCommand promptContext
	json.Unmarshal([]byte(messages[1]["content"]), &withCommand)
	if withCommand.LastExit == nil || *withCommand.LastExit != 0 {
		t.Fatalf("successful exit status was omitted: %+v", withCommand)
	}

	body, _ = p.buildBody(Request{Buffer: "g", LastExit: 42})
	messages = body["messages"].([]map[string]string)
	var withoutCommand promptContext
	json.Unmarshal([]byte(messages[1]["content"]), &withoutCommand)
	if withoutCommand.LastExit != nil {
		t.Fatalf("orphan exit status was included: %+v", withoutCommand)
	}
}

func TestOpenAIChatHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte(`{"error":"rate limited"}`))
	}))
	defer srv.Close()

	p := &OpenAIChat{BaseURL: srv.URL, Model: "m", Client: srv.Client()}
	if _, err := p.Suggest(context.Background(), Request{Buffer: "ls"}); err == nil {
		t.Fatal("want error on non-200 response")
	}
}

func TestOpenAIChatRequiresConfig(t *testing.T) {
	p := &OpenAIChat{}
	if _, err := p.Suggest(context.Background(), Request{}); err != ErrNoProvider {
		t.Fatalf("want ErrNoProvider, got %v", err)
	}
}

func TestSanitize(t *testing.T) {
	cases := map[string]string{
		"git status":              "git status",
		"```\ngit status\n```":    "git status",
		"```zsh\ngit status\n```": "git status",
		"  ls -la\nsecond line":   "",
		"`grep foo file`":         "grep foo file",
		"":                        "",
	}
	for in, want := range cases {
		if got := sanitize(in); got != want {
			t.Errorf("sanitize(%q) = %q, want %q", in, got, want)
		}
	}
}

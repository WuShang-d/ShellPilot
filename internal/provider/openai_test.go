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
			Model    string `json:"model"`
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		if body.Model != "test-model" {
			t.Errorf("model = %q", body.Model)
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

	p := &OpenAIChat{BaseURL: srv.URL, APIKey: "secret", Model: "test-model", Client: srv.Client()}
	got, err := p.Suggest(context.Background(), Request{Buffer: "git st", Cwd: "/tmp"})
	if err != nil {
		t.Fatal(err)
	}
	if got != "git status" {
		t.Fatalf("sanitize failed: %q", got)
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
		"git status":            "git status",
		"```\ngit status\n```":  "git status",
		"  ls -la\nsecond line": "ls -la",
		"`grep foo file`":       "grep foo file",
		"":                      "",
	}
	for in, want := range cases {
		if got := sanitize(in); got != want {
			t.Errorf("sanitize(%q) = %q, want %q", in, got, want)
		}
	}
}

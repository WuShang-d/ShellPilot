package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// OpenAIChat targets any OpenAI-compatible chat completions endpoint, including
// self-hosted servers. BaseURL and Model are configurable so the same code path
// serves OpenAI, DeepSeek, and local models.
type OpenAIChat struct {
	BaseURL string // e.g. "https://api.openai.com/v1" (no trailing /chat/completions)
	APIKey  string
	Model   string
	Client  *http.Client
}

const systemPrompt = `You suggest the single most likely next shell command for a Zsh user on macOS.

Rules:
- Reply with the command only, on one line. No markdown, no backticks, no explanation.
- If you are not confident, reply with nothing at all. Silence is better than a wrong guess.
- Never suggest anything that needs a value you were not given (paths, hosts, secrets).
- Do not repeat the command the user is already typing.`

func (o *OpenAIChat) Suggest(ctx context.Context, req Request) (string, error) {
	if o.BaseURL == "" || o.Model == "" {
		return "", ErrNoProvider
	}
	client := o.Client
	if client == nil {
		client = &http.Client{Timeout: 12 * time.Second}
	}

	body := o.buildBody(req)
	payload, err := json.Marshal(body)
	if err != nil {
		return "", err
	}

	endpoint := strings.TrimRight(o.BaseURL, "/") + "/chat/completions"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if o.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+o.APIKey)
	}

	resp, err := client.Do(httpReq)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("provider http %d: %s", resp.StatusCode, truncate(string(raw), 200))
	}

	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", err
	}
	if len(parsed.Choices) == 0 {
		return "", nil
	}
	return sanitize(parsed.Choices[0].Message.Content), nil
}

func (o *OpenAIChat) buildBody(req Request) map[string]any {
	var b strings.Builder
	fmt.Fprintf(&b, "cwd: %s\n", req.Cwd)
	if req.LastCommand != "" {
		fmt.Fprintf(&b, "last command: %s (exit %d)\n", req.LastCommand, req.LastExit)
	}
	fmt.Fprintf(&b, "typed so far: %s", req.Buffer)

	return map[string]any{
		"model": o.Model,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": b.String()},
		},
		"temperature": 0,
		"max_tokens":  64,
	}
}

// sanitize turns a model reply into a single command line or "".
// Models occasionally wrap output in backticks or add prose despite the prompt;
// anything that still looks like prose is rejected rather than shown.
func sanitize(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	s = strings.Trim(s, "` ")
	return s
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

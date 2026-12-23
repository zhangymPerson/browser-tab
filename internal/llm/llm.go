// Package llm talks to an OpenAI-compatible chat/completions endpoint and
// tolerantly parses the structured link list it returns. It carries no
// business logic: callers decide when to use it and what to do when it
// fails (the add/extract commands degrade to the regex extractor).
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"browser-tab/internal/model"
)

// systemPrompt asks the model for a strict JSON object with a links array.
// Pinned verbatim by the implementation plan; keep in sync there.
const systemPrompt = `你是链接提取助手。从给定文本中提取所有链接，包括带 scheme 的 URL（http/https/ftp/ws 等）、裸 IPv4、IP:端口、以及没有 scheme 的域名如 example.com/path。为每条链接给出标题与 2-5 个简短标签。只输出一个 JSON 对象，不要 markdown 代码块，不要任何额外文字。格式：{"links":[{"url":"...","title":"...","tags":["..."],"note":""}]}`

// Client is an OpenAI-compatible chat/completions client.
type Client struct {
	BaseURL string
	APIKey  string
	Model   string
	Timeout time.Duration
	// HTTP is the transport; tests inject an httptest server via it.
	HTTP *http.Client
}

// New returns a client for the given compatible endpoint.
func New(baseURL, apiKey, model string, timeout time.Duration) *Client {
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		APIKey:  apiKey,
		Model:   model,
		Timeout: timeout,
		HTTP:    &http.Client{Timeout: timeout},
	}
}

// Enabled reports whether LLM extraction is active: an API key is set and
// the --no-llm flag did not force the pure-regex path.
func Enabled(apiKey string, noLLM bool) bool {
	return apiKey != "" && !noLLM
}

// ExtractLinks sends text to the model and parses the structured reply.
// Any transport, HTTP, or parse failure is returned as an error; the
// caller degrades to the regex extractor on error.
func (c *Client) ExtractLinks(ctx context.Context, text string) (model.LLMResponse, error) {
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(map[string]any{
		"model": c.Model,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": text},
		},
		"temperature": 0,
		"response_format": map[string]string{
			"type": "json_object",
		},
	}); err != nil {
		return model.LLMResponse{}, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/chat/completions", &buf)
	if err != nil {
		return model.LLMResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.APIKey)

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return model.LLMResponse{}, fmt.Errorf("llm request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		io.Copy(io.Discard, resp.Body)
		return model.LLMResponse{}, fmt.Errorf("llm request: status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return model.LLMResponse{}, fmt.Errorf("llm response: %w", err)
	}
	out, err := ParseJSON(body)
	if err != nil {
		return model.LLMResponse{}, fmt.Errorf("llm response parse: %w", err)
	}
	return out, nil
}

// ParseJSON tolerantly parses model output: markdown code fences around
// the JSON, a bare array of links instead of {"links":[...]}, unknown
// fields, and missing per-link fields are all accepted. Empty and
// whitespace-only tag entries are dropped; tag normalization itself is
// the caller's job.
func ParseJSON(data []byte) (model.LLMResponse, error) {
	raw := strings.TrimSpace(string(data))
	raw = stripFence(raw)
	if raw == "" {
		return model.LLMResponse{}, fmt.Errorf("empty model output")
	}

	start := strings.IndexAny(raw, "[{")
	if start < 0 {
		return model.LLMResponse{}, fmt.Errorf("no JSON object or array found")
	}
	open := raw[start]
	close := byte('}')
	if open == '[' {
		close = ']'
	}
	end := strings.LastIndexByte(raw, close)
	if end < start {
		return model.LLMResponse{}, fmt.Errorf("unbalanced JSON")
	}
	raw = raw[start : end+1]

	var resp model.LLMResponse
	// Prefer the {"links":[...]} envelope; fall back to a bare array.
	if open == '{' {
		if err := json.Unmarshal([]byte(raw), &resp); err == nil && resp.Links != nil {
			return dropEmptyTags(resp), nil
		}
	}
	var arr []model.LLMLink
	if err := json.Unmarshal([]byte(raw), &arr); err == nil {
		return dropEmptyTags(model.LLMResponse{Links: arr}), nil
	}
	return model.LLMResponse{}, fmt.Errorf("invalid JSON: %s", truncate(raw))
}

// stripFence removes a leading/trailing ```lang ... ``` code fence if the
// whole payload is fenced.
func stripFence(s string) string {
	if !strings.HasPrefix(s, "```") {
		return s
	}
	if i := strings.Index(s, "\n"); i >= 0 {
		s = s[i+1:]
	}
	s = strings.TrimSpace(s)
	if strings.HasSuffix(s, "```") {
		s = strings.TrimSpace(s[:len(s)-3])
	}
	return strings.TrimSpace(s)
}

func dropEmptyTags(resp model.LLMResponse) model.LLMResponse {
	for i := range resp.Links {
		tags := resp.Links[i].Tags[:0]
		for _, t := range resp.Links[i].Tags {
			if strings.TrimSpace(t) != "" {
				tags = append(tags, t)
			}
		}
		resp.Links[i].Tags = tags
	}
	return resp
}

func truncate(s string) string {
	if len(s) > 64 {
		return s[:64] + "..."
	}
	return s
}

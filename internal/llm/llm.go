// Package llm talks to an OpenAI-compatible chat/completions endpoint and
// tolerantly parses the structured link list it returns. It carries no
// business logic: callers decide when to use it and what to do when it
// fails (the add/extract commands degrade to the regex extractor).
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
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

// Endpoint returns the chat/completions URL to POST to. It tolerates a
// configured base URL that already carries the path (many gateways paste
// the full endpoint), which used to produce /chat/completions/chat/completions.
func (c *Client) Endpoint() string {
	if strings.HasSuffix(strings.ToLower(c.BaseURL), "/chat/completions") {
		return c.BaseURL
	}
	return c.BaseURL + "/chat/completions"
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
	content, err := c.chat(ctx, systemPrompt, text)
	if err != nil {
		return model.LLMResponse{}, err
	}
	out, err := ParseJSON(content)
	if err != nil {
		return model.LLMResponse{}, fmt.Errorf("llm response parse: %w (content: %s)", err, snippet(content))
	}
	return out, nil
}

// linkMetaPrompt asks the model to describe one bookmark: a short title
// and a few tags. Used by `btab import`, which analyses bookmarks one by
// one instead of pasting a whole text blob.
const linkMetaPrompt = `你是书签整理助手。针对给定的网页链接，给出不超过 20 字的中文标题，以及 1-5 个简短标签；若有原书签标题，尽量保留其含义。只输出一个 JSON 对象，不要 markdown 代码块，不要任何额外文字。格式：{"title":"...","tags":["..."],"note":""}`

// Meta is the per-link analysis result returned by AnalyzeLink.
type Meta struct {
	Title string   `json:"title"`
	Tags  []string `json:"tags"`
	Note  string   `json:"note"`
}

// AnalyzeLink asks the model for a title and tags for a single bookmark.
// The current browser title (if any) is passed as context so the model
// refines it rather than inventing a new one. Errors are returned to the
// caller, which keeps the bookmark's original title on failure.
func (c *Client) AnalyzeLink(ctx context.Context, url, title string) (Meta, error) {
	user := "链接：" + url
	if t := strings.TrimSpace(title); t != "" {
		user += "\n原书签标题：" + t
	}
	content, err := c.chat(ctx, linkMetaPrompt, user)
	if err != nil {
		return Meta{}, err
	}
	meta, err := ParseMeta(content)
	if err != nil {
		return Meta{}, fmt.Errorf("llm response parse: %w (content: %s)", err, snippet(content))
	}
	return meta, nil
}

// editLinkPrompt rewrites one link from a natural-language instruction. The
// model returns the complete new state (not a diff) so the caller can apply
// it verbatim and still keep the user in control via a confirmation.
const editLinkPrompt = `你是书签整理助手。用户会给出一条修改要求，请据此输出该链接修改后的完整标题和完整标签集合。
规则：
- 只输出一个 JSON 对象，不要 markdown 代码块，不要任何额外文字：{"title":"...","tags":["..."]}
- 标题用中文，不超过 20 字；标签 1-5 个，简短小写。
- 要求删除的标签不要出现；要求新增的标签必须出现；没有提到的内容保持原样。
- 用户要求清空标签时返回 "tags":[]。`

// EditLink rewrites a link's title and tags from a natural-language
// instruction ("标题改成 Go 官方文档，删掉 go，加个 docs"). The returned
// Meta is the complete desired state: a nil Tags slice means the model did
// not mention tags (keep the current ones), an empty non-nil slice means
// clear them.
func (c *Client) EditLink(ctx context.Context, url, title string, tags []string, instruction string) (Meta, error) {
	user := "链接：" + url +
		"\n当前标题：" + strings.TrimSpace(title) +
		"\n当前标签：" + strings.Join(tags, ", ") +
		"\n修改要求：" + strings.TrimSpace(instruction)
	content, err := c.chat(ctx, editLinkPrompt, user)
	if err != nil {
		return Meta{}, err
	}
	meta, err := ParseMeta(content)
	if err != nil {
		return Meta{}, fmt.Errorf("llm response parse: %w (content: %s)", err, snippet(content))
	}
	return meta, nil
}

// chat posts one chat/completions request and returns the assistant text.
// All transport/HTTP/protocol handling lives here so ExtractLinks,
// AnalyzeLink and EditLink share identical error reporting.
func (c *Client) chat(ctx context.Context, system, user string) ([]byte, error) {
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(map[string]any{
		"model": c.Model,
		"messages": []map[string]string{
			{"role": "system", "content": system},
			{"role": "user", "content": user},
		},
		"temperature": 0,
		"response_format": map[string]string{
			"type": "json_object",
		},
	}); err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Endpoint(), &buf)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.APIKey)

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, c.transportError(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("llm response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("llm request: status %d (%s): %s",
			resp.StatusCode, http.StatusText(resp.StatusCode), snippet(body))
	}
	return messageContent(body)
}

// transportError turns a failed round trip into one readable line. net/http
// already reports the method and URL inside the error, so the endpoint must
// not be prepended again; a timeout gets an actionable hint instead of a bare
// "context deadline exceeded".
func (c *Client) transportError(err error) error {
	var nerr net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &nerr) && nerr.Timeout()) {
		return fmt.Errorf("llm 请求超时（%s 内无响应，endpoint %s）：可调大 llm_timeout 后重试，或先用 btab llm test 复现",
			c.Timeout, c.Endpoint())
	}
	return fmt.Errorf("llm request failed: %w", err)
}

// maxBodyBytes caps how much of a response we read, so a runaway body
// cannot exhaust memory.
const maxBodyBytes = 4 << 20

// chatEnvelope is the OpenAI-compatible chat/completions response shape.
type chatEnvelope struct {
	// Choices is a pointer so an explicit "choices":[] (a real but empty
	// envelope) is distinguishable from a body that has no choices key at
	// all (a gateway returning the model output directly).
	Choices *[]struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		Text string `json:"text"` // legacy completions fallback
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Code    any    `json:"code"`
	} `json:"error"`
}

// messageContent unwraps the assistant text from a chat/completions
// response. It is tolerant of gateways that answer with the model output
// directly (a bare {"links":[...]} object or an array), in which case
// the body itself is returned.
func messageContent(body []byte) ([]byte, error) {
	var env chatEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return body, nil // not an envelope: treat as raw model output
	}
	if env.Error != nil && env.Error.Message != "" {
		return nil, fmt.Errorf("llm api error: %s (type %s)", env.Error.Message, env.Error.Type)
	}
	if env.Choices == nil {
		// Not a chat/completions envelope: assume the body already is the
		// structured output.
		return body, nil
	}
	for _, ch := range *env.Choices {
		if s := strings.TrimSpace(ch.Message.Content); s != "" {
			return []byte(s), nil
		}
		if s := strings.TrimSpace(ch.Text); s != "" {
			return []byte(s), nil
		}
	}
	return nil, fmt.Errorf("llm response has no message content: %s", snippet(body))
}

// snippet renders a response body for an error message: whitespace
// collapsed, truncated to keep stderr readable.
func snippet(b []byte) string {
	s := strings.Join(strings.Fields(string(b)), " ")
	const max = 300
	if len(s) > max {
		return s[:max] + "..."
	}
	if s == "" {
		return "(empty body)"
	}
	return s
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

// ParseMeta parses the single-link analysis reply. It accepts the plain
// {"title":..,"tags":[..]} object, a fenced/annotated variant, and (when a
// gateway still answers in extraction shape) {"links":[{...}]} or a bare
// one-element array.
func ParseMeta(data []byte) (Meta, error) {
	raw := strings.TrimSpace(string(data))
	raw = stripFence(raw)
	if raw == "" {
		return Meta{}, fmt.Errorf("empty model output")
	}
	start := strings.IndexAny(raw, "[{")
	if start < 0 {
		return Meta{}, fmt.Errorf("no JSON object or array found")
	}
	open := raw[start]
	close := byte('}')
	if open == '[' {
		close = ']'
	}
	end := strings.LastIndexByte(raw, close)
	if end < start {
		return Meta{}, fmt.Errorf("unbalanced JSON")
	}
	raw = raw[start : end+1]

	if open == '{' {
		var m Meta
		if err := json.Unmarshal([]byte(raw), &m); err == nil {
			m.Tags = dropEmptyStrings(m.Tags)
			if m.Title != "" || len(m.Tags) > 0 || m.Note != "" {
				return m, nil
			}
		}
	}

	// Fall back to the extraction shape and keep the first link.
	resp, err := ParseJSON([]byte(raw))
	if err != nil {
		return Meta{}, fmt.Errorf("invalid JSON: %s", truncate(raw))
	}
	if len(resp.Links) == 0 {
		return Meta{}, fmt.Errorf("empty model output: %s", truncate(raw))
	}
	l := resp.Links[0]
	return Meta{Title: l.Title, Tags: l.Tags, Note: l.Note}, nil
}

// dropEmptyStrings trims and removes blank entries.
func dropEmptyStrings(in []string) []string {
	out := in[:0]
	for _, v := range in {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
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

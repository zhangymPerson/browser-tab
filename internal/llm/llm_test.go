package llm

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// testClient builds a client pointing at an arbitrary base URL with an
// injectable HTTP transport (the httptest server).
func testClient(serverURL string) *Client {
	return New(serverURL, "sk-test", "gpt-4o-mini", 5*time.Second)
}

func TestEnabled(t *testing.T) {
	cases := []struct {
		name   string
		key    string
		noLLM  bool
		expect bool
	}{
		{"empty key", "", false, false},
		{"no-llm flag", "sk-1", true, false},
		{"configured", "sk-1", false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Enabled(c.key, c.noLLM); got != c.expect {
				t.Fatalf("Enabled(%q, %v) = %v, want %v", c.key, c.noLLM, got, c.expect)
			}
		})
	}
}

func TestExtractLinksSuccess(t *testing.T) {
	var gotPath, gotAuth, gotModel, gotText string
	var gotMethod string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotMethod = r.Method
		gotAuth = r.Header.Get("Authorization")
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Model    string `json:"model"`
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			t.Errorf("bad request body: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		gotModel = req.Model
		for _, m := range req.Messages {
			if m.Role == "user" {
				gotText = m.Content
			}
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"links":[{"url":"https://a.com","title":"A","tags":["x","y"],"note":"n"}]}`)
	}))
	defer srv.Close()

	c := testClient(srv.URL)
	resp, err := c.ExtractLinks(context.Background(), "paste https://a.com")
	if err != nil {
		t.Fatalf("ExtractLinks: %v", err)
	}
	if gotPath != "/chat/completions" {
		t.Errorf("path = %q, want /chat/completions", gotPath)
	}
	if gotMethod != http.MethodPost {
		t.Errorf("method = %q, want POST", gotMethod)
	}
	if gotAuth != "Bearer sk-test" {
		t.Errorf("auth = %q, want Bearer sk-test", gotAuth)
	}
	if gotModel != "gpt-4o-mini" {
		t.Errorf("model = %q, want gpt-4o-mini", gotModel)
	}
	if !strings.Contains(gotText, "paste https://a.com") {
		t.Errorf("user message %q missing the pasted text", gotText)
	}
	if len(resp.Links) != 1 {
		t.Fatalf("links = %d, want 1", len(resp.Links))
	}
	got := resp.Links[0]
	if got.URL != "https://a.com" || got.Title != "A" || got.Note != "n" {
		t.Errorf("link = %+v", got)
	}
	if len(got.Tags) != 2 || got.Tags[0] != "x" || got.Tags[1] != "y" {
		t.Errorf("tags = %v, want [x y]", got.Tags)
	}
}

func TestExtractLinksServerError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	c := testClient(srv.URL)
	if _, err := c.ExtractLinks(context.Background(), "text"); err == nil {
		t.Fatal("expected error on HTTP 500, got nil")
	}
}

func TestParseJSONFenced(t *testing.T) {
	data := []byte("```json\n{\"links\":[{\"url\":\"https://f.com\",\"title\":\"F\"}]}\n```")
	resp, err := ParseJSON(data)
	if err != nil {
		t.Fatalf("ParseJSON: %v", err)
	}
	if len(resp.Links) != 1 || resp.Links[0].URL != "https://f.com" {
		t.Errorf("parsed = %+v", resp.Links)
	}
}

func TestParseJSONBareArray(t *testing.T) {
	data := []byte(`[{"url":"https://b.com","title":"B","tags":["t"]}]`)
	resp, err := ParseJSON(data)
	if err != nil {
		t.Fatalf("ParseJSON: %v", err)
	}
	if len(resp.Links) != 1 || resp.Links[0].URL != "https://b.com" {
		t.Errorf("parsed = %+v", resp.Links)
	}
}

func TestParseJSONExtraFields(t *testing.T) {
	// Unknown top-level keys, extra per-link keys, and missing fields are
	// all tolerated; missing fields get zero values.
	data := []byte(`{"ok":true,"links":[{"url":"https://e.com","unexpected":1,"title":"E"},{"url":"https://e2.com"}]}`)
	resp, err := ParseJSON(data)
	if err != nil {
		t.Fatalf("ParseJSON: %v", err)
	}
	if len(resp.Links) != 2 {
		t.Fatalf("links = %d, want 2", len(resp.Links))
	}
	if resp.Links[0].Title != "E" || resp.Links[1].Title != "" {
		t.Errorf("titles = %q, %q; want E and empty", resp.Links[0].Title, resp.Links[1].Title)
	}
	if resp.Links[1].URL != "https://e2.com" {
		t.Errorf("second url = %q", resp.Links[1].URL)
	}
}

func TestParseJSONEmptyTagsDropped(t *testing.T) {
	// Empty strings and whitespace-only entries are dropped from Tags;
	// normalization (lowercase/dedup/cap) is Task 3's job.
	data := []byte(`{"links":[{"url":"https://t.com","tags":["", "  ", "keep"]}]}`)
	resp, err := ParseJSON(data)
	if err != nil {
		t.Fatalf("ParseJSON: %v", err)
	}
	if len(resp.Links) != 1 {
		t.Fatalf("links = %d, want 1", len(resp.Links))
	}
	if len(resp.Links[0].Tags) != 1 || resp.Links[0].Tags[0] != "keep" {
		t.Errorf("tags = %v, want [keep]", resp.Links[0].Tags)
	}
}

func TestParseJSONGarbage(t *testing.T) {
	cases := []string{
		"hello world",
		"<html><body>no links</body></html>",
		"",
	}
	for _, c := range cases {
		if _, err := ParseJSON([]byte(c)); err == nil {
			t.Errorf("ParseJSON(%q) expected error, got nil", c)
		}
	}
}

// TestEndpointToleratesFullPath pins the base-URL normalization: gateways
// are often configured with the whole /chat/completions path, which used
// to be appended twice.
func TestEndpointToleratesFullPath(t *testing.T) {
	cases := map[string]string{
		"https://h/v1":                   "https://h/v1/chat/completions",
		"https://h/v1/":                  "https://h/v1/chat/completions",
		"https://h/v1/chat/completions":  "https://h/v1/chat/completions",
		"https://h/v1/Chat/Completions/": "https://h/v1/Chat/Completions",
	}
	for base, want := range cases {
		c := New(base, "k", "m", time.Second)
		if got := c.Endpoint(); got != want {
			t.Errorf("Endpoint(%q) = %q, want %q", base, got, want)
		}
	}
}

// envelopeBody wraps model JSON in an OpenAI-compatible chat/completions
// response, the shape every real endpoint returns.
func envelopeBody(content string) string {
	b, err := json.Marshal(map[string]any{
		"choices": []map[string]any{
			{"index": 0, "message": map[string]string{"role": "assistant", "content": content}},
		},
	})
	if err != nil {
		panic(err)
	}
	return string(b)
}

// TestExtractLinksUnwrapsChatEnvelope is the regression test for the real
// bug behind "LLM 不可用": the envelope was parsed as if it were the
// model's JSON, so a live endpoint never worked.
func TestExtractLinksUnwrapsChatEnvelope(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, envelopeBody("```json\n{\"links\":[{\"url\":\"https://x.com/a\",\"title\":\"XA\",\"tags\":[\"t\"]}]}\n```"))
	}))
	defer srv.Close()

	c := testClient(srv.URL + "/v1")
	resp, err := c.ExtractLinks(context.Background(), "see https://x.com/a")
	if err != nil {
		t.Fatalf("ExtractLinks: %v", err)
	}
	if gotPath != "/v1/chat/completions" {
		t.Errorf("path = %q, want /v1/chat/completions", gotPath)
	}
	if len(resp.Links) != 1 || resp.Links[0].URL != "https://x.com/a" || resp.Links[0].Title != "XA" {
		t.Fatalf("links = %+v, want single https://x.com/a titled XA", resp.Links)
	}
}

// TestExtractLinksHTTPErrorShowsBody makes sure a rejected request
// explains itself (status + body snippet) instead of a bare status.
func TestExtractLinksHTTPErrorShowsBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"error":{"message":"invalid api key","type":"auth"}}`)
	}))
	defer srv.Close()

	_, err := testClient(srv.URL).ExtractLinks(context.Background(), "x")
	if err == nil {
		t.Fatal("expected an error for HTTP 401")
	}
	for _, want := range []string{"status 401", "invalid api key"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q should contain %q", err, want)
		}
	}
}

// A 200 carrying an error object (some gateways do this) must also fail
// with the upstream message.
func TestExtractLinksAPIErrorField(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"error":{"message":"model deepseek-v9 not found","type":"invalid_request_error"}}`)
	}))
	defer srv.Close()

	_, err := testClient(srv.URL).ExtractLinks(context.Background(), "x")
	if err == nil || !strings.Contains(err.Error(), "model deepseek-v9 not found") {
		t.Fatalf("err = %v, want the upstream error message", err)
	}
}

// An empty choices list is a contract violation and must say so.
func TestExtractLinksEmptyChoices(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"choices":[]}`)
	}))
	defer srv.Close()

	_, err := testClient(srv.URL).ExtractLinks(context.Background(), "x")
	if err == nil || !strings.Contains(err.Error(), "no message content") {
		t.Fatalf("err = %v, want a no-content error", err)
	}
}

// --- per-link analysis (btab import) ---

// AnalyzeLink must unwrap the chat envelope and return title + tags.
func TestAnalyzeLinkParsesEnvelope(t *testing.T) {
	var user string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var req struct {
			Messages []struct {
				Role, Content string
			} `json:"messages"`
		}
		if err := json.Unmarshal(raw, &req); err != nil {
			t.Errorf("request body: %v", err)
		}
		for _, m := range req.Messages {
			if m.Role == "user" {
				user = m.Content
			}
		}
		io.WriteString(w, envelopeBody(`{"title":"Go 文档","tags":["go","  ","文档"],"note":""}`))
	}))
	defer srv.Close()

	c := testClient(srv.URL)
	meta, err := c.AnalyzeLink(context.Background(), "https://go.dev/doc/", "Go Documentation")
	if err != nil {
		t.Fatalf("AnalyzeLink: %v", err)
	}
	if meta.Title != "Go 文档" {
		t.Errorf("title = %q, want Go 文档", meta.Title)
	}
	if strings.Join(meta.Tags, ",") != "go,文档" {
		t.Errorf("tags = %v, want blank entries dropped", meta.Tags)
	}
	if !strings.Contains(user, "https://go.dev/doc/") || !strings.Contains(user, "Go Documentation") {
		t.Errorf("prompt should carry url and current title, got: %q", user)
	}
}

func TestParseMetaVariants(t *testing.T) {
	cases := map[string]struct {
		raw       string
		wantTitle string
		wantTags  string
	}{
		"plain object": {`{"title":"标题","tags":["a","b"]}`, "标题", "a,b"},
		"fenced":       {"```json\n{\"title\":\"标题\",\"tags\":[\"a\"]}\n```", "标题", "a"},
		"chatty":       {`好的，结果如下：{"title":"标题","tags":["a"]} 希望有帮助`, "标题", "a"},
		"links shape":  {`{"links":[{"url":"https://x.com","title":"标题","tags":["a"]}]}`, "标题", "a"},
	}
	for name, c := range cases {
		got, err := ParseMeta([]byte(c.raw))
		if err != nil {
			t.Errorf("%s: ParseMeta: %v", name, err)
			continue
		}
		if got.Title != c.wantTitle || strings.Join(got.Tags, ",") != c.wantTags {
			t.Errorf("%s: got %q / %v, want %q / %q", name, got.Title, got.Tags, c.wantTitle, c.wantTags)
		}
	}
}

func TestParseMetaErrors(t *testing.T) {
	for _, raw := range []string{"", "   ", "no json here"} {
		if _, err := ParseMeta([]byte(raw)); err == nil {
			t.Errorf("ParseMeta(%q) should fail", raw)
		}
	}
}

// An HTTP failure keeps the upstream detail so import can report it.
func TestAnalyzeLinkHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		io.WriteString(w, `{"error":{"message":"Invalid token"}}`)
	}))
	defer srv.Close()
	_, err := testClient(srv.URL).AnalyzeLink(context.Background(), "https://x.com", "")
	if err == nil || !strings.Contains(err.Error(), "status 401") || !strings.Contains(err.Error(), "Invalid token") {
		t.Fatalf("error = %v, want status 401 with upstream message", err)
	}
}

func TestEditLinkSendsCurrentState(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var req struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(raw, &req)
		got = req.Messages[len(req.Messages)-1].Content
		io.WriteString(w, `{"choices":[{"message":{"content":"{\"title\":\"Go 官方文档\",\"tags\":[\"go\",\"docs\"]}"}}]}`)
	}))
	defer srv.Close()

	c := New(srv.URL, "sk-test", "m", 5*time.Second)
	meta, err := c.EditLink(context.Background(), "https://go.dev/doc", "Go Doc", []string{"go", "手记"}, "删掉手记，加个 docs")
	if err != nil {
		t.Fatalf("EditLink: %v", err)
	}
	for _, want := range []string{"https://go.dev/doc", "当前标题：Go Doc", "当前标签：go, 手记", "修改要求：删掉手记，加个 docs"} {
		if !strings.Contains(got, want) {
			t.Errorf("user message missing %q:\n%s", want, got)
		}
	}
	if meta.Title != "Go 官方文档" || len(meta.Tags) != 2 {
		t.Fatalf("meta = %+v", meta)
	}
}

func TestEditLinkReportsHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		io.WriteString(w, `{"error":{"message":"bad key"}}`)
	}))
	defer srv.Close()

	c := New(srv.URL, "sk-test", "m", 5*time.Second)
	if _, err := c.EditLink(context.Background(), "https://a.com", "", nil, "改标题"); err == nil ||
		!strings.Contains(err.Error(), "bad key") {
		t.Fatalf("expected upstream error, got %v", err)
	}
}

func TestParseMetaDistinguishesMissingTags(t *testing.T) {
	meta, err := ParseMeta([]byte(`{"title":"A"}`))
	if err != nil {
		t.Fatalf("ParseMeta: %v", err)
	}
	if meta.Tags != nil {
		t.Errorf("absent tags should stay nil, got %#v", meta.Tags)
	}
	meta, err = ParseMeta([]byte(`{"title":"A","tags":[]}`))
	if err != nil {
		t.Fatalf("ParseMeta: %v", err)
	}
	if meta.Tags == nil || len(meta.Tags) != 0 {
		t.Errorf("explicit empty tags should be non-nil empty, got %#v", meta.Tags)
	}
}

// A dead endpoint must not print the URL twice and must say how to fix it.
func TestTransportErrorMessages(t *testing.T) {
	c := New("http://127.0.0.1:1/v1", "sk-test", "m", 50*time.Millisecond)
	if _, err := c.ExtractLinks(context.Background(), "https://a.com"); err == nil {
		t.Fatal("expected a connection error")
	} else if msg := err.Error(); !strings.HasPrefix(msg, "llm request failed: ") ||
		strings.Count(msg, "llm request") != 1 {
		// net/http's own error already names the URL; we add a prefix once.
		t.Errorf("unexpected message: %q", msg)
	}

	// A server that never answers exercises the timeout branch.
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
	}))
	defer slow.Close()
	tc := New(slow.URL+"/v1", "sk-test", "m", 50*time.Millisecond)
	_, err := tc.ExtractLinks(context.Background(), "https://a.com")
	if err == nil {
		t.Fatal("expected a timeout")
	}
	msg := err.Error()
	if !strings.Contains(msg, "llm 请求超时") || !strings.Contains(msg, "llm_timeout") {
		t.Errorf("timeout should be actionable, got %q", msg)
	}
	if strings.Count(msg, "chat/completions") > 1 {
		t.Errorf("endpoint duplicated in %q", msg)
	}
}

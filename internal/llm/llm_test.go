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

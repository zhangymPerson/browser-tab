package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"browser-tab/internal/store"
)

// clearBTABEnv unsets every BTAB_LLM_* variable so tests are hermetic
// even when the developer's shell has LLM configured; it restores the
// previous environment afterwards. Call at the top of any add/extract
// test that must not accidentally call the network.
//
// It also points BTAB_CONFIG at a non-existent file: without that, the
// developer's real ~/.config/btab/config.toml (API key, endpoint) leaks
// in and the "offline" tests silently hit the network.
func clearBTABEnv(t *testing.T) {
	t.Helper()
	t.Setenv("BTAB_CONFIG", filepath.Join(t.TempDir(), "config.toml"))
	keys := []string{
		"BTAB_LLM_BASE_URL", "BTAB_LLM_API_KEY", "BTAB_LLM_MODEL", "BTAB_LLM_TIMEOUT",
		"BTAB_DB",
	}
	saved := map[string]string{}
	for _, k := range keys {
		if v, ok := os.LookupEnv(k); ok {
			saved[k] = v
			os.Unsetenv(k)
		}
	}
	t.Cleanup(func() {
		for k, v := range saved {
			os.Setenv(k, v)
		}
	})
}

// llmServer returns an httptest server answering every request with the
// given status and body.
func llmServer(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if body != "" {
			io.WriteString(w, body)
		}
	}))
}

func TestAddLLMTitleAndTags(t *testing.T) {
	srv := llmServer(t, 200, `{"links":[{"url":"https://a.com","title":"Title A","tags":["x","y"],"note":""}]}`)
	defer srv.Close()
	t.Setenv("BTAB_LLM_BASE_URL", srv.URL)
	t.Setenv("BTAB_LLM_API_KEY", "sk-test")

	db := filepath.Join(t.TempDir(), "btab.db")
	stdout, _, err := runCmdIO(t, "", "add", "--db", db, "paste https://a.com")
	if err != nil {
		t.Fatalf("add with LLM should succeed, got %v", err)
	}
	if !strings.Contains(stdout, "新增 1 条") {
		t.Fatalf("summary should insert 1, got: %q", stdout)
	}
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	links, err := st.List("", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 1 || links[0].URL != "https://a.com" {
		t.Fatalf("stored links = %+v, want single https://a.com", links)
	}
	if links[0].Title != "Title A" {
		t.Errorf("title = %q, want Title A", links[0].Title)
	}
	if len(links[0].Tags) != 2 || links[0].Tags[0] != "x" || links[0].Tags[1] != "y" {
		t.Errorf("tags = %v, want [x y]", links[0].Tags)
	}
	exts, err := st.Extractions()
	if err != nil {
		t.Fatal(err)
	}
	if len(exts) != 1 || exts[0].Mode != "llm" {
		t.Errorf("extractions = %+v, want one llm-mode record", exts)
	}
}

func TestAddLLMDegradeToRegex(t *testing.T) {
	srv := llmServer(t, 500, "")
	defer srv.Close()
	t.Setenv("BTAB_LLM_BASE_URL", srv.URL)
	t.Setenv("BTAB_LLM_API_KEY", "sk-test")

	db := filepath.Join(t.TempDir(), "btab.db")
	stdout, _, err := runCmdIO(t, "", "add", "--db", db, "https://b.com")
	if err != nil {
		t.Fatalf("add must not fail when LLM is down, got %v", err)
	}
	if !strings.Contains(stdout, "LLM 解析失败") {
		t.Errorf("stdout should report the LLM failure, got: %q", stdout)
	}
	if !strings.Contains(stdout, "新增 1 条") {
		t.Fatalf("regex fallback should still insert 1, got: %q", stdout)
	}
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	n, err := st.CountLinks()
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("links in db = %d, want 1 (regex fallback)", n)
	}
	exts, err := st.Extractions()
	if err != nil {
		t.Fatal(err)
	}
	if len(exts) != 1 || exts[0].Mode != "regex" {
		t.Errorf("degraded run should record mode=regex, got %+v", exts)
	}
}

func TestAddLLMTagNormalization(t *testing.T) {
	srv := llmServer(t, 200, `{"links":[{"url":"https://t.com","tags":["Ops","ops",""," a ","B","C","D","E"]}]}`)
	defer srv.Close()
	t.Setenv("BTAB_LLM_BASE_URL", srv.URL)
	t.Setenv("BTAB_LLM_API_KEY", "sk-test")

	db := filepath.Join(t.TempDir(), "btab.db")
	if _, _, err := runCmdIO(t, "", "add", "--db", db, "https://t.com"); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	links, err := st.List("", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 1 {
		t.Fatalf("stored links = %+v", links)
	}
	want := []string{"ops", "a", "b", "c", "d"}
	if len(links[0].Tags) != len(want) {
		t.Fatalf("tags = %v, want %v (≤5, lowercase, deduped)", links[0].Tags, want)
	}
	// Read-back order is not guaranteed (GROUP_CONCAT via the tags name
	// index), so compare as a set.
	gotSet := map[string]bool{}
	for _, g := range links[0].Tags {
		gotSet[g] = true
	}
	for _, w := range want {
		if !gotSet[w] {
			t.Fatalf("tags = %v, missing %q from %v", links[0].Tags, w, want)
		}
	}
}

func TestAddLLMNoticePrintedOnce(t *testing.T) {
	srv := llmServer(t, 200, `{"links":[{"url":"https://n.com","title":"","tags":[]}]}`)
	defer srv.Close()
	t.Setenv("BTAB_LLM_BASE_URL", srv.URL)
	t.Setenv("BTAB_LLM_API_KEY", "sk-test")

	db := filepath.Join(t.TempDir(), "btab.db")
	_, stderr1, err := runCmdIO(t, "", "add", "--db", db, "https://n.com")
	if err != nil {
		t.Fatal(err)
	}
	_, stderr2, err2 := runCmdIO(t, "", "add", "--db", db, "https://n.com")
	if err2 != nil {
		t.Fatal(err2)
	}
	if !strings.Contains(stderr1, "LLM 已启用") {
		t.Errorf("first LLM use should print the privacy notice, got: %q", stderr1)
	}
	if strings.Contains(stderr2, "LLM 已启用") {
		t.Errorf("notice must print only once, second stderr: %q", stderr2)
	}
}

func TestAddLLMSchemeLessDomain(t *testing.T) {
	srv := llmServer(t, 200, `{"links":[{"url":"example.com/path","title":"T","tags":[]}]}`)
	defer srv.Close()
	t.Setenv("BTAB_LLM_BASE_URL", srv.URL)
	t.Setenv("BTAB_LLM_API_KEY", "sk-test")

	db := filepath.Join(t.TempDir(), "btab.db")
	if _, _, err := runCmdIO(t, "", "add", "--db", db, "example.com/path"); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	links, err := st.List("", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 1 || links[0].URL != "https://example.com/path" {
		t.Fatalf("stored = %+v, want https://example.com/path", links)
	}
}

func TestAddOfflineNoLLM(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(200)
		io.WriteString(w, `{"links":[]}`)
	}))
	defer srv.Close()
	clearBTABEnv(t) // no API key anywhere: LLM must not engage

	db := filepath.Join(t.TempDir(), "btab.db")
	stdout, _, err := runCmdIO(t, "", "add", "--db", db, "https://o.com")
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 0 {
		t.Errorf("LLM endpoint called %d times without an API key", calls.Load())
	}
	if !strings.Contains(stdout, "新增 1 条") {
		t.Fatalf("offline add should insert 1, got: %q", stdout)
	}
}

func TestExtractLLMJSON(t *testing.T) {
	srv := llmServer(t, 200, `{"links":[{"url":"https://e.com","title":"ET","tags":["t1"]}]}`)
	defer srv.Close()
	t.Setenv("BTAB_LLM_BASE_URL", srv.URL)
	t.Setenv("BTAB_LLM_API_KEY", "sk-test")

	stdout, _, err := runCmdIO(t, "", "extract", "--json", "https://e.com")
	if err != nil {
		t.Fatal(err)
	}
	var arr []map[string]any
	if err := json.Unmarshal([]byte(stdout), &arr); err != nil {
		t.Fatalf("extract --json should output a JSON array, got: %q (%v)", stdout, err)
	}
	if len(arr) != 1 || arr[0]["url"] != "https://e.com" {
		t.Fatalf("unexpected JSON: %v", arr)
	}
	if arr[0]["title"] != "ET" {
		t.Errorf("title = %v, want ET", arr[0]["title"])
	}
	tags, ok := arr[0]["tags"].([]any)
	if !ok || len(tags) != 1 || tags[0] != "t1" {
		t.Errorf("tags = %v, want [t1]", arr[0]["tags"])
	}
}

// envelope wraps model JSON in a chat/completions response, the shape a
// real endpoint returns.
func envelope(t *testing.T, content string) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"choices": []map[string]any{
			{"index": 0, "message": map[string]string{"role": "assistant", "content": content}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestLLMTestCommandSuccess(t *testing.T) {
	srv := llmServer(t, 200, envelope(t,
		`{"links":[{"url":"https://go.dev/doc/","title":"Go 文档","tags":["go","doc"]}]}`))
	defer srv.Close()
	t.Setenv("BTAB_LLM_BASE_URL", srv.URL+"/v1")
	t.Setenv("BTAB_LLM_API_KEY", "sk-test")
	t.Setenv("BTAB_LLM_MODEL", "deepseek-v4-flash")

	stdout, stderr, err := runCmdIO(t, "", "llm", "test")
	if err != nil {
		t.Fatalf("llm test should succeed, got %v (stderr: %s)", err, stderr)
	}
	for _, want := range []string{"POST " + srv.URL + "/v1/chat/completions", "deepseek-v4-flash", "成功", "https://go.dev/doc/", "Go 文档"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout %q missing %q", stdout, want)
		}
	}
	// The API key must stay masked.
	if strings.Contains(stdout, "sk-test") {
		t.Errorf("stdout leaks the full api key: %q", stdout)
	}
}

func TestLLMTestCommandReportsUpstreamError(t *testing.T) {
	srv := llmServer(t, 401, `{"error":{"message":"invalid api key","type":"auth"}}`)
	defer srv.Close()
	t.Setenv("BTAB_LLM_BASE_URL", srv.URL)
	t.Setenv("BTAB_LLM_API_KEY", "sk-bad")

	stdout, _, err := runCmdIO(t, "", "llm", "test")
	if err == nil {
		t.Fatal("llm test must fail on HTTP 401")
	}
	for _, want := range []string{"status 401", "invalid api key"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q should contain %q", err, want)
		}
	}
	// The endpoint is echoed even when the call fails, so the user can spot
	// a wrong base_url immediately.
	if !strings.Contains(stdout, "POST "+srv.URL+"/chat/completions") {
		t.Errorf("stdout %q should show the endpoint that was tried", stdout)
	}
}

func TestLLMTestCommandUnwrapsEnvelope(t *testing.T) {
	// A fenced markdown reply inside the envelope still parses.
	srv := llmServer(t, 200, envelope(t, "```json\n{\"links\":[{\"url\":\"https://a.dev\"}]}\n```"))
	defer srv.Close()
	t.Setenv("BTAB_LLM_BASE_URL", srv.URL)
	t.Setenv("BTAB_LLM_API_KEY", "sk-test")

	stdout, _, err := runCmdIO(t, "", "llm", "test")
	if err != nil {
		t.Fatalf("fenced envelope should parse, got %v", err)
	}
	if !strings.Contains(stdout, "https://a.dev") {
		t.Errorf("stdout %q should list the extracted link", stdout)
	}
}

func TestLLMTestCommandNoAPIKey(t *testing.T) {
	clearBTABEnv(t) // no key anywhere: nothing to test
	_, _, err := runCmdIO(t, "", "llm", "test")
	if err == nil || !strings.Contains(err.Error(), "未配置 llm_api_key") {
		t.Fatalf("err = %v, want a missing-api-key error", err)
	}
}

// The add fallback must now carry the cause instead of a bare message.
func TestAddDegradeMessageIncludesReason(t *testing.T) {
	srv := llmServer(t, 500, `{"error":{"message":"upstream boom"}}`)
	defer srv.Close()
	t.Setenv("BTAB_LLM_BASE_URL", srv.URL)
	t.Setenv("BTAB_LLM_API_KEY", "sk-test")

	db := filepath.Join(t.TempDir(), "btab.db")
	stdout, _, err := runCmdIO(t, "", "add", "--db", db, "https://r.com")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout, "LLM 解析失败") || !strings.Contains(stdout, "status 500") {
		t.Errorf("stdout should explain the fallback reason, got: %q", stdout)
	}
}

// On success the summary must state that the LLM parsed the input and list
// each URL with the title/tags the model produced.
func TestAddLLMReportPerLink(t *testing.T) {
	srv := llmServer(t, 200, envelope(t, `{"links":[
		{"url":"https://a.com/1","title":"甲文档","tags":["Go","文档","","go"],"note":"备注一"},
		{"url":"https://b.com/2","title":"","tags":[]}
	]}`))
	defer srv.Close()
	t.Setenv("BTAB_LLM_BASE_URL", srv.URL)
	t.Setenv("BTAB_LLM_API_KEY", "sk-test")
	t.Setenv("BTAB_LLM_MODEL", "deepseek-v4-flash")

	db := filepath.Join(t.TempDir(), "btab.db")
	stdout, _, err := runCmdIO(t, "", "add", "--db", db, "https://a.com/1 和 https://b.com/2")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"LLM 解析成功（deepseek-v4-flash）：2 条链接",
		"1. https://a.com/1",
		"标题: 甲文档",
		"标签: go, 文档", // normalized: lowercase, deduped, empties dropped
		"备注: 备注一",
		"2. https://b.com/2",
		"标题: （无）",
		"标签: （无）",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout missing %q\n---\n%s", want, stdout)
		}
	}
	if strings.Index(stdout, "LLM 解析成功") > strings.Index(stdout, "入库 2 条") {
		t.Errorf("LLM report should precede the save summary:\n%s", stdout)
	}
}

// A skipped (unparseable) LLM URL is called out in the report.
func TestAddLLMReportSkippedLinks(t *testing.T) {
	srv := llmServer(t, 200, envelope(t, `{"links":[
		{"url":"https://ok.com/a","title":"OK","tags":["t"]},
		{"url":"not a url at all","title":"bad","tags":[]}
	]}`))
	defer srv.Close()
	t.Setenv("BTAB_LLM_BASE_URL", srv.URL)
	t.Setenv("BTAB_LLM_API_KEY", "sk-test")

	db := filepath.Join(t.TempDir(), "btab.db")
	stdout, _, err := runCmdIO(t, "", "add", "--db", db, "https://ok.com/a")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout, "另有 1 条链接无效，已跳过") {
		t.Errorf("stdout should mention the skipped link:\n%s", stdout)
	}
	if strings.Contains(stdout, "not a url") {
		t.Errorf("skipped URL should not be reported as parsed:\n%s", stdout)
	}
}

// With --no-llm the summary says so instead of staying silent.
func TestAddNoLLMNotice(t *testing.T) {
	clearBTABEnv(t)
	db := filepath.Join(t.TempDir(), "btab.db")
	stdout, _, err := runCmdIO(t, "", "add", "--no-llm", "--db", db, "https://o.com")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout, "LLM 未启用（--no-llm）") {
		t.Errorf("stdout should explain the offline mode:\n%s", stdout)
	}
}

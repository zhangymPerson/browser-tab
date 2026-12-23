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
func clearBTABEnv(t *testing.T) {
	t.Helper()
	keys := []string{
		"BTAB_LLM_BASE_URL", "BTAB_LLM_API_KEY", "BTAB_LLM_MODEL", "BTAB_LLM_TIMEOUT",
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
	stdout, stderr, err := runCmdIO(t, "", "add", "--db", db, "https://b.com")
	if err != nil {
		t.Fatalf("add must not fail when LLM is down, got %v", err)
	}
	if !strings.Contains(stderr, "LLM 不可用") {
		t.Errorf("stderr should hint at regex fallback, got: %q", stderr)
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

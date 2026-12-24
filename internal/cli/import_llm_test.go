package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"browser-tab/internal/model"
	"browser-tab/internal/store"
)

// metaServer answers AnalyzeLink requests with whatever reply returns for
// the URL found in the prompt. It records how many requests were made so
// tests can prove one call per bookmark.
func metaServer(t *testing.T, reply func(url string) (status int, body string)) (*httptest.Server, func() int) {
	t.Helper()
	var mu sync.Mutex
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(raw, &req)
		url := ""
		for _, m := range req.Messages {
			if m.Role != "user" {
				continue
			}
			for _, line := range strings.Split(m.Content, "\n") {
				if u, ok := strings.CutPrefix(line, "链接："); ok {
					url = strings.TrimSpace(u)
				}
			}
		}
		mu.Lock()
		calls++
		mu.Unlock()

		status, body := reply(url)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv, func() int {
		mu.Lock()
		defer mu.Unlock()
		return calls
	}
}

// metaBody wraps a per-link analysis result in a chat/completions
// envelope, i.e. what a real gateway returns.
func metaBody(t *testing.T, title string, tags ...string) string {
	t.Helper()
	if tags == nil {
		tags = []string{}
	}
	b, err := json.Marshal(map[string]any{"title": title, "tags": tags})
	if err != nil {
		t.Fatal(err)
	}
	return envelope(t, string(b))
}

// tagsAre reports whether the tags match want, ignoring order.
func tagsAre(got []string, want ...string) bool {
	sorted := append([]string(nil), want...)
	sort.Strings(sorted)
	have := append([]string(nil), got...)
	sort.Strings(have)
	if len(have) != len(sorted) {
		return false
	}
	for i := range sorted {
		if have[i] != sorted[i] {
			return false
		}
	}
	return true
}

// bookmarksFixture builds a Chrome Bookmarks file from url/title pairs.
func bookmarksFixture(pairs ...[2]string) string {
	var nodes []string
	for _, p := range pairs {
		nodes = append(nodes, fmt.Sprintf(`{"type":"url","url":%q,"name":%q}`, p[0], p[1]))
	}
	return `{"roots":{"bookmark_bar":{"children":[` + strings.Join(nodes, ",") +
		`]},"other":{"children":[]},"synced":{"children":[]}}}`
}

func savedLinks(t *testing.T, db string) map[string]model.LinkWithTags {
	t.Helper()
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	links, err := st.List("", "")
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[string]model.LinkWithTags, len(links))
	for _, l := range links {
		out[l.URL] = l
	}
	return out
}

// Every bookmark is analysed individually, and the LLM title/tags replace
// the browser's own title.
func TestImportAnalyzesEachBookmark(t *testing.T) {
	clearBTABEnv(t)
	srv, calls := metaServer(t, func(url string) (int, string) {
		switch url {
		case "https://a.com":
			return 200, metaBody(t, "甲站点", "go", "docs")
		case "https://b.com":
			return 200, metaBody(t, "乙站点", "rust")
		}
		return 500, `{"error":{"message":"unexpected url " + url}}`
	})
	t.Setenv("BTAB_LLM_BASE_URL", srv.URL)
	t.Setenv("BTAB_LLM_API_KEY", "sk-test")
	t.Setenv("BTAB_LLM_MODEL", "gpt-4o-mini")

	db := filepath.Join(t.TempDir(), "btab.db")
	fixture := writeTempFile(t, bookmarksFixture([2]string{"https://a.com", "A"}, [2]string{"https://b.com", "B"}))
	stdout, _, err := runCmdIO(t, "", "import", "chrome", "--db", db, fixture)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if n := calls(); n != 2 {
		t.Errorf("LLM calls = %d, want one per bookmark (2)", n)
	}
	if !strings.Contains(stdout, "LLM 分析成功（gpt-4o-mini）：2 条") {
		t.Errorf("summary should report the LLM analysis, got: %q", stdout)
	}
	if !strings.Contains(stdout, "新增 2 条") {
		t.Errorf("summary should insert 2, got: %q", stdout)
	}

	got := savedLinks(t, db)
	if l := got["https://a.com"]; l.Title != "甲站点" || !tagsAre(l.Tags, "go", "docs") {
		t.Errorf("a.com = title %q tags %v, want 甲站点 / [go docs]", l.Title, l.Tags)
	}
	if l := got["https://b.com"]; l.Title != "乙站点" || !tagsAre(l.Tags, "rust") {
		t.Errorf("b.com = title %q tags %v, want 乙站点 / [rust]", l.Title, l.Tags)
	}
}

// A link that already carries tags counts as analysed: re-importing it
// must not hit the LLM again nor rewrite the stored title/tags.
func TestImportSkipsAlreadyAnalyzedLinks(t *testing.T) {
	clearBTABEnv(t)
	round := 0
	srv, calls := metaServer(t, func(string) (int, string) {
		if round == 0 {
			return 200, metaBody(t, "旧标题", "旧标签")
		}
		return 200, metaBody(t, "新标题", "新标签")
	})
	t.Setenv("BTAB_LLM_BASE_URL", srv.URL)
	t.Setenv("BTAB_LLM_API_KEY", "sk-test")

	db := filepath.Join(t.TempDir(), "btab.db")
	fixture := writeTempFile(t, bookmarksFixture([2]string{"https://a.com", "A"}))
	if _, _, err := runCmdIO(t, "", "import", "chrome", "--db", db, fixture); err != nil {
		t.Fatalf("first import: %v", err)
	}
	first := savedLinks(t, db)["https://a.com"]
	if first.Title != "旧标题" || !tagsAre(first.Tags, "旧标签") {
		t.Fatalf("first import stored title %q tags %v", first.Title, first.Tags)
	}
	if n := calls(); n != 1 {
		t.Fatalf("first import made %d LLM calls, want 1", n)
	}

	round = 1
	stdout, _, err := runCmdIO(t, "", "import", "chrome", "--db", db, fixture)
	if err != nil {
		t.Fatalf("second import: %v", err)
	}
	if n := calls(); n != 1 {
		t.Errorf("LLM calls = %d after re-import, want still 1 (already analysed)", n)
	}
	if !strings.Contains(stdout, "无需导入：1 条 AI 已分析过，跳过 LLM") {
		t.Errorf("summary should report the skip, got: %q", stdout)
	}
	again := savedLinks(t, db)["https://a.com"]
	if again.Title != "旧标题" || !tagsAre(again.Tags, "旧标签") {
		t.Errorf("stored title/tags = %q/%v, want them untouched", again.Title, again.Tags)
	}
	if again.SeenCount != first.SeenCount || again.ID != first.ID {
		t.Errorf("row changed: id %d→%d seen %d→%d", first.ID, again.ID, first.SeenCount, again.SeenCount)
	}
}

// --reanalyze forces a fresh analysis: the stored title/tags are replaced
// in place, so an improved prompt can refresh an existing library.
func TestImportReanalyzeOverwritesPreviousAnalysis(t *testing.T) {
	clearBTABEnv(t)
	round := 0
	srv, _ := metaServer(t, func(string) (int, string) {
		if round == 0 {
			return 200, metaBody(t, "旧标题", "旧标签", "共同")
		}
		return 200, metaBody(t, "新标题", "新标签")
	})
	t.Setenv("BTAB_LLM_BASE_URL", srv.URL)
	t.Setenv("BTAB_LLM_API_KEY", "sk-test")

	db := filepath.Join(t.TempDir(), "btab.db")
	fixture := writeTempFile(t, bookmarksFixture([2]string{"https://a.com", "A"}))
	if _, _, err := runCmdIO(t, "", "import", "chrome", "--db", db, fixture); err != nil {
		t.Fatalf("first import: %v", err)
	}
	first := savedLinks(t, db)["https://a.com"]

	round = 1
	stdout, _, err := runCmdIO(t, "", "import", "chrome", "--reanalyze", "--db", db, fixture)
	if err != nil {
		t.Fatalf("reanalyze import: %v", err)
	}
	if !strings.Contains(stdout, "更新 1 条") {
		t.Errorf("reanalyze should update, got: %q", stdout)
	}
	again := savedLinks(t, db)["https://a.com"]
	if again.Title != "新标题" {
		t.Errorf("title = %q, want 新标题", again.Title)
	}
	if !tagsAre(again.Tags, "新标签") {
		t.Errorf("tags = %v, want only 新标签 (reanalyze replaces tags)", again.Tags)
	}
	if again.ID != first.ID || again.SeenCount != first.SeenCount {
		t.Errorf("row identity/counters changed: id %d→%d seen %d→%d",
			first.ID, again.ID, first.SeenCount, again.SeenCount)
	}
}

// Hand-made tags are not evidence of analysis: the link is analysed anyway,
// and the tag the user typed survives the refresh.
func TestImportAnalyzesManuallyTaggedLink(t *testing.T) {
	clearBTABEnv(t)
	srv, calls := metaServer(t, func(string) (int, string) {
		return 200, metaBody(t, "AI 标题", "ai标签")
	})
	t.Setenv("BTAB_LLM_BASE_URL", srv.URL)
	t.Setenv("BTAB_LLM_API_KEY", "sk-test")

	db := filepath.Join(t.TempDir(), "btab.db")
	if _, _, err := runCmdIO(t, "", "add", "--no-llm", "--db", db, "--tag", "手工", "https://a.com"); err != nil {
		t.Fatal(err)
	}
	fixture := writeTempFile(t, bookmarksFixture([2]string{"https://a.com", "A"}))
	stdout, _, err := runCmdIO(t, "", "import", "chrome", "--db", db, fixture)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if n := calls(); n != 1 {
		t.Errorf("LLM calls = %d, want 1 (manual tags are not analysis)", n)
	}
	if !strings.Contains(stdout, "LLM 分析成功（gpt-4o-mini）：1 条") {
		t.Errorf("summary = %q, want one analysed link", stdout)
	}
	got := savedLinks(t, db)["https://a.com"]
	if got.Title != "AI 标题" {
		t.Errorf("title = %q, want the analysed title", got.Title)
	}
	if !tagsAre(got.Tags, "ai标签", "手工") {
		t.Errorf("tags = %v, want both the manual and the ai tag", got.Tags)
	}
}

// --keep-tags merges instead of replacing, for users who curate tags by hand.
func TestImportKeepTagsMerges(t *testing.T) {
	clearBTABEnv(t)
	srv, _ := metaServer(t, func(string) (int, string) { return 200, metaBody(t, "标题", "新标签") })
	t.Setenv("BTAB_LLM_BASE_URL", srv.URL)
	t.Setenv("BTAB_LLM_API_KEY", "sk-test")

	db := filepath.Join(t.TempDir(), "btab.db")
	if _, _, err := runCmdIO(t, "", "add", "--no-llm", "--db", db, "--tag", "手工", "https://a.com"); err != nil {
		t.Fatal(err)
	}
	fixture := writeTempFile(t, bookmarksFixture([2]string{"https://a.com", "A"}))
	stdout, _, err := runCmdIO(t, "", "import", "chrome", "--reanalyze", "--keep-tags", "--db", db, fixture)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if !strings.Contains(stdout, "标签：合并保留已有标签") {
		t.Errorf("summary should mention tag merging, got: %q", stdout)
	}
	tags := strings.Join(savedLinks(t, db)["https://a.com"].Tags, ",")
	if !strings.Contains(tags, "手工") || !strings.Contains(tags, "新标签") {
		t.Errorf("tags = %q, want both 手工 and 新标签", tags)
	}
}

// A failing LLM must not abort the import: the browser title survives and
// the summary says how many links could not be analysed.
func TestImportLLMFailureKeepsBrowserTitle(t *testing.T) {
	clearBTABEnv(t)
	srv, _ := metaServer(t, func(string) (int, string) {
		return 500, `{"error":{"message":"upstream exploded"}}`
	})
	t.Setenv("BTAB_LLM_BASE_URL", srv.URL)
	t.Setenv("BTAB_LLM_API_KEY", "sk-test")

	db := filepath.Join(t.TempDir(), "btab.db")
	fixture := writeTempFile(t, bookmarksFixture([2]string{"https://a.com", "浏览器标题"}))
	stdout, stderr, err := runCmdIO(t, "", "import", "chrome", "--db", db, fixture)
	if err != nil {
		t.Fatalf("import must degrade, not fail: %v", err)
	}
	if !strings.Contains(stdout, "成功 0 条 / 失败 1 条") {
		t.Errorf("summary should count the failure, got: %q", stdout)
	}
	if !strings.Contains(stderr, "status 500") {
		t.Errorf("stderr should carry the real reason, got: %q", stderr)
	}
	if got := savedLinks(t, db)["https://a.com"].Title; got != "浏览器标题" {
		t.Errorf("title = %q, want the browser title kept", got)
	}
}

// --no-llm keeps the import fully offline: no HTTP calls at all.
func TestImportNoLLMMakesNoRequests(t *testing.T) {
	clearBTABEnv(t)
	srv, calls := metaServer(t, func(string) (int, string) { return 200, metaBody(t, "不应使用") })
	t.Setenv("BTAB_LLM_BASE_URL", srv.URL)
	t.Setenv("BTAB_LLM_API_KEY", "sk-test")

	db := filepath.Join(t.TempDir(), "btab.db")
	fixture := writeTempFile(t, bookmarksFixture([2]string{"https://a.com", "A"}))
	stdout, _, err := runCmdIO(t, "", "import", "chrome", "--no-llm", "--db", db, fixture)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if n := calls(); n != 0 {
		t.Errorf("LLM calls = %d, want 0 with --no-llm", n)
	}
	if !strings.Contains(stdout, "LLM 未启用（--no-llm）") {
		t.Errorf("summary should say the LLM was disabled, got: %q", stdout)
	}
	if got := savedLinks(t, db)["https://a.com"].Title; got != "A" {
		t.Errorf("title = %q, want the browser title A", got)
	}
}

// The same URL often lives in several bookmark folders; it must be
// analysed (and stored) once.
func TestImportDedupesRepeatedURLBeforeAnalyzing(t *testing.T) {
	clearBTABEnv(t)
	srv, calls := metaServer(t, func(string) (int, string) { return 200, metaBody(t, "标题", "tag") })
	t.Setenv("BTAB_LLM_BASE_URL", srv.URL)
	t.Setenv("BTAB_LLM_API_KEY", "sk-test")

	db := filepath.Join(t.TempDir(), "btab.db")
	fixture := writeTempFile(t, bookmarksFixture(
		[2]string{"https://a.com", "A"},
		[2]string{"https://a.com/", "A again"},
	))
	stdout, _, err := runCmdIO(t, "", "import", "chrome", "--db", db, fixture)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if n := calls(); n != 1 {
		t.Errorf("LLM calls = %d, want 1 for a URL listed twice", n)
	}
	if !strings.Contains(stdout, "新增 1 条") {
		t.Errorf("summary should insert 1, got: %q", stdout)
	}
}

// --verbose prints one block per bookmark.
func TestImportVerbosePrintsEachBookmark(t *testing.T) {
	clearBTABEnv(t)
	srv, _ := metaServer(t, func(url string) (int, string) {
		if url == "https://a.com" {
			return 200, metaBody(t, "甲站点", "go")
		}
		return 200, metaBody(t, "乙站点", "rust")
	})
	t.Setenv("BTAB_LLM_BASE_URL", srv.URL)
	t.Setenv("BTAB_LLM_API_KEY", "sk-test")

	db := filepath.Join(t.TempDir(), "btab.db")
	fixture := writeTempFile(t, bookmarksFixture([2]string{"https://a.com", "A"}, [2]string{"https://b.com", "B"}))
	stdout, _, err := runCmdIO(t, "", "import", "chrome", "--verbose", "--db", db, fixture)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	for _, want := range []string{"1/2 https://a.com", "标题: 甲站点", "标签: go", "2/2 https://b.com", "标题: 乙站点"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("verbose output missing %q:\n%s", want, stdout)
		}
	}
}

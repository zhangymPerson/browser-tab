package cli

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"browser-tab/internal/model"
	"browser-tab/internal/store"
	"browser-tab/internal/tui"
)

// stubAlter makes the interactive flow drivable from a test: isInteractive
// reports true, the picker returns the first match, and each prompt pops the
// next scripted answer ("<esc>" cancels).
func stubAlter(t *testing.T, answers ...string) {
	t.Helper()
	queue := append([]string(nil), answers...)
	next := func() (string, error) {
		if len(queue) == 0 {
			t.Errorf("unexpected extra prompt")
			return "", errors.New("unexpected extra prompt")
		}
		v := queue[0]
		queue = queue[1:]
		if v == "<esc>" {
			return "", tui.ErrCanceled
		}
		return v, nil
	}
	oldInteractive, oldLine, oldValue, oldPick := isInteractive, promptLine, promptValue, pickLink
	isInteractive = func() bool { return true }
	promptLine = func(string) (string, error) { return next() }
	promptValue = func(string, string) (string, error) { return next() }
	pickLink = func(items []model.LinkWithTags) (model.LinkWithTags, error) { return items[0], nil }
	t.Cleanup(func() {
		isInteractive, promptLine, promptValue, pickLink = oldInteractive, oldLine, oldValue, oldPick
	})
}

// alterServer serves one Meta JSON reply and remembers the last user message
// so tests can assert the model was told the current state.
func alterServer(t *testing.T, status int, title string, tags []string) (*httptest.Server, func() string) {
	t.Helper()
	var mu sync.Mutex
	last := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var req struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(raw, &req)
		mu.Lock()
		if len(req.Messages) > 1 {
			last = req.Messages[len(req.Messages)-1].Content
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status != 200 {
			io.WriteString(w, `{"error":{"message":"boom"}}`)
			return
		}
		body := map[string]any{"title": title}
		if tags != nil {
			body["tags"] = tags
		}
		b, _ := json.Marshal(body)
		io.WriteString(w, envelope(t, string(b)))
	}))
	t.Cleanup(srv.Close)
	return srv, func() string {
		mu.Lock()
		defer mu.Unlock()
		return last
	}
}

// alterFixture inserts one link and returns its db path.
func alterFixture(t *testing.T) (string, int64) {
	t.Helper()
	db := filepath.Join(t.TempDir(), "btab.db")
	if _, _, err := runCmdIO(t, "", "add", "--no-llm", "--db", db, "--tag", "go", "--tag", "手记", "https://go.dev/doc"); err != nil {
		t.Fatalf("fixture add: %v", err)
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
		t.Fatalf("fixture should hold 1 link, got %d", len(links))
	}
	return db, links[0].ID
}

func loadLink(t *testing.T, db string, id int64) model.LinkWithTags {
	t.Helper()
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	lw, err := st.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return lw
}

func TestAlterFlagsEditTitleAndTags(t *testing.T) {
	clearBTABEnv(t)
	db, id := alterFixture(t)

	stdout, _, err := runCmdIO(t, "", "alter", "1", "--db", db,
		"--title", "Go 官方文档", "--add-tags", "docs, 最佳", "--rm-tags", "手记")
	if err != nil {
		t.Fatalf("alter: %v", err)
	}
	if !strings.Contains(stdout, "标题: （无） → Go 官方文档") {
		t.Errorf("missing title diff, got %q", stdout)
	}
	if !strings.Contains(stdout, "+ 标签: docs, 最佳") {
		t.Errorf("missing added tags, got %q", stdout)
	}
	if !strings.Contains(stdout, "- 标签: 手记") {
		t.Errorf("missing removed tags, got %q", stdout)
	}

	lw := loadLink(t, db, id)
	if lw.Title != "Go 官方文档" {
		t.Errorf("title = %q", lw.Title)
	}
	if !tagsAre(lw.Tags, "go", "docs", "最佳") {
		t.Errorf("tags = %v", lw.Tags)
	}
	for _, info := range tagList(t, db, id) {
		if info.Source != store.TagSourceManual {
			t.Errorf("tag %q source = %q, want manual", info.Name, info.Source)
		}
	}
}

func TestAlterNoChangeIsReported(t *testing.T) {
	clearBTABEnv(t)
	db, _ := alterFixture(t)

	stdout, _, err := runCmdIO(t, "", "alter", "1", "--db", db, "--add-tags", "go")
	if err != nil {
		t.Fatalf("alter: %v", err)
	}
	if !strings.Contains(stdout, "没有变化") {
		t.Fatalf("expected no-change notice, got %q", stdout)
	}
}

func TestAlterLLMUsesNaturalLanguage(t *testing.T) {
	clearBTABEnv(t)
	srv, lastUser := alterServer(t, 200, "Go 官方文档", []string{"go", "docs"})
	t.Setenv("BTAB_LLM_BASE_URL", srv.URL)
	t.Setenv("BTAB_LLM_API_KEY", "sk-test")
	db, id := alterFixture(t)
	stubAlter(t, "标题改成 Go 官方文档，删掉手记，加个 docs", "" /* 回车确认 */)

	stdout, _, err := runCmdIO(t, "", "alter", "1", "--db", db)
	if err != nil {
		t.Fatalf("alter: %v", err)
	}
	prompt := lastUser()
	for _, want := range []string{"https://go.dev/doc", "当前标题：", "当前标签：go, 手记", "修改要求：标题改成 Go 官方文档"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt missing %q:\n%s", want, prompt)
		}
	}
	if !strings.Contains(stdout, "AI 建议:") || !strings.Contains(stdout, "已更新 #1") {
		t.Errorf("missing AI proposal/apply lines, got %q", stdout)
	}
	lw := loadLink(t, db, id)
	if lw.Title != "Go 官方文档" || !tagsAre(lw.Tags, "go", "docs") {
		t.Fatalf("got title=%q tags=%v", lw.Title, lw.Tags)
	}
}

func TestAlterLLMReplyWithoutTagsKeepsThem(t *testing.T) {
	clearBTABEnv(t)
	srv, _ := alterServer(t, 200, "Go 文档首页", nil) // no "tags" key at all
	t.Setenv("BTAB_LLM_BASE_URL", srv.URL)
	t.Setenv("BTAB_LLM_API_KEY", "sk-test")
	db, id := alterFixture(t)
	stubAlter(t, "改个标题", "y")

	if _, _, err := runCmdIO(t, "", "alter", "1", "--db", db); err != nil {
		t.Fatalf("alter: %v", err)
	}
	lw := loadLink(t, db, id)
	if lw.Title != "Go 文档首页" {
		t.Errorf("title = %q", lw.Title)
	}
	if !tagsAre(lw.Tags, "go", "手记") {
		t.Errorf("tags should be untouched, got %v", lw.Tags)
	}
}

func TestAlterLLMFailureFallsBackToManual(t *testing.T) {
	clearBTABEnv(t)
	srv, _ := alterServer(t, 500, "", nil)
	t.Setenv("BTAB_LLM_BASE_URL", srv.URL)
	t.Setenv("BTAB_LLM_API_KEY", "sk-test")
	db, id := alterFixture(t)
	stubAlter(t, "标题改成 X", "手改标题", "手记")

	stdout, stderr, err := runCmdIO(t, "", "alter", "1", "--db", db)
	if err != nil {
		t.Fatalf("alter should still work, got %v", err)
	}
	if !strings.Contains(stderr, "LLM 修改失败") || !strings.Contains(stderr, "改为手动输入") {
		t.Errorf("stderr should explain the fallback, got %q", stderr)
	}
	if !strings.Contains(stdout, "已更新 #1") {
		t.Errorf("expected manual edit to apply, got %q", stdout)
	}
	lw := loadLink(t, db, id)
	if lw.Title != "手改标题" || !tagsAre(lw.Tags, "手记") {
		t.Fatalf("got title=%q tags=%v", lw.Title, lw.Tags)
	}
}

func TestAlterManualPromptsWithoutLLM(t *testing.T) {
	clearBTABEnv(t)
	db, id := alterFixture(t)
	stubAlter(t, "手动标题", "go, 新标签")

	if _, _, err := runCmdIO(t, "", "alter", "1", "--db", db); err != nil {
		t.Fatalf("alter: %v", err)
	}
	lw := loadLink(t, db, id)
	if lw.Title != "手动标题" || !tagsAre(lw.Tags, "go", "新标签") {
		t.Fatalf("got title=%q tags=%v", lw.Title, lw.Tags)
	}
}

func TestAlterNoLLMFlagSkipsNaturalLanguage(t *testing.T) {
	clearBTABEnv(t)
	srv, lastUser := alterServer(t, 200, "X", []string{"x"})
	t.Setenv("BTAB_LLM_BASE_URL", srv.URL)
	t.Setenv("BTAB_LLM_API_KEY", "sk-test")
	db, _ := alterFixture(t)
	stubAlter(t, "手动标题", "go")

	if _, _, err := runCmdIO(t, "", "alter", "1", "--db", db, "--no-llm"); err != nil {
		t.Fatalf("alter: %v", err)
	}
	if got := lastUser(); got != "" {
		t.Fatalf("--no-llm must not call the model, got prompt %q", got)
	}
}

func TestAlterCancelKeepsLinkUntouched(t *testing.T) {
	clearBTABEnv(t)
	db, id := alterFixture(t)
	stubAlter(t, "<esc>")

	stdout, _, err := runCmdIO(t, "", "alter", "1", "--db", db)
	if err != nil {
		t.Fatalf("cancel is not an error, got %v", err)
	}
	if !strings.Contains(stdout, "已取消") {
		t.Errorf("expected cancel notice, got %q", stdout)
	}
	if lw := loadLink(t, db, id); lw.Title != "" || !tagsAre(lw.Tags, "go", "手记") {
		t.Fatalf("link changed on cancel: title=%q tags=%v", lw.Title, lw.Tags)
	}
}

func TestAlterDeclineLLMSuggestionKeepsLinkUntouched(t *testing.T) {
	clearBTABEnv(t)
	srv, _ := alterServer(t, 200, "不该应用", []string{"x"})
	t.Setenv("BTAB_LLM_BASE_URL", srv.URL)
	t.Setenv("BTAB_LLM_API_KEY", "sk-test")
	db, id := alterFixture(t)
	stubAlter(t, "改成不该应用", "n")

	stdout, _, err := runCmdIO(t, "", "alter", "1", "--db", db)
	if err != nil {
		t.Fatalf("alter: %v", err)
	}
	if !strings.Contains(stdout, "AI 建议:") || !strings.Contains(stdout, "已取消") {
		t.Errorf("expected proposal then cancel, got %q", stdout)
	}
	if lw := loadLink(t, db, id); lw.Title != "" || !tagsAre(lw.Tags, "go", "手记") {
		t.Fatalf("link changed after declining: title=%q tags=%v", lw.Title, lw.Tags)
	}
}

func TestAlterSearchThenPick(t *testing.T) {
	clearBTABEnv(t)
	db := filepath.Join(t.TempDir(), "btab.db")
	if _, _, err := runCmdIO(t, "", "add", "--no-llm", "--db", db, "https://go.dev/doc"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runCmdIO(t, "", "add", "--no-llm", "--db", db, "https://example.com/other"); err != nil {
		t.Fatal(err)
	}
	// pickLink takes items[0], so picking proves the query filtered first.
	stubAlter(t, "标题", "go")

	stdout, _, err := runCmdIO(t, "", "alter", "go", "dev", "--db", db)
	if err != nil {
		t.Fatalf("alter by query: %v", err)
	}
	if !strings.Contains(stdout, "https://go.dev/doc") {
		t.Fatalf("picked the wrong link: %q", stdout)
	}
}

func TestAlterQueryWithoutTerminalExplainsFlags(t *testing.T) {
	clearBTABEnv(t)
	db, _ := alterFixture(t)

	_, _, err := runCmdIO(t, "", "alter", "go", "--db", db)
	if err == nil || !strings.Contains(err.Error(), "--title") {
		t.Fatalf("expected hint about non-interactive flags, got %v", err)
	}
}

func TestAlterUnknownID(t *testing.T) {
	clearBTABEnv(t)
	db, _ := alterFixture(t)

	_, _, err := runCmdIO(t, "", "alter", "99", "--db", db, "--title", "x")
	if err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("expected not-found error, got %v", err)
	}
}

func TestDiffTags(t *testing.T) {
	added, removed := diffTags([]string{"go", "手记"}, []string{"go", "docs"})
	if len(added) != 1 || added[0] != "docs" {
		t.Errorf("added = %v", added)
	}
	if len(removed) != 1 || removed[0] != "手记" {
		t.Errorf("removed = %v", removed)
	}
}

func TestApplyTagEdits(t *testing.T) {
	got := applyTagEdits([]string{"go", "手记"}, []string{"docs", "go"}, []string{"手记"})
	if !tagsAre(got, "go", "docs") {
		t.Fatalf("got %v", got)
	}
}

func TestParseTags(t *testing.T) {
	got := parseTags("Go, 文档 、web; go")
	if !tagsAre(got, "go", "文档", "web") {
		t.Fatalf("got %v", got)
	}
	if got := parseTags("  "); len(got) != 0 {
		t.Fatalf("blank input should yield no tags, got %v", got)
	}
}

// tagList reads a link's tags with their provenance.
func tagList(t *testing.T, db string, id int64) []store.TagInfo {
	t.Helper()
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	infos, err := st.TagList(id)
	if err != nil {
		t.Fatal(err)
	}
	return infos
}

// A slow gateway: the per-run --timeout must be what the client uses, and a
// timeout must degrade to manual input with an actionable message.
func TestAlterTimeoutFlagAndHint(t *testing.T) {
	clearBTABEnv(t)
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(400 * time.Millisecond)
	}))
	defer slow.Close()
	t.Setenv("BTAB_LLM_BASE_URL", slow.URL)
	t.Setenv("BTAB_LLM_API_KEY", "sk-test")
	db, id := alterFixture(t)
	stubAlter(t, "改标题", "新标题", "go")

	start := time.Now()
	_, stderr, err := runCmdIO(t, "", "alter", "1", "--db", db, "--timeout", "50ms")
	if err != nil {
		t.Fatalf("alter: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 300*time.Millisecond {
		t.Fatalf("--timeout was ignored, took %v", elapsed)
	}
	if !strings.Contains(stderr, "llm 请求超时") || !strings.Contains(stderr, "llm_timeout") {
		t.Errorf("timeout should be spelled out, got %q", stderr)
	}
	if lw := loadLink(t, db, id); lw.Title != "新标题" {
		t.Fatalf("manual fallback should apply, got title %q", lw.Title)
	}
}

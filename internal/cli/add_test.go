package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"browser-tab/internal/store"
)

// runCmdIO runs the root command with args, injecting stdin and capturing
// stdout/stderr separately.
func runCmdIO(t *testing.T, in string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	root := NewRootCmd()
	var out, errBuf bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errBuf)
	if in != "" {
		root.SetIn(strings.NewReader(in))
	}
	root.SetArgs(args)
	err = root.Execute()
	return out.String(), errBuf.String(), err
}

func TestAddExtractsAndStores(t *testing.T) {
	clearBTABEnv(t)
	db := filepath.Join(t.TempDir(), "btab.db")
	stdout, _, err := runCmdIO(t, "", "add", "--db", db, "https://a.com https://b.com ftp://c")
	if err != nil {
		t.Fatalf("add should succeed, got %v", err)
	}
	if !strings.Contains(stdout, "新增 3 条") {
		t.Fatalf("summary should say 3 links inserted, got: %q", stdout)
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
	if n != 3 {
		t.Errorf("links in db = %d, want 3", n)
	}
}

func TestAddDedupOnReAdd(t *testing.T) {
	clearBTABEnv(t)
	db := filepath.Join(t.TempDir(), "btab.db")
	first, _, err := runCmdIO(t, "", "add", "--db", db, "https://a.com")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(first, "新增 1 条") {
		t.Fatalf("first add should insert 1, got: %q", first)
	}
	second, _, err := runCmdIO(t, "", "add", "--db", db, "https://a.com")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(second, "新增 0 条") || !strings.Contains(second, "更新 1 条") {
		t.Fatalf("re-add should update 1 (seen_count+1), got: %q", second)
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
		t.Errorf("links in db = %d, want 1 (dedup)", n)
	}
}

func TestAddTags(t *testing.T) {
	clearBTABEnv(t)
	db := filepath.Join(t.TempDir(), "btab.db")
	stdout, _, err := runCmdIO(t, "", "add", "--db", db, "--tag", "运维", "--tag", "web", "https://a.com")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout, "运维") || !strings.Contains(stdout, "web") {
		t.Fatalf("summary should mention the tags, got: %q", stdout)
	}
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	n, err := st.CountLinkTags()
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("link_tags in db = %d, want 2", n)
	}
}

func TestAddEmptyWarnsNoRows(t *testing.T) {
	clearBTABEnv(t)
	db := filepath.Join(t.TempDir(), "btab.db")
	// explicit empty argument
	stdout, stderr, err := runCmdIO(t, "", "add", "--db", db, "")
	if err != nil {
		t.Fatalf("empty input should exit 0, got %v", err)
	}
	if stdout != "" || !strings.Contains(stderr, "未提取到任何链接") {
		t.Fatalf("empty input should warn on stderr only, stdout=%q stderr=%q", stdout, stderr)
	}
	// piped blank input
	_, stderr2, err2 := runCmdIO(t, "  \r\n", "add", "--db", db)
	if err2 != nil {
		t.Fatalf("piped blank input should exit 0, got %v", err2)
	}
	if !strings.Contains(stderr2, "未提取到任何链接") {
		t.Fatalf("piped blank input should warn, got: %q", stderr2)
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
	if n != 0 {
		t.Errorf("links in db = %d, want 0 (empty input must not write)", n)
	}
}

func TestAddStdinCRLF(t *testing.T) {
	clearBTABEnv(t)
	db := filepath.Join(t.TempDir(), "btab.db")
	stdout, stderr, err := runCmdIO(t, "https://a.com\r\nhttps://b.com", "add", "--db", db)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout, "新增 2 条") {
		t.Fatalf("stdin add should insert 2, got: %q", stdout)
	}
	if strings.Contains(stdout+stderr, "\r") {
		t.Fatalf("CRLF leaked into output: %q", stdout+stderr)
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
	if n != 2 {
		t.Errorf("links in db = %d, want 2", n)
	}
}

func TestExtractDryRun(t *testing.T) {
	clearBTABEnv(t)
	db := filepath.Join(t.TempDir(), "btab.db")
	stdout, _, err := runCmdIO(t, "", "extract", "--json", "--db", db, "https://a.com https://b.com")
	if err != nil {
		t.Fatal(err)
	}
	var arr []map[string]any
	if err := json.Unmarshal([]byte(stdout), &arr); err != nil {
		t.Fatalf("extract --json should output valid JSON array, got: %q (%v)", stdout, err)
	}
	if len(arr) != 2 || arr[0]["url"] != "https://a.com" || arr[1]["url"] != "https://b.com" {
		t.Fatalf("unexpected JSON: %v", arr)
	}
	if _, err := os.Stat(db); !os.IsNotExist(err) {
		t.Fatalf("extract must not create the database, stat err = %v", err)
	}
}

func TestNonInteractiveAdd(t *testing.T) {
	clearBTABEnv(t)
	// No args, stdin is not a TTY and provides no piped content at all
	// (go test runs with /dev/null stdin): the add command must fail with
	// a clear stderr hint, not hang or silently do nothing.
	db := filepath.Join(t.TempDir(), "btab.db")
	_, _, err := runCmdIO(t, "", "add", "--db", db)
	if err == nil {
		t.Fatal("add with no args and no piped input should error")
	}
	if !strings.Contains(err.Error(), "交互") {
		t.Fatalf("error should hint at interactive usage, got: %q", err.Error())
	}
}

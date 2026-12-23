package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"browser-tab/internal/model"
	"browser-tab/internal/store"
)

// writeTempFile writes data to a temp file and returns its path.
func writeTempFile(t *testing.T, data string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "bookmarks.json")
	if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func importFixture() string {
	return `{"roots":{"bookmark_bar":{"children":[
		{"type":"url","url":"https://a.com","name":"A"},
		{"type":"folder","name":"f","children":[
			{"type":"url","url":"https://x.com","name":"X"}
		]}
	]},"other":{"children":[]},"synced":{"children":[]}}}`
}

func TestImportChromeDryRun(t *testing.T) {
	clearBTABEnv(t)
	fixture := writeTempFile(t, importFixture())
	db := filepath.Join(t.TempDir(), "btab.db")
	stdout, _, err := runCmdIO(t, "", "import", "chrome", "--db", db, "--dry-run", fixture)
	if err != nil {
		t.Fatalf("import --dry-run: %v", err)
	}
	if !strings.Contains(stdout, "将导入 2 条") {
		t.Fatalf("dry-run should preview 2, got: %q", stdout)
	}
	if _, err := os.Stat(db); !os.IsNotExist(err) {
		t.Fatalf("dry-run must not create the database (stat err = %v)", err)
	}
}

func TestImportChromeStoresOriginAndTitle(t *testing.T) {
	clearBTABEnv(t)
	fixture := writeTempFile(t, importFixture())
	db := filepath.Join(t.TempDir(), "btab.db")
	stdout, _, err := runCmdIO(t, "", "import", "chrome", "--db", db, fixture)
	if err != nil {
		t.Fatalf("import chrome: %v", err)
	}
	if !strings.Contains(stdout, "新增 2 条") {
		t.Fatalf("summary should insert 2, got: %q", stdout)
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
	if len(links) != 2 {
		t.Fatalf("stored links = %d, want 2", len(links))
	}
	byURL := map[string]model.LinkWithTags{}
	for _, l := range links {
		if l.Origin != "import:chrome" {
			t.Errorf("origin of %s = %q, want import:chrome", l.URL, l.Origin)
		}
		byURL[l.URL] = l
	}
	if byURL["https://a.com"].Title != "A" || byURL["https://x.com"].Title != "X" {
		t.Errorf("titles not inherited: %+v", byURL)
	}
	exts, err := st.Extractions()
	if err != nil {
		t.Fatal(err)
	}
	if len(exts) != 1 || exts[0].Source != "import:chrome" || exts[0].Mode != "bookmark" {
		t.Errorf("extractions = %+v, want one import:chrome bookmark record", exts)
	}
}

func TestImportChromeDedupKeepsManual(t *testing.T) {
	clearBTABEnv(t)
	db := filepath.Join(t.TempDir(), "btab.db")
	if _, _, err := runCmdIO(t, "", "add", "--db", db, "https://a.com"); err != nil {
		t.Fatal(err)
	}
	fixture := writeTempFile(t, importFixture()) // a.com (dup) + x.com (new)
	stdout, _, err := runCmdIO(t, "", "import", "chrome", "--db", db, fixture)
	if err != nil {
		t.Fatalf("import chrome: %v", err)
	}
	if !strings.Contains(stdout, "新增 1 条 / 更新 1 条") {
		t.Fatalf("summary should add 1 update 1, got: %q", stdout)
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
	if len(links) != 2 {
		t.Fatalf("links = %d, want 2 (deduped)", len(links))
	}
	for _, l := range links {
		if l.URL == "https://a.com" {
			if l.Origin != "manual" {
				t.Errorf("manual link origin overwritten to %q", l.Origin)
			}
			if l.SeenCount != 2 {
				t.Errorf("seen_count = %d, want 2 after re-import", l.SeenCount)
			}
		} else if l.Origin != "import:chrome" {
			t.Errorf("new link origin = %q, want import:chrome", l.Origin)
		}
	}
}

func TestImportChromeSkipsBadURLs(t *testing.T) {
	clearBTABEnv(t)
	fixture := writeTempFile(t, `{"roots":{"bookmark_bar":{"children":[
		{"type":"url","url":"https://ok.com","name":"OK"},
		{"type":"url","url":"chrome://version","name":"Internal"},
		{"type":"url","url":"","name":"Empty"},
		{"type":"url","url":"gopher://x.com","name":"Bad"}
	]},"other":{"children":[]},"synced":{"children":[]}}}`)
	db := filepath.Join(t.TempDir(), "btab.db")
	stdout, _, err := runCmdIO(t, "", "import", "chrome", "--db", db, fixture)
	if err != nil {
		t.Fatalf("import chrome: %v", err)
	}
	if !strings.Contains(stdout, "跳过 3 条") {
		t.Fatalf("summary should report 3 skipped, got: %q", stdout)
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
		t.Errorf("links = %d, want 1 (only ok.com)", n)
	}
}

package cli

import (
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"browser-tab/internal/bookmark"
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

// buildFirefoxDB writes a real places.sqlite with the given bookmarks
// (type=1) and no folders, and returns nothing (path is caller-owned).
func buildFirefoxDB(t *testing.T, p string, bookmarks []bookmark.Bookmark) {
	t.Helper()
	sqldb, err := sql.Open("sqlite", p)
	if err != nil {
		t.Fatal(err)
	}
	defer sqldb.Close()
	if _, err := sqldb.Exec(`CREATE TABLE moz_places (id INTEGER PRIMARY KEY, url TEXT, title TEXT);
		CREATE TABLE moz_bookmarks (id INTEGER PRIMARY KEY, fk INTEGER, type INTEGER, title TEXT);`); err != nil {
		t.Fatal(err)
	}
	for i, bm := range bookmarks {
		if _, err := sqldb.Exec(`INSERT INTO moz_places(id, url, title) VALUES (?, ?, ?)`, i+1, bm.URL, bm.Title); err != nil {
			t.Fatal(err)
		}
		if _, err := sqldb.Exec(`INSERT INTO moz_bookmarks(id, fk, type, title) VALUES (?, ?, 1, ?)`, i+1, i+1, bm.Title); err != nil {
			t.Fatal(err)
		}
	}
}

// safariFixtureCLI is a minimal Safari plist with two valid leaves.
const safariFixtureCLI = `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0">
<dict>
	<key>Children</key>
	<array>
		<dict>
			<key>WebBookmarkType</key>
			<string>WebBookmarkTypeLeaf</string>
			<key>URLString</key>
			<string>https://s1.com</string>
			<key>Title</key>
			<string>S1</string>
		</dict>
		<dict>
			<key>WebBookmarkType</key>
			<string>WebBookmarkTypeLeaf</string>
			<key>URLString</key>
			<string>https://s2.com</string>
			<key>Title</key>
			<string>S2</string>
		</dict>
	</array>
</dict>
</plist>`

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
			// Importing is not "using" the link: re-import overwrites the
			// imported data but leaves the usage counter alone.
			if l.SeenCount != 1 {
				t.Errorf("seen_count = %d, want 1: re-import must not count as a visit", l.SeenCount)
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

func TestImportFirefoxStores(t *testing.T) {
	clearBTABEnv(t)
	ffDB := filepath.Join(t.TempDir(), "places.sqlite")
	buildFirefoxDB(t, ffDB, []bookmark.Bookmark{
		{URL: "https://ff.com", Title: "FF"},
		{URL: "https://ff2.com", Title: ""},
	})
	db := filepath.Join(t.TempDir(), "btab.db")
	stdout, _, err := runCmdIO(t, "", "import", "firefox", "--db", db, ffDB)
	if err != nil {
		t.Fatalf("import firefox: %v", err)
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
		t.Fatalf("links = %d, want 2", len(links))
	}
	byURL := map[string]model.LinkWithTags{}
	for _, l := range links {
		if l.Origin != "import:firefox" {
			t.Errorf("origin of %s = %q, want import:firefox", l.URL, l.Origin)
		}
		byURL[l.URL] = l
	}
	if byURL["https://ff.com"].Title != "FF" {
		t.Errorf("title = %q, want FF", byURL["https://ff.com"].Title)
	}
}

func TestImportSafariSkipsInvalid(t *testing.T) {
	clearBTABEnv(t)
	fixture := writeTempFile(t, safariFixtureCLI)
	db := filepath.Join(t.TempDir(), "btab.db")
	stdout, _, err := runCmdIO(t, "", "import", "safari", "--db", db, fixture)
	if err != nil {
		t.Fatalf("import safari: %v", err)
	}
	if !strings.Contains(stdout, "新增 2 条") {
		t.Fatalf("summary should insert 2, got: %q", stdout)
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
		t.Errorf("links = %d, want 2 (invalid leaf dropped by parser)", n)
	}
}

func TestImportUnknownBrowser(t *testing.T) {
	clearBTABEnv(t)
	_, _, err := runCmdIO(t, "", "import", "opera", "--dry-run", "x")
	if err == nil {
		t.Fatal("unknown browser should error")
	}
	if !strings.Contains(err.Error(), "支持 chrome/edge/firefox/safari") {
		t.Errorf("error should list supported browsers, got: %q", err.Error())
	}
}

// A permission error from the OS must explain the macOS privacy fix
// instead of surfacing a bare EPERM.
func TestImportReadErrorPermissionHint(t *testing.T) {
	err := importReadError("edge", &fs.PathError{Op: "open", Path: "/x/Bookmarks", Err: fs.ErrPermission})
	if !strings.Contains(err.Error(), "完全磁盘访问权限") {
		t.Errorf("permission error should mention Full Disk Access, got: %v", err)
	}
	if !strings.Contains(err.Error(), "btab import edge") {
		t.Errorf("permission error should suggest an explicit path, got: %v", err)
	}

	// A parse failure keeps the plain message.
	parseErr := importReadError("chrome", errors.New("invalid character 'x'"))
	if strings.Contains(parseErr.Error(), "完全磁盘访问权限") {
		t.Errorf("parse error should not mention permissions: %v", parseErr)
	}
	if !strings.Contains(parseErr.Error(), "解析 chrome 书签失败") {
		t.Errorf("unexpected parse error message: %v", parseErr)
	}
}

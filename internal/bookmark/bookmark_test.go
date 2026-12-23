package bookmark

import (
	"database/sql"
	"path/filepath"
	"reflect"
	"testing"

	_ "modernc.org/sqlite"
)

// chromeFixture is a representative Chrome/Edge Bookmarks JSON with nested
// folders, an empty-name URL, and one browser-internal URL.
const chromeFixture = `{
  "checksum": "abc",
  "roots": {
    "bookmark_bar": {
      "children": [
        {"date_added": "1", "type": "url", "url": "https://a.com", "name": "A"},
        {"type": "folder", "name": "folder", "children": [
          {"type": "url", "url": "https://b.com/", "name": "B"},
          {"type": "url", "url": "chrome://version", "name": "Internal"}
        ]},
        {"type": "url", "url": "https://c.com", "name": ""}
      ]
    },
    "other": {
      "children": [{"type": "url", "url": "https://d.com", "name": "D"}]
    },
    "synced": {"children": []}
  }
}`

func TestParseChrome(t *testing.T) {
	bs, err := ParseChrome([]byte(chromeFixture))
	if err != nil {
		t.Fatalf("ParseChrome: %v", err)
	}
	want := []Bookmark{
		{URL: "https://a.com", Title: "A"},
		{URL: "https://b.com/", Title: "B"},          // nested folder, recursed
		{URL: "chrome://version", Title: "Internal"}, // kept raw; import filters it
		{URL: "https://c.com", Title: ""},            // empty name is tolerated
		{URL: "https://d.com", Title: "D"},           // "other" root
	}
	if !reflect.DeepEqual(bs, want) {
		t.Fatalf("ParseChrome:\n got %+v\nwant %+v", bs, want)
	}
}

func TestParseChromeEmpty(t *testing.T) {
	data := []byte(`{"roots":{"bookmark_bar":{"children":[]},"other":{"children":[]},"synced":{"children":[]}}}`)
	bs, err := ParseChrome(data)
	if err != nil {
		t.Fatalf("ParseChrome: %v", err)
	}
	if len(bs) != 0 {
		t.Fatalf("expected no bookmarks, got %+v", bs)
	}
}

func TestParseChromeInvalidJSON(t *testing.T) {
	if _, err := ParseChrome([]byte("not json")); err == nil {
		t.Fatal("expected error for invalid JSON")
	}
}

// firefoxDB writes a minimal real places.sqlite (the tables and rows
// ParseFirefox queries) and returns its path.
func firefoxDB(t *testing.T, bookmarks [][2]string, folderCount int) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "places.sqlite")
	db, err := sql.Open("sqlite", p)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE moz_places (id INTEGER PRIMARY KEY, url TEXT, title TEXT);
		CREATE TABLE moz_bookmarks (id INTEGER PRIMARY KEY, fk INTEGER, type INTEGER, title TEXT);`); err != nil {
		t.Fatal(err)
	}
	for i, bm := range bookmarks {
		if _, err := db.Exec(`INSERT INTO moz_places(id, url, title) VALUES (?, ?, ?)`, i+1, bm[0], bm[1]); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO moz_bookmarks(id, fk, type, title) VALUES (?, ?, 1, ?)`, i+1, i+1, bm[1]); err != nil {
			t.Fatal(err)
		}
	}
	for i := len(bookmarks) + 1; i <= len(bookmarks)+folderCount; i++ {
		if _, err := db.Exec(`INSERT INTO moz_bookmarks(id, fk, type, title) VALUES (?, NULL, 2, ?)`, i, "folder"); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func TestParseFirefox(t *testing.T) {
	p := firefoxDB(t, [][2]string{{"https://ff.com", "FF"}, {"https://ff2.com", ""}}, 1)
	bs, err := ParseFirefox(p)
	if err != nil {
		t.Fatalf("ParseFirefox: %v", err)
	}
	want := []Bookmark{
		{URL: "https://ff.com", Title: "FF"},
		{URL: "https://ff2.com", Title: ""}, // NULL title → empty
	}
	if !reflect.DeepEqual(bs, want) {
		t.Fatalf("ParseFirefox:\n got %+v\nwant %+v", bs, want)
	}
}

func TestParseFirefoxEmpty(t *testing.T) {
	p := firefoxDB(t, nil, 2) // only folders, no bookmarks
	bs, err := ParseFirefox(p)
	if err != nil {
		t.Fatalf("ParseFirefox: %v", err)
	}
	if len(bs) != 0 {
		t.Fatalf("expected no bookmarks, got %+v", bs)
	}
}

// safariFixture is an XML plist with one leaf, one nested folder with a
// leaf, and one invalid leaf lacking a URLString.
const safariFixture = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Children</key>
	<array>
		<dict>
			<key>WebBookmarkType</key>
			<string>WebBookmarkTypeLeaf</string>
			<key>URLString</key>
			<string>https://s.com</string>
			<key>Title</key>
			<string>S</string>
		</dict>
		<dict>
			<key>WebBookmarkType</key>
			<string>WebBookmarkTypeList</string>
			<key>Title</key>
			<string>Folder</string>
			<key>Children</key>
			<array>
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
		<dict>
			<key>WebBookmarkType</key>
			<string>WebBookmarkTypeLeaf</string>
			<key>Title</key>
			<string>NoURL</string>
		</dict>
	</array>
</dict>
</plist>`

func TestParseSafari(t *testing.T) {
	bs, err := ParseSafari([]byte(safariFixture))
	if err != nil {
		t.Fatalf("ParseSafari: %v", err)
	}
	want := []Bookmark{
		{URL: "https://s.com", Title: "S"},
		{URL: "https://s2.com", Title: "S2"}, // nested folder recursed
	}
	if !reflect.DeepEqual(bs, want) {
		t.Fatalf("ParseSafari:\n got %+v\nwant %+v", bs, want)
	}
}

func TestParseSafariInvalid(t *testing.T) {
	if _, err := ParseSafari([]byte("<plist><dict></dict></plist>")); err != nil {
		t.Fatalf("unexpected error on minimal plist: %v", err)
	}
}

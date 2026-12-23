package bookmark

import (
	"reflect"
	"testing"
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

package cli

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"browser-tab/internal/model"
	"browser-tab/internal/store"
)

// seedLinks creates two links a/b with the given extra setup, returning
// the store (already open) and both ids. Callers close it themselves.
func seedLinks(t *testing.T, db string) (*store.Store, int64, int64) {
	t.Helper()
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	idA, _, err := st.UpsertLink(model.Link{URL: "https://a.com", Scheme: "https", Host: "a.com", Title: "A"})
	if err != nil {
		t.Fatal(err)
	}
	idB, _, err := st.UpsertLink(model.Link{URL: "https://b.com", Scheme: "https", Host: "b.com", Title: "B"})
	if err != nil {
		t.Fatal(err)
	}
	return st, idA, idB
}

func TestListFreqSort(t *testing.T) {
	db := filepath.Join(t.TempDir(), "btab.db")
	st, idA, _ := seedLinks(t, db)
	if err := st.BumpFreq(idA); err != nil { // a: freq=1, b: freq=0
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	stdout, _, err := runCmdIO(t, "", "list", "--db", db)
	if err != nil {
		t.Fatal(err)
	}
	if i := strings.Index(stdout, "https://a.com"); i < 0 {
		t.Fatalf("a.com missing from list: %q", stdout)
	} else if j := strings.Index(stdout, "https://b.com"); j < 0 || j < i {
		t.Fatalf("default sort should put the higher-freq link first, got: %q", stdout)
	}
}

func TestListRecentSort(t *testing.T) {
	db := filepath.Join(t.TempDir(), "btab.db")
	st, idA, _ := seedLinks(t, db)
	if err := st.BumpFreq(idA); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	stdout, _, err := runCmdIO(t, "", "list", "--db", db, "--sort", "recent")
	if err != nil {
		t.Fatal(err)
	}
	if i := strings.Index(stdout, "https://a.com"); i < 0 {
		t.Fatalf("a.com missing: %q", stdout)
	} else if j := strings.Index(stdout, "https://b.com"); j < 0 || j < i {
		t.Fatalf("--sort recent should put last-accessed first, got: %q", stdout)
	}
}

func TestListTagFilter(t *testing.T) {
	db := filepath.Join(t.TempDir(), "btab.db")
	st, idA, idB := seedLinks(t, db)
	if err := st.AddTags(idA, []string{"运维"}); err != nil {
		t.Fatal(err)
	}
	if err := st.AddTags(idB, []string{"web"}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	stdout, _, err := runCmdIO(t, "", "list", "--db", db, "--tag", "运维")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout, "https://a.com") {
		t.Fatalf("filtered list should contain a.com, got: %q", stdout)
	}
	if strings.Contains(stdout, "https://b.com") {
		t.Fatalf("filtered list should exclude b.com, got: %q", stdout)
	}
}

func TestListJSONStableFields(t *testing.T) {
	db := filepath.Join(t.TempDir(), "btab.db")
	st, idA, _ := seedLinks(t, db)
	if err := st.AddTags(idA, []string{"web"}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	stdout, _, err := runCmdIO(t, "", "list", "--db", db, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var arr []map[string]any
	if err := json.Unmarshal([]byte(stdout), &arr); err != nil {
		t.Fatalf("list --json should be a valid JSON array: %v", err)
	}
	if len(arr) != 2 {
		t.Fatalf("list --json length = %d, want 2", len(arr))
	}
	want := []string{
		"id", "url", "raw_url", "scheme", "host", "port", "title", "note",
		"freq", "seen_count", "origin", "first_seen_at", "last_seen_at",
		"last_accessed_at", "created_at", "updated_at", "tags",
	}
	var keys []string
	for k := range arr[0] {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	sort.Strings(want)
	if strings.Join(keys, ",") != strings.Join(want, ",") {
		t.Errorf("json keys = %v, want %v", keys, want)
	}
}

func TestRmDeletesAndCleansTags(t *testing.T) {
	db := filepath.Join(t.TempDir(), "btab.db")
	st, idA, idB := seedLinks(t, db)
	if err := st.AddTags(idA, []string{"运维", "web"}); err != nil {
		t.Fatal(err)
	}
	if err := st.AddTags(idB, []string{"web"}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	stdout, _, err := runCmdIO(t, "", "rm", "--db", db, "1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout, "已删除 1 条") {
		t.Fatalf("rm should report 1 deleted, got: %q", stdout)
	}

	st2, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	links, err := st2.CountLinks()
	if err != nil {
		t.Fatal(err)
	}
	if links != 1 {
		t.Errorf("links after rm = %d, want 1", links)
	}
	mappings, err := st2.CountLinkTags()
	if err != nil {
		t.Fatal(err)
	}
	if mappings != 1 {
		t.Errorf("link_tags after rm = %d, want 1 (b.com's web survives)", mappings)
	}
	tags, err := st2.Tags(idB)
	if err != nil {
		t.Fatal(err)
	}
	if len(tags) != 1 || tags[0] != "web" {
		t.Errorf("tags after rm = %v, want [web] (orphan 运维 cleaned)", tags)
	}
}

func TestTagAddRemoveList(t *testing.T) {
	db := filepath.Join(t.TempDir(), "btab.db")
	if _, _, err := runCmdIO(t, "", "add", "--db", db, "https://a.com"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runCmdIO(t, "", "tag", "--db", db, "1", "add", "运维", "web"); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := st.CountLinkTags(); err != nil {
		t.Fatal(err)
	} else if n != 2 {
		t.Fatalf("link_tags after add = %d, want 2", n)
	}

	if _, _, err := runCmdIO(t, "", "tag", "--db", db, "1", "rm", "运维"); err != nil {
		t.Fatal(err)
	}
	if n, err := st.CountLinkTags(); err != nil {
		t.Fatal(err)
	} else if n != 1 {
		t.Fatalf("link_tags after rm = %d, want 1", n)
	}

	stdout, _, err := runCmdIO(t, "", "tag", "--db", db, "1", "list")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout, "web") || strings.Contains(stdout, "运维") {
		t.Fatalf("tag list should show [web], got: %q", stdout)
	}
	if strings.Contains(stdout, "（AI）") {
		t.Errorf("manual tags must not be marked as AI, got: %q", stdout)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
}

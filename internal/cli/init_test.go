package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"browser-tab/internal/model"
	"browser-tab/internal/store"
)

func TestInitCreatesDB(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "nested", "btab.db")
	out, err := runCmd(t, "init", "--db", db)
	if err != nil {
		t.Fatalf("init should succeed, got %v", err)
	}
	if _, err := os.Stat(db); err != nil {
		t.Fatalf("db file not created: %v", err)
	}
	if !strings.Contains(out, db) {
		t.Fatalf("init output should mention the db path %q, got: %q", db, out)
	}
}

func TestInitExisting(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "btab.db")
	if _, err := runCmd(t, "init", "--db", db); err != nil {
		t.Fatal(err)
	}
	// Preload data.
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.UpsertLink(model.Link{URL: "https://a.com", Scheme: "https", Host: "a.com"}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	out, err := runCmd(t, "init", "--db", db)
	if err != nil {
		t.Fatalf("init on existing db should succeed, got %v", err)
	}
	if !strings.Contains(out, "数据库已存在") {
		t.Fatalf("init output should say 数据库已存在, got: %q", out)
	}

	// Data must survive a second init: re-upserting the same url must hit
	// the existing row (inserted=false), which is all of Task 3's API.
	st2, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	_, inserted, err := st2.UpsertLink(model.Link{URL: "https://a.com", Scheme: "https", Host: "a.com"})
	if err != nil {
		t.Fatal(err)
	}
	if inserted {
		t.Error("link should already exist after re-init (data lost)")
	}
}

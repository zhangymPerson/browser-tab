package store

import (
	"path/filepath"
	"testing"

	"browser-tab/internal/model"
)

func openTemp(t *testing.T) *Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "btab.db")
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open(%q): %v", path, err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestOpenCreatesSchema(t *testing.T) {
	s := openTemp(t)

	var tables int
	if err := s.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'`).Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if tables != 5 {
		t.Errorf("table count = %d, want 5 (meta/links/tags/link_tags/extractions)", tables)
	}

	var triggers int
	if err := s.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='trigger'`).Scan(&triggers); err != nil {
		t.Fatal(err)
	}
	if triggers != 2 {
		t.Errorf("trigger count = %d, want 2", triggers)
	}

	var idx int
	if err := s.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='index' AND name='idx_links_freq'`).Scan(&idx); err != nil {
		t.Fatal(err)
	}
	if idx != 1 {
		t.Errorf("idx_links_freq not created")
	}

	var version string
	if err := s.db.QueryRow(`SELECT value FROM meta WHERE key='schema_version'`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != "1" {
		t.Errorf("schema_version = %q, want 1", version)
	}
}

func TestUpsertDedup(t *testing.T) {
	s := openTemp(t)
	l := model.Link{URL: "https://a.com", RawURL: "https://A.com/", Scheme: "https", Host: "a.com"}

	id1, ins1, err := s.UpsertLink(l)
	if err != nil {
		t.Fatal(err)
	}
	id2, ins2, err := s.UpsertLink(l)
	if err != nil {
		t.Fatal(err)
	}
	if id1 != id2 {
		t.Errorf("same url should return same id: %d vs %d", id1, id2)
	}
	if !ins1 || ins2 {
		t.Errorf("inserted flags = %v, %v; want true, false", ins1, ins2)
	}

	var count int
	if err := s.db.QueryRow(`SELECT count(*) FROM links`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Errorf("link rows = %d, want 1", count)
	}
	var seen int64
	if err := s.db.QueryRow(`SELECT seen_count FROM links WHERE id=?`, id1).Scan(&seen); err != nil {
		t.Fatal(err)
	}
	if seen != 2 {
		t.Errorf("seen_count = %d, want 2", seen)
	}
}

func TestUpsertTitleMerge(t *testing.T) {
	s := openTemp(t)
	id, _, err := s.UpsertLink(model.Link{URL: "https://a.com", Scheme: "https", Host: "a.com"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.UpsertLink(model.Link{URL: "https://a.com", Title: "A 标题"}); err != nil {
		t.Fatal(err)
	}
	var title string
	if err := s.db.QueryRow(`SELECT title FROM links WHERE id=?`, id).Scan(&title); err != nil {
		t.Fatal(err)
	}
	if title != "A 标题" {
		t.Errorf("title = %q, want %q (title merged on conflict)", title, "A 标题")
	}
}

func TestAddTagsLowerDedup(t *testing.T) {
	s := openTemp(t)
	id, _, err := s.UpsertLink(model.Link{URL: "https://a.com", Scheme: "https", Host: "a.com"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddTags(id, []string{"运维", "运维", "Web"}); err != nil {
		t.Fatal(err)
	}
	var tags int
	if err := s.db.QueryRow(`SELECT count(*) FROM tags`).Scan(&tags); err != nil {
		t.Fatal(err)
	}
	if tags != 2 {
		t.Errorf("tags = %d, want 2 (lowercased, deduped)", tags)
	}
	var mappings int
	if err := s.db.QueryRow(`SELECT count(*) FROM link_tags`).Scan(&mappings); err != nil {
		t.Fatal(err)
	}
	if mappings != 2 {
		t.Errorf("link_tags = %d, want 2", mappings)
	}
	var names []string
	rows, err := s.db.Query(`SELECT name FROM tags ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		names = append(names, n)
	}
	if len(names) != 2 || names[0] != "web" || names[1] != "运维" {
		t.Errorf("tag names = %v, want [web 运维]", names)
	}
}

func TestForeignKeyCascade(t *testing.T) {
	s := openTemp(t)
	id, _, err := s.UpsertLink(model.Link{URL: "https://a.com", Scheme: "https", Host: "a.com"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddTags(id, []string{"运维"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`DELETE FROM links WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	var mappings int
	if err := s.db.QueryRow(`SELECT count(*) FROM link_tags`).Scan(&mappings); err != nil {
		t.Fatal(err)
	}
	if mappings != 0 {
		t.Errorf("link_tags after delete = %d, want 0 (cascade)", mappings)
	}
	var orphanTags int
	if err := s.db.QueryRow(`SELECT count(*) FROM tags`).Scan(&orphanTags); err != nil {
		t.Fatal(err)
	}
	if orphanTags != 0 {
		t.Errorf("orphan tags after delete = %d, want 0 (trigger cleanup)", orphanTags)
	}
}

func TestMkdirAll(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a", "b", "c", "btab.db")
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open with nested missing dirs: %v", err)
	}
	defer s.Close()
	var count int
	if err := s.db.QueryRow(`SELECT count(*) FROM links`).Scan(&count); err != nil {
		t.Fatal(err)
	}
}

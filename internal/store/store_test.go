package store

import (
	"database/sql"
	"path/filepath"
	"strconv"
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
	if want := strconv.Itoa(len(migrations)); version != want {
		t.Errorf("schema_version = %q, want %s", version, want)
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

// --- import semantics ---

// A repeated import updates in place: same row, new title/origin, and the
// usage counter is untouched (importing is not a visit).
func TestUpsertImportedOverwritesWithoutBump(t *testing.T) {
	s := openTemp(t)

	l := model.Link{URL: "https://a.com", RawURL: "https://a.com", Scheme: "https", Host: "a.com", Title: "旧", Origin: "import:chrome"}
	id1, ins, err := s.UpsertImported(l)
	if err != nil || !ins {
		t.Fatalf("first import: id=%d inserted=%v err=%v", id1, ins, err)
	}

	l.Title = "新"
	l.Origin = "import:edge"
	id2, ins, err := s.UpsertImported(l)
	if err != nil {
		t.Fatal(err)
	}
	if ins {
		t.Error("second import reported an insert, want update")
	}
	if id2 != id1 {
		t.Errorf("id changed %d → %d, want in-place update", id1, id2)
	}

	got, err := s.Get(id1)
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "新" || got.Origin != "import:edge" {
		t.Errorf("title/origin = %q/%q, want 新/import:edge", got.Title, got.Origin)
	}
	if got.SeenCount != 1 {
		t.Errorf("seen_count = %d, want 1 (import is not a visit)", got.SeenCount)
	}
}

// An empty imported title never wipes a title the user already has, and a
// manual link keeps its origin.
func TestUpsertImportedKeepsManualAndFillsTitle(t *testing.T) {
	s := openTemp(t)

	if _, _, err := s.UpsertLink(model.Link{URL: "https://m.com", Scheme: "https", Host: "m.com", Title: "", Origin: "manual"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.UpsertImported(model.Link{URL: "https://m.com", Scheme: "https", Host: "m.com", Title: "来自书签", Origin: "import:chrome"}); err != nil {
		t.Fatal(err)
	}
	links, err := s.List("", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 1 {
		t.Fatalf("links = %d, want 1", len(links))
	}
	if links[0].Title != "来自书签" {
		t.Errorf("title = %q, want the imported title to fill the blank", links[0].Title)
	}
	if links[0].Origin != "manual" {
		t.Errorf("origin = %q, want manual preserved", links[0].Origin)
	}
}

// SetTags replaces the whole tag set, leaving no stale mappings behind.
func TestSetTagsReplacesPreviousTags(t *testing.T) {
	s := openTemp(t)

	id, _, err := s.UpsertLink(model.Link{URL: "https://t.com", Scheme: "https", Host: "t.com"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddTags(id, []string{"旧一", "旧二"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTags(id, []string{"新"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Tags) != 1 || got.Tags[0] != "新" {
		t.Errorf("tags = %v, want [新]", got.Tags)
	}
	var orphans int
	if err := s.db.QueryRow(`SELECT count(*) FROM tags`).Scan(&orphans); err != nil {
		t.Fatal(err)
	}
	if orphans != 1 {
		t.Errorf("tags table has %d rows, want 1 (orphans cleaned)", orphans)
	}
}

// AIAnalyzedURLs is how import knows which links an LLM already described;
// hand-made tags must not hide a link from analysis.
func TestAIAnalyzedURLs(t *testing.T) {
	s := openTemp(t)

	tagged, _, err := s.UpsertLink(model.Link{URL: "https://tagged.com", Scheme: "https", Host: "tagged.com"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.TagAddAs(tagged, []string{"go"}, TagSourceAI); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkAIAnalyzed(tagged); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.UpsertLink(model.Link{URL: "https://bare.com", Scheme: "https", Host: "bare.com"}); err != nil {
		t.Fatal(err)
	}

	manual, _, err := s.UpsertLink(model.Link{URL: "https://manual.com", Scheme: "https", Host: "manual.com"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.TagAdd(manual, []string{"手工"}); err != nil {
		t.Fatal(err)
	}

	got, err := s.AIAnalyzedURLs()
	if err != nil {
		t.Fatal(err)
	}
	if !got["https://tagged.com"] {
		t.Error("tagged.com (marked analysed) should be reported")
	}
	if got["https://bare.com"] {
		t.Error("bare.com has no tags and must not be reported")
	}
	if got["https://manual.com"] {
		t.Error("manual.com only has hand-made tags and must stay analysable")
	}
}

// An existing version-1 database gains the tag source column; mappings of
// unknown provenance become "manual" so their links still get analysed.
func TestMigrateAddsTagSourceToExistingDB(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v1.db")
	raw, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		migration0001,
		`INSERT INTO links(url, scheme, host) VALUES ('https://old.com', 'https', 'old.com')`,
		`INSERT INTO tags(name) VALUES ('旧标签')`,
		`INSERT INTO link_tags(link_id, tag_id) SELECT 1, id FROM tags`,
	} {
		if _, err := raw.Exec(stmt); err != nil {
			t.Fatalf("seed v1 db: %v", err)
		}
	}
	raw.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open(v1 db): %v", err)
	}
	defer s.Close()

	var src, version string
	if err := s.db.QueryRow(`SELECT source FROM link_tags`).Scan(&src); err != nil {
		t.Fatal(err)
	}
	if src != "manual" {
		t.Errorf("migrated mapping source = %q, want manual", src)
	}
	if err := s.db.QueryRow(`SELECT value FROM meta WHERE key='schema_version'`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if want := strconv.Itoa(len(migrations)); version != want {
		t.Errorf("schema_version = %q, want %s after migration", version, want)
	}
	got, err := s.AIAnalyzedURLs()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("AIAnalyzedURLs = %v, want none (a v1 db has no analysis marker)", got)
	}
	// The migrated mapping stays manual, so a re-analysis will not delete it
	// but will add its own ai-sourced tags alongside.
	if list, err := s.TagList(1); err != nil || len(list) != 1 || list[0].Source != TagSourceManual {
		t.Fatalf("TagList = %v (err %v), want one manual tag", list, err)
	}
}

// Tag sources drive import skipping: AI tags are replaced on re-analysis,
// manual ones survive, and an overlap keeps the manual claim so a hand-made
// tag is never deleted by a later analysis.
func TestTagSourceSemantics(t *testing.T) {
	s := openTemp(t)
	id, _, err := s.UpsertLink(model.Link{URL: "https://x.com", Scheme: "https", Host: "x.com"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.TagAdd(id, []string{"手工"}); err != nil {
		t.Fatal(err)
	}
	if err := s.TagAddAs(id, []string{"ai旧", "手工"}, TagSourceAI); err != nil {
		t.Fatal(err)
	}
	var src0 string
	if err := s.MarkAIAnalyzed(id); err != nil {
		t.Fatal(err)
	}
	got, err := s.AIAnalyzedURLs()
	if err != nil {
		t.Fatal(err)
	}
	if !got["https://x.com"] {
		t.Error("analysed link should be reported")
	}
	if err := s.db.QueryRow(`SELECT source FROM link_tags lt JOIN tags t ON t.id = lt.tag_id
		WHERE lt.link_id = ? AND t.name = '手工'`, id).Scan(&src0); err != nil {
		t.Fatal(err)
	}
	if src0 != "manual" {
		t.Errorf("手工 source = %q, want manual (ai must not steal a manual tag)", src0)
	}

	// Re-analysis keeps the manual tag and refreshes AI tags.
	if err := s.ReplaceTagsAs(id, []string{"ai新"}, TagSourceAI); err != nil {
		t.Fatal(err)
	}
	tags, err := s.Tags(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(tags) != 2 || tags[0] != "ai新" || tags[1] != "手工" {
		t.Errorf("tags = %v, want [ai新 手工] (manual kept, ai refreshed)", tags)
	}

	// A manual re-add does not downgrade an AI mapping.
	if err := s.TagAdd(id, []string{"ai新"}); err != nil {
		t.Fatal(err)
	}
	var src string
	if err := s.db.QueryRow(`SELECT source FROM link_tags lt JOIN tags t ON t.id = lt.tag_id
		WHERE lt.link_id = ? AND t.name = 'ai新'`, id).Scan(&src); err != nil {
		t.Fatal(err)
	}
	if src != "ai" {
		t.Errorf("source = %q, want ai (manual re-add must not downgrade)", src)
	}
}

// TagList exposes provenance so `btab tag list` can mark AI tags.
func TestTagListReportsSource(t *testing.T) {
	s := openTemp(t)
	id, _, err := s.UpsertLink(model.Link{URL: "https://x.com", Scheme: "https", Host: "x.com"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.TagAddAs(id, []string{"ai甲"}, TagSourceAI); err != nil {
		t.Fatal(err)
	}
	if err := s.TagAdd(id, []string{"手工乙"}); err != nil {
		t.Fatal(err)
	}
	list, err := s.TagList(id)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]TagSource{}
	for _, ti := range list {
		got[ti.Name] = ti.Source
	}
	if got["ai甲"] != TagSourceAI || got["手工乙"] != TagSourceManual {
		t.Errorf("sources = %v, want ai甲=ai 手工乙=manual", got)
	}
	if names, _ := s.Tags(id); len(names) != 2 {
		t.Errorf("Tags() = %v, want both names", names)
	}
}

package cli

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"browser-tab/internal/model"
	"browser-tab/internal/store"
)

func TestSearchMatches(t *testing.T) {
	db := filepath.Join(t.TempDir(), "btab.db")
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	idA, _, err := st.UpsertLink(model.Link{URL: "https://alpha.example/path", Scheme: "https", Host: "alpha.example", Title: "运维手册"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddTags(idA, []string{"ops"}); err != nil {
		t.Fatal(err)
	}
	idB, _, err := st.UpsertLink(model.Link{URL: "https://beta.example.com/docs", Scheme: "https", Host: "beta.example.com", Title: "beta 文档"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddTags(idB, []string{"web"}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		query string
		want  string // URL substring that must appear
		not   string // URL substring that must NOT appear
	}{
		{"运维", "alpha.example", "beta.example"},   // title hit
		{"beta", "beta.example", "alpha.example"}, // url+title hit
		{"web", "beta.example", "alpha.example"},  // tag hit
		{"ops", "alpha.example", "beta.example"},  // tag hit
	}
	for _, tc := range cases {
		stdout, _, err := runCmdIO(t, "", "search", "--db", db, tc.query)
		if err != nil {
			t.Fatalf("search %q: %v", tc.query, err)
		}
		if !strings.Contains(stdout, tc.want) {
			t.Fatalf("search %q should hit %q, got: %q", tc.query, tc.want, stdout)
		}
		if strings.Contains(stdout, tc.not) {
			t.Fatalf("search %q should NOT hit %q, got: %q", tc.query, tc.not, stdout)
		}
	}
}

func TestSearchFreqFirst(t *testing.T) {
	db := filepath.Join(t.TempDir(), "btab.db")
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	idA, _, err := st.UpsertLink(model.Link{URL: "https://x.com/doc-a", Scheme: "https", Host: "x.com"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.UpsertLink(model.Link{URL: "https://x.com/doc-b", Scheme: "https", Host: "x.com"}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if err := st.BumpFreq(idA); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	stdout, _, err := runCmdIO(t, "", "search", "--db", db, "doc")
	if err != nil {
		t.Fatal(err)
	}
	if i := strings.Index(stdout, "doc-a"); i < 0 {
		t.Fatalf("doc-a missing: %q", stdout)
	} else if j := strings.Index(stdout, "doc-b"); j < 0 || j < i {
		t.Fatalf("search should rank the higher-freq link first, got: %q", stdout)
	}
}

func TestSearchEscapesLike(t *testing.T) {
	db := filepath.Join(t.TempDir(), "btab.db")
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"https://s.com/100%-off", "https://s.com/xx_yy", "https://s.com/plain"} {
		if _, _, err := st.UpsertLink(model.Link{URL: u, Scheme: "https", Host: "s.com"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	// "%" must match the literal percent, not act as a wildcard.
	stdout, _, err := runCmdIO(t, "", "search", "--db", db, "100%")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout, "100%-off") || strings.Contains(stdout, "xx_yy") || strings.Contains(stdout, "plain") {
		t.Fatalf("search 100%% should hit only the literal url, got: %q", stdout)
	}

	// "_" must match the literal underscore, not any single char.
	stdout2, _, err := runCmdIO(t, "", "search", "--db", db, "_")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout2, "xx_yy") || strings.Contains(stdout2, "100%-off") || strings.Contains(stdout2, "plain") {
		t.Fatalf("search _ should hit only the url with literal _, got: %q", stdout2)
	}
}

func TestSearchTagFilter(t *testing.T) {
	db := filepath.Join(t.TempDir(), "btab.db")
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	idA, _, err := st.UpsertLink(model.Link{URL: "https://alpha.example/path", Scheme: "https", Host: "alpha.example"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddTags(idA, []string{"ops"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.UpsertLink(model.Link{URL: "https://beta.example.com/docs", Scheme: "https", Host: "beta.example.com"}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	stdout, _, err := runCmdIO(t, "", "search", "--db", db, "", "--tag", "ops")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout, "alpha.example") || strings.Contains(stdout, "beta.example") {
		t.Fatalf("--tag filter should keep only ops links, got: %q", stdout)
	}
}

func TestOpenIncrementsFreq(t *testing.T) {
	db := filepath.Join(t.TempDir(), "btab.db")
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	id, _, err := st.UpsertLink(model.Link{URL: "https://a.com", Scheme: "https", Host: "a.com"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	var recorded []string
	prev := openURL
	openURL = func(u string) error { recorded = append(recorded, u); return nil }
	defer func() { openURL = prev }()

	stdout, _, err := runCmdIO(t, "", "open", "--db", db, "1")
	if err != nil {
		t.Fatal(err)
	}
	if len(recorded) != 1 || recorded[0] != "https://a.com" {
		t.Fatalf("browser hook should be called once with the url, got %v", recorded)
	}
	if !strings.Contains(stdout, "已打开") {
		t.Fatalf("open should confirm, got: %q", stdout)
	}

	st2, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	lw, err := st2.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if lw.Freq != 1 {
		t.Errorf("freq after open = %d, want 1", lw.Freq)
	}
	if lw.LastAccessedAt == "" {
		t.Error("last_accessed_at should be set after open")
	}
}

func TestOpenByQuery(t *testing.T) {
	db := filepath.Join(t.TempDir(), "btab.db")
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	idA, _, err := st.UpsertLink(model.Link{URL: "https://example.com/a", Scheme: "https", Host: "example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.UpsertLink(model.Link{URL: "https://example.org/b", Scheme: "https", Host: "example.org"}); err != nil {
		t.Fatal(err)
	}
	if err := st.BumpFreq(idA); err != nil { // make a.com the top hit
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	var recorded []string
	prev := openURL
	openURL = func(u string) error { recorded = append(recorded, u); return nil }
	defer func() { openURL = prev }()

	if _, _, err := runCmdIO(t, "", "open", "--db", db, "example"); err != nil {
		t.Fatalf("open by query should succeed, got %v", err)
	}
	if len(recorded) != 1 || recorded[0] != "https://example.com/a" {
		t.Fatalf("open by query should open the top match, got %v", recorded)
	}

	// unknown id → error
	if _, _, err := runCmdIO(t, "", "open", "--db", db, "999"); err == nil {
		t.Fatal("open of a missing id should error")
	}
}

func TestStats(t *testing.T) {
	db := filepath.Join(t.TempDir(), "btab.db")
	if _, _, err := runCmdIO(t, "", "add", "--db", db, "--tag", "ops", "https://a.com"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runCmdIO(t, "", "add", "--db", db, "https://b.com"); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	stats, err := st.Stats()
	if err != nil {
		t.Fatal(err)
	}
	if stats.Links != 2 || stats.Tags != 1 || stats.Extractions != 2 {
		t.Errorf("stats = %+v, want links=2 tags=1 extractions=2", stats)
	}
	if len(stats.Top) != 2 {
		t.Errorf("top = %d rows, want 2", len(stats.Top))
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	stdout, _, err := runCmdIO(t, "", "stats", "--db", db)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout, "链接 2 条") || !strings.Contains(stdout, "标签 1 个") || !strings.Contains(stdout, "提取记录 2 次") {
		t.Fatalf("stats output should reflect counts, got: %q", stdout)
	}
}

func TestSearchMultiTermFuzzy(t *testing.T) {
	db := filepath.Join(t.TempDir(), "btab.db")
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"http://asffsb.com", "https://example.com/xyz"} {
		if _, _, err := st.UpsertLink(model.Link{URL: u, Scheme: "https", Host: "placeholder"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	// "a b" must match asffsb.com (non-contiguous subsequence) and must
	// not match example.com/xyz (no 'b' anywhere).
	stdout, _, err := runCmdIO(t, "", "search", "--db", db, "a b")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout, "asffsb.com") || strings.Contains(stdout, "example.com") {
		t.Fatalf("search 'a b' should fuzzy-hit asffsb only, got: %q", stdout)
	}
}

func TestOpenByQueryFuzzyMultiTerm(t *testing.T) {
	db := filepath.Join(t.TempDir(), "btab.db")
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.UpsertLink(model.Link{URL: "http://asffsb.com", Scheme: "http", Host: "asffsb.com"}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	var recorded []string
	prev := openURL
	openURL = func(u string) error { recorded = append(recorded, u); return nil }
	defer func() { openURL = prev }()

	if _, _, err := runCmdIO(t, "", "open", "--db", db, "a b"); err != nil {
		t.Fatalf("open by multi-term fuzzy query should succeed, got %v", err)
	}
	if len(recorded) != 1 || recorded[0] != "http://asffsb.com" {
		t.Fatalf("open should fuzzy-hit asffsb, got %v", recorded)
	}
}

func TestSearchNoQueryNonTTY(t *testing.T) {
	db := filepath.Join(t.TempDir(), "btab.db")
	if _, _, err := runCmdIO(t, "", "search", "--db", db); err == nil {
		t.Fatal("search without a query and without a TTY should error")
	}
}

// TestSearchMultiTermArgs covers unquoted multi-term queries: `btab
// search a b` must AND the terms just like `btab search "a b"`.
func TestSearchMultiTermArgs(t *testing.T) {
	db := filepath.Join(t.TempDir(), "btab.db")
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range []model.Link{
		{URL: "https://alpha.example/doc", Scheme: "https", Host: "alpha.example"},
		{URL: "https://alpha.example/blog", Scheme: "https", Host: "alpha.example"},
		{URL: "https://beta.example/doc", Scheme: "https", Host: "beta.example"},
	} {
		if _, _, err := st.UpsertLink(l); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	stdout, _, err := runCmdIO(t, "", "search", "--db", db, "--json", "alpha", "doc")
	if err != nil {
		t.Fatalf("search with two args should succeed, got %v", err)
	}
	if !strings.Contains(stdout, "alpha.example/doc") {
		t.Fatalf("search 'alpha doc' should hit alpha.example/doc, got: %q", stdout)
	}
	for _, unwanted := range []string{"alpha.example/blog", "beta.example/doc"} {
		if strings.Contains(stdout, unwanted) {
			t.Fatalf("search 'alpha doc' must NOT hit %q, got: %q", unwanted, stdout)
		}
	}
}

// TestOpenMultiTermArgs covers `btab open a b` (terms passed as separate
// args, not one quoted string).
func TestOpenMultiTermArgs(t *testing.T) {
	db := filepath.Join(t.TempDir(), "btab.db")
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.UpsertLink(model.Link{URL: "https://asffsb.com", Scheme: "https", Host: "asffsb.com"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.UpsertLink(model.Link{URL: "https://example.com/xyz", Scheme: "https", Host: "example.com"}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	var recorded []string
	prev := openURL
	openURL = func(u string) error { recorded = append(recorded, u); return nil }
	defer func() { openURL = prev }()

	if _, _, err := runCmdIO(t, "", "open", "--db", db, "asf", "fbs"); err != nil {
		t.Fatalf("open with two args should succeed, got %v", err)
	}
	if len(recorded) != 1 || recorded[0] != "https://asffsb.com" {
		t.Fatalf("open 'asf fbs' should hit asffsb.com, got %v", recorded)
	}
}

// TestOpenNumericIdStillWorks guards that joining args did not break the
// id form of `btab open`.
func TestOpenNumericIdStillWorks(t *testing.T) {
	db := filepath.Join(t.TempDir(), "btab.db")
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	id, _, err := st.UpsertLink(model.Link{URL: "https://a.com", Scheme: "https", Host: "a.com"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	var recorded []string
	prev := openURL
	openURL = func(u string) error { recorded = append(recorded, u); return nil }
	defer func() { openURL = prev }()

	if _, _, err := runCmdIO(t, "", "open", "--db", db, strconv.FormatInt(id, 10)); err != nil {
		t.Fatalf("open by id should succeed, got %v", err)
	}
	if len(recorded) != 1 || recorded[0] != "https://a.com" {
		t.Fatalf("open by id should open https://a.com, got %v", recorded)
	}
}

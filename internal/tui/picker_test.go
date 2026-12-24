package tui

import (
	"fmt"
	"strings"
	"testing"

	"browser-tab/internal/model"

	tea "github.com/charmbracelet/bubbletea"
)

func TestFuzzyMatch(t *testing.T) {
	cands := []string{"nginx 日志", "go 手册", "运维 nginx"}
	got := FuzzyMatch("ngx", cands)
	if len(got) != 2 || got[0] != 0 || got[1] != 2 {
		t.Errorf("FuzzyMatch(%q) = %v, want [0 2]", "ngx", got)
	}
	// case-insensitive
	got2 := FuzzyMatch("NGX", cands)
	if len(got2) != 2 || got2[0] != 0 || got2[1] != 2 {
		t.Errorf("FuzzyMatch(%q) = %v, want [0 2]", "NGX", got2)
	}
	// no match → empty
	if got3 := FuzzyMatch("zzz", cands); len(got3) != 0 {
		t.Errorf("FuzzyMatch(%q) = %v, want empty", "zzz", got3)
	}
	// empty query → all in original order
	got4 := FuzzyMatch("", cands)
	if len(got4) != 3 || got4[0] != 0 || got4[1] != 1 || got4[2] != 2 {
		t.Errorf("FuzzyMatch(%q) = %v, want [0 1 2]", "", got4)
	}
}

func testLinks() []model.LinkWithTags {
	return []model.LinkWithTags{
		{Link: model.Link{ID: 1, URL: "https://archery.example/sqlquery", Title: "SQL 查询"}},
		{Link: model.Link{ID: 2, URL: "https://alpha.example/doc", Title: "alpha 文档"}},
		{Link: model.Link{ID: 3, URL: "https://beta.example/blog", Title: "beta 博客"}},
	}
}

// typeKeys feeds s one rune at a time, like a human typing.
func typeKeys(m pickModel, s string) pickModel {
	for _, r := range s {
		out, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		m = out.(pickModel)
	}
	return m
}

func TestPickLinks(t *testing.T) {
	prev := stdin
	stdin = strings.NewReader("ngx\r")
	defer func() { stdin = prev }()

	items := []model.LinkWithTags{
		{Link: model.Link{ID: 1, URL: "https://a.com/nginx-log", Title: "nginx 日志"}},
		{Link: model.Link{ID: 2, URL: "https://b.com/go", Title: "go 手册"}},
		{Link: model.Link{ID: 3, URL: "https://c.com/ops-nginx", Title: "运维 nginx"}},
	}
	got, err := PickLinks(items)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != 1 || !strings.Contains(got.URL, "nginx") {
		t.Errorf("PickLinks selected id=%d url=%q, want the top nginx link", got.ID, got.URL)
	}
}

// TestPickLinksMultiTermQuery guards the interactive filter: "alpha doc"
// must AND the terms, matching only the link that contains both.
func TestPickLinksMultiTermQuery(t *testing.T) {
	prev := stdin
	stdin = strings.NewReader("alpha doc\r")
	defer func() { stdin = prev }()

	got, err := PickLinks(testLinks())
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != 2 {
		t.Errorf("PickLinks(alpha doc) selected id=%d url=%q, want id 2", got.ID, got.URL)
	}
}

// TestPickViewShowsListNotPaginator guards the "•••" regression: every
// match must be rendered as its own row instead of a one-item page.
func TestPickViewShowsListNotPaginator(t *testing.T) {
	m := newPickModel(testLinks())
	out, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	view := out.(pickModel).View()

	for _, lw := range testLinks() {
		if !strings.Contains(view, lw.URL) {
			t.Errorf("view should list %q, got:\n%s", lw.URL, view)
		}
	}
	if strings.Contains(view, "•••") || strings.Contains(view, "•") {
		t.Errorf("view should not page through one item at a time, got:\n%s", view)
	}
	if !strings.Contains(view, "3 条匹配") {
		t.Errorf("hint should report 3 matches, got:\n%s", view)
	}
}

// TestPickViewMultiTermFilter covers the interactive multi-term filter:
// results are the AND of the whitespace-separated terms.
func TestPickViewMultiTermFilter(t *testing.T) {
	m := newPickModel(testLinks())
	out, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = typeKeys(out.(pickModel), "alpha doc")

	view := m.View()
	if !strings.Contains(view, "alpha.example/doc") {
		t.Errorf("view should keep the alpha doc link, got:\n%s", view)
	}
	if strings.Contains(view, "beta.example/blog") || strings.Contains(view, "archery.example") {
		t.Errorf("single-term-only links must be filtered out, got:\n%s", view)
	}
	if !strings.Contains(view, "1 条匹配") {
		t.Errorf("hint should report 1 match, got:\n%s", view)
	}
}

// TestPickViewScrolling checks that long result sets scroll instead of
// paging, and that the window follows the cursor.
func TestPickViewScrolling(t *testing.T) {
	items := make([]model.LinkWithTags, 30)
	for i := range items {
		n := i + 1
		items[i] = model.LinkWithTags{Link: model.Link{
			ID:    int64(n),
			URL:   fmt.Sprintf("https://site%02d.example.com", n),
			Title: fmt.Sprintf("链接 %02d", n),
		}}
	}
	m := newPickModel(items)
	out, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = out.(pickModel)

	rows := m.visibleRows()
	if rows != pickMaxVisible {
		t.Fatalf("visibleRows = %d, want %d", rows, pickMaxVisible)
	}
	first := m.View()
	if !strings.Contains(first, "链接 01") {
		t.Errorf("first page should start at link 01, got:\n%s", first)
	}
	if strings.Contains(first, fmt.Sprintf("链接 %02d", rows+1)) {
		t.Errorf("first page should not show row %d, got:\n%s", rows+1, first)
	}

	// "j" is a filter character (not a cursor key), so only End/arrows
	// move: typing 'q' or 'j' must stay searchable.
	typed := typeKeys(newPickModel(items), "q")
	if !strings.Contains(typed.ti.Value(), "q") || !strings.Contains(m.View(), "链接 01") {
		t.Fatalf("typing q should go to the filter, got ti=%q", typed.ti.Value())
	}

	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnd})
	m = next.(pickModel)

	last := m.View()
	if !strings.Contains(last, "链接 30") {
		t.Errorf("End should scroll to the last link, got:\n%s", last)
	}
	if strings.Contains(last, "链接 01 ") {
		t.Errorf("scrolled view should hide the first rows, got:\n%s", last)
	}
	if !strings.Contains(last, "30 条匹配") {
		t.Errorf("hint should report 30 matches, got:\n%s", last)
	}
}

// Literal hits must outrank scattered ones: from a real report, searching
// "501" put a link whose URL merely contained 3…2…5…0…0 first and the actual
// "501" second.
func TestRankLinksLiteralBeatsScatteredMatch(t *testing.T) {
	// "501" appears only as separate characters here (50 … 1).
	scattered := model.LinkWithTags{Link: model.Link{
		URL:   "http://10.3.16.248:32500/ui#/debug?agentId=acme-sales-1",
		Title: "acme-sales-assistant debug dev",
	}}
	literal := model.LinkWithTags{Link: model.Link{
		URL:   "http://10.3.16.248:32501/order/501/detail",
		Title: "订单 501 详情",
	}}
	got := RankedLinks("501", []model.LinkWithTags{scattered, literal})
	if len(got) != 2 {
		t.Fatalf("both links should match (fuzzy keeps the subsequence case), got %d", len(got))
	}
	if got[0].URL != literal.URL {
		t.Fatalf("literal 501 should rank first, got %q", got[0].URL)
	}
}

func TestRankLinksPrefersTagHit(t *testing.T) {
	tagged := model.LinkWithTags{
		Link: model.Link{URL: "https://example.com/a", Title: "示例"},
		Tags: []string{"go"},
	}
	inText := model.LinkWithTags{Link: model.Link{
		URL:   "https://go.dev/doc",
		Title: "go 官方文档",
	}}
	got := RankedLinks("go", []model.LinkWithTags{inText, tagged})
	if got[0].URL != tagged.URL {
		t.Fatalf("exact tag should win, got %q", got[0].URL)
	}
}

func TestRankLinksPrefersTokenStart(t *testing.T) {
	pathStart := model.LinkWithTags{Link: model.Link{URL: "https://h.example/ui#/debug"}}
	midWord := model.LinkWithTags{Link: model.Link{URL: "https://h.example/guide"}}
	got := RankedLinks("ui", []model.LinkWithTags{midWord, pathStart})
	if got[0].URL != pathStart.URL {
		t.Fatalf("token-start hit should win, got %q", got[0].URL)
	}
}

func TestRankLinksMultiTermStillRequiresAllTerms(t *testing.T) {
	a := model.LinkWithTags{Link: model.Link{URL: "https://h.example/501/a"}, Tags: []string{"agent"}}
	b := model.LinkWithTags{Link: model.Link{URL: "https://h.example/501/b"}}
	got := RankedLinks("501 agent", []model.LinkWithTags{b, a})
	if len(got) != 1 || got[0].URL != a.URL {
		t.Fatalf("only the link with both terms should match, got %#v", got)
	}
}

func TestLiteralDetailRewardsBoundaries(t *testing.T) {
	start := literalDetail("ui/debug", 0)
	boundary := literalDetail("x-ui/debug", 2)
	buried := literalDetail("guidance", 2)
	if !(start > boundary && boundary > buried) {
		t.Fatalf("start=%d boundary=%d buried=%d", start, boundary, buried)
	}
}

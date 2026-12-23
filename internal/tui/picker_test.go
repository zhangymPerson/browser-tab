package tui

import (
	"strings"
	"testing"

	"browser-tab/internal/model"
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

package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// flexURLTitleTags mirrors the flexible columns used by list/search.
var flexURLTitleTags = []tableFlex{{col: 1, weight: 4}, {col: 2, weight: 3}, {col: 3, weight: 2}}

// The list/search table must render exactly one terminal line per link,
// even when a title carries newlines or tabs.
func TestWriteTableOneLinePerRow(t *testing.T) {
	var buf bytes.Buffer
	rows := [][]string{
		{"1", "https://a.com", "多行\n标题\t带制表符", "go", "2", "3", "-"},
		{"2", "https://b.com", "", "", "0", "0", "-"},
	}
	if err := writeTable(&buf, []string{"ID", "URL", "TITLE", "TAGS", "FREQ", "SEEN", "LAST"}, rows, flexURLTitleTags, 100); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("got %d lines, want 3 (header + 2 rows):\n%s", len(lines), buf.String())
	}
	if strings.Contains(buf.String(), "\n标题") {
		t.Errorf("title newline not flattened:\n%s", buf.String())
	}
}

// A long URL is cut with an ellipsis so the row never exceeds the width.
func TestWriteTableTruncatesLongURL(t *testing.T) {
	longURL := "https://example.com/" + strings.Repeat("segment/", 30)
	var buf bytes.Buffer
	rows := [][]string{{"7", longURL, "一个很长的标题" + strings.Repeat("很长的", 20), "go,docs", "1", "1", "-"}}
	const width = 80
	if err := writeTable(&buf, []string{"ID", "URL", "TITLE", "TAGS", "FREQ", "SEEN", "LAST_ACCESSED"}, rows, flexURLTitleTags, width); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("got %d lines, want 2:\n%s", len(lines), buf.String())
	}
	for _, ln := range lines {
		if w := ansi.StringWidth(ln); w > width {
			t.Errorf("line is %d cells wide, want <= %d: %q", w, width, ln)
		}
	}
	if !strings.Contains(lines[1], "…") {
		t.Errorf("long URL should be truncated with an ellipsis: %q", lines[1])
	}
	if strings.Contains(lines[1], longURL) {
		t.Errorf("URL was not truncated: %q", lines[1])
	}
}

// Non-terminal writers keep full values so scripting stays lossless.
func TestWriteTableWidthZeroKeepsFullValue(t *testing.T) {
	longURL := "https://example.com/" + strings.Repeat("x", 200)
	var buf bytes.Buffer
	rows := [][]string{{"1", longURL, "t", "", "0", "0", "-"}}
	if err := writeTable(&buf, []string{"ID", "URL", "TITLE", "TAGS", "FREQ", "SEEN", "LAST"}, rows, flexURLTitleTags, 0); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), longURL) {
		t.Errorf("width 0 must not truncate:\n%s", buf.String())
	}
}

// outputWidth only reports a width for real terminals.
func TestOutputWidthNonTerminalIsZero(t *testing.T) {
	var buf bytes.Buffer
	if got := outputWidth(&buf); got != 0 {
		t.Errorf("outputWidth(buffer) = %d, want 0", got)
	}
}

func TestFlattenCell(t *testing.T) {
	cases := map[string]string{
		"plain":          "plain",
		"a\r\nb":         "a b",
		"a\nb":           "a b",
		"a\tb":           "a b",
		"  spaced\n":     "spaced",
		"line1\nline2\r": "line1 line2",
	}
	for in, want := range cases {
		if got := flattenCell(in); got != want {
			t.Errorf("flattenCell(%q) = %q, want %q", in, got, want)
		}
	}
}

// Wide (CJK) characters must not shift the columns that follow them.
func TestWriteTableCJKColumnsAlign(t *testing.T) {
	var buf bytes.Buffer
	rows := [][]string{
		{"1", "https://a.com", "中文标题测试特别长的一个标题", "中文标签", "5", "6", "-"},
		{"2", "https://b.com", "", "", "0", "0", "-"},
	}
	if err := writeTable(&buf, []string{"ID", "URL", "TITLE", "TAGS", "FREQ", "SEEN", "LAST_ACCESSED"}, rows, flexURLTitleTags, 120); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("got %d lines, want 3:\n%s", len(lines), buf.String())
	}
	wantCol := -1
	for i, ln := range lines {
		freq := []string{"FREQ", "5", "0"}[i]
		col := displayColumnOf(ln, freq)
		if col < 0 {
			t.Fatalf("line %d has no %q cell: %q", i, freq, ln)
		}
		if wantCol < 0 {
			wantCol = col
			continue
		}
		if col != wantCol {
			t.Errorf("line %d: %q starts at display column %d, want %d: %q", i, freq, col, wantCol, ln)
		}
	}
}

// displayColumnOf returns the display width of ln before the first
// standalone occurrence of token, or -1.
func displayColumnOf(ln, token string) int {
	runes := []rune(ln)
	for j := 0; j < len(runes); j++ {
		rest := string(runes[j:])
		if strings.HasPrefix(rest, token) && strings.HasPrefix(rest[len(token):], strings.Repeat(" ", tableColPad)) {
			return ansi.StringWidth(string(runes[:j]))
		}
	}
	return -1
}

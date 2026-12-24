package tui

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"browser-tab/internal/model"

	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// quietOutput keeps bubbletea rendering out of go test's stdout.
func quietOutput(t *testing.T) {
	t.Helper()
	prev := stdout
	t.Cleanup(func() { stdout = prev })
	stdout = io.Discard
}

func TestPromptSingleLine(t *testing.T) {
	quietOutput(t)
	prev := stdin
	// a real terminal sends \r for Enter; bubbletea decodes 0x0a as ctrl+j.
	stdin = strings.NewReader("https://a.com\r")
	defer func() { stdin = prev }()

	got, err := PromptSingleLine("粘贴一个链接")
	if err != nil {
		t.Fatal(err)
	}
	if got != "https://a.com" {
		t.Errorf("PromptSingleLine = %q, want %q", got, "https://a.com")
	}
}

func TestPromptMultiline(t *testing.T) {
	quietOutput(t)
	prev := stdin
	// type the first line, Enter (\r) inserts a newline, type the second
	// line, then ctrl+d (0x04) confirms without an extra trailing newline.
	stdin = strings.NewReader("https://a.com\rhttps://b.com\x04")
	defer func() { stdin = prev }()

	got, err := PromptMultiline("粘贴文本，Ctrl+D 确认")
	if err != nil {
		t.Fatal(err)
	}
	if got != "https://a.com\nhttps://b.com" {
		t.Errorf("PromptMultiline = %q, want %q", got, "https://a.com\nhttps://b.com")
	}
}

func TestPromptSingleLineShowsConfirmHint(t *testing.T) {
	prevOut := stdout
	t.Cleanup(func() { stdout = prevOut })
	var buf bytes.Buffer
	stdout = &buf

	prev := stdin
	stdin = strings.NewReader("https://a.com\r")
	defer func() { stdin = prev }()

	if _, err := PromptSingleLine("粘贴一个链接"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "回车确认") {
		t.Errorf("rendered output should show a confirm hint, got: %q", buf.String())
	}
}

func TestPromptMultilineShowsConfirmHint(t *testing.T) {
	prevOut := stdout
	t.Cleanup(func() { stdout = prevOut })
	var buf bytes.Buffer
	stdout = &buf

	prev := stdin
	stdin = strings.NewReader("https://a.com\rhttps://b.com\x04")
	defer func() { stdin = prev }()

	if _, err := PromptMultiline("粘贴文本，Ctrl+D 确认"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "Ctrl+D 确认") || !strings.Contains(buf.String(), "Esc 取消") {
		t.Errorf("rendered output should show confirm/cancel hints, got: %q", buf.String())
	}
}

func TestRankLinksMultiTermFuzzy(t *testing.T) {
	// "a b" must match http://asffsb.com (a and b as a non-contiguous
	// subsequence, fzf-style) and must not require consecutive chars.
	links := []model.LinkWithTags{
		{Link: model.Link{URL: "https://example.com/xyz"}},
		{Link: model.Link{URL: "http://asffsb.com"}},
	}
	ranked := RankLinks("a b", links)
	if len(ranked) != 1 || ranked[0].Link.URL != "http://asffsb.com" {
		t.Fatalf("RankLinks(a b) = %+v, want only asffsb", ranked)
	}
}

func TestRankLinksStableTiebreakAndScore(t *testing.T) {
	// Equal scores must keep the input order (which is freq-first from
	// the store), and scores must be positive for matches.
	links := []model.LinkWithTags{
		{Link: model.Link{URL: "https://x.com/doc-a"}},
		{Link: model.Link{URL: "https://x.com/doc-b"}},
		{Link: model.Link{URL: "https://other.com/nothing"}},
	}
	ranked := RankLinks("doc", links)
	if len(ranked) != 2 {
		t.Fatalf("want 2 matches, got %+v", ranked)
	}
	if ranked[0].Link.URL != "https://x.com/doc-a" || ranked[1].Link.URL != "https://x.com/doc-b" {
		t.Fatalf("stable tiebreak should keep original order, got %+v", ranked)
	}
	if ranked[0].Score <= 0 || ranked[1].Score <= 0 {
		t.Fatalf("match scores should be positive, got %+v", ranked)
	}
}

func TestInputSizingFollowsTerminal(t *testing.T) {
	cases := []struct {
		name  string
		w, h  int
		wantW int
		wantH int
	}{
		{"typical 120x40", 120, 40, 119, 20}, // height capped at inputMaxHeight
		{"small 40x10", 40, 10, 39, 7},
		{"tiny clamps", 10, 3, inputMinWidth, inputMinHeight},
		{"unknown size falls back", 0, 0, inputFallbackWidth - 1, inputMaxHeight},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := inputWidth(c.w); got != c.wantW {
				t.Errorf("inputWidth(%d) = %d, want %d", c.w, got, c.wantW)
			}
			if got := textareaHeight(c.h); got != c.wantH {
				t.Errorf("textareaHeight(%d) = %d, want %d", c.h, got, c.wantH)
			}
		})
	}
}

// The editor must follow tea.WindowSizeMsg instead of keeping bubbles'
// zero width, which rendered an unusably narrow input.
func TestMultilineResizesWithWindow(t *testing.T) {
	ta := textarea.New()
	ta.SetValue("one\ntwo")
	m := multilineModel{ta: ta}
	next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	got := next.(multilineModel)
	if got.ta.Width() == 0 {
		t.Fatal("textarea width still 0 after WindowSizeMsg")
	}
	if w := got.ta.Width(); w > inputWidth(120) {
		t.Errorf("textarea width %d exceeds terminal width", w)
	}
	if got.maxHeight != textareaHeight(40) {
		t.Errorf("maxHeight = %d, want %d", got.maxHeight, textareaHeight(40))
	}
	// Two typed lines → three rows (caret line included), not the 20 row cap.
	if h := got.ta.Height(); h != 3 {
		t.Errorf("textarea height = %d, want 3", h)
	}
}

// The editor grows with content and is capped by the terminal height.
func TestDesiredTextareaHeight(t *testing.T) {
	ta := textarea.New()
	cases := []struct {
		value string
		maxH  int
		want  int
	}{
		{"", 20, inputMinHeight},
		{"one", 20, inputMinHeight},
		{"1\n2\n3", 20, 4},
		{"1\n2\n3\n4\n5\n6", 20, 7},
		{"1\n2\n3\n4\n5\n6", 4, 4}, // capped by the terminal
		{"1\n2\n3", inputMinHeight, inputMinHeight},
	}
	for _, c := range cases {
		ta.SetValue(c.value)
		if got := desiredTextareaHeight(ta, c.maxH); got != c.want {
			t.Errorf("desiredTextareaHeight(%q, %d) = %d, want %d", c.value, c.maxH, got, c.want)
		}
	}
}

// A long unbroken URL must soft-wrap inside the editor rather than being
// clipped or overflowing the terminal.
func TestMultilineWrapsLongURL(t *testing.T) {
	ta := textarea.New()
	ta.ShowLineNumbers = false
	width := 40
	ta.SetWidth(width)
	ta.SetHeight(6)
	ta.SetValue("https://example.com/" + strings.Repeat("segment/", 20))
	ta.Focus()

	lines := strings.Split(ansi.Strip(ta.View()), "\n")
	longest := 0
	for _, l := range lines {
		if w := ansi.StringWidth(l); w > longest {
			longest = w
		}
	}
	if longest > width {
		t.Fatalf("rendered line width %d exceeds editor width %d", longest, width)
	}
	if !strings.Contains(ansi.Strip(ta.View()), "example.com") {
		t.Fatal("URL content missing from the rendered editor")
	}
}

// Esc only cancels prompts that opted in (btab alter); `btab add` keeps
// ignoring it so a stray Esc never discards typed text.
func TestSingleLineModelEscCancel(t *testing.T) {
	newModel := func(cancelable bool) singleLineModel {
		ti := textinput.New()
		ti.Focus()
		return singleLineModel{ti: ti, cancelable: cancelable}
	}
	esc := tea.KeyMsg{Type: tea.KeyEsc}

	ok, _ := newModel(true).Update(esc)
	if got := ok.(singleLineModel); !got.canceled || !got.done {
		t.Fatalf("cancelable prompt should cancel on Esc, got %+v", got)
	}
	if !strings.Contains(newModel(true).View(), "Esc 取消") {
		t.Error("cancelable prompt should advertise Esc")
	}
	if strings.Contains(newModel(false).View(), "Esc 取消") {
		t.Error("plain prompt should not advertise Esc")
	}
	plain, _ := newModel(false).Update(esc)
	if got := plain.(singleLineModel); got.done || got.canceled {
		t.Fatalf("plain prompt must ignore Esc, got %+v", got)
	}
	enter, _ := newModel(true).Update(tea.KeyMsg{Type: tea.KeyEnter})
	if got := enter.(singleLineModel); !got.done || got.canceled {
		t.Fatalf("Enter should confirm, not cancel: %+v", got)
	}
}

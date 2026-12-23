package tui

import (
	"strings"
	"testing"
)

func TestPromptSingleLine(t *testing.T) {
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

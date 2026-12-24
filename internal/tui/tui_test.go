package tui

import (
	"bytes"
	"io"
	"strings"
	"testing"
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

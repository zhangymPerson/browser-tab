// Package tui provides gum-style interactive input and (in Task 9)
// fuzzy selection, built on the charmbracelet stack. It only collects
// input / returns choices; business logic stays in the CLI layer.
package tui

import (
	"errors"
	"io"
	"os"
	"strings"

	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"golang.org/x/term"
)

// stdin is overridable so tests can inject scripted key input.
var stdin io.Reader = os.Stdin

// stdout is overridable so tests can capture or silence the rendered UI.
// Output must not be discarded: users need to see what they type and how
// to finish (Enter / Ctrl+D / Esc).
var stdout io.Writer = os.Stdout

// IsInteractive reports whether stdin is a terminal (a human at a
// keyboard, not a pipe or a file).
func IsInteractive() bool {
	return term.IsTerminal(int(os.Stdin.Fd()))
}

// --- terminal geometry for the input widgets ---

const (
	// inputFallbackWidth/Height are used when the terminal size cannot be
	// queried (pipes, tests, `tea.WithOutput` redirected to a buffer). The
	// real size is applied from tea.WindowSizeMsg as soon as it arrives.
	inputFallbackWidth  = 80
	inputFallbackHeight = 24
	// multilineChrome is how many lines the multiline view draws outside
	// the textarea: one blank spacer plus the hint line.
	multilineChrome = 3
	// inputMinWidth/Height keep the widget usable on tiny terminals.
	inputMinWidth  = 20
	inputMinHeight = 3
	// inputMaxHeight stops the editor from swallowing a tall terminal;
	// textarea scrolls internally once the content exceeds it.
	inputMaxHeight = 20
)

// termSize reports the terminal size, falling back to a default when the
// output is not a TTY.
func termSize() (w, h int) {
	if f, ok := stdout.(*os.File); ok {
		if fw, fh, err := term.GetSize(int(f.Fd())); err == nil && fw > 0 && fh > 0 {
			return fw, fh
		}
	}
	return inputFallbackWidth, inputFallbackHeight
}

// inputWidth is the widget width for a terminal w columns wide. One column
// is kept spare so a soft-wrapped line cannot trigger terminal autowrap.
func inputWidth(w int) int {
	if w <= 0 {
		w = inputFallbackWidth
	}
	return max(inputMinWidth, w-1)
}

// textareaHeight is the maximum editable height for a terminal h rows tall.
func textareaHeight(h int) int {
	if h <= 0 {
		h = inputFallbackHeight
	}
	return max(inputMinHeight, min(h-multilineChrome, inputMaxHeight))
}

// desiredTextareaHeight grows the editor with its content (one spare line
// so the caret always has a row to sit on) up to maxH.
func desiredTextareaHeight(ta textarea.Model, maxH int) int {
	lines := strings.Count(ta.Value(), "\n") + 1
	return max(inputMinHeight, min(maxH, lines+1))
}

// --- single-line input (gum input style) ---

type singleLineModel struct {
	ti   textinput.Model
	done bool
	// canceled is set when the user pressed Esc on a cancelable prompt, so
	// callers can tell "confirmed with this text" from "gave up".
	canceled bool
	// cancelable enables Esc; `btab add` keeps the old behaviour where Esc
	// is just ignored (the text is what gets submitted).
	cancelable bool
}

func (m singleLineModel) Init() tea.Cmd {
	return textinput.Blink
}

func (m singleLineModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.ti.Width = inputWidth(msg.Width)
		return m, nil
	case tea.KeyMsg:
		switch msg.String() {
		case "enter":
			m.done = true
			return m, tea.Quit
		case "esc":
			if m.cancelable {
				m.canceled = true
				m.done = true
				return m, tea.Quit
			}
		case "ctrl+c":
			return m, tea.Quit
		}
	}
	var cmd tea.Cmd
	m.ti, cmd = m.ti.Update(msg)
	return m, cmd
}

func (m singleLineModel) View() string {
	if m.cancelable {
		return m.ti.View() + "\n\n回车确认 · Esc 取消"
	}
	return m.ti.View() + "\n\n回车确认"
}

// ErrCanceled reports that the user aborted an interactive prompt (Esc).
var ErrCanceled = errors.New("已取消")

// PromptSingleLine collects one line of text (Enter confirms). For
// `btab add --input`, gum input style.
func PromptSingleLine(title string) (string, error) {
	return promptLine(title, "", false)
}

// PromptSingleLineValue collects one line of text prefilled with initial,
// so the user refines an existing value instead of retyping it. Esc cancels
// (ErrCanceled), Enter confirms — used by `btab alter`.
func PromptSingleLineValue(title, initial string) (string, error) {
	return promptLine(title, initial, true)
}

func promptLine(title, initial string, cancelable bool) (string, error) {
	ti := textinput.New()
	ti.Placeholder = title
	ti.CharLimit = 0
	if initial != "" {
		ti.SetValue(initial)
		ti.CursorEnd()
	}
	w, _ := termSize()
	ti.Width = inputWidth(w)
	ti.Focus()
	p := tea.NewProgram(singleLineModel{ti: ti, cancelable: cancelable}, tea.WithInput(stdin), tea.WithOutput(stdout))
	m, err := p.Run()
	if err != nil {
		return "", err
	}
	final := m.(singleLineModel)
	if final.canceled {
		return "", ErrCanceled
	}
	return final.ti.Value(), nil
}

// --- multiline input (gum write style) ---

type multilineModel struct {
	ta   textarea.Model
	done bool
	// maxHeight is the tallest the editor may get for the current
	// terminal; it grows with the content up to this.
	maxHeight int
}

func (m multilineModel) Init() tea.Cmd {
	return textarea.Blink
}

func (m multilineModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		// Follow the terminal: a wide window means long pasted URLs stay
		// on one line, and a narrow one soft-wraps them instead of
		// clipping (textarea hard-wraps words wider than its width).
		m.ta.SetWidth(inputWidth(msg.Width))
		m.maxHeight = textareaHeight(msg.Height)
		m.ta.SetHeight(desiredTextareaHeight(m.ta, m.maxHeight))
		return m, nil
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+d", "esc":
			m.done = true
			return m, tea.Quit
		case "ctrl+c":
			return m, tea.Quit
		}
	}
	var cmd tea.Cmd
	m.ta, cmd = m.ta.Update(msg)
	m.ta.SetHeight(desiredTextareaHeight(m.ta, m.maxHeight))
	return m, cmd
}

func (m multilineModel) View() string {
	return m.ta.View() + "\n\nCtrl+D 确认 · Esc 取消"
}

// PromptMultiline collects free-form text (Ctrl+D or Esc confirms).
// For `btab add` without --input, gum write style.
func PromptMultiline(title string) (string, error) {
	ta := textarea.New()
	ta.Placeholder = title
	ta.ShowLineNumbers = false
	ta.CharLimit = 0
	w, h := termSize()
	ta.SetWidth(inputWidth(w))
	maxHeight := textareaHeight(h)
	ta.SetHeight(desiredTextareaHeight(ta, maxHeight))
	ta.Focus()
	p := tea.NewProgram(multilineModel{ta: ta, maxHeight: maxHeight}, tea.WithInput(stdin), tea.WithOutput(stdout))
	m, err := p.Run()
	if err != nil {
		return "", err
	}
	return m.(multilineModel).ta.Value(), nil
}

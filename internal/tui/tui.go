// Package tui provides gum-style interactive input and (in Task 9)
// fuzzy selection, built on the charmbracelet stack. It only collects
// input / returns choices; business logic stays in the CLI layer.
package tui

import (
	"io"
	"os"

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

// --- single-line input (gum input style) ---

type singleLineModel struct {
	ti   textinput.Model
	done bool
}

func (m singleLineModel) Init() tea.Cmd {
	return textinput.Blink
}

func (m singleLineModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "enter":
			m.done = true
			return m, tea.Quit
		case "ctrl+c":
			return m, tea.Quit
		}
	}
	var cmd tea.Cmd
	m.ti, cmd = m.ti.Update(msg)
	return m, cmd
}

func (m singleLineModel) View() string {
	return m.ti.View() + "\n\n回车确认"
}

// PromptSingleLine collects one line of text (Enter confirms). For
// `btab add --input`, gum input style.
func PromptSingleLine(title string) (string, error) {
	ti := textinput.New()
	ti.Placeholder = title
	ti.CharLimit = 0
	ti.Focus()
	p := tea.NewProgram(singleLineModel{ti: ti}, tea.WithInput(stdin), tea.WithOutput(stdout))
	m, err := p.Run()
	if err != nil {
		return "", err
	}
	return m.(singleLineModel).ti.Value(), nil
}

// --- multiline input (gum write style) ---

type multilineModel struct {
	ta   textarea.Model
	done bool
}

func (m multilineModel) Init() tea.Cmd {
	return textarea.Blink
}

func (m multilineModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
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
	ta.SetHeight(10)
	ta.Focus()
	p := tea.NewProgram(multilineModel{ta: ta}, tea.WithInput(stdin), tea.WithOutput(stdout))
	m, err := p.Run()
	if err != nil {
		return "", err
	}
	return m.(multilineModel).ta.Value(), nil
}

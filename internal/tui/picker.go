package tui

import (
	"errors"
	"io"
	"strings"

	"browser-tab/internal/model"

	"github.com/charmbracelet/bubbles/list"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/sahilm/fuzzy"
)

// FuzzyMatch returns the indices of candidates matching query as a
// fuzzy, case-insensitive subsequence, ordered by relevance (best first).
// An empty query returns every index in original order.
func FuzzyMatch(query string, candidates []string) []int {
	if query == "" {
		out := make([]int, len(candidates))
		for i := range candidates {
			out[i] = i
		}
		return out
	}
	matches := fuzzy.Find(query, candidates)
	out := make([]int, len(matches))
	for i, m := range matches {
		out[i] = m.Index
	}
	return out
}

// linkItem adapts a link for bubbles list.
type linkItem struct {
	title, desc string
	lw          model.LinkWithTags
}

func (i linkItem) Title() string       { return i.title }
func (i linkItem) Description() string { return i.desc }
func (i linkItem) FilterValue() string { return i.lw.URL }

func linkTitle(lw model.LinkWithTags) string {
	if lw.Title != "" {
		return lw.Title + "  " + lw.URL
	}
	return lw.URL
}

// --- picker model: filter textinput on top, results list below ---

type pickModel struct {
	items     []model.LinkWithTags
	urls      []string
	ti        textinput.Model
	list      list.Model
	selected  model.LinkWithTags
	done      bool
	cancelled bool
}

func newPickModel(items []model.LinkWithTags) pickModel {
	ti := textinput.New()
	ti.Placeholder = "输入过滤词，↑↓ 选择，回车确认"
	ti.CharLimit = 0
	ti.Focus()
	urls := make([]string, len(items))
	for i, it := range items {
		urls[i] = it.URL
	}
	l := buildList(items, urls, "")
	l.SetShowStatusBar(false)
	l.SetShowTitle(false)
	l.SetFilteringEnabled(false) // we drive filtering via FuzzyMatch
	return pickModel{items: items, urls: urls, ti: ti, list: l}
}

func buildList(items []model.LinkWithTags, urls []string, query string) list.Model {
	idx := FuzzyMatch(query, urls)
	lis := make([]list.Item, 0, len(idx))
	for _, i := range idx {
		it := items[i]
		lis = append(lis, linkItem{title: linkTitle(it), desc: strings.Join(it.Tags, ", "), lw: it})
	}
	h := len(lis)
	if h > 10 {
		h = 10
	}
	if h < 1 {
		h = 1
	}
	return list.New(lis, list.NewDefaultDelegate(), 80, h)
}

func (m pickModel) Init() tea.Cmd { return textinput.Blink }

func (m pickModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "enter":
			if si := m.list.SelectedItem(); si != nil {
				m.selected = si.(linkItem).lw
			}
			m.done = true
			return m, tea.Quit
		case "esc", "ctrl+c":
			m.cancelled = true
			return m, tea.Quit
		}
	}

	// textinput consumes typing; on every change rebuild the filtered list,
	// preserving the cursor position.
	cursor := m.list.Index()
	var cmds []tea.Cmd
	var cmd tea.Cmd
	m.ti, cmd = m.ti.Update(msg)
	if cmd != nil {
		cmds = append(cmds, cmd)
	}
	m.list = buildList(m.items, m.urls, m.ti.Value())
	if n := len(m.list.Items()); n > 0 && cursor > n-1 {
		cursor = n - 1
	}
	m.list.Select(cursor)
	var lcmd tea.Cmd
	m.list, lcmd = m.list.Update(msg)
	if lcmd != nil {
		cmds = append(cmds, lcmd)
	}
	return m, tea.Batch(cmds...)
}

func (m pickModel) View() string {
	return m.ti.View() + "\n" + m.list.View()
}

// PickLinks presents items in a filterable list (gum filter style) and
// returns the user's selection. Cancel (esc/ctrl+c) or an empty match
// on Enter is an error.
func PickLinks(items []model.LinkWithTags) (model.LinkWithTags, error) {
	if len(items) == 0 {
		return model.LinkWithTags{}, errors.New("没有可选择的链接")
	}
	p := tea.NewProgram(newPickModel(items), tea.WithInput(stdin), tea.WithOutput(io.Discard))
	m, err := p.Run()
	if err != nil {
		return model.LinkWithTags{}, err
	}
	pm := m.(pickModel)
	if pm.cancelled {
		return model.LinkWithTags{}, errors.New("已取消")
	}
	if pm.selected.ID == 0 {
		return model.LinkWithTags{}, errors.New("没有匹配的链接")
	}
	return pm.selected, nil
}

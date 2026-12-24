package tui

import (
	"errors"
	"sort"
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

// RankedLink pairs a link with its fuzzy match score (empty query yields
// Score 0 for every link).
type RankedLink struct {
	Link  model.LinkWithTags
	Score int
}

// linkHaystack builds the searchable text for a link: url, title, host
// and tags joined with spaces, so a query term may match across fields
// (fzf-style multi-field search).
func linkHaystack(lw model.LinkWithTags) string {
	s := lw.URL + " " + lw.Title
	if lw.Host != "" {
		s += " " + lw.Host
	}
	if len(lw.Tags) > 0 {
		s += " " + strings.Join(lw.Tags, " ")
	}
	return s
}

// RankLinks ranks links by fuzzy relevance for query (fzf-style:
// whitespace-separated terms, each a case-insensitive subsequence that
// must all match; scores are summed across terms and measure match
// quality). Results are ordered by score desc, and ties keep the input
// order (which the store makes freq-first) via a stable sort. An empty
// query returns all links unchanged.
func RankLinks(query string, links []model.LinkWithTags) []RankedLink {
	if query == "" {
		out := make([]RankedLink, len(links))
		for i, l := range links {
			out[i] = RankedLink{Link: l}
		}
		return out
	}
	terms := strings.Fields(query)
	hay := make([]string, len(links))
	for i, l := range links {
		hay[i] = linkHaystack(l)
	}
	hitCount := make([]int, len(links))
	scores := make([]int, len(links))
	for _, term := range terms {
		for _, m := range fuzzy.Find(term, hay) {
			hitCount[m.Index]++
			scores[m.Index] += m.Score
		}
	}
	scored := make([]RankedLink, 0, len(links))
	for i := range links {
		if hitCount[i] == len(terms) {
			scored = append(scored, RankedLink{Link: links[i], Score: scores[i]})
		}
	}
	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].Score != scored[j].Score {
			return scored[i].Score > scored[j].Score
		}
		return false // keep input order on ties
	})
	return scored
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
	p := tea.NewProgram(newPickModel(items), tea.WithInput(stdin), tea.WithOutput(stdout))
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

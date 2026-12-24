package tui

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"browser-tab/internal/model"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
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

// linkFields is the searchable view of one link: a query term may match any
// single field, so "agent dev" finds a link whose tags are agent and dev.
type linkFields struct {
	url, title, host string // lowercased
	tags             []string
	all              string
}

func fieldsOf(lw model.LinkWithTags) linkFields {
	f := linkFields{
		url:   strings.ToLower(lw.URL),
		title: strings.ToLower(lw.Title),
		host:  strings.ToLower(lw.Host),
	}
	for _, t := range lw.Tags {
		f.tags = append(f.tags, strings.ToLower(t))
	}
	f.all = linkHaystack(lw)
	return f
}

// linkHaystack builds the searchable text for a link: url, title, host
// and tags joined with spaces, so a fuzzy term may match across fields.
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

// Ranking is tiered: a literal hit always beats a hit made of scattered
// characters. Without this, "501" ranks a URL that merely contains 50…0…1
// above the link that actually says 501.
const (
	tierTagExact = 6 // a tag is exactly the term: the most deliberate signal
	tierTag      = 5
	tierTitle    = 4
	tierURL      = 3
	tierHost     = 2
	tierFuzzy    = 1 // subsequence only
	// tierStride keeps tiers strictly ordered no matter how large the
	// within-tier detail score is.
	tierStride = 1 << 24
)

// RankLinks ranks links by relevance for query (fzf-style:
// whitespace-separated terms, each of which must match somewhere in the
// link; scores are summed across terms). Results are ordered by score desc,
// and ties keep the input order (which the store makes freq-first) via a
// stable sort. An empty query returns all links unchanged.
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
	// Initialize with the pure subsequence score, then upgrade every link a
	// term literally contains.
	scores := make([]int, len(links))
	hitCount := make([]int, len(links))
	for _, term := range terms {
		bestTerm := make([]int, len(links))
		for i := range bestTerm {
			bestTerm[i] = -1
		}
		for _, m := range fuzzy.Find(term, hay) {
			bestTerm[m.Index] = max(m.Score, 0) + tierFuzzy*tierStride
		}
		lower := strings.ToLower(term)
		for i, l := range links {
			if s, ok := literalScore(fieldsOf(l), lower); ok && s > bestTerm[i] {
				bestTerm[i] = s
			}
			if bestTerm[i] >= 0 {
				hitCount[i]++
				scores[i] += bestTerm[i]
			}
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

// literalScore scores a term that literally occurs in the link, picking the
// most meaningful field it appears in and preferring earlier positions and
// word starts.
func literalScore(f linkFields, term string) (int, bool) {
	if term == "" {
		return 0, false
	}
	best, found := 0, false
	consider := func(tier int, field string) {
		pos := strings.Index(field, term)
		if pos < 0 {
			return
		}
		s := tier*tierStride + literalDetail(field, pos)
		if !found || s > best {
			best, found = s, true
		}
	}
	for _, tag := range f.tags {
		if tag == term {
			s := tierTagExact * tierStride
			if !found || s > best {
				best, found = s, true
			}
			continue
		}
		consider(tierTag, tag)
	}
	consider(tierTitle, f.title)
	consider(tierURL, f.url)
	consider(tierHost, f.host)
	return best, found
}

// literalDetail turns a match position into a within-tier score: earlier is
// better, and a hit at a token boundary (start, "/", "-", ".", "#", "?" …)
// beats one buried in the middle of a word.
func literalDetail(field string, pos int) int {
	d := 1_000_000 - 1_000*min(pos, 900)
	if pos == 0 || !isWordChar(field[pos-1]) {
		d += 400_000
	}
	return d
}

// isWordChar reports whether b can be part of a "word", used to detect token
// boundaries in URLs and tags.
func isWordChar(b byte) bool {
	switch {
	case b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z', b >= '0' && b <= '9':
		return true
	case b >= 0x80: // UTF-8 continuation/lead byte: treat CJK runs as words
		return true
	}
	return false
}

// RankedLinks is RankLinks reduced to just the links, best first.
func RankedLinks(query string, links []model.LinkWithTags) []model.LinkWithTags {
	ranked := RankLinks(query, links)
	out := make([]model.LinkWithTags, len(ranked))
	for i, r := range ranked {
		out[i] = r.Link
	}
	return out
}

func linkTitle(lw model.LinkWithTags) string {
	if lw.Title != "" {
		return lw.Title + "  " + lw.URL
	}
	return lw.URL
}

// --- picker geometry and styles ---

const (
	pickMaxVisible = 10
	// fallbackHeight is used when the terminal size is unknown (pipes,
	// tests); the real size arrives via tea.WindowSizeMsg.
	fallbackHeight = 24
	// pickerChrome is the number of lines drawn outside the results: the
	// filter input, a blank spacer and the hint line.
	pickerChrome = 3
	// pickRowLines is how many lines one result occupies: title + detail.
	pickRowLines = 2
)

var (
	pickCursorStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("212")).Bold(true)
	pickDescStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("241"))
	pickHintStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("241"))
)

// --- picker model: filter textinput on top, ranked results below ---

type pickModel struct {
	items     []model.LinkWithTags // full library
	filtered  []model.LinkWithTags // ranked matches for the current filter
	ti        textinput.Model
	cursor    int // index into filtered
	offset    int // first visible index into filtered
	width     int
	height    int
	selected  model.LinkWithTags
	done      bool
	cancelled bool
}

func newPickModel(items []model.LinkWithTags) pickModel {
	ti := textinput.New()
	ti.Placeholder = "输入过滤词（空格分隔多个词），↑↓ 选择，回车确认"
	ti.CharLimit = 0
	ti.Focus()
	return pickModel{
		items:    items,
		filtered: RankedLinks("", items),
		ti:       ti,
	}
}

// visibleRows is how many results fit on screen, at least one.
func (m pickModel) visibleRows() int {
	h := m.height
	if h <= 0 {
		h = fallbackHeight
	}
	rows := (h - pickerChrome) / pickRowLines
	if rows > pickMaxVisible {
		rows = pickMaxVisible
	}
	if rows < 1 {
		rows = 1
	}
	return rows
}

// clampCursor keeps the cursor inside the result set and scrolls the
// window so that the cursor stays visible.
func (m *pickModel) clampCursor() {
	rows := m.visibleRows()
	if len(m.filtered) == 0 {
		m.cursor, m.offset = 0, 0
		return
	}
	if m.cursor > len(m.filtered)-1 {
		m.cursor = len(m.filtered) - 1
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
	if m.cursor < m.offset {
		m.offset = m.cursor
	}
	if m.cursor >= m.offset+rows {
		m.offset = m.cursor - rows + 1
	}
	maxOffset := len(m.filtered) - rows
	if maxOffset < 0 {
		maxOffset = 0
	}
	if m.offset > maxOffset {
		m.offset = maxOffset
	}
	if m.offset < 0 {
		m.offset = 0
	}
}

// rebuild re-ranks the results for the current filter (multi-term fuzzy
// matching, same as `btab search`) and resets the cursor to the best hit.
func (m *pickModel) rebuild() {
	m.filtered = RankedLinks(m.ti.Value(), m.items)
	m.cursor = 0
	m.offset = 0
	m.clampCursor()
}

func (m pickModel) Init() tea.Cmd { return textinput.Blink }

// pickNavKeys move the cursor; every other key is typed into the filter
// (so "q", "/", "j" and friends stay searchable).
var pickNavKeys = map[string]bool{
	"up": true, "ctrl+p": true, "down": true, "ctrl+n": true,
	"pgup": true, "pgdown": true, "home": true, "end": true,
}

func (m pickModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.clampCursor()
		return m, nil
	case tea.KeyMsg:
		switch msg.String() {
		case "enter":
			if len(m.filtered) > 0 {
				m.selected = m.filtered[m.cursor]
			}
			m.done = true
			return m, tea.Quit
		case "esc", "ctrl+c":
			m.cancelled = true
			return m, tea.Quit
		case "up", "ctrl+p":
			m.cursor--
			m.clampCursor()
			return m, nil
		case "down", "ctrl+n":
			m.cursor++
			m.clampCursor()
			return m, nil
		case "pgup":
			m.cursor -= m.visibleRows()
			m.clampCursor()
			return m, nil
		case "pgdown":
			m.cursor += m.visibleRows()
			m.clampCursor()
			return m, nil
		case "home":
			m.cursor = 0
			m.clampCursor()
			return m, nil
		case "end":
			m.cursor = len(m.filtered) - 1
			m.clampCursor()
			return m, nil
		}
		if pickNavKeys[msg.String()] {
			return m, nil
		}
	}

	// Everything else feeds the filter input; on every change re-rank,
	// which naturally scrolls back to the best match.
	prev := m.ti.Value()
	var cmd tea.Cmd
	m.ti, cmd = m.ti.Update(msg)
	if m.ti.Value() != prev {
		m.rebuild()
	}
	return m, cmd
}

// truncateLine clips s to width terminal cells (wide CJK runes included).
func truncateLine(s string, width int) string {
	if width <= 0 || s == "" {
		return ""
	}
	return ansi.Truncate(s, width, "…")
}

func (m pickModel) View() string {
	width := m.width
	if width <= 0 {
		width = 80
	}
	rows := m.visibleRows()

	var b strings.Builder
	b.WriteString(m.ti.View())
	b.WriteString("\n\n")

	if len(m.filtered) == 0 {
		b.WriteString("  " + pickDescStyle.Render("（无匹配）") + "\n")
	} else {
		end := m.offset + rows
		if end > len(m.filtered) {
			end = len(m.filtered)
		}
		for i := m.offset; i < end; i++ {
			lw := m.filtered[i]
			title := truncateLine(linkTitle(lw), width-2)
			if i == m.cursor {
				b.WriteString(pickCursorStyle.Render("❯ ") + pickCursorStyle.Render(title) + "\n")
			} else {
				b.WriteString("  " + title + "\n")
			}
			desc := truncateLine(strings.Join(lw.Tags, " · "), width-2)
			b.WriteString("  " + pickDescStyle.Render(desc) + "\n")
		}
	}

	hint := fmt.Sprintf("%d 条匹配 · ↑↓ 选择 · 回车打开 · Esc 取消", len(m.filtered))
	if len(m.filtered) == 0 {
		hint = "无匹配 · Backspace 删除过滤词 · Esc 取消"
	}
	b.WriteString(pickHintStyle.Render(hint))
	return b.String()
}

// PickLinks presents items in a filterable, ranked list (gum filter
// style) and returns the user's selection. Cancel (esc/ctrl+c) or an
// empty match on Enter is an error.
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

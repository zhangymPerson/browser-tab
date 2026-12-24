package cli

import (
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"golang.org/x/term"
)

// Table rendering rules:
//   - exactly one terminal line per record (never wrapped),
//   - long cells are cut with "…" when the output is a terminal,
//   - pipes/files get full values so `btab list | grep` keeps working,
//   - columns are padded by display width, so CJK titles stay aligned.
const (
	tableColPad  = 2 // spaces between columns
	tableFlexMin = 8 // smallest width a "…"-truncated column may get
)

// tableFlex marks a column that may be truncated to fit, with a relative
// weight deciding how much of the leftover width it gets.
type tableFlex struct {
	col    int
	weight int
}

// outputWidth returns the terminal width for w, or 0 when w is not a
// terminal (no truncation then). $COLUMNS is a fallback when the
// terminal size cannot be queried.
func outputWidth(w io.Writer) int {
	f, ok := w.(*os.File)
	if !ok {
		return 0
	}
	fd := int(f.Fd())
	if !term.IsTerminal(fd) {
		return 0
	}
	if cw, _, err := term.GetSize(fd); err == nil && cw > 0 {
		return cw
	}
	if n, err := strconv.Atoi(os.Getenv("COLUMNS")); err == nil && n > 0 {
		return n
	}
	return 0
}

// writeTable renders headers + rows with aligned columns. flex lists the
// columns allowed to be truncated so a row fits width cells (width <= 0
// disables truncation). Cells are flattened to one line, so a record with
// newlines or tabs cannot break the layout.
func writeTable(w io.Writer, headers []string, rows [][]string, flex []tableFlex, width int) error {
	for _, r := range rows {
		for j := range r {
			r[j] = flattenCell(r[j])
		}
	}

	widths := naturalWidths(headers, rows)
	if width > 0 {
		for j, cap := range columnCaps(headers, rows, flex, width) {
			if cap < widths[j] {
				widths[j] = cap
			}
		}
		for _, r := range rows {
			for _, f := range flex {
				if j := f.col; j < len(r) && j < len(widths) {
					r[j] = ansi.Truncate(r[j], widths[j], "…")
				}
			}
		}
	}

	var b strings.Builder
	writeRow(&b, headers, widths)
	for _, r := range rows {
		writeRow(&b, r, widths)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// writeRow pads every cell to its column width (by display width, not
// bytes) so wide characters do not shift the following columns.
func writeRow(b *strings.Builder, cells []string, widths []int) {
	for j, c := range cells {
		b.WriteString(c)
		if j == len(cells)-1 {
			break
		}
		w := 0
		if j < len(widths) {
			w = widths[j]
		}
		if pad := w - ansi.StringWidth(c) + tableColPad; pad > 0 {
			b.WriteString(strings.Repeat(" ", pad))
		} else {
			b.WriteString(strings.Repeat(" ", tableColPad))
		}
	}
	b.WriteString("\n")
}

// naturalWidths is each column's ideal display width.
func naturalWidths(headers []string, rows [][]string) []int {
	widths := make([]int, len(headers))
	for j, h := range headers {
		widths[j] = ansi.StringWidth(h)
	}
	for _, r := range rows {
		for j := 0; j < len(widths) && j < len(r); j++ {
			if w := ansi.StringWidth(r[j]); w > widths[j] {
				widths[j] = w
			}
		}
	}
	return widths
}

// flattenCell turns a multi-line value into a single line.
func flattenCell(s string) string {
	if !strings.ContainsAny(s, "\n\r\t") {
		return s
	}
	r := strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ")
	return strings.TrimSpace(r.Replace(s))
}

// columnCaps decides how wide each flexible column may render so that the
// whole row (cells + separators) fits width. Space is handed out by weight
// (URL before title before tags); a column narrower than its share keeps
// its natural width and passes the rest on, and every column keeps a
// readable floor.
func columnCaps(headers []string, rows [][]string, flex []tableFlex, width int) []int {
	natural := naturalWidths(headers, rows)
	n := len(natural)

	isFlex := make([]bool, n)
	for _, f := range flex {
		if f.col >= 0 && f.col < n {
			isFlex[f.col] = true
		}
	}
	fixed := tableColPad * (n - 1)
	for j := 0; j < n; j++ {
		if !isFlex[j] {
			fixed += natural[j]
		}
	}
	avail := max(0, width-fixed)

	// Non-flexible columns always keep their natural width.
	caps := make([]int, n)
	copy(caps, natural)
	active := make([]tableFlex, 0, len(flex))
	for _, f := range flex {
		if f.col >= 0 && f.col < n && natural[f.col] > 0 {
			if f.weight <= 0 {
				f.weight = 1
			}
			active = append(active, f)
		}
	}

	rem := avail
	for len(active) > 0 {
		totalW := 0
		for _, f := range active {
			totalW += f.weight
		}
		var next []tableFlex
		for _, f := range active {
			share := rem * f.weight / totalW
			if natural[f.col] <= share {
				// Fits: take what it needs, hand the rest to the others.
				caps[f.col] = natural[f.col]
				rem -= natural[f.col]
				continue
			}
			next = append(next, f)
		}
		if len(next) == len(active) {
			// Nobody fits: split what is left by weight, with a floor.
			for _, f := range next {
				share := rem * f.weight / totalW
				caps[f.col] = min(max(share, tableFlexMin), natural[f.col])
			}
			break
		}
		active = next
	}

	// Floors may overshoot on a narrow terminal; shrink the widest
	// columns until the row fits again.
	used := 0
	for _, f := range flex {
		if f.col >= 0 && f.col < n {
			used += caps[f.col]
		}
	}
	for used > avail {
		wide, wideW := -1, 0
		for _, f := range flex {
			if f.col < 0 || f.col >= n {
				continue
			}
			if c := caps[f.col]; c > wideW {
				wide, wideW = f.col, c
			}
		}
		if wide < 0 {
			break
		}
		shrink := min(used-avail, wideW-2)
		if shrink <= 0 {
			break
		}
		caps[wide] -= shrink
		used -= shrink
	}
	return caps
}

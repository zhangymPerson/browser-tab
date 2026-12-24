package cli

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"golang.org/x/term"
)

// progressWriter shows progress as a single line rewritten in place. It
// stays silent when the writer is not a terminal, so piped or redirected
// output never collects stray carriage returns.
type progressWriter struct {
	w      io.Writer
	tty    bool
	width  int
	lastWd int
	active bool
}

func newProgressWriter(w io.Writer) *progressWriter {
	p := &progressWriter{w: w}
	if f, ok := w.(*os.File); ok {
		fd := int(f.Fd())
		if term.IsTerminal(fd) {
			p.tty = true
			if cw, _, err := term.GetSize(fd); err == nil {
				p.width = cw
			}
		}
	}
	return p
}

// update repaints the progress line with the current step.
func (p *progressWriter) update(i, n int, label string) {
	if !p.tty {
		return
	}
	line := fmt.Sprintf("[%d/%d] 分析 %s", i, n, label)
	if p.width > 0 {
		line = ansi.Truncate(line, p.width-1, "…")
	}
	wd := ansi.StringWidth(line)
	pad := 0
	if p.lastWd > wd {
		pad = p.lastWd - wd
	}
	fmt.Fprintf(p.w, "\r%s%s", line, strings.Repeat(" ", pad))
	p.lastWd = wd
	p.active = true
}

// clear erases the progress line so the next message starts at column 0.
func (p *progressWriter) clear() {
	if !p.tty || !p.active {
		return
	}
	fmt.Fprintf(p.w, "\r%s\r", strings.Repeat(" ", p.lastWd))
	p.lastWd = 0
	p.active = false
}

// done finishes the progress display.
func (p *progressWriter) done() { p.clear() }

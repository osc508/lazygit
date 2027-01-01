package gocui

import (
	"io"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"github.com/rivo/uniseg"
	"github.com/stefanhaller/tcell/v3"
)

// What a program needs in order to describe its interface to the terminal
// besides drawing it: a moment after each frame, the terminal's input and
// output, and a way to act on a view as the mouse does.

// inputTapTty lets someone watch the terminal's input as it goes by. tcell
// drops the escape sequences that it doesn't know, so there is no need to take
// them out.
type inputTapTty struct {
	tcell.Tty

	onInput atomic.Pointer[func([]byte)]
}

func (self *inputTapTty) Read(p []byte) (int, error) {
	n, err := self.Tty.Read(p)
	if onInput := self.onInput.Load(); onInput != nil && n > 0 {
		(*onInput)(p[:n])
	}
	return n, err
}

// SetTerminalInputHandler sets a function that sees everything the terminal
// sends. It is called on the goroutine that reads from the terminal, so it must
// not block, nor keep the slice. It does nothing when running headless.
func (g *Gui) SetTerminalInputHandler(onInput func([]byte)) {
	if g.inputTap != nil {
		g.inputTap.onInput.Store(&onInput)
	}
}

// TerminalOutput returns a writer for escape sequences that tcell doesn't know
// about, or nil when running headless. Each write stays in one piece among
// tcell's own. Don't write while suspended.
func (g *Gui) TerminalOutput() io.Writer {
	if g.colorSchemeTty == nil {
		return nil
	}
	return g.colorSchemeTty
}

// TerminalAnswersQueries reports whether the terminal can be asked about its
// private modes. Some terminals print such a question instead.
func (g *Gui) TerminalAnswersQueries() bool {
	return g.colorSchemeTty != nil && strings.Contains(g.colorSchemeTty.queries, requestColorScheme)
}

// ClickViewLine does what a left click on the given view line does, whether or
// not the line is on screen. The click is to the left of the line's text, so
// that it hits none of the things in a line that have a click of their own.
func (g *Gui) ClickViewLine(v *View, line int) error {
	if g.ShouldHandleMouseEvent != nil && !g.ShouldHandleMouseEvent(v, MouseLeft) {
		return nil
	}

	// This click is nobody's first half of a double click
	g.lastClick = nil

	ev := &GocuiEvent{Type: eventMouse, Key: NewKeyName(MouseLeft)}
	v.SetCursorY(line - v.OriginY())
	_, err := g.execMouseKeybindings(v, ev, ViewMouseBindingOpts{X: -1, Y: line, Key: MouseLeft}, false)
	return err
}

// VisibleLines returns the text of the view lines that are on screen. The first
// of them is view line OriginY.
func (v *View) VisibleLines() []string {
	v.writeMutex.Lock()
	defer v.writeMutex.Unlock()

	v.refreshViewLinesIfNeeded()

	first := max(v.oy, 0)
	last := min(v.oy+v.InnerHeight(), v.viewLineCount())
	lines := make([]string, 0, max(last-first, 0))
	for y := first; y < last; y++ {
		line, _ := v.viewLineAt(y)
		lines = append(lines, cells(line.line).String())
	}
	return lines
}

// GetCursorIndex returns how many characters (code points) of the unwrapped
// content come before the cursor.
func (self *TextArea) GetCursorIndex() int {
	return utf8.RuneCountInString(self.content[:self.cursor])
}

// SetCursorIndex is the reverse of GetCursorIndex. An index past the end of the
// content means the end.
func (self *TextArea) SetCursorIndex(index int) {
	for i := range self.content {
		if index <= 0 {
			self.cursor = self.cellCursorToContentCursor(self.contentCursorToCellCursor(i))
			return
		}
		index--
	}
	self.cursor = len(self.content)
}

// TabColumns returns where each tab's title is on the view's top row: its first
// column, counted from the view's left edge, and its width. It agrees with
// GetClickedTabIndex.
func (v *View) TabColumns() [][2]int {
	if len(v.Tabs) <= 1 {
		return nil
	}

	columns := make([][2]int, 0, len(v.Tabs))
	charX := len(v.TitlePrefix) + 1
	if v.TitlePrefix != "" {
		charX += 1
	}
	for _, tab := range v.Tabs {
		width := uniseg.StringWidth(tab)
		columns = append(columns, [2]int{charX + 1, width})
		charX += width + uniseg.StringWidth(" - ")
	}
	return columns
}

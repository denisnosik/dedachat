package client

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// Size used for layout until the first tea.WindowSizeMsg arrives.
const (
	defaultWidth  = 80
	defaultHeight = 24
)

// frame stacks rendered blocks top to bottom and keeps track of where the
// focused input ended up, so the root view can put the terminal's real cursor
// there.
type frame struct {
	blocks []string
	height int
	cursor *tea.Cursor
}

func (f *frame) add(blocks ...string) {
	for _, b := range blocks {
		f.blocks = append(f.blocks, b)
		f.height += lipgloss.Height(b)
	}
}

// addWithCursor adds a block that contains the focused input. c is relative
// to the block's top-left corner and may be nil.
func (f *frame) addWithCursor(block string, c *tea.Cursor) {
	if c != nil {
		c.Y += f.height
		f.cursor = c
	}
	f.add(block)
}

// render joins the blocks and shifts everything, cursor included, right by
// indent columns.
func (f *frame) render(indent int) (string, *tea.Cursor) {
	content := strings.Join(f.blocks, "\n")
	if indent > 0 {
		content = lipgloss.NewStyle().MarginLeft(indent).Render(content)
		if f.cursor != nil {
			f.cursor.X += indent
		}
	}
	return content, f.cursor
}

// boxed renders content inside style and moves c, which is relative to
// content, to be relative to the box.
func boxed(style lipgloss.Style, content string, c *tea.Cursor) (string, *tea.Cursor) {
	if c != nil {
		c.X += style.GetBorderLeftSize() + style.GetPaddingLeft()
		c.Y += style.GetBorderTopSize() + style.GetPaddingTop()
	}
	return style.Render(content), c
}

// screenIndent is the left margin of every screen.
const screenIndent = 2

// withLogo lays out a menu-style screen: a blank line, the logo if the window
// is tall enough to fit it above body, then body.
func withLogo(th theme, body *frame, height int) (string, *tea.Cursor) {
	var f frame
	f.add("")

	logoBlock := th.accent.Render(logo)
	if f.height+lipgloss.Height(logoBlock)+1+body.height <= orDefault(height, defaultHeight) {
		f.add(logoBlock, "")
	}

	content, c := body.render(0)
	f.addWithCursor(content, c)
	return f.render(screenIndent)
}

// orDefault replaces a size that is not known yet.
func orDefault(v, def int) int {
	if v <= 0 {
		return def
	}
	return v
}

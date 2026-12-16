package client

import (
	"strings"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

var logo = strings.Trim(`
██████╗ ███████╗██████╗  █████╗
██╔══██╗██╔════╝██╔══██╗██╔══██╗
██║  ██║█████╗  ██║  ██║███████║
██║  ██║██╔══╝  ██║  ██║██╔══██║
██████╔╝███████╗██████╔╝██║  ██║
╚═════╝ ╚══════╝╚═════╝ ╚═╝  ╚═╝

 ██████╗██╗  ██╗ █████╗ ████████╗
██╔════╝██║  ██║██╔══██╗╚══██╔══╝
██║     ███████║███████║   ██║
██║     ██╔══██║██╔══██║   ██║
╚██████╗██║  ██║██║  ██║   ██║
 ╚═════╝╚═╝  ╚═╝╚═╝  ╚═╝   ╚═╝
`, "\n")

// theme holds every style the screens draw with. It depends on whether the
// terminal background is dark, which is only known once the terminal answers
// tea.RequestBackgroundColor, so it is rebuilt when tea.BackgroundColorMsg
// arrives and components that keep their own styles are re-styled from it.
type theme struct {
	accent     lipgloss.Style
	label      lipgloss.Style
	muted      lipgloss.Style
	errText    lipgloss.Style
	command    lipgloss.Style
	timestamp  lipgloss.Style
	peer       lipgloss.Style
	self       lipgloss.Style
	box        lipgloss.Style
	boxBlurred lipgloss.Style

	input textinput.Styles
	help  help.Styles
}

func newTheme(isDark bool) theme {
	lightDark := lipgloss.LightDark(isDark)

	muted := lightDark(lipgloss.Color("244"), lipgloss.Color("245"))
	border := lightDark(lipgloss.Color("240"), lipgloss.Color("252"))
	borderBlurred := lightDark(lipgloss.Color("251"), lipgloss.Color("238"))
	errColor := lightDark(lipgloss.Red, lipgloss.BrightRed)

	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(border).
		Padding(0, 1)

	input := textinput.DefaultStyles(isDark)
	input.Focused.Prompt = lipgloss.NewStyle().Foreground(muted)
	input.Blurred.Prompt = lipgloss.NewStyle().Foreground(muted)
	// A nil color leaves the cursor in the terminal's own cursor color,
	// which is readable on any background.
	input.Cursor.Color = nil
	input.Cursor.Shape = tea.CursorBar

	return theme{
		accent:     lipgloss.NewStyle().Foreground(lipgloss.Green).Bold(true),
		label:      lipgloss.NewStyle().Foreground(muted),
		muted:      lipgloss.NewStyle().Foreground(muted).Italic(true),
		errText:    lipgloss.NewStyle().Foreground(errColor),
		command:    lipgloss.NewStyle().Bold(true),
		timestamp:  lipgloss.NewStyle().Foreground(muted),
		peer:       lipgloss.NewStyle().Foreground(lipgloss.Cyan).Bold(true),
		self:       lipgloss.NewStyle().Foreground(lipgloss.Green).Bold(true),
		box:        box,
		boxBlurred: box.BorderForeground(borderBlurred),
		input:      input,
		help:       help.DefaultStyles(isDark),
	}
}

// newInput returns a single-line input that draws no cursor of its own: the
// root view places the terminal's real cursor where Cursor() reports it.
func newInput(th theme, prompt, placeholder string) textinput.Model {
	in := textinput.New()
	in.Prompt = prompt
	in.Placeholder = placeholder
	in.SetVirtualCursor(false)
	in.SetStyles(th.input)
	return in
}

func newSpinner(th theme) spinner.Model {
	return spinner.New(spinner.WithSpinner(spinner.Dot), spinner.WithStyle(th.accent))
}

func newHelp(th theme) help.Model {
	h := help.New()
	h.Styles = th.help
	return h
}

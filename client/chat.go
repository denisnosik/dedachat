package client

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

const (
	maxInputRunes = 150
	// Must not exceed maxMessageSize on the server, which hangs up on any
	// larger frame. The rune limit alone doesn't guarantee it: 150 emoji
	// take 600 bytes.
	maxMessageBytes = 512

	chatTimeFormat = "02 Jan 15:04"

	// Longest message text put into a desktop notification, in runes.
	notificationBodyRunes = 200

	// Rows taken by everything but the message history: top margin,
	// header, the history box border, status line, the input box (border,
	// input and counter) and the help line.
	chatChromeHeight = 1 + 1 + 2 + 1 + 4 + 1
	chatMinWidth     = 30
	chatMinHistory   = 3
)

type chatOpenedMsg struct {
	session *chatSession
	peer    string
}

type chatModel struct {
	cfg      *config
	session  *chatSession
	peer     string
	messages []wsMessage
	viewport viewport.Model
	input    textinput.Model
	help     help.Model
	width    int
	height   int
	// unseen counts messages that arrived while scrolled up.
	unseen int
	// away counts messages that arrived while the window was in the
	// background; it is shown in the window title until focus returns.
	away         int
	status       string
	disconnected bool
}

var chatKeys = struct {
	send, scroll, page, back key.Binding
}{
	send:   key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "send")),
	scroll: key.NewBinding(key.WithKeys("up", "down"), key.WithHelp("↑/↓", "scroll")),
	page:   key.NewBinding(key.WithKeys("pgup", "pgdown"), key.WithHelp("pgup/pgdn", "page")),
	back:   key.NewBinding(key.WithKeys("esc", "ctrl+c"), key.WithHelp("esc", "back")),
}

// historyKeys limits the viewport to keys the message input doesn't need:
// its default pager bindings include letters, space and left/right.
func historyKeys() viewport.KeyMap {
	off := key.NewBinding(key.WithDisabled())
	return viewport.KeyMap{
		Up:           key.NewBinding(key.WithKeys("up")),
		Down:         key.NewBinding(key.WithKeys("down")),
		PageUp:       key.NewBinding(key.WithKeys("pgup")),
		PageDown:     key.NewBinding(key.WithKeys("pgdown")),
		HalfPageUp:   off,
		HalfPageDown: off,
		Left:         off,
		Right:        off,
	}
}

func newChatModel(cfg *config, session *chatSession, peer string, width, height int) chatModel {
	input := newInput(cfg.theme, "> ", "Type a message…")
	input.CharLimit = maxInputRunes
	input.Focus()

	vp := viewport.New()
	vp.KeyMap = historyKeys()

	m := chatModel{
		cfg:      cfg,
		session:  session,
		peer:     peer,
		viewport: vp,
		input:    input,
		help:     newHelp(cfg.theme),
		width:    width,
		height:   height,
	}
	m.resize()
	return m
}

func (m chatModel) Init() tea.Cmd {
	return m.session.waitForEvent()
}

func (m chatModel) Update(msg tea.Msg) (screen, tea.Cmd) {
	switch msg := msg.(type) {

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.resize()
		return m, nil

	case tea.BackgroundColorMsg:
		m.input.SetStyles(m.cfg.theme.input)
		m.help.Styles = m.cfg.theme.help
		m.refresh()
		return m, nil

	case tea.FocusMsg:
		m.session.setFocused(true)
		m.away = 0
		return m, nil

	case tea.BlurMsg:
		m.session.setFocused(false)
		return m, nil

	case incomingMsg:
		if msg.session != m.session {
			return m, nil
		}
		m.appendMessage(msg.message, false)

		cmds := []tea.Cmd{m.session.waitForEvent()}
		if m.cfg.focus.away() && msg.message.Nickname != m.cfg.currentUser.Nickname {
			m.away++
			if n, ok := m.notificationFor(msg.message); ok {
				cmds = append(cmds, tea.SendNotification(n))
			}
		}
		return m, tea.Batch(cmds...)

	case sendFailedMsg:
		if msg.session != m.session {
			return m, nil
		}
		m.status = "couldn't send message"
		return m, m.session.waitForEvent()

	case chatDisconnectedMsg:
		if msg.session != m.session {
			return m, nil
		}
		// Nothing more will come from this session, so stop listening.
		m.disconnected = true
		m.status = msg.reason + " · esc to go back"
		m.input.Blur()
		return m, nil

	case tea.KeyPressMsg:
		switch {
		case key.Matches(msg, chatKeys.back):
			return m, func() tea.Msg { return switchToAppMsg{} }
		case key.Matches(msg, chatKeys.send):
			return m.send()
		case key.Matches(msg, chatKeys.scroll, chatKeys.page):
			return m.scroll(msg)
		}

	case tea.MouseWheelMsg:
		return m.scroll(msg)
	}

	if m.disconnected {
		return m, nil
	}

	before := m.input.Value()
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	if m.input.Value() != before {
		m.status = ""
	}
	return m, cmd
}

func (m chatModel) scroll(msg tea.Msg) (screen, tea.Cmd) {
	var cmd tea.Cmd
	m.viewport, cmd = m.viewport.Update(msg)
	if m.viewport.AtBottom() {
		m.unseen = 0
	}
	return m, cmd
}

func (m chatModel) send() (screen, tea.Cmd) {
	if m.disconnected {
		return m, nil
	}

	// The server closes the connection on a message with control or bidi
	// characters, and pasted right-to-left text often carries invisible
	// direction marks, so the text is cleaned with the same rule used for
	// drawing before it is measured, sent and echoed.
	text := cleanText(m.input.Value())
	if strings.TrimSpace(text) == "" {
		return m, nil
	}
	if len(text) > maxMessageBytes {
		m.status = fmt.Sprintf("message is too long: %d of %d bytes", len(text), maxMessageBytes)
		return m, nil
	}
	if err := m.session.send(text); err != nil {
		m.status = err.Error()
		return m, nil
	}

	// The server doesn't echo a message back to its sender, so it is shown
	// right away.
	m.input.Reset()
	m.status = ""
	m.appendMessage(wsMessage{
		Nickname:  m.cfg.currentUser.Nickname,
		CreatedAt: time.Now(),
		Content:   text,
	}, true)
	return m, nil
}

func (m *chatModel) appendMessage(msg wsMessage, own bool) {
	wasAtBottom := m.viewport.AtBottom()
	m.messages = append(m.messages, msg)
	m.refresh()

	switch {
	case own:
		m.viewport.GotoBottom()
		m.unseen = 0
	case !wasAtBottom:
		m.unseen++
	}
}

// notificationFor builds the desktop notification for a message received
// while the window is in the background, if notifications are enabled.
func (m chatModel) notificationFor(msg wsMessage) (tea.Notification, bool) {
	if !m.cfg.notify || msg.Nickname == "" {
		return tea.Notification{}, false
	}

	body := []rune(cleanText(msg.Content))
	if len(body) > notificationBodyRunes {
		body = append(body[:notificationBodyRunes-1], '…')
	}

	return tea.Notification{
		Title: cleanText(msg.Nickname),
		Body:  string(body),
		// Kitty-style terminals judge focus themselves and may know better
		// than the last focus report.
		OnlyWhenUnfocused: true,
	}, true
}

func (m chatModel) title() string {
	t := cleanText(m.peer) + " · " + appName
	if m.away > 0 {
		t = fmt.Sprintf("(%d) %s", m.away, t)
	}
	return t
}

func (m *chatModel) boxWidth() int {
	return max(orDefault(m.width, defaultWidth), chatMinWidth) - 2*screenIndent
}

func (m *chatModel) resize() {
	// Inside a box: a border and one column of padding on each side.
	inner := m.boxWidth() - 4

	m.viewport.SetWidth(inner)
	m.viewport.SetHeight(max(orDefault(m.height, defaultHeight)-chatChromeHeight, chatMinHistory))
	m.input.SetWidth(inner - lipgloss.Width(m.input.Prompt) - 1)
	m.help.SetWidth(m.boxWidth())
	m.refresh()
}

// refresh re-renders the history. Messages are kept raw and rendered here,
// so a resize re-wraps them and a theme change recolors them.
func (m *chatModel) refresh() {
	atBottom := m.viewport.AtBottom()

	width := m.viewport.Width()
	rendered := make([]string, len(m.messages))
	for i, msg := range m.messages {
		rendered[i] = m.renderMessage(msg, width)
	}
	content := strings.Join(rendered, "\n")

	// A short history sits at the bottom of the box, next to the input,
	// the way chats usually read.
	if gap := m.viewport.Height() - lipgloss.Height(content); len(m.messages) > 0 && gap > 0 {
		content = strings.Repeat("\n", gap) + content
	}
	m.viewport.SetContent(content)

	if atBottom {
		m.viewport.GotoBottom()
	}
}

// renderMessage lays a message out in width columns, wrapping the text under
// itself so the timestamp and nickname stay in their own column.
func (m chatModel) renderMessage(msg wsMessage, width int) string {
	th := m.cfg.theme
	content := cleanText(msg.Content)

	// Lines without a sender are notices from the client itself.
	if msg.Nickname == "" {
		return th.muted.Width(width).Render(content)
	}

	nick := th.peer.Render("[" + cleanText(msg.Nickname) + "]")
	if msg.Nickname == m.cfg.currentUser.Nickname {
		nick = th.self.Render("[You]")
	}
	prefix := th.timestamp.Render("["+msg.CreatedAt.Local().Format(chatTimeFormat)+"]") + " " + nick + " "

	prefixWidth := lipgloss.Width(prefix)
	if width-prefixWidth < 10 {
		return lipgloss.NewStyle().Width(width).Render(prefix + content)
	}

	lines := strings.Split(lipgloss.NewStyle().Width(width-prefixWidth).Render(content), "\n")
	indent := strings.Repeat(" ", prefixWidth)
	for i := range lines {
		if i == 0 {
			lines[i] = prefix + lines[i]
		} else {
			lines[i] = indent + lines[i]
		}
	}
	return strings.Join(lines, "\n")
}

func (m chatModel) View() (string, *tea.Cursor) {
	th := m.cfg.theme
	boxWidth := m.boxWidth()
	inner := boxWidth - 4

	var f frame
	f.add("", th.accent.Render("Chat with "+cleanText(m.peer)))

	history := m.viewport.View()
	if len(m.messages) == 0 {
		history = th.muted.
			Width(m.viewport.Width()).
			Height(m.viewport.Height()).
			Render("No messages yet…")
	}
	f.add(th.box.Width(boxWidth).Render(history))

	f.add(m.statusLine(boxWidth))

	value := m.input.Value()
	counter := th.label.Render(fmt.Sprintf("%d/%d", utf8.RuneCountInString(value), maxInputRunes))
	if len(value) > maxMessageBytes {
		counter = th.errText.Render(fmt.Sprintf("too long: %d/%d bytes", len(value), maxMessageBytes))
	}
	counterLine := lipgloss.NewStyle().Width(inner).Align(lipgloss.Right).Render(counter)

	inputStyle := th.box
	if m.disconnected {
		inputStyle = th.boxBlurred
	}
	box, c := boxed(inputStyle.Width(boxWidth), m.input.View()+"\n"+counterLine, m.input.Cursor())
	f.addWithCursor(box, c)

	f.add(m.help.ShortHelpView([]key.Binding{chatKeys.send, chatKeys.scroll, chatKeys.page, chatKeys.back}))

	return f.render(screenIndent)
}

func (m chatModel) statusLine(width int) string {
	th := m.cfg.theme

	var line string
	switch {
	case m.status != "":
		line = th.errText.Render(m.status)
	case m.unseen == 1:
		line = th.label.Render("↓ 1 new message below")
	case m.unseen > 1:
		line = th.label.Render(fmt.Sprintf("↓ %d new messages below", m.unseen))
	case !m.viewport.AtBottom():
		line = th.label.Render("↓ more below")
	}
	return lipgloss.NewStyle().MaxWidth(width).Render(line)
}

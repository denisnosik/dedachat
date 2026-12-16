package client

import (
	"flag"
	"fmt"
	"net/http"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"
)

var baseURL string

type Client struct {
	httpClient http.Client
}

type CurrentUser struct {
	Nickname string
	Token    string
}

type config struct {
	client      Client
	currentUser *CurrentUser
	presence    *presence
	theme       theme
	// notify enables desktop notifications for messages that arrive while
	// the terminal is in the background.
	notify bool
	focus  focusState
}

// focusState is what the terminal last reported about window focus. Many
// terminals never report it, so unknown is a state of its own and is treated
// as focused: notifications stay quiet and the open chat keeps being marked
// as read, which is how the client behaves without focus reporting at all.
type focusState struct {
	known   bool
	focused bool
}

func (f focusState) away() bool {
	return f.known && !f.focused
}

// screen is one page of the UI. Only the root model talks to Bubble Tea
// directly: screens return plain content plus the position of their focused
// input, and the root turns that into a tea.View.
type screen interface {
	Init() tea.Cmd
	Update(msg tea.Msg) (screen, tea.Cmd)
	View() (string, *tea.Cursor)
	// title is the terminal window title while the screen is shown.
	title() string
}

const appName = "DEDA Chat"

// clientModel routes between screens. Transitions happen by intercepting the
// messages below and swapping current; everything else goes to current.
type clientModel struct {
	cfg     *config
	current screen
	width   int
	height  int
}

func newClientModel(cfg *config) clientModel {
	return clientModel{
		cfg:     cfg,
		current: newAppModel(cfg, 0, 0),
	}
}

func (m clientModel) Init() tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, m.current.Init())
}

func (m clientModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height

	case tea.BackgroundColorMsg:
		// Screens restyle their components when they see the same message.
		m.cfg.theme = newTheme(msg.IsDark())

	case tea.FocusMsg:
		m.cfg.focus = focusState{known: true, focused: true}

	case tea.BlurMsg:
		m.cfg.focus = focusState{known: true, focused: false}

	case loginSuccessMsg:
		// The presence socket is already up by now, so the login is recorded
		// even if the user left the login screen while it was in flight.
		m.cfg.currentUser.Nickname = msg.nickname
		m.cfg.currentUser.Token = msg.token
		if _, ok := m.current.(chatModel); ok {
			return m, nil
		}
		return m.show(newAppModel(m.cfg, m.width, m.height))

	case registerSuccessMsg:
		if _, ok := m.current.(authModel); !ok {
			return m, nil
		}
		next := newAppModel(m.cfg, m.width, m.height)
		next.output = fmt.Sprintf("registered as %s, now log in", msg.nickname)
		return m.show(next)

	case switchToAuthMsg:
		if _, ok := m.current.(appModel); !ok {
			return m, nil
		}
		return m.show(newAuthModel(m.cfg, msg.mode, m.width, m.height))

	case chatOpenedMsg:
		if _, ok := m.current.(appModel); !ok {
			// The user moved on while the chat was connecting.
			return m, msg.session.closeCmd()
		}
		return m.show(newChatModel(m.cfg, msg.session, msg.peer, m.width, m.height))

	case switchToAppMsg:
		var closeCmd tea.Cmd
		if chat, ok := m.current.(chatModel); ok {
			closeCmd = chat.session.closeCmd()
		}
		next, cmd := m.show(newAppModel(m.cfg, m.width, m.height))
		return next, tea.Batch(closeCmd, cmd)
	}

	var cmd tea.Cmd
	m.current, cmd = m.current.Update(msg)
	return m, cmd
}

func (m clientModel) show(next screen) (tea.Model, tea.Cmd) {
	m.current = next
	return m, next.Init()
}

func (m clientModel) View() tea.View {
	content, cursor := m.current.View()

	v := tea.NewView(content)
	v.AltScreen = true
	v.Cursor = cursor
	v.ReportFocus = true
	v.WindowTitle = m.current.title()
	if _, ok := m.current.(chatModel); ok {
		// Mouse reporting is what makes the wheel scroll the history. It
		// also takes over plain click-and-drag, so it stays off on the other
		// screens; most terminals still select text with shift held.
		v.MouseMode = tea.MouseModeCellMotion
	}
	return v
}

func Run() {
	serverFlag := flag.String("server", "", "server address")
	notifyFlag := flag.Bool("notify", true, "show a desktop notification for messages that arrive while the terminal is in the background")
	flag.Parse()

	server := *serverFlag

	if server == "" {
		server = os.Getenv("SERVER_ADDR")
		if server == "" {
			server = "http://localhost:8080"
		}
	}

	baseURL = server

	cfg := &config{
		client:      Client{httpClient: http.Client{Timeout: 5 * time.Second}},
		currentUser: &CurrentUser{},
		presence:    newPresence(),
		notify:      *notifyFlag,
		// Assume a dark terminal until it reports its background color.
		theme: newTheme(true),
	}

	// Bubble Tea turns SIGINT and SIGTERM into a normal quit and restores the
	// terminal before Run returns, so the cleanup below covers signals too.
	final, err := tea.NewProgram(newClientModel(cfg)).Run()

	if m, ok := final.(clientModel); ok {
		if chat, ok := m.current.(chatModel); ok {
			chat.session.close()
		}
	}

	// closing the presence socket is what sets the user offline
	cfg.presence.Stop()

	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

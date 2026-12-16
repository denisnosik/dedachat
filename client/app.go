package client

import (
	"errors"
	"fmt"
	"strings"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// Outer width of the command box, border included.
const appBoxWidth = 42

type appModel struct {
	cfg     *config
	input   textinput.Model
	help    help.Model
	spinner spinner.Model
	// busy is set while a command waits on the server; busyText says what
	// for.
	busy          bool
	busyText      string
	output        string
	friendsList   []string
	notifMessages []string
	notifFriends  []string
	err           error
	width         int
	height        int
}

type command struct {
	name        string
	usage       string
	description string
	// args holds the whole command line split on spaces, args[0] being the
	// command name.
	callback func(m appModel, args []string) (appModel, tea.Cmd)
}

type switchToAppMsg struct{}

type friendsResultMsg struct {
	output string
	list   []string
}

type notificationsResultMsg struct {
	messages []string
	friends  []string
}

type appErrMsg struct{ err error }

var errNotLoggedIn = errors.New("you must be logged in first")

var appKeys = struct {
	run, complete, quit key.Binding
}{
	run:      key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "run")),
	complete: key.NewBinding(key.WithKeys("tab"), key.WithHelp("tab", "complete")),
	quit:     key.NewBinding(key.WithKeys("esc", "ctrl+c"), key.WithHelp("esc", "quit")),
}

// commandSuggestions feed the input's tab completion.
var commandSuggestions = []string{
	"register",
	"login",
	"chat ",
	"friends ",
	"friends --list",
	"friends --delete ",
	"friends --help",
	"notifications",
}

func newAppModel(cfg *config, width, height int) appModel {
	input := newInput(cfg.theme, "> ", "")
	// Border, padding, prompt and a free column for the cursor.
	input.SetWidth(appBoxWidth - 4 - lipgloss.Width(input.Prompt) - 1)
	input.ShowSuggestions = true
	input.SetSuggestions(commandSuggestions)
	input.Focus()

	return appModel{
		cfg:     cfg,
		input:   input,
		help:    newHelp(cfg.theme),
		spinner: newSpinner(cfg.theme),
		width:   width,
		height:  height,
	}
}

func (m appModel) Init() tea.Cmd {
	return nil
}

func (m appModel) Update(msg tea.Msg) (screen, tea.Cmd) {
	switch msg := msg.(type) {

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case tea.BackgroundColorMsg:
		m.input.SetStyles(m.cfg.theme.input)
		m.help.Styles = m.cfg.theme.help
		m.spinner.Style = m.cfg.theme.accent
		return m, nil

	case spinner.TickMsg:
		// Not passing the tick on once idle is what stops the animation.
		if !m.busy {
			return m, nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case friendsResultMsg:
		m.busy = false
		m.output = msg.output
		m.friendsList = msg.list
		return m, nil

	case notificationsResultMsg:
		m.busy = false
		m.output = ""
		if len(msg.messages) == 0 && len(msg.friends) == 0 {
			m.output = "no notifications"
			return m, nil
		}

		m.notifMessages = msg.messages
		m.notifFriends = msg.friends
		return m, nil

	case appErrMsg:
		m.busy = false
		m.output = ""
		m.err = msg.err
		return m, nil

	case tea.KeyPressMsg:
		switch {
		case key.Matches(msg, appKeys.quit):
			return m, tea.Quit
		case key.Matches(msg, appKeys.run):
			if m.busy {
				return m, nil
			}
			return m.run()
		}
		m.err = nil
	}

	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m, cmd
}

func (m appModel) run() (screen, tea.Cmd) {
	args := strings.Fields(m.input.Value())
	if len(args) == 0 {
		m.err = errors.New("command cannot be empty")
		return m, nil
	}

	m.input.Reset()
	// Reset keeps the last completion matches, which would linger as ghost
	// text in the empty input; setting the suggestions recomputes them.
	m.input.SetSuggestions(commandSuggestions)
	m.output = ""
	m.friendsList = nil
	m.notifMessages = nil
	m.notifFriends = nil
	m.err = nil

	name := strings.ToLower(args[0])
	for _, cmd := range getCommands() {
		if cmd.name == name {
			return cmd.callback(m, args)
		}
	}

	m.err = fmt.Errorf("unknown command %q", args[0])
	return m, nil
}

// await runs cmd, a request to the server, with a spinner and text shown
// until its result arrives.
func (m appModel) await(text string, cmd tea.Cmd) (appModel, tea.Cmd) {
	m.busy = true
	m.busyText = text
	return m, tea.Batch(cmd, m.spinner.Tick)
}

func (m appModel) title() string {
	if m.cfg.currentUser.Token != "" {
		return cleanText(m.cfg.currentUser.Nickname) + " · " + appName
	}
	return appName
}

func (m appModel) View() (string, *tea.Cursor) {
	th := m.cfg.theme

	// Everything below the command list. It is built first so the list can
	// be dropped when the window is too short to show both.
	var rest frame

	if m.cfg.currentUser.Token != "" {
		rest.add(th.accent.Render(fmt.Sprintf("Hello, %s!", cleanText(m.cfg.currentUser.Nickname))), "")
	}

	if m.output != "" {
		rest.add(cleanText(m.output), "")
	}

	if len(m.friendsList) > 0 {
		rest.add(th.label.Render("Friends"), "")
		for _, friend := range m.friendsList {
			rest.add(cleanText(friend))
		}
		rest.add("")
	}

	if len(m.notifMessages) > 0 || len(m.notifFriends) > 0 {
		rest.add(th.label.Render("Your notifications"), "")
		for _, group := range [][]string{m.notifMessages, m.notifFriends} {
			if len(group) == 0 {
				continue
			}
			for _, notif := range group {
				rest.add(cleanText(notif))
			}
			rest.add("")
		}
	}

	rest.add(th.label.Render("Enter command"))
	box, c := boxed(th.box.Width(appBoxWidth), m.input.View(), m.input.Cursor())
	rest.addWithCursor(box, c)

	switch {
	case m.busy:
		rest.add(m.spinner.View() + " " + th.muted.Render(cleanText(m.busyText)))
	case m.err != nil:
		rest.add(th.errText.Render(cleanText(m.err.Error())))
	default:
		rest.add("")
	}
	rest.add(m.help.ShortHelpView([]key.Binding{appKeys.run, appKeys.complete, appKeys.quit}))

	commands := []string{th.label.Render("Available commands"), ""}
	for _, cmd := range getCommands() {
		commands = append(commands, th.command.Width(24).Render(cmd.usage)+th.label.Render(cmd.description))
	}
	commands = append(commands, "")

	var body frame
	// One line stays free for the top margin added by withLogo.
	if len(commands)+rest.height+1 <= orDefault(m.height, defaultHeight) {
		body.add(commands...)
	}
	content, c := rest.render(0)
	body.addWithCursor(content, c)

	return withLogo(th, &body, m.height)
}

func commandRegister(m appModel, _ []string) (appModel, tea.Cmd) {
	return m, func() tea.Msg {
		return switchToAuthMsg{mode: modeRegister}
	}
}

func commandLogin(m appModel, _ []string) (appModel, tea.Cmd) {
	return m, func() tea.Msg {
		return switchToAuthMsg{mode: modeLogin}
	}
}

func commandChat(m appModel, args []string) (appModel, tea.Cmd) {
	token := m.cfg.currentUser.Token
	if token == "" {
		m.err = errNotLoggedIn
		return m, nil
	}

	if len(args) < 2 {
		m.err = errors.New("usage: chat <nickname>")
		return m, nil
	}

	nickname := args[1]
	client := m.cfg.client
	focused := !m.cfg.focus.away()

	return m.await(fmt.Sprintf("opening chat with %s…", nickname), func() tea.Msg {
		result, err := client.startChat(nickname, token)
		if err != nil {
			return appErrMsg{err}
		}

		session, err := client.openChat(result.ChatID, token, focused)
		if err != nil {
			return appErrMsg{err}
		}

		return chatOpenedMsg{session: session, peer: nickname}
	})
}

func commandFriends(m appModel, args []string) (appModel, tea.Cmd) {
	token := m.cfg.currentUser.Token
	if token == "" {
		m.err = errNotLoggedIn
		return m, nil
	}

	if len(args) < 2 {
		m.err = errors.New("usage: friends <nickname> | friends --list | friends --delete <nickname>")
		return m, nil
	}

	client := m.cfg.client

	switch strings.ToLower(args[1]) {
	case "--help":
		return m, func() tea.Msg {
			return friendsResultMsg{
				list: []string{
					fmt.Sprintf("%-30s %s", "friends <nickname>", "Send or accept a friend request"),
					fmt.Sprintf("%-30s %s", "friends --list", "Show all friends"),
					fmt.Sprintf("%-30s %s", "friends --delete <nickname>", "Remove a friend"),
				},
			}
		}

	case "--list":
		return m.await("loading friends…", func() tea.Msg {
			friends, err := client.getFriends(token)
			if err != nil {
				return appErrMsg{err}
			}

			if len(friends) == 0 {
				return friendsResultMsg{output: "your friends list is empty"}
			}

			var result friendsResultMsg
			for i, f := range friends {
				status := "offline"
				if f.Online {
					status = "online"
				}
				result.list = append(result.list, fmt.Sprintf("%d. %-15s [%s]", i+1, cleanText(f.Nickname), status))
			}

			return result
		})

	case "--delete":
		if len(args) < 3 {
			m.err = errors.New("usage: friends --delete <nickname>")
			return m, nil
		}

		target := args[2]
		return m.await(fmt.Sprintf("removing %s…", target), func() tea.Msg {
			if err := client.deleteFriendship(target, token); err != nil {
				return appErrMsg{err}
			}

			return friendsResultMsg{output: fmt.Sprintf("removed %s from friends", target)}
		})

	default:
		target := args[1]
		return m.await(fmt.Sprintf("sending friend request to %s…", target), func() tea.Msg {
			result, err := client.sendFriendRequest(target, token)
			if err != nil {
				return appErrMsg{err}
			}
			switch result.Status {
			case "created":
				return friendsResultMsg{output: fmt.Sprintf("friend request sent to %s", target)}
			case "accepted":
				return friendsResultMsg{output: fmt.Sprintf("you and %s are now friends", target)}
			case "sent":
				return friendsResultMsg{output: fmt.Sprintf("friend request to %s already sent", target)}
			case "friends":
				return friendsResultMsg{output: fmt.Sprintf("you and %s are already friends", target)}
			}
			return appErrMsg{fmt.Errorf("unexpected friend request status %q", result.Status)}
		})
	}
}

func commandNotifications(m appModel, _ []string) (appModel, tea.Cmd) {
	token := m.cfg.currentUser.Token
	if token == "" {
		m.err = errNotLoggedIn
		return m, nil
	}

	client := m.cfg.client
	nickname := m.cfg.currentUser.Nickname

	return m.await("loading notifications…", func() tea.Msg {
		notifs, err := client.getNotifications(token)
		if err != nil {
			return appErrMsg{err}
		}

		var messages, friends []string

		for _, msg := range notifs.UnreadMessages {
			noun := "messages"
			if msg.Count == 1 {
				noun = "message"
			}
			messages = append(messages, fmt.Sprintf("you have %d unread %s from %s", msg.Count, noun, msg.Nickname))
		}

		for _, f := range notifs.FriendRequests {
			if f.SenderNickname == nickname {
				friends = append(friends, fmt.Sprintf("pending request to %s", f.ReceiverNickname))
			} else {
				friends = append(friends, fmt.Sprintf("friend request from %s", f.SenderNickname))
			}
		}

		return notificationsResultMsg{
			messages: messages,
			friends:  friends,
		}
	})
}

func getCommands() []command {
	return []command{
		{
			name:        "register",
			usage:       "register",
			description: "Create a new account",
			callback:    commandRegister,
		},
		{
			name:        "login",
			usage:       "login",
			description: "Log in with your nickname and password",
			callback:    commandLogin,
		},
		{
			name:        "chat",
			usage:       "chat <nickname>",
			description: "Open a chat with a friend",
			callback:    commandChat,
		},
		{
			name:        "friends",
			usage:       "friends <nickname>",
			description: "Send a friend request (friends --help for more)",
			callback:    commandFriends,
		},
		{
			name:        "notifications",
			usage:       "notifications",
			description: "View unread messages and friend requests",
			callback:    commandNotifications,
		},
	}
}

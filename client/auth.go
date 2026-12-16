package client

import (
	"errors"
	"strings"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
)

type authMode int

const (
	modeLogin authMode = iota
	modeRegister
)

type authField int

const (
	fieldNickname authField = iota
	fieldPassword
)

// Outer width of the input boxes, border included.
const authBoxWidth = 42

type authModel struct {
	cfg      *config
	mode     authMode
	nickname textinput.Model
	password textinput.Model
	focus    authField
	help     help.Model
	spinner  spinner.Model
	busy     bool
	err      error
	width    int
	height   int
}

type switchToAuthMsg struct {
	mode authMode
}

type loginSuccessMsg struct {
	nickname string
	token    string
}

type registerSuccessMsg struct {
	nickname string
}

type loginErrMsg struct{ err error }

var authKeys = struct {
	submit, switchField, back key.Binding
}{
	submit:      key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "next")),
	switchField: key.NewBinding(key.WithKeys("tab", "shift+tab", "up", "down"), key.WithHelp("tab", "switch field")),
	back:        key.NewBinding(key.WithKeys("esc", "ctrl+c"), key.WithHelp("esc", "back")),
}

func newAuthModel(cfg *config, mode authMode, width, height int) authModel {
	// The box adds a border and one column of padding on each side, and the
	// input keeps one more column free for the cursor.
	inputWidth := authBoxWidth - 4 - 1

	nickname := newInput(cfg.theme, "", "nickname")
	nickname.SetWidth(inputWidth)

	password := newInput(cfg.theme, "", "password")
	password.SetWidth(inputWidth)
	password.EchoMode = textinput.EchoPassword

	m := authModel{
		cfg:      cfg,
		mode:     mode,
		nickname: nickname,
		password: password,
		help:     newHelp(cfg.theme),
		spinner:  newSpinner(cfg.theme),
		width:    width,
		height:   height,
	}
	m.setFocus(fieldNickname)
	return m
}

func (m authModel) Init() tea.Cmd {
	return nil
}

func (m authModel) Update(msg tea.Msg) (screen, tea.Cmd) {
	switch msg := msg.(type) {

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case tea.BackgroundColorMsg:
		m.nickname.SetStyles(m.cfg.theme.input)
		m.password.SetStyles(m.cfg.theme.input)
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

	case loginErrMsg:
		m.busy = false
		m.err = msg.err
		return m, nil

	case tea.KeyPressMsg:
		if key.Matches(msg, authKeys.back) {
			return m, func() tea.Msg { return switchToAppMsg{} }
		}
		if m.busy {
			return m, nil
		}

		switch {
		case key.Matches(msg, authKeys.submit):
			return m.submit()
		case key.Matches(msg, authKeys.switchField):
			if m.focus == fieldNickname {
				m.setFocus(fieldPassword)
			} else {
				m.setFocus(fieldNickname)
			}
			return m, nil
		}
		m.err = nil
	}

	if m.busy {
		return m, nil
	}

	var cmd tea.Cmd
	if m.focus == fieldNickname {
		m.nickname, cmd = m.nickname.Update(msg)
	} else {
		m.password, cmd = m.password.Update(msg)
	}
	return m, cmd
}

func (m *authModel) setFocus(field authField) {
	m.focus = field
	if field == fieldNickname {
		m.password.Blur()
		m.nickname.Focus()
	} else {
		m.nickname.Blur()
		m.password.Focus()
	}
}

func (m authModel) submit() (screen, tea.Cmd) {
	nickname, password := m.nickname.Value(), m.password.Value()

	if nickname == "" {
		m.err = errors.New("nickname cannot be empty")
		m.setFocus(fieldNickname)
		return m, nil
	}
	if m.focus == fieldNickname {
		m.setFocus(fieldPassword)
		return m, nil
	}
	if password == "" {
		m.err = errors.New("password cannot be empty")
		return m, nil
	}

	m.busy = true
	m.err = nil
	if m.mode == modeLogin {
		return m, tea.Batch(loginCmd(m.cfg, nickname, password), m.spinner.Tick)
	}
	return m, tea.Batch(registerCmd(m.cfg, nickname, password), m.spinner.Tick)
}

func (m authModel) title() string {
	if m.mode == modeRegister {
		return "Register · " + appName
	}
	return "Log in · " + appName
}

func (m authModel) View() (string, *tea.Cursor) {
	th := m.cfg.theme

	title, busyText := "Log in", "logging in…"
	if m.mode == modeRegister {
		title, busyText = "Register", "registering…"
	}

	var body frame
	body.add(th.accent.Render(title), "")

	for _, field := range []struct {
		label string
		input textinput.Model
	}{
		{"Nickname", m.nickname},
		{"Password", m.password},
	} {
		style := th.boxBlurred
		if field.input.Focused() {
			style = th.box
		}
		box, c := boxed(style.Width(authBoxWidth), field.input.View(), field.input.Cursor())
		body.add(th.label.Render(field.label))
		body.addWithCursor(box, c)
		body.add("")
	}

	switch {
	case m.busy:
		body.add(m.spinner.View() + " " + th.muted.Render(busyText))
	case m.err != nil:
		body.add(th.errText.Render(m.err.Error()))
	default:
		body.add("")
	}

	submit := authKeys.submit
	if m.focus == fieldPassword {
		submit.SetHelp("enter", strings.ToLower(title))
	}
	body.add(m.help.ShortHelpView([]key.Binding{submit, authKeys.switchField, authKeys.back}))

	return withLogo(th, &body, m.height)
}

func loginCmd(cfg *config, nickname, password string) tea.Cmd {
	return func() tea.Msg {
		result, err := cfg.client.login(nickname, password)
		if err != nil {
			return loginErrMsg{errors.New("couldn't log in")}
		}

		if err := cfg.presence.Start(result.Token); err != nil {
			return loginErrMsg{errors.New("couldn't set online")}
		}

		return loginSuccessMsg{
			nickname: result.Nickname,
			token:    result.Token,
		}
	}
}

func registerCmd(cfg *config, nickname, password string) tea.Cmd {
	return func() tea.Msg {
		result, err := cfg.client.register(nickname, password)
		if err != nil {
			return loginErrMsg{errors.New("couldn't register")}
		}

		return registerSuccessMsg{
			nickname: result.Nickname,
		}
	}
}

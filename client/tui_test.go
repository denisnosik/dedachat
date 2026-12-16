package client

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestCleanText(t *testing.T) {
	cases := map[string]struct{ in, want string }{
		"plain":           {"hello", "hello"},
		"cyrillic":        {"привет, мир", "привет, мир"},
		"emoji":           {"ok 👍", "ok 👍"},
		"color":           {"\x1b[31mred\x1b[0m", "red"},
		"window title":    {"a\x1b]0;pwned\x07b", "ab"},
		"clipboard write": {"x\x1b]52;c;cm0gLXJmIH4=\x07y", "xy"},
		"trailing escape": {"ab\x1b", "ab"},
		"c1 control":      {"a\u009bb", "ab"},
		"bidi override":   {"abc\u202edcba", "abcdcba"},
		"line breaks":     {"one\ntwo\r\nthree\tfour\u2028five", "one two  three four five"},
		"bell and delete": {"a\x07b\x7fc", "abc"},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := cleanText(tc.in); got != tc.want {
				t.Errorf("cleanText(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func testConfig() *config {
	return &config{
		currentUser: &CurrentUser{Nickname: "alice", Token: "token"},
		presence:    newPresence(),
		theme:       newTheme(true),
	}
}

// testSession is a chat session with no connection behind it: enough for
// the UI, which only queues outgoing text and reads events.
func testSession(t *testing.T) *chatSession {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return &chatSession{
		ctx:    ctx,
		cancel: cancel,
		events: make(chan tea.Msg, chatEventBuffer),
		outbox: make(chan string, chatOutboxBuffer),
	}
}

func typeText(s screen, text string) screen {
	for _, r := range text {
		s, _ = s.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	return s
}

func press(s screen, code rune) screen {
	s, _ = s.Update(tea.KeyPressMsg{Code: code})
	return s
}

func TestChatSendsUnicodeAndSpaces(t *testing.T) {
	session := testSession(t)
	var s screen = newChatModel(testConfig(), session, "bob", 80, 24)

	s = typeText(s, "привет мир 👋")
	s = press(s, tea.KeyEnter)

	select {
	case got := <-session.outbox:
		if got != "привет мир 👋" {
			t.Fatalf("sent %q", got)
		}
	default:
		t.Fatal("nothing was queued for sending")
	}

	chat := s.(chatModel)
	if chat.input.Value() != "" {
		t.Errorf("input not cleared: %q", chat.input.Value())
	}
	if len(chat.messages) != 1 {
		t.Fatalf("got %d messages in history, want the local echo", len(chat.messages))
	}
}

func TestChatStripsBidiControlsBeforeSending(t *testing.T) {
	session := testSession(t)
	var s screen = newChatModel(testConfig(), session, "bob", 80, 24)

	// Pasted right-to-left text with a right-to-left mark and override.
	s, _ = s.Update(tea.PasteMsg{Content: "שלום\u200f abc\u202e"})
	s = press(s, tea.KeyEnter)

	select {
	case got := <-session.outbox:
		if got != "שלום abc" {
			t.Fatalf("sent %q", got)
		}
	default:
		t.Fatal("nothing was queued for sending")
	}

	chat := s.(chatModel)
	if len(chat.messages) != 1 || chat.messages[0].Content != "שלום abc" {
		t.Fatalf("local echo is %+v, want the cleaned text", chat.messages)
	}

	// A message made only of invisible controls is not sent at all.
	s, _ = s.Update(tea.PasteMsg{Content: "\u200e\u200f\u061c\u2066"})
	press(s, tea.KeyEnter)

	select {
	case got := <-session.outbox:
		t.Fatalf("sent %q for a message with no visible text", got)
	default:
	}
}

func TestChatRejectsMessagesOverServerLimit(t *testing.T) {
	session := testSession(t)
	var s screen = newChatModel(testConfig(), session, "bob", 80, 24)

	// Within the rune limit, but 4 bytes each: over the server's frame limit.
	s, _ = s.Update(tea.PasteMsg{Content: strings.Repeat("😀", maxInputRunes)})
	s = press(s, tea.KeyEnter)

	select {
	case got := <-session.outbox:
		t.Fatalf("oversized message was sent (%d bytes)", len(got))
	default:
	}

	chat := s.(chatModel)
	if chat.status == "" {
		t.Error("no error shown for an oversized message")
	}
	if chat.input.Value() == "" {
		t.Error("input was cleared although nothing was sent")
	}
}

func TestChatIgnoresEventsFromOtherSessions(t *testing.T) {
	session := testSession(t)
	var s screen = newChatModel(testConfig(), session, "bob", 80, 24)

	s, _ = s.Update(incomingMsg{session: testSession(t), message: wsMessage{Nickname: "eve", Content: "stale"}})
	s, _ = s.Update(chatDisconnectedMsg{session: testSession(t), reason: "stale"})

	chat := s.(chatModel)
	if len(chat.messages) != 0 || chat.disconnected {
		t.Fatal("an event from a previous session reached the current chat")
	}
}

func TestChatCountsUnseenMessagesWhileScrolledUp(t *testing.T) {
	session := testSession(t)
	var s screen = newChatModel(testConfig(), session, "bob", 80, 24)

	for range 40 {
		s, _ = s.Update(incomingMsg{session: session, message: wsMessage{Nickname: "bob", Content: "hi"}})
	}
	s, _ = s.Update(tea.KeyPressMsg{Code: tea.KeyPgUp})
	s, _ = s.Update(incomingMsg{session: session, message: wsMessage{Nickname: "bob", Content: "new"}})

	if got := s.(chatModel).unseen; got != 1 {
		t.Fatalf("unseen = %d, want 1", got)
	}

	s, _ = s.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
	s, _ = s.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
	if got := s.(chatModel).unseen; got != 0 {
		t.Fatalf("unseen = %d after scrolling back down, want 0", got)
	}
}

// assertCursorAfter checks that the real cursor sits right after want on
// screen, which is where the focused input's caret belongs.
func assertCursorAfter(t *testing.T, s screen, want string) {
	t.Helper()

	content, c := s.View()
	if c == nil {
		t.Fatal("no cursor")
	}

	lines := strings.Split(ansi.Strip(content), "\n")
	if c.Y < 0 || c.Y >= len(lines) {
		t.Fatalf("cursor row %d outside %d lines", c.Y, len(lines))
	}
	before := ansi.Truncate(lines[c.Y], c.X, "")
	if !strings.HasSuffix(before, want) {
		t.Fatalf("text before cursor (%d,%d) is %q, want suffix %q", c.X, c.Y, before, want)
	}
}

func TestCursorFollowsFocusedInput(t *testing.T) {
	cfg := testConfig()

	for _, size := range []struct{ w, h int }{{80, 24}, {120, 50}, {0, 0}} {
		chat := typeText(newChatModel(cfg, testSession(t), "bob", size.w, size.h), "hi")
		assertCursorAfter(t, chat, "> hi")

		app := typeText(newAppModel(cfg, size.w, size.h), "lo")
		assertCursorAfter(t, app, "> lo")

		auth := typeText(newAuthModel(cfg, modeLogin, size.w, size.h), "bob")
		assertCursorAfter(t, auth, "│ bob")

		auth = press(auth, tea.KeyTab)
		auth = typeText(auth, "pw")
		assertCursorAfter(t, auth, "│ **")
	}
}

func TestAppClearsCompletionAfterRun(t *testing.T) {
	var s screen = newAppModel(testConfig(), 80, 24)

	// "fr" completes to "friends "; running it must not leave that
	// completion behind in the emptied input.
	s = typeText(s, "fr")
	s = press(s, tea.KeyEnter)

	if got := ansi.Strip(s.(appModel).input.View()); strings.Contains(got, "friends") {
		t.Fatalf("input still shows a completion after running a command: %q", got)
	}
}

func TestChatTracksMessagesWhileAway(t *testing.T) {
	cfg := testConfig()
	session := testSession(t)
	var s screen = newChatModel(cfg, session, "bob", 80, 24)

	incoming := func(s screen, from string) screen {
		s, _ = s.Update(incomingMsg{session: session, message: wsMessage{Nickname: from, Content: "hi"}})
		return s
	}

	// Focus never reported: the user is assumed to be looking.
	s = incoming(s, "bob")
	if got := s.(chatModel).away; got != 0 {
		t.Fatalf("away = %d with unknown focus, want 0", got)
	}

	cfg.focus = focusState{known: true, focused: false}
	s, _ = s.Update(tea.BlurMsg{})
	if session.focused.Load() {
		t.Error("session still marks messages as read after the window lost focus")
	}

	s = incoming(s, "bob")
	s = incoming(s, "bob")
	s = incoming(s, "alice") // the user's own message from another session
	if got := s.(chatModel).title(); !strings.HasPrefix(got, "(2) bob") {
		t.Errorf("title = %q, want the two messages from bob counted", got)
	}

	cfg.focus = focusState{known: true, focused: true}
	s, _ = s.Update(tea.FocusMsg{})
	if !session.focused.Load() {
		t.Error("session doesn't mark messages as read after focus came back")
	}
	if got := s.(chatModel).title(); got != "bob · "+appName {
		t.Errorf("title = %q after focus came back", got)
	}
}

func TestChatNotification(t *testing.T) {
	cfg := testConfig()
	cfg.notify = true
	chat := newChatModel(cfg, testSession(t), "bob", 80, 24)

	n, ok := chat.notificationFor(wsMessage{
		Nickname: "bo\x1b[31mb",
		Content:  "\x1b]0;x\x07" + strings.Repeat("я", 2*notificationBodyRunes),
	})
	if !ok {
		t.Fatal("no notification")
	}
	if n.Title != "bob" {
		t.Errorf("title = %q, want the cleaned nickname", n.Title)
	}
	if body := []rune(n.Body); len(body) != notificationBodyRunes || body[0] != 'я' {
		t.Errorf("body is %d runes starting with %q, want %d cleaned runes", len(body), string(body[:1]), notificationBodyRunes)
	}
	if !n.OnlyWhenUnfocused {
		t.Error("notification would show while the user is looking at the terminal")
	}

	if _, ok := chat.notificationFor(wsMessage{Content: "notice"}); ok {
		t.Error("client notices must not raise notifications")
	}

	cfg.notify = false
	if _, ok := chat.notificationFor(wsMessage{Nickname: "bob", Content: "hi"}); ok {
		t.Error("notification raised although notifications are off")
	}
}

func TestRootViewAndFocusRouting(t *testing.T) {
	cfg := testConfig()
	session := testSession(t)
	session.focused.Store(true)

	m := newClientModel(cfg)
	if v := m.View(); !v.AltScreen || !v.ReportFocus || v.MouseMode != tea.MouseModeNone || v.WindowTitle == "" {
		t.Errorf("menu view: alt=%v focus=%v mouse=%v title=%q", v.AltScreen, v.ReportFocus, v.MouseMode, v.WindowTitle)
	}

	m.current = newChatModel(cfg, session, "bob", 80, 24)
	if v := m.View(); v.MouseMode != tea.MouseModeCellMotion || !strings.Contains(v.WindowTitle, "bob") {
		t.Errorf("chat view: mouse=%v title=%q", v.MouseMode, v.WindowTitle)
	}

	next, _ := m.Update(tea.BlurMsg{})
	if !cfg.focus.away() || session.focused.Load() {
		t.Fatal("blur did not reach the config and the open chat")
	}
	next.(clientModel).Update(tea.FocusMsg{})
	if cfg.focus.away() || !session.focused.Load() {
		t.Fatal("focus did not reach the config and the open chat")
	}
}

func TestBusyStateShowsSpinnerUntilResult(t *testing.T) {
	cfg := testConfig()

	var auth screen = newAuthModel(cfg, modeLogin, 80, 40)
	auth = typeText(auth, "bob")
	auth = press(auth, tea.KeyEnter)
	auth = typeText(auth, "pw")
	auth, cmd := auth.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil || !auth.(authModel).busy {
		t.Fatal("submitting the login form didn't start a request")
	}
	if content, _ := auth.View(); !strings.Contains(content, "logging in…") {
		t.Error("no progress shown while logging in")
	}
	auth, _ = auth.Update(loginErrMsg{err: errNotLoggedIn})
	if auth.(authModel).busy {
		t.Error("still busy after the login failed")
	}

	var app screen = newAppModel(cfg, 80, 40)
	app = typeText(app, "notifications")
	app, cmd = app.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil || !app.(appModel).busy {
		t.Fatal("a server command didn't show progress")
	}

	// A second command waits until the first one has answered.
	app = typeText(app, "notifications")
	if _, cmd := app.Update(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil {
		t.Error("a command ran while another was still in flight")
	}

	app, _ = app.Update(notificationsResultMsg{})
	if app.(appModel).busy {
		t.Error("still busy after the result arrived")
	}
}

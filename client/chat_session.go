package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

	tea "charm.land/bubbletea/v2"
	"github.com/gorilla/websocket"
)

const (
	chatDialWait     = 5 * time.Second
	chatWriteWait    = 10 * time.Second
	chatCloseWait    = time.Second
	markAsReadPeriod = 2 * time.Second
	chatEventBuffer  = 64
	chatOutboxBuffer = 16
)

var errSendingTooFast = errors.New("sending too fast, message not sent")

type wsMessage struct {
	Nickname  string    `json:"nickname"`
	CreatedAt time.Time `json:"created_at"`
	Content   string    `json:"content"`
}

// Messages a chatSession delivers to the program. Each carries the session it
// came from, so an event that was already queued when the user left a chat
// cannot show up in the next one.
type (
	incomingMsg struct {
		session *chatSession
		message wsMessage
	}
	chatDisconnectedMsg struct {
		session *chatSession
		reason  string
	}
	sendFailedMsg struct {
		session *chatSession
		err     error
	}
)

// chatSession is one open chat socket. Its goroutines own all network I/O,
// so the UI never blocks on the connection: incoming traffic arrives as
// messages through waitForEvent, and outgoing text is handed over through a
// buffered outbox that a single writer drains, which keeps messages in order
// and satisfies gorilla's one-writer rule.
type chatSession struct {
	conn      *websocket.Conn
	ctx       context.Context
	cancel    context.CancelFunc
	events    chan tea.Msg
	outbox    chan string
	closeOnce sync.Once
	// focused mirrors the window focus the UI last saw. Read receipts are
	// only sent while it is set, so messages that arrive while the user is
	// in another window stay unread until they come back.
	focused atomic.Bool
}

// openChat dials the chat socket. focused is the window focus at the time,
// see chatSession.focused.
func (c *Client) openChat(chatID uuid.UUID, token string, focused bool) (*chatSession, error) {
	wsURL := fmt.Sprintf("%s/api/chats/ws?chat_id=%s&token=%s", wsBaseURL(), chatID, url.QueryEscape(token))

	dialer := websocket.Dialer{HandshakeTimeout: chatDialWait}
	conn, res, err := dialer.Dial(wsURL, nil)
	if res != nil {
		defer res.Body.Close()
	}
	if err != nil {
		return nil, fmt.Errorf("couldn't connect to chat")
	}

	ctx, cancel := context.WithCancel(context.Background())
	s := &chatSession{
		conn:   conn,
		ctx:    ctx,
		cancel: cancel,
		events: make(chan tea.Msg, chatEventBuffer),
		outbox: make(chan string, chatOutboxBuffer),
	}
	s.focused.Store(focused)

	go s.readLoop()
	go s.writeLoop()
	go s.markAsReadLoop(c, chatID, token)

	return s, nil
}

// waitForEvent returns a command that delivers the session's next event.
// Whoever handles the event issues it again to keep listening.
func (s *chatSession) waitForEvent() tea.Cmd {
	return func() tea.Msg {
		select {
		case msg := <-s.events:
			return msg
		case <-s.ctx.Done():
			// The reader queues the disconnect notice before it cancels
			// ctx, so drain what is left instead of losing it to select's
			// random choice.
			select {
			case msg := <-s.events:
				return msg
			default:
				return nil
			}
		}
	}
}

// send queues text for the writer without blocking the UI.
func (s *chatSession) send(text string) error {
	select {
	case s.outbox <- text:
		return nil
	default:
		return errSendingTooFast
	}
}

// close sends a close frame and hangs up. It is safe to call more than once
// and from any goroutine: WriteControl and Close are the only connection
// methods that may run concurrently with the reader and writer.
func (s *chatSession) close() {
	s.closeOnce.Do(func() {
		s.cancel()
		_ = s.conn.WriteControl(
			websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""),
			time.Now().Add(chatCloseWait),
		)
		_ = s.conn.Close()
	})
}

// closeCmd runs close off the UI goroutine, since the close frame may wait
// on the network.
func (s *chatSession) closeCmd() tea.Cmd {
	return func() tea.Msg {
		s.close()
		return nil
	}
}

func (s *chatSession) post(msg tea.Msg) bool {
	select {
	case s.events <- msg:
		return true
	case <-s.ctx.Done():
		return false
	}
}

func (s *chatSession) readLoop() {
	// A dead connection stops the writer and the read-receipt loop too.
	defer s.cancel()

	for {
		_, data, err := s.conn.ReadMessage()
		if err != nil {
			s.post(chatDisconnectedMsg{session: s, reason: disconnectReason(err)})
			return
		}

		var msg wsMessage
		if err := json.Unmarshal(data, &msg); err != nil {
			// Shown as a system line rather than dropped, so nothing the
			// server sent goes missing silently.
			msg = wsMessage{Content: string(data), CreatedAt: time.Now()}
		}

		if !s.post(incomingMsg{session: s, message: msg}) {
			return
		}
	}
}

func (s *chatSession) writeLoop() {
	for {
		select {
		case <-s.ctx.Done():
			return
		case text := <-s.outbox:
			if err := s.conn.SetWriteDeadline(time.Now().Add(chatWriteWait)); err != nil {
				s.post(sendFailedMsg{session: s, err: err})
				return
			}
			if err := s.conn.WriteMessage(websocket.TextMessage, []byte(text)); err != nil {
				s.post(sendFailedMsg{session: s, err: err})
				return
			}
		}
	}
}

// setFocused records the window focus; it is called from the UI goroutine.
func (s *chatSession) setFocused(focused bool) {
	s.focused.Store(focused)
}

// markAsReadLoop keeps the chat marked as read while it is open and the
// window has focus. A failed request is simply retried on the next tick:
// there is nowhere useful to report it, and writing to stderr would draw over
// the full-screen UI.
func (s *chatSession) markAsReadLoop(c *Client, chatID uuid.UUID, token string) {
	ticker := time.NewTicker(markAsReadPeriod)
	defer ticker.Stop()

	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			if s.focused.Load() {
				_ = c.markAsRead(chatID, token)
			}
		}
	}
}

// disconnectReason turns a read error into a short line for the status bar,
// using the server's close reason when it gave one.
func disconnectReason(err error) string {
	var closeErr *websocket.CloseError
	if errors.As(err, &closeErr) {
		switch {
		case closeErr.Text != "":
			return "disconnected: " + cleanText(closeErr.Text)
		case closeErr.Code == websocket.CloseServiceRestart:
			return "disconnected: server is restarting"
		}
	}
	return "disconnected from server"
}

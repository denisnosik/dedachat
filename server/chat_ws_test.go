package server

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
)

func createChat(t *testing.T, targetNickname, userToken string) uuid.UUID {
	t.Helper()

	res := createChatRequest(t, targetNickname, userToken)
	defer res.Body.Close()
	require.Contains(t, []int{http.StatusOK, http.StatusCreated}, res.StatusCode)

	var chat Chat
	require.NoError(t, json.NewDecoder(res.Body).Decode(&chat))
	require.NotEqual(t, uuid.UUID{}, chat.ID)

	return chat.ID
}

func dialChatWS(t *testing.T, chatID, token string) (*websocket.Conn, *http.Response, error) {
	t.Helper()

	wsURL := "ws" + strings.TrimPrefix(baseURL, "http")
	wsURL += "/api/chats/ws?chat_id=" + url.QueryEscape(chatID) + "&token=" + url.QueryEscape(token)

	return websocket.DefaultDialer.Dial(wsURL, nil)
}

// dialChatWSExpectError asserts the handshake was rejected with wantStatus.
func dialChatWSExpectError(t *testing.T, chatID, token string, wantStatus int) {
	t.Helper()

	conn, res, err := dialChatWS(t, chatID, token)
	if conn != nil {
		defer conn.Close()
	}
	require.ErrorIs(t, err, websocket.ErrBadHandshake)
	require.NotNil(t, res)
	defer res.Body.Close()
	require.Equal(t, wantStatus, res.StatusCode)
}

func TestChatWS(t *testing.T) {
	withLeakCheck(t)

	t.Run("member connects", func(t *testing.T) {
		user := createAndLoginUser(t)
		friend := createAndLoginUser(t)
		makeFriends(t, user, friend)
		chatID := createChat(t, friend.nickname, user.token)

		conn, res, err := dialChatWS(t, chatID.String(), user.token)
		require.NoError(t, err)
		defer conn.Close()
		defer res.Body.Close()
	})

	t.Run("non-member is rejected", func(t *testing.T) {
		user := createAndLoginUser(t)
		friend := createAndLoginUser(t)
		stranger := createAndLoginUser(t)
		makeFriends(t, user, friend)
		chatID := createChat(t, friend.nickname, user.token)

		dialChatWSExpectError(t, chatID.String(), stranger.token, http.StatusForbidden)
	})

	t.Run("nonexistent chat is rejected", func(t *testing.T) {
		user := createAndLoginUser(t)

		dialChatWSExpectError(t, uuid.New().String(), user.token, http.StatusForbidden)
	})

	t.Run("invalid token", func(t *testing.T) {
		user := createAndLoginUser(t)
		friend := createAndLoginUser(t)
		makeFriends(t, user, friend)
		chatID := createChat(t, friend.nickname, user.token)

		dialChatWSExpectError(t, chatID.String(), "not-a-jwt", http.StatusUnauthorized)
	})

	t.Run("missing token", func(t *testing.T) {
		user := createAndLoginUser(t)
		friend := createAndLoginUser(t)
		makeFriends(t, user, friend)
		chatID := createChat(t, friend.nickname, user.token)

		dialChatWSExpectError(t, chatID.String(), "", http.StatusBadRequest)
	})

	t.Run("invalid chat_id", func(t *testing.T) {
		user := createAndLoginUser(t)

		dialChatWSExpectError(t, "not-a-uuid", user.token, http.StatusBadRequest)
	})

	t.Run("missing chat_id", func(t *testing.T) {
		user := createAndLoginUser(t)

		dialChatWSExpectError(t, "", user.token, http.StatusBadRequest)
	})
}

// sendExpectInvalidPayloadClose sends text and asserts that the server hangs
// up with 1007 (invalid frame payload data). Chat history sent on connect may
// arrive before the close frame and is skipped.
func sendExpectInvalidPayloadClose(t *testing.T, conn *websocket.Conn, text string) {
	t.Helper()

	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(text)))
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))

	var err error
	for err == nil {
		_, _, err = conn.ReadMessage()
	}
	var closeErr *websocket.CloseError
	require.ErrorAs(t, err, &closeErr)
	require.Equal(t, websocket.CloseInvalidFramePayloadData, closeErr.Code)
}

// readChatMessage reads one chat message, failing the test if none arrives
// in time.
func readChatMessage(t *testing.T, conn *websocket.Conn) wsMessage {
	t.Helper()

	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
	_, data, err := conn.ReadMessage()
	require.NoError(t, err)

	var msg wsMessage
	require.NoError(t, json.Unmarshal(data, &msg))
	return msg
}

func TestChatWSMessageValidation(t *testing.T) {
	withLeakCheck(t)

	t.Run("invalid message closes the connection", func(t *testing.T) {
		user := createAndLoginUser(t)
		friend := createAndLoginUser(t)
		makeFriends(t, user, friend)
		chatID := createChat(t, friend.nickname, user.token)

		cases := map[string]string{
			"invalid UTF-8":           "bad \xff byte",
			"truncated UTF-8":         "bad \xd0",
			"CSI sequence":            "\x1b[2Jbad",
			"OSC title sequence":      "\x1b]0;bad\x07",
			"OSC clipboard sequence":  "\x1b]52;c;YmFk\x1b\\",
			"C1 CSI":                  "bad \u009b2J",
			"newline":                 "first\nsecond",
			"carriage return":         "first\rsecond",
			"tab":                     "bad\ttab",
			"NUL":                     "bad\x00nul",
			"DEL":                     "bad\x7fdel",
			"line separator":          "first\u2028second",
			"paragraph separator":     "first\u2029second",
			"right-to-left override":  "bad \u202ereversed",
			"left-to-right embedding": "bad \u202aembedded",
			"first strong isolate":    "bad \u2068isolated\u2069",
			"right-to-left mark":      "bad \u200fmark",
		}

		for name, text := range cases {
			t.Run(name, func(t *testing.T) {
				conn, res, err := dialChatWS(t, chatID.String(), user.token)
				require.NoError(t, err)
				defer conn.Close()
				defer res.Body.Close()

				sendExpectInvalidPayloadClose(t, conn, text)
			})
		}
	})

	t.Run("invalid message is not stored", func(t *testing.T) {
		user := createAndLoginUser(t)
		friend := createAndLoginUser(t)
		makeFriends(t, user, friend)
		chatID := createChat(t, friend.nickname, user.token)

		// The zero-width joiner in the emoji sequence is a format character
		// that must stay allowed.
		valid := []string{"before", "привет 👨\u200d👩\u200d👧 مرحبا"}
		invalid := []string{"\x1b]0;bad\x07", "bad \u202ereversed"}

		// The server handles one connection's frames in order, so once the
		// 1007 close arrives the valid message sent before it is stored.
		for i := range valid {
			conn, res, err := dialChatWS(t, chatID.String(), user.token)
			require.NoError(t, err)
			defer conn.Close()
			defer res.Body.Close()

			require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(valid[i])))
			sendExpectInvalidPayloadClose(t, conn, invalid[i])
		}

		// History arrives oldest first. A stored invalid message would sit
		// between the two valid ones.
		conn, res, err := dialChatWS(t, chatID.String(), friend.token)
		require.NoError(t, err)
		defer conn.Close()
		defer res.Body.Close()

		for _, want := range valid {
			msg := readChatMessage(t, conn)
			require.Equal(t, want, msg.Content)
			require.Equal(t, user.nickname, msg.Nickname)
		}
	})
}

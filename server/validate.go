package server

import (
	"errors"
	"fmt"
	"unicode"
	"unicode/utf8"
)

// Nickname length bounds, in runes. The upper bound keeps a nickname short
// enough to fit next to a message in a terminal line.
const (
	minNicknameLen = 3
	maxNicknameLen = 32
)

// validateNickname reports why a nickname cannot be registered, or nil if it
// can. Nicknames are shown to every user on every client, so they are limited
// to visible characters: no control or format characters (which covers escape
// sequences and bidirectional overrides), no whitespace of any kind, no
// unassigned or private-use code points, and valid UTF-8 only.
func validateNickname(nickname string) error {
	if !utf8.ValidString(nickname) {
		return errors.New("nickname must be valid UTF-8")
	}

	n := utf8.RuneCountInString(nickname)
	if n < minNicknameLen || n > maxNicknameLen {
		return fmt.Errorf("nickname must be %d to %d characters long", minNicknameLen, maxNicknameLen)
	}

	for _, r := range nickname {
		if unicode.IsSpace(r) {
			return errors.New("nickname must not contain whitespace")
		}
		// IsGraphic excludes the control (Cc), format (Cf), private-use (Co)
		// and unassigned (Cn) categories, as well as line and paragraph
		// separators.
		if !unicode.IsGraphic(r) {
			return errors.New("nickname must contain only printable characters")
		}
	}

	return nil
}

// validMessageContent reports whether a chat message can be stored and
// broadcast. Messages are single-line text drawn straight into other users'
// terminals, so they must be valid UTF-8 and must not contain control
// characters (C0, DEL and C1, which covers every escape sequence and line
// break), line or paragraph separators, or bidirectional formatting
// characters. Other format characters stay allowed: the zero-width joiner and
// non-joiner are part of emoji sequences and of several scripts.
func validMessageContent(msg []byte) bool {
	if !utf8.Valid(msg) {
		return false
	}

	for _, r := range string(msg) {
		if unicode.IsControl(r) ||
			unicode.In(r, unicode.Zl, unicode.Zp, unicode.Bidi_Control) {
			return false
		}
	}

	return true
}

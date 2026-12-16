package client

import (
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

// cleanText makes text that came from the server safe to draw. Message
// bodies and nicknames are stored exactly as other users sent them, so they
// can carry escape sequences that would retitle the window, rewrite the
// clipboard or garble the screen, and bidirectional overrides that make text
// read differently from what it is. Escape sequences are stripped, other
// control characters are dropped, and tabs and line breaks become spaces so
// that every message stays on its own line.
func cleanText(s string) string {
	s = ansi.Strip(s)
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n' || r == '\r', unicode.In(r, unicode.Zl, unicode.Zp):
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Bidi_Control, r):
			return -1
		}
		return r
	}, s)
}

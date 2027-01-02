package words

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Clip shortens a text for the page.
func Clip(s string, size int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= size {
		return s
	}
	return strings.TrimSpace(string([]rune(s)[:size-1])) + "…"
}

// LastRunes is the end of a text, at most size runes of it.
func LastRunes(s string, size int) string {
	if utf8.RuneCountInString(s) <= size {
		return s
	}
	all := []rune(s)
	return string(all[len(all)-size:])
}

// Shorten puts a text on one line and cuts it between two words.
func Shorten(s string, size int) string {
	all := strings.Fields(s)
	res := ""
	for i, word := range all {
		next := strings.TrimSpace(res + " " + word)
		room := size
		if i < len(all)-1 {
			room -= len(" ...")
		}
		if len([]rune(next)) > room {
			return strings.TrimSpace(res + " ...")
		}
		res = next
	}
	return res
}

// CutAtSpace shortens a text at the last space before its limit.
func CutAtSpace(s string, size int) string {
	all := []rune(s)
	if len(all) <= size {
		return s
	}
	head := strings.TrimRightFunc(string(all[:size]), unicode.IsSpace)
	if i := strings.LastIndexFunc(head, unicode.IsSpace); i > 0 {
		head = strings.TrimRightFunc(head[:i], unicode.IsSpace)
	}
	return head + " …"
}

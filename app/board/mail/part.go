package mail

import (
	"slices"
	"strings"

	"github.com/umputun/agterm-hub/app/images"
	"github.com/umputun/agterm-hub/app/store"
)

// Part is a text of the user, or the part of it that is one task's, copied exactly, with its pictures.
func Part(pictures *images.Images, e store.Entry, part string) (string, error) {
	typed, names := pictures.Split(e.Text)
	// a session copies the paths of the pictures along
	part, copied := pictures.Split(part)
	if slices.ContainsFunc(copied, func(name string) bool { return !slices.Contains(names, name) }) {
		return "", store.Refuse("A picture in WORDS is not one of that text")
	}
	if part != "" {
		// an apostrophe of the user cannot stand in the quotes of a command, so either form finds the text
		plain := func(s string) string { return strings.ReplaceAll(s, "’", "'") }
		at := strings.Index(plain(typed), plain(part))
		if at < 0 {
			return "", store.Refuse("WORDS is copied from what the user typed exactly")
		}
		from := len([]rune(plain(typed)[:at]))
		typed = string([]rune(typed)[from : from+len([]rune(part))])
	}
	var res []string
	if typed != "" {
		res = append(res, typed)
	}
	for _, name := range names {
		res = append(res, pictures.Dir()+"/"+name)
	}
	return strings.Join(res, "\n"), nil
}

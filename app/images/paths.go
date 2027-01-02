package images

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// what can stand right before a path. After anything else, as in ./a.png or host:/a.png, it is another file
	before = "([\"'\u201c\u2018\u00ab*`"
	// what ends a path
	after = "<>()[]\"'`*,;\u201c\u201d\u2018\u2019\u00ab\u00bb\u2026"
)

// ending is .png, .jpg or .jpeg anywhere in a word.
var ending = regexp.MustCompile(`(?i)\.(?:png|jpe?g)`)

// pathsIn is the full paths of pictures in a text, as the page makes links of them.
func pathsIn(text string) []string {
	res := []string{}
	last := ' ' // the rune before
	for at := 0; at < len(text); {
		r, size := utf8.DecodeRuneInString(text[at:])
		if r != '/' || !unicode.IsSpace(last) && !strings.ContainsRune(before, last) {
			last = r
			at += size
			continue
		}
		word := text[at:]
		if end := strings.IndexFunc(word, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(after, r) }); end >= 0 {
			word = word[:end]
		}
		path := pictureIn(word)
		if path == "" {
			last = r
			at += size
			continue
		}
		res = append(res, path)
		at += len(path)
		last, _ = utf8.DecodeLastRuneInString(path)
	}
	return res
}

// pictureIn is the longest start of a word that ends as the name of a picture, "" for none.
func pictureIn(word string) string {
	ends := ending.FindAllStringIndex(word, -1)
	for _, end := range slices.Backward(ends) {
		if rest := word[end[1]:]; !goesOn(rest) {
			return word[:end[1]]
		}
	}
	return ""
}

// goesOn tells whether a name does not end here, as in a.png.bak or a.png/b, but a full stop at the end of a sentence is
// no part of it.
func goesOn(rest string) bool {
	r, size := utf8.DecodeRuneInString(rest)
	if r == '.' {
		r, _ = utf8.DecodeRuneInString(rest[size:])
		return isWord(r)
	}
	return isWord(r) || r == '/' || r == '-'
}

func isWord(r rune) bool {
	return r != utf8.RuneError && (r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r))
}

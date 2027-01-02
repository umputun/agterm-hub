package review

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// contextMax is about the few lines an agent should write before a question.
const contextMax = 700

var (
	// partStart is a heading, or a rule of three and more -, * or _. It starts the part of a document a question is about.
	partStart = regexp.MustCompile(`^ {0,3}(?:#{1,6}\s|-(?: *-){2,} *$|\*(?: *\*){2,} *$|_(?: *_){2,} *$)`)
	// fenceOpen is the first line of a block of code, ``` or ~~~ with any language after it.
	fenceOpen = regexp.MustCompile("^ {0,3}(?:(`{3,})[^`]*|(~{3,}).*)$")
	// blankRow is what stands between two paragraphs.
	blankRow = regexp.MustCompile(`\n[ \t]*\n`)
	// asksLast is a question mark at the end, also under emphasis as in **Why?**.
	asksLast = regexp.MustCompile(`\?[*_\s]*$`)
)

// contextOf is the short text a question is pinned to: what stands between the last heading or rule and its line,
// without the question itself. For one pinned to a heading that is the text under it.
func contextOf(source string, lines *Lines) string {
	if lines == nil {
		return ""
	}
	rows := strings.Split(source, "\n")
	starts, at, end := partStarts(rows), lines.First-1, lines.Last
	headed := slices.Contains(starts, at)
	from, next := 0, len(rows)
	for _, start := range starts {
		if start > at {
			next = start
			break
		}
		from = start + 1
	}
	if headed && end == lines.First {
		end = next
	}
	end = max(from, min(end, len(rows)))
	parts := paragraphs(strings.Join(rows[from:end], "\n"))
	if len(parts) > 0 && asksLast.MatchString(parts[len(parts)-1]) {
		parts = parts[:len(parts)-1]
	}
	for len(parts) > 1 && utf8.RuneCountInString(strings.Join(parts, "\n\n")) > contextMax {
		if headed {
			parts = parts[:len(parts)-1]
		} else {
			parts = parts[1:]
		}
	}
	return cutTo(strings.Join(parts, "\n\n"), contextMax)
}

// partStarts is the headings and rules of a markdown text by their rows, without those in a block of code.
func partStarts(rows []string) []int {
	res, fence := []int{}, ""
	for i, row := range rows {
		if fence != "" {
			if closes(row, fence) {
				fence = ""
			}
			continue
		}
		if m := fenceOpen.FindStringSubmatch(row); m != nil {
			fence = m[1] + m[2]
			continue
		}
		if partStart.MatchString(row) {
			res = append(res, i)
		}
	}
	return res
}

// closes tells whether a row ends a block of code: at least as many of the same sign, and nothing else.
func closes(row, fence string) bool {
	signs := strings.TrimLeft(row, " ")
	if len(row)-len(signs) > 3 {
		return false
	}
	signs = strings.TrimRightFunc(signs, unicode.IsSpace)
	return len(signs) >= len(fence) && strings.Trim(signs, fence[:1]) == ""
}

func paragraphs(text string) []string {
	res := []string{}
	for _, part := range blankRow.Split(strings.Trim(text, "\n"), -1) {
		if strings.TrimSpace(part) != "" {
			res = append(res, part)
		}
	}
	return res
}

// cutTo shortens a text to a number of runes, at the end of a word where it has one.
func cutTo(text string, size int) string {
	if utf8.RuneCountInString(text) <= size {
		return text
	}
	res := string([]rune(text)[:size])
	if i := strings.LastIndexFunc(res, unicode.IsSpace); i >= 0 {
		res = strings.TrimRightFunc(res[:i], unicode.IsSpace)
	}
	return res + "\u2026"
}

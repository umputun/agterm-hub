package screen

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

var anySpace = strings.NewReplacer(`[^\s]`, `[^\s\v\x{85}\p{Z}]`, `\s`, `[\s\v\x{85}\p{Z}]`)

// pattern compiles an expression whose \s is any white space, since the agents draw no-break spaces too.
func pattern(expr string) *regexp.Regexp { return regexp.MustCompile(anySpace.Replace(expr)) }

// rowsOf takes a text apart into its lines, none for an empty one.
func rowsOf(text string) []string {
	if text == "" {
		return nil
	}
	res := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	for i, ln := range res {
		res[i] = strings.TrimSuffix(ln, "\r")
	}
	return res
}

func blank(line string) bool { return strings.TrimSpace(line) == "" }

func trimRight(line string) string { return strings.TrimRightFunc(line, unicode.IsSpace) }

func size(s string) int { return utf8.RuneCountInString(s) }

// skip is a text without its first n characters.
func skip(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[i:]
		}
		n--
	}
	return ""
}

// indentOf is how many blank characters a line starts with.
func indentOf(line string) int {
	return size(line) - size(strings.TrimLeftFunc(line, unicode.IsSpace))
}

// words makes each run of white space one space, so that a line wrapped between words still matches.
func words(text string) string { return strings.Join(strings.Fields(text), " ") }

func clip(text string, limit int) string {
	text = strings.TrimSpace(text)
	if r := []rune(text); len(r) > limit {
		return trimRight(string(r[:limit-1])) + "…"
	}
	return text
}

// tailOf is the last characters of a text.
func tailOf(text string, limit int) string { return skip(text, max(0, size(text)-limit)) }

// isRule is whether a line is nothing but one of the lines that part a dialog, wherever it starts.
func isRule(line, sign string) bool {
	text := strings.TrimSpace(line)
	return size(text) > 10 && strings.Trim(text, sign) == ""
}

// isEdge is whether a line is a rule of Claude Code itself. Only those start in the first column, and no text does.
func isEdge(line, sign string) bool { return strings.HasPrefix(line, sign) && isRule(line, sign) }

// edges are the places of the rules of Claude Code itself.
func edges(rows []string, sign string) []int {
	var res []int
	for i, ln := range rows {
		if isEdge(ln, sign) {
			res = append(res, i)
		}
	}
	return res
}

// dedent takes the blanks off that all lines start with, and all of a blank line.
func dedent(text string) string {
	rows := strings.Split(text, "\n")
	margin := -1
	for _, ln := range rows {
		if !blank(ln) && (margin < 0 || indentOf(ln) < margin) {
			margin = indentOf(ln)
		}
	}
	for i, ln := range rows {
		if blank(ln) {
			rows[i] = ""
			continue
		}
		rows[i] = skip(ln, margin)
	}
	return strings.Join(rows, "\n")
}

// cutByWidth is whether a row of a dialog can go on in the one after it, since the next word did not fit into the pane.
func cutByWidth(row, after string, width int) bool {
	next := strings.Fields(after)
	return !blank(row) && len(next) > 0 && size(row)+1+size(next[0]) > width-2
}

func expandTabs(line string) string {
	var b strings.Builder
	col := 0
	for _, r := range line {
		if r != '\t' {
			b.WriteRune(r)
			col++
			continue
		}
		n := 8 - col%8
		b.WriteString(strings.Repeat(" ", n))
		col += n
	}
	return b.String()
}

var chunk = pattern(`\s+|[^\s]+`)

// wrappedRows is how many rows a line takes when it breaks between words, and in one that is wider than a row.
func wrappedRows(line string, width int) int {
	res, used := 1, 0
	for _, part := range chunk.FindAllString(line, -1) {
		n := size(part)
		if used+n <= width {
			used += n
			continue
		}
		if n > width {
			n -= width - used // a long word starts in the row before
		}
		res++
		for ; n > width; n -= width {
			res++
		}
		used = n
	}
	return res
}

func hasDuplicates(list []string) bool {
	return len(slices.Compact(slices.Sorted(slices.Values(list)))) != len(list)
}

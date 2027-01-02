package review

import (
	"regexp"
	"strings"
)

var (
	// unshownFile is what stands before the name of a file with a merge conflict: "diff --cc " or "* Unmerged path ".
	unshownFile = regexp.MustCompile(`^(?:diff --\w+|\* Unmerged path) `)
	// movedTo is the new path of a renamed or copied file.
	movedTo = regexp.MustCompile(`(?m)^(?:rename|copy) to (.*)`)
)

type file struct {
	path   string
	status string   // A, M, D or R
	lines  []string // the changed ones, each with its sign
}

// filesIn is the files of a patch with their changed lines.
func filesIn(patch string) []file {
	res := []file{}
	for _, part := range fileParts(patch) {
		// a changed line can look like the rows git puts before the first change
		head, rows, _ := strings.Cut(part, "\n@@")
		named, _, _ := strings.Cut(head, "\n")
		names, plain := strings.CutPrefix(named, "diff --git ")
		if !plain {
			// agterm does not show the changes of a file with a merge conflict either
			res = append(res, file{path: unshownFile.ReplaceAllString(named, ""), status: "M"})
			continue
		}
		f := file{path: pathIn(names, head), status: statusIn(head)}
		for row := range strings.SplitSeq(rows, "\n") {
			if row != "" && (row[0] == '+' || row[0] == '-') {
				f.lines = append(f.lines, row)
			}
		}
		res = append(res, f)
	}
	return res
}

// fileParts cuts a patch where a file starts, without what is before the first one. A row of a file's text starts with
// a sign or a blank, so it never looks like that.
func fileParts(patch string) []string {
	res, start, at := []string{}, -1, 0
	for line := range strings.SplitAfterSeq(patch, "\n") {
		if strings.HasPrefix(line, "diff ") || strings.HasPrefix(line, "* Unmerged path ") {
			if start >= 0 {
				res = append(res, patch[start:at])
			}
			start = at
		}
		at += len(line)
	}
	if start >= 0 {
		res = append(res, patch[start:])
	}
	return res
}

// pathIn is the new path of a file.
func pathIn(names, head string) string {
	if m := movedTo.FindStringSubmatch(head); m != nil {
		return m[1]
	}
	// each name can hold a blank, and without a new one both are the same behind a/ and b/
	second := names[min(len(names)/2+1, len(names)):]
	return strings.TrimPrefix(strings.Trim(second, `"`), "b/")
}

func statusIn(head string) string {
	for _, s := range []struct{ row, sign string }{{"new file mode", "A"}, {"deleted file mode", "D"}, {"rename from", "R"}, {"copy from", "A"}} {
		if strings.Contains(head, "\n"+s.row+" ") {
			return s.sign
		}
	}
	return "M"
}

// wordsOf is a patch in words: each file with its status and its changed lines.
func wordsOf(files []file) string {
	parts := make([]string, 0, len(files))
	for _, f := range files {
		parts = append(parts, f.status+" "+f.path+"\n"+strings.Join(f.lines, "\n"))
	}
	return strings.Join(parts, "\n")
}

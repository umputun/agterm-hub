package transcript

import (
	"bytes"
	"errors"
	"io"
	"maps"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// checkedBytes is how much of the end of what was read is compared with the file before it is read on.
const checkedBytes = 512

var itemLink = regexp.MustCompile(`https://([\w.-]+)/([\w./-]+?)/(?:-/)?(pulls?|merge_requests|issues|work_items|discussions)/(\d+)\b`)

// tail is the end of a log, read on from where the last read ended. A long turn grows to megabytes, which each round of
// the hub would else read again.
type tail struct {
	path  string
	marks marks

	// the part of the file that was read, and its last bytes, to see that they are still there
	start, end int64
	lastStop   float64 // a Codex interruption survives eviction of its row
	last       []byte
	events     []event
	prs        map[string]bool // they stay when the rows they came from are let go
}

// read is what the last limit bytes of the file say, and whether the file begins before them. A first line that is not
// whole is left out. Of what was read before, no more than the last held bytes are kept.
func (t *tail) read(limit, held int64) (events []event, cut bool, err error) {
	f, err := os.Open(t.path)
	if err != nil {
		return nil, false, err //nolint:wrapcheck // the Reader says what was read
	}
	defer f.Close()
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, false, err //nolint:wrapcheck // the Reader says what was read
	}
	from := max(0, size-limit)
	same, err := t.unchanged(f)
	if err != nil {
		return nil, false, err
	}
	if !same || t.start > from {
		err = t.restart(f, from)
		if err == nil && !same && CodexThread(t.path) != "" {
			t.lastStop = 0
			if t.end > 0 {
				err = t.previousStop(io.NewSectionReader(f, 0, t.end))
			}
		}
	}
	if err != nil {
		return nil, false, err
	}
	rest, err := t.readOn(f)
	if err != nil {
		return nil, false, err
	}
	if size > held {
		t.events = slices.Delete(t.events, 0, t.after(size-held))
		t.start = max(t.start, size-held)
	}
	events, cut = t.events, size > limit
	if cut {
		events = events[t.after(size-limit):]
	}
	if rest != nil {
		events = append(slices.Clip(events), *rest)
	}
	return events, cut, nil
}

// after is the index of the first event whose line starts after an offset.
func (t *tail) after(off int64) int {
	return sort.Search(len(t.events), func(i int) bool { return t.events[i].off > off })
}

// unchanged tells whether the file still has what was read last. Claude Code can take its last rows back and write others.
func (t *tail) unchanged(f io.ReaderAt) (bool, error) {
	if len(t.last) == 0 {
		return false, nil
	}
	now, err := readAt(f, t.end-int64(len(t.last)), len(t.last))
	return bytes.Equal(now, t.last), err
}

// restart forgets what was read and goes to the first whole line after an offset.
func (t *tail) restart(f io.ReaderAt, from int64) error {
	t.start, t.end, t.last, t.events = from, from, nil, nil
	if from == 0 {
		return nil
	}
	err := eachLine(onFrom(f, from), func(line []byte) error {
		t.end += int64(len(line))
		return io.EOF
	})
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

// readOn reads the lines after the last one that was read. One without a newline is still being written: when it is whole
// already it is returned and not kept, and it is read again.
func (t *tail) readOn(f io.ReaderAt) (rest *event, err error) {
	err = eachLine(onFrom(f, t.end), func(line []byte) error {
		var r row
		whole := decode(line, &r)
		e, says := t.marks.event(&r, t.end)
		if line[len(line)-1] != '\n' {
			if whole && says {
				rest = &e
			}
			return nil
		}
		t.end += int64(len(line))
		if !whole {
			return nil
		}
		if says {
			if r.Type == "event_msg" && r.Payload != nil && r.Payload.interrupted() {
				t.lastStop = e.at
			}
			t.events = append(t.events, e)
		}
		if r.Type == "event_msg" && r.Payload != nil && r.Payload.Type == "item_completed" {
			item := r.Payload.Item
			if item.Type == "CommandExecution" && item.Exit != nil && *item.Exit == 0 && creates.MatchString(strings.Join(item.Command, " ")) {
				if links := made.FindAllString(item.Output, -1); len(links) > 0 {
					t.keepLinks(links[len(links)-1])
				}
			}
		}
		if r.Type == rowPRLink {
			t.keepLinks(r.PRURL)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	n := min(t.end, checkedBytes)
	t.last, err = readAt(f, t.end-n, int(n))
	return rest, err
}

func (t *tail) keepLinks(text string) {
	if t.prs == nil {
		t.prs = map[string]bool{}
	}
	for _, link := range itemLink.FindAllString(text, -1) {
		t.prs[link] = true
	}
}

func (t *tail) links() []string { return slices.Sorted(maps.Keys(t.prs)) }

// onFrom reads a file from an offset to its end.
func onFrom(f io.ReaderAt, off int64) io.Reader {
	return io.NewSectionReader(f, off, 1<<62)
}

// readAt reads n bytes, less where the file ends before.
func readAt(f io.ReaderAt, off int64, n int) ([]byte, error) {
	buf := make([]byte, n)
	got, err := f.ReadAt(buf, off)
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return buf[:got], err
}

// on the first read after opening or replacing a rollout, check just the
// interruption records before the tail. Subsequent reads handle appends.
func (t *tail) previousStop(r io.Reader) error {
	return eachLine(r, func(line []byte) error {
		if !bytes.Contains(line, []byte(`"turn_aborted"`)) && !bytes.Contains(line, []byte(`"error"`)) {
			return nil
		}
		var logRow row
		if decode(line, &logRow) && logRow.Type == "event_msg" && logRow.Payload != nil && logRow.Payload.interrupted() {
			t.lastStop = float64(logRow.Timestamp)
		}
		return nil
	})
}

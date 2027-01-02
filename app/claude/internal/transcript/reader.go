// Package transcript reads the JSONL logs Claude Code writes: where the turn of a session stands, how the work of a task
// went, which skills a session has and which folder it was in.
package transcript

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"sync"
	"time"

	"github.com/umputun/agterm-hub/app/agent"
)

const (
	nearBytes = 512 << 10        // of a log that is looked at first
	farBytes  = 8 << 20          // looked at when the turn began before that, and always kept
	keepFor   = 10 * time.Minute // a log nobody asked for that long is let go
)

// Reader reads the logs of running sessions, each on from where the last read ended. It is safe for concurrent use.
type Reader struct {
	marks     marks
	near, far int64

	mu   sync.Mutex
	logs map[string]*session
}

// session is one log with the turn that was made of it.
type session struct {
	used time.Time // guarded by the mutex of the Reader

	mu     sync.Mutex
	tail   tail
	seen   version // what the turn was made from
	turn   agent.Turn
	short  bool  // the user wrote nothing in the part that was read, and there is more before it
	reach  int64 // how far back the last turn was found to start, which spares the next look a new read
	filled bool
}

// version is what a turn depends on: the file and the question a hook reported beside it.
type version struct {
	changed time.Time
	size    int64
	asked   string
}

// Look is what a caller needs of a turn beyond the log itself.
type Look struct {
	Asked *Asked // the last question a hook of this conversation reported, nil for none
	Typed bool   // it matters what the user typed last, so the log is read further back when that is out of sight
}

// New makes a Reader. labels tell the mail of the hub apart, and reported matches the command of a report to it, nil for
// none. Rows are read with the labels given here, so changed ones need a new Reader.
func New(labels Labels, reported *regexp.Regexp) *Reader {
	return &Reader{marks: newMarks(labels, reported), near: nearBytes, far: farBytes, logs: map[string]*session{}}
}

// Turn is the current or last turn in a log. A log that does not exist yet has none: Claude Code writes the file at the
// first prompt of a conversation.
func (r *Reader) Turn(path string, look Look) (agent.Turn, error) {
	st, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return agent.Turn{State: agent.None}, nil
	}
	if err != nil {
		return agent.Turn{}, fmt.Errorf("look at the transcript: %w", err)
	}
	s := r.session(path)
	s.mu.Lock()
	defer s.mu.Unlock()
	now := version{changed: st.ModTime(), size: st.Size()}
	if look.Asked != nil {
		now.asked = look.Asked.ID
	}
	if s.filled && s.seen == now && (!look.Typed || !s.short) {
		return s.turn, nil
	}
	if err := r.renew(s, look); err != nil {
		return agent.Turn{}, fmt.Errorf("read the transcript: %w", err)
	}
	s.seen, s.filled = now, true
	return s.turn, nil
}

// session is the log at a path, and lets go of those nobody asked for.
func (r *Reader) session(path string) *session {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	for at, s := range r.logs {
		if at != path && now.Sub(s.used) > keepFor {
			delete(r.logs, at)
		}
	}
	s := r.logs[path]
	if s == nil {
		s = &session{tail: tail{path: path, marks: r.marks}}
		r.logs[path] = s
	}
	s.used = now
	return s
}

// renew reads what was added, and further back when the start of the turn is not in sight.
func (r *Reader) renew(s *session, look Look) error {
	t, cut, err := s.read(r.near, r.far, look.Asked)
	if err != nil {
		return err
	}
	short, reach := cut && t.LastTyped().At == 0, int64(0)
	if t.State == agent.Unknown || look.Typed && short {
		short = false
		// the pictures of one turn can push its start out of any fixed length
		for reach = r.far; ; reach *= 2 {
			if t, cut, err = s.read(reach, r.far, look.Asked); err != nil {
				return err
			}
			if t.Started > 0 || !cut {
				break
			}
		}
	}
	// a short look at a turn that ended does not see its start, and the next one can need it
	if t.Started > 0 || !cut {
		s.reach = reach
	}
	s.turn, s.short = t, short
	return nil
}

// read makes a turn of the last limit bytes, and tells whether the log begins before them.
func (s *session) read(limit, far int64, asked *Asked) (agent.Turn, bool, error) {
	all, cut, err := s.tail.read(limit, max(limit, far, s.reach))
	if err != nil {
		return agent.Turn{}, false, err
	}
	events := withoutNotices(all)
	t := turnOf(events, cut, asked)
	t.Reply, t.PRs = lastReply(events), s.tail.links()
	return t, cut, nil
}

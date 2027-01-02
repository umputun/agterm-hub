package transcript

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// Find is the log of a conversation in one of the given config folders of Claude Code, such as ~/.claude, false when none
// has it. Of several it is the one written last.
func Find(folders []string, conversation string) (string, bool) {
	newest, at := "", time.Time{}
	for _, folder := range folders {
		for _, path := range logsIn(folder, conversation) {
			if st, err := os.Stat(path); err == nil && (newest == "" || st.ModTime().After(at)) {
				newest, at = path, st.ModTime()
			}
		}
	}
	return newest, newest != ""
}

// logsIn is the logs of a conversation in one config folder. One that went on in another project has two.
func logsIn(folder, conversation string) []string {
	if conversation == "" || filepath.Base(conversation) != conversation {
		return nil
	}
	root := filepath.Join(folder, "projects")
	projects, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var res []string
	for _, project := range projects {
		path := filepath.Join(root, project.Name(), conversation+".jsonl")
		if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() {
			res = append(res, path)
		}
	}
	return res
}

// Cwd is the folder the Claude of a log was in last, which can be a worktree while its pane is still in the checkout.
// It is "" for a log that names none.
func Cwd(path string) (string, error) { return lastCwd(path, nearBytes) }

func lastCwd(path string, limit int64) (string, error) {
	f, err := os.Open(path) //nolint:gosec // the path of a log
	if err != nil {
		return "", fmt.Errorf("open the transcript: %w", err)
	}
	defer f.Close()
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return "", fmt.Errorf("read the transcript: %w", err)
	}
	for ; ; limit *= 4 {
		from := max(0, size-limit)
		cwd, first := "", from > 0
		err := eachLine(onFrom(f, from), func(line []byte) error {
			var r struct {
				Cwd string `json:"cwd"`
			}
			// the first line can lack its start
			if !first && bytes.Contains(line, []byte(`"cwd"`)) && decode(line, &r) && r.Cwd != "" {
				cwd = r.Cwd
			}
			first = false
			return nil
		})
		if err != nil {
			return "", fmt.Errorf("read the transcript: %w", err)
		}
		if cwd != "" || from == 0 {
			return cwd, nil
		}
	}
}

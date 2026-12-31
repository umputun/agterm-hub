package transcript

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Find is the log of a conversation in one of the given Claude Code or Codex folders, false when none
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
	var res []string
	if threadName.MatchString(conversation) {
		for _, dir := range []string{"sessions/*/*/*", "archived_sessions"} {
			paths, _ := fs.Glob(os.DirFS(folder), dir+"/rollout-*-"+conversation+".jsonl")
			for _, path := range paths {
				res = append(res, filepath.Join(folder, path))
			}
		}
	}
	root := filepath.Join(folder, "projects")
	projects, err := os.ReadDir(root)
	if err != nil {
		return res
	}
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

// Top is the checkout, worktree or project a folder is in, where a Claude finds the settings of the project, else the
// folder itself.
func Top(folder, project string) string {
	folder = filepath.Clean(folder)
	for up := folder; ; up = filepath.Dir(up) {
		if up == project {
			return up
		}
		if _, err := os.Stat(filepath.Join(up, ".git")); err == nil {
			return up
		}
		if up == filepath.Dir(up) {
			return folder
		}
	}
}

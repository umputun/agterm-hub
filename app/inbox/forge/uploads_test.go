package forge

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const secret = "0123456789abcdef0123456789abcdef"

func TestUploadName_TakesOnlyASafeNameOfAPicture(t *testing.T) {
	for raw, want := range map[string]string{
		"a.png": "a.png", "a%20b.JPG": "a b.JPG", "a.svg": "", "a.html": "", "..%2F..%2Fa.png": "", ".a.png": "", "a%2Fb.png": "", "a%00.png": "", "a%0Ab.png": "", "%zz.png": "%zz.png", "at%20100%.png": "at 100%.png", "%2%2Fa.png": "", "100%": "",
	} {
		assert.Equal(t, want, uploadName(raw), raw)
	}
}

func TestUploads_APictureIsFetchedOnce(t *testing.T) {
	u := uploads{dir: filepath.Join(t.TempDir(), "pictures")}
	long := strings.Repeat("x", 251) + ".png"
	texts := []string{"![a](/uploads/" + secret + "/a.png) ![b](/uploads/" + secret + "/b.png)", "/uploads/" + secret + "/a.png and /uploads/" + secret + "/" + long}
	var asked []string
	broken := true
	fetch := func() map[string]string {
		asked = nil
		return u.fetch(t.Context(), texts, "git.example.com", 7, func(_ context.Context, path string) ([]byte, error) {
			asked = append(asked, path)
			if broken && strings.HasSuffix(path, "b.png") {
				return nil, errors.New("down")
			}
			return []byte("data"), nil
		})
	}
	got := fetch()
	assert.Len(t, got, 2)
	assert.Contains(t, asked, "projects/7/uploads/"+secret+"/a.png")
	broken = false
	got = fetch()
	assert.Equal(t, []string{"projects/7/uploads/" + secret + "/b.png"}, asked)
	at := got["/uploads/"+secret+"/a.png"]
	data, kind, err := u.read(at)
	require.NoError(t, err)
	assert.Equal(t, "data", string(data))
	assert.Equal(t, "image/png", kind)
	info, err := os.Stat(filepath.Join(u.dir, at))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	files, err := os.ReadDir(filepath.Dir(filepath.Join(u.dir, at)))
	require.NoError(t, err)
	assert.Len(t, files, 3)
}

func TestUploads_NothingLeadsOutOfTheFolder(t *testing.T) {
	root := t.TempDir()
	u := uploads{dir: filepath.Join(root, "pictures")}
	writeFile(t, filepath.Join(root, "out", "a.png"), "outside")
	require.NoError(t, os.MkdirAll(filepath.Join(u.dir, "git.example.com"), 0o700))
	require.NoError(t, os.Symlink(filepath.Join(root, "out"), filepath.Join(u.dir, "git.example.com", "7")))
	got := u.fetch(t.Context(), []string{"/uploads/" + secret + "/a.png"}, "git.example.com", 7, func(context.Context, string) ([]byte, error) { return []byte("x"), nil })
	assert.Empty(t, got)
	assert.NoDirExists(t, filepath.Join(root, "out", secret))
	for _, at := range []string{"", "git.example.com/7/a.png", "../out/a.png", "a.txt"} {
		_, _, err := u.read(at)
		require.Error(t, err, at)
	}
}

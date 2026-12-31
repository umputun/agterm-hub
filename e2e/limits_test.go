//go:build e2e

package e2e

import (
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/store"
)

// account is what the command of the settings prints of one. Hours are those to the reset and since it was read.
type account struct {
	name       string
	used       float64 // below 0 for one nobody knows
	left, read float64 // 0 hours left is one without a reset
}

// accounts is a hub whose command for the limits prints these.
func accounts(t *testing.T, settings map[string]string, all ...account) *hub {
	t.Helper()
	file := filepath.Join(t.TempDir(), "limits.json")
	set := map[string]string{"limits-command": "cat '" + file + "'"}
	maps.Copy(set, settings)
	h := newHub(t, setup{settings: set})
	// the hub can have waited for its turn, and the times are from now on
	rows := []map[string]any{}
	for _, one := range all {
		row := map[string]any{"name": one.name}
		if one.used >= 0 {
			row["used"], row["read"] = one.used, store.Now()-one.read*3600
		}
		if one.left != 0 {
			row["resets"] = store.Now() + one.left*3600
		}
		rows = append(rows, row)
	}
	require.NoError(t, os.WriteFile(file, []byte(asJSON(map[string]any{"accounts": rows})), 0o600))
	return h
}

func TestLimits_FitANarrowWindow(t *testing.T) {
	h := accounts(t, map[string]string{"account-full": "95"}, account{"full", 99, 3, 0}, account{"fast", 61, 115, 0}, account{"lasts", 18, 128, 5})
	h.work("S1", "one", "app")
	p := h.open(look{width: 400})
	p.press("Control+g")
	p.until("document.querySelectorAll('.limit').length === 3")
	assert.True(t, p.is(`((n) => {
		const at = n.getBoundingClientRect();
		return at.left >= 0 && at.right <= innerWidth && n.scrollWidth <= n.clientWidth;
	})(document.getElementById('limits'))`))
}

func TestLimits_SayWhatThePaceOfEachAccountMeans(t *testing.T) {
	const date = `\w{3}, \w{3} \d{1,2} \d\d:\d\d`
	const soon = `(today \d\d:\d\d|` + date + `)`
	cases := []struct {
		account
		tone, words, percent string
	}{
		{account{"full", 99, 3, 0}, "limit full", `Full\|Resets in 2h 59m · ` + soon, "99%"},
		{account{"fast", 61, 115, 0}, "limit fast", `Full ` + date + ` at this pace\|Resets in 4d 18h · ` + date, "61%"},
		{account{"near", 78, 34, 0}, "limit fast", `Full ` + soon + ` at this pace\|Resets in 1d 9h · ` + date, "78%"},
		{account{"lasts", 18, 128, 0}, "limit", `Lasts at this pace\|Resets in 5d 7h · ` + date, "18%"},
		{account{"spare", 35, 7, 0}, "limit", `About 63% will go unused\|Resets in 6h 59m · ` + soon, "35%"},
		{account{"mid-week", 19, 5, 91}, "limit old", `Lasts at this pace\|Resets in 4h 59m · ` + soon + ` · read 3d ago`, "19%"},
		{account{"young", 20, 167.99, 0}, "limit", `Resets in 6d 23h · ` + date, "20%"},
		{account{"stale", 60, 60, 48}, "limit fast old", `Full by now at this pace\|Resets in 2d 11h · ` + date + ` · read 2d ago`, "60%"},
		{account{"over", 80, -2, 5}, "limit old", `Reset ` + soon + `, nothing reported since`, "?"},
		{account{"idle", 0, 0, 0}, "limit", `No reset time reported`, "0%"},
		{account{"none", -1, 0, 0}, "limit old", `No numbers yet`, "?"},
	}
	all := []account{}
	for _, one := range cases {
		all = append(all, one.account)
	}
	h := accounts(t, map[string]string{"account-full": "95"}, all...)
	h.work("S1", "one", "app")
	p := h.open(look{width: 1300})
	p.click("#to-limits")
	p.until("document.querySelector('.limit') !== null")
	names, tones, percents := p.each(".limit", "n.firstChild.textContent"), p.each(".limit", "[...n.classList].join(' ')"), p.each(".limit", "n.querySelector('b').textContent")
	words := p.each(".limit", "[...n.querySelectorAll('p')].map((p) => p.textContent).join('|')")
	marks := p.each(".limit", "!!n.querySelector('.gone')")
	require.Len(t, names, len(cases))
	for n, one := range cases {
		assert.Equal(t, []string{one.name, one.tone, one.percent}, []string{names[n], tones[n], percents[n]})
		assert.Regexp(t, "^"+one.words+"$", words[n], one.name)
		mark := "false"
		if one.left > 0 {
			mark = "true"
		}
		assert.Equal(t, mark, marks[n], one.name)
	}
	assert.Zero(t, p.count(".instead"))
}

func TestLimits_SayWhereNewTasksOfAFullAccountStart(t *testing.T) {
	h := accounts(t, map[string]string{"account-full": "95", "claude": "claude,claude2"}, account{"claude", 99, 3, 0}, account{"claude2", 18, 128, 0})
	h.work("S1", "one", "app")
	p := h.open(look{width: 1300})
	p.click("#to-limits")
	p.until("document.querySelector('.instead') !== null")
	assert.Regexp(t, `^New tasks for claude start on claude2 until (\w{3}, \w{3} \d{1,2} )?\d\d:\d\d$`, p.text(".instead"))
}

func TestLimits_OpenAndCloseAndLeaveTheRestOfThePageAsItWas(t *testing.T) {
	const path = "/api/limits"
	h := accounts(t, nil, account{"claude", 18, 128, 0})
	h.work("S1", "one", "app")
	var reads atomic.Int32
	h.front.stand(path, func(w http.ResponseWriter, r *http.Request) { reads.Add(1); h.front.pass.ServeHTTP(w, r) })
	p := h.open(look{width: 1300})
	p.openTask("one")
	p.quiet()
	assert.Zero(t, reads.Load())
	button, key := func() { p.click("#to-limits") }, func() { p.press("Control+g") }
	for n, way := range []struct {
		name         string
		opens, leave func()
	}{{"button", button, button}, {"key", key, key}, {"Escape", button, func() { p.press("Escape") }}, {"outside", button, func() { p.click("#name") }}} {
		way.opens()
		p.until(limitsOpen + " && document.querySelector('.limit') !== null")
		p.untilHere("the limits are read", func() bool { return int(reads.Load()) > n })
		way.leave()
		p.until("!" + limitsOpen)
		assert.Equal(t, "box", p.str(focused), way.name)
		assert.Equal(t, "one", p.title(), way.name)
	}
	assert.EqualValues(t, 4, reads.Load())
	h.front.stand(path, answer(http.StatusConflict, map[string]string{"error": "The limits cannot be read: gone"}))
	button()
	p.until("document.getElementById('limits').textContent.includes('cannot be read: gone')")
}

func TestLimits_AWindowWithoutACommandHasNoButton(t *testing.T) {
	h := newHub(t)
	h.work("S1", "one", "app")
	p := h.open(look{width: 1300})
	assert.False(t, p.sees("#to-limits"))
}

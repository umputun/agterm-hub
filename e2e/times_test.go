//go:build e2e

package e2e

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/umputun/agterm-hub/app/store"
)

const rowAges = "[...document.querySelectorAll('#board .task .age')].map((n) => n.textContent)"

func TestTimes_ARowSaysHowLongItsTaskRunsAndNotWhenItLastReported(t *testing.T) {
	h := newHub(t)
	p, one, two, three := h.three()
	for _, session := range []string{"S1", "S2", "S3"} {
		h.claude(session).run("stage", "implementing", "writing it")
	}
	now := store.Now()
	for _, step := range []struct {
		seconds, idle float64
		want          string
	}{{20, 0, "under 1m"}, {330, 0, "5m"}, {3870, 0, "1h 4m"}, {97230, 0, "1d 3h"}, {97230, 97230 - 750, "12m"}} {
		h.sql("UPDATE tasks SET created = ?, reported = ?, idle = ? WHERE id = ?", now-step.seconds, now-1050, step.idle, one)
		p.until(rowAges + "[0] === " + quoted(step.want))
	}
	p.openTask("one")
	p.until("document.querySelector('#about .state')?.textContent.includes('reported 17m ago')")

	h.joined(three)
	h.claude("S1").run("need", "Which one?")
	h.claude("S2").run("moved", "another session")
	h.claude("S3").run("finish", "done")
	h.sql("UPDATE tasks SET created = ?, idle = 0, idle_since = ? WHERE id = ?", now-7530, now-3930, one)
	h.sql("UPDATE tasks SET created = ?1, idle = 0, reported = ?2, idle_since = ?2 WHERE id IN (?3, ?4)", now-7530, now-330, two, three)
	p.until(rowAges + ".join() === '1h 0m,5m ago,2h 0m'")
	assert.Equal(t, "took 2h 0m", p.text(".task .spent"))
	p.openTask("three")
	p.sends("one more thing")
	p.until(rowAges + ".join() === '1h 0m,2h 0m,2h 0m' && !document.querySelector('.task .spent')")
	assert.InDelta(t, 330, h.task(three).Idle, 20)

	// it closed before its first report, and the time it ran was left out of the row
	h.sql("UPDATE tasks SET need = 0, reported = 0 WHERE id = ?", one)
	h.app.Close("S1")
	p.until(rowAges + "[0] === '1h 0m' && document.querySelector('.task .phase').textContent === 'Session closed'")
}

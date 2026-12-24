package engine

import (
	"math"
	"math/bits"
	"slices"
)

// The roll call is for keys that have no clock of their own but come together: forty servers that report after every release, whenever that
// is. Nobody knows when the next round will be, but once half of the usual attendance has come, those who normally come too are expected
// within moments. A key with a rhythm answers to its own rhythm instead, which makes fewer mistakes.

const (
	quorum    = 3  // keys in a group that is worth a roll call: with two, one witness is not enough
	rollKnown = 8  // rounds after which a key can be called absent
	doorWidth = 20 // the doors stay open this many times longer than the second quarter of the attendance took to come
	minDoors  = minute
)

type group struct {
	name  string
	keys  []*key      // by name
	open  []*incident // oldest first
	timer timer       // rings when the doors close
	hold  int64       // no roll call before this moment, like key.hold

	round  uint32
	came   int     // keys that came in this round
	first  int64   // when the first one did
	early  int64   // when a quarter of the usual attendance had come
	half   int64   // when half of it had come: the roll will be called
	doors  int64   // when it will be called
	usual  []int64 // attendance of the last 8 rounds
	paces  []int64 // how long the second quarter took to come, in the last 8 rounds
	halves []int64 // when half had come, in the last 9 rounds
}

// dismiss ends the round without calling the roll.
func (g *group) dismiss() {
	if g.came > 0 {
		g.round++
		g.came, g.first, g.early, g.half, g.doors = 0, 0, 0, 0, 0
	}
}

// present says that k has opened a new turn at t.
func (e *Engine) present(k *key, t int64) {
	if e.now-t > minute { // a roll is called among those who are there, not among those who say that they were
		return
	}
	g := k.group
	if g.half == 0 && g.came > 0 && len(g.halves) >= 3 {
		gaps := make([]int64, 0, 8)
		for i := 1; i < len(g.halves); i++ {
			gaps = append(gaps, g.halves[i]-g.halves[i-1])
		}
		if t-g.first > 4*lowerMedian(gaps) { // half of them do not come any more: from now on, count on those who do
			g.usual = append(g.usual[:0], int64(g.came))
			g.dismiss()
		}
	}
	if k.round == g.round {
		return
	}
	k.round = g.round
	g.came++
	if g.came == 1 {
		g.first = t
	}
	usual := int64(len(g.keys))
	if len(g.usual) > 0 {
		usual = lowerMedian(g.usual)
	}
	half := max(2, int(usual+1)/2)
	if g.early == 0 && g.came >= (half+1)/2 {
		g.early = t
	}
	if g.half == 0 && g.came >= half {
		g.half = t
		g.halves = push(g.halves, t, 9)
		g.paces = push(g.paces, g.half-g.early, 8)
		g.doors = t + max(minDoors, doorWidth*lowerMedian(g.paces))
	}
	if g.doors != 0 {
		g.hold = max(g.hold, e.now+min(e.now-t, minute))
		e.set(&g.timer, max(g.doors, g.hold))
	}
}

// rollCall closes the round: who was not there?
func (e *Engine) rollCall(g *group) {
	t := g.doors
	worth := len(g.keys) >= quorum
	if worth {
		for _, k := range g.keys {
			switch {
			case k.round == g.round:
				k.record, k.streak = k.record<<1|1, 0
			case k.missing != 0: // an outage teaches nothing
				continue
			default:
				k.record, k.streak = k.record<<1, min(56, k.streak+1)
			}
			k.known = min(64, k.known+1)
		}
		g.usual = push(g.usual, int64(g.came), 8)
	}
	g.dismiss()
	e.set(&g.timer, 0)
	if !worth {
		return
	}
	for _, k := range g.keys {
		if k.missing == 0 && k.once == 0 && k.every == 0 && k.mood != moodRegular && k.absentTooOften() {
			e.goMissing(k, t, byRoll)
		}
	}
}

// absentTooOften: given how often it was absent before, is this stretch of absences less likely than one in a hundred?
func (k *key) absentTooOften() bool {
	came, n := k.attendance()
	if n < rollKnown || k.streak == 0 {
		return false
	}
	if 4*came < 3*n {
		return false // it misses too many rounds anyway
	}
	odds := float64(2*(n+1)) / float64(2*(n-came)+1) // one in this many
	p := 1.0
	for range k.streak {
		if p *= odds; p >= 100 {
			return true
		}
	}
	return false
}

// attendance returns to how many rounds it came, out of those that it is known for, before the present stretch of absences.
func (k *key) attendance() (came, rounds int) {
	rounds = k.known - k.streak
	if rounds <= 0 {
		return 0, 0
	}
	return bits.OnesCount64(k.record >> k.streak & (math.MaxUint64 >> (64 - rounds))), rounds
}

func lowerMedian(x []int64) int64 {
	if len(x) == 0 {
		return 0
	}
	return slices.Sorted(slices.Values(x))[max(0, len(x)/2-1)]
}

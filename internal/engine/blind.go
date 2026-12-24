package engine

import "math"

// What happens to a key when nobody was listening for a while: noshow was down, or the machine was asleep.
//
// Two mistakes are possible. One is to accuse a key whose arrival was not heard. The other is to excuse a dead key for ever, because
// something is always a little wrong at the moment when it is due: a laptop that sleeps every night, a server restarted every hour.
//
// So deafness is added up over the time in which the arrival could have come. When the deadline passes, a key that was not listened to for at
// least a twentieth of that time is excused: its arrival is assumed to have come when it was due, the key becomes unknown (neither fine nor
// missing), and it is waited for at its next turn. But every excuse has a price. The rest of the time somebody was listening, and heard
// nothing: that is evidence, it adds up from one excuse to the next, and when it amounts to a whole turn there are no more excuses.
type doubt struct {
	deaf  int64 // how long nobody listened, in the present window
	heard int   // hundredths of a window in which somebody did, over the last excuses
}

func (d *doubt) add(start, end, from, to int64) { d.deaf += max(0, min(to, end)-max(from, start)) }

func (d *doubt) reasonable(start, end int64) bool { return 20*d.deaf >= end-start && d.deaf > 0 }

func (d *doubt) excuse(start, end int64) bool {
	if !d.reasonable(start, end) {
		return false
	}
	d.heard += int(100 - 100*min(d.deaf, end-start)/(end-start))
	d.deaf = 0
	return d.heard < 100
}

// window is the time in which the next arrival of a regular key is likely to come, going by how early and how late it has been.
func (k *rhythm) window() (start, end int64) {
	early := max(k.gap/50, 5*second)
	late := early
	for _, t := range k.turns {
		if t.late > afterHole && !k.lost(t.late) {
			early, late = max(early, -t.late), max(late, t.late)
		}
	}
	return k.due - k.slot - min(early, k.gap/2), min(k.due+late, k.deadline())
}

// hush says that nobody was listening between from and to. It reports whether an arrival may have been lost.
func (k *rhythm) hush(from, to int64) bool {
	switch k.mood {
	case moodLearning: // whatever it was, it is not known well enough to say what it would have done
		return false
	case moodRegular:
		if to-from >= minute {
			k.assumeSheet(from, to)
		}
		start, end := k.window()
		k.doubt.add(start, end, from, to)
		if k.deadline() >= to || !k.excused(to) {
			return false
		}
		start, end = k.window() // of its next turn, which may have begun already
		k.doubt.add(start, end, from, to)
		return true
	}
	return k.standStill(from, to)
}

// excused is asked when the deadline has passed without an arrival. If the key deserves an excuse, it is now waited for at its first turn
// after now.
func (k *rhythm) excused(now int64) bool {
	if k.mood != moodRegular || !k.doubt.excuse(k.window()) {
		return false
	}
	v, turns := k.due-k.slot/2, 1
	if k.gap < hour {
		if n := (now - v) / k.gap; n > 0 {
			v, turns = v+n*k.gap, turns+int(n)
		}
		for h := now / hour; h > (now-week)/hour; h-- { // not in the middle of the night, if it rests at night
			if k.came(h) {
				v = min(v, (h+1)*hour-1)
				break
			}
		}
	} else {
		if n := (now - v) / week; n > 0 && k.gap < 2*week { // whole weeks do not change the phase
			v, turns = v+n*week, turns+int(n*week/k.gap)
		}
		for {
			due, slot := k.next(v)
			if due-slot/2 >= now {
				break
			}
			v, turns = due-slot/2, turns+1
		}
	}
	k.assumed, k.skipped = v, k.skipped+turns
	k.fit()
	return true
}

// standStill is for keys without a rhythm: their patience does not run while nobody listens. If that was for long enough to hide an arrival,
// they also get some fresh patience, but only once until they come.
func (k *rhythm) standStill(from, to int64) bool {
	if k.deadline() <= from {
		return false
	}
	base := k.base()
	length := to - max(from, base)
	hidden := length >= k.gap/2
	assumed := base + length
	if hidden && k.skipped < math.MaxInt16 {
		assumed = max(assumed, to+2*k.gap-(k.deadline()-base))
		k.skipped = math.MaxInt16
	}
	k.assumed, k.skipped = assumed, max(1, k.skipped)
	k.fit()
	return hidden
}

// isTheAssumedOne reports whether an arrival at t is the one that was assumed, only later than assumed. Then nothing was lost, and the gap
// before it can be trusted.
func (k *rhythm) isTheAssumedOne(t int64) bool {
	if k.mood != moodRegular {
		gap := t - k.turns[len(k.turns)-1].at
		return k.skipped < math.MaxInt16 || 4*abs(gap-k.gap) <= k.gap // it came as it always does: nothing was lost
	}
	return k.skipped == 1 && t-k.assumed <= (k.due-k.assumed)/2
}

// assumeSheet fills in the attendance of the hours in which nobody listened with that of a week before, or of the day before. If they were
// left blank, two such silences would look like a habit.
func (k *rhythm) assumeSheet(from, to int64) {
	for h := max(from/hour, to/hour-sheetHours); h <= to/hour; h++ {
		came := true
		for _, period := range [2]int64{168, 24} {
			if x := h - period; x > k.born/hour && x > max(h, k.sheetAt)-sheetHours {
				came = k.came(x)
				break
			}
		}
		if came {
			k.mark(h)
		} else {
			k.turnPage(h)
		}
	}
}

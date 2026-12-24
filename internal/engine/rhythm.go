package engine

import (
	"math"
	"slices"
)

// All times are milliseconds since 1970, all durations are milliseconds. Decisions use integers only, so that the same file gives the
// same verdicts on every machine.
const (
	second = int64(1000)
	minute = 60 * second
	hour   = 60 * minute
	day    = 24 * hour
	week   = 7 * day
	year   = 365 * day
)

// Every number that the rhythm depends on. docs/rules.md explains them.
const (
	maxTurns   = 17          // turns remembered: 16 gaps, three weeks of weekdays or four years of quarters
	enough     = 8           // gaps before a key is judged strictly: a daily key must have seen a weekend
	enoughSlow = 4           // the same for keys slower than a week, which have no weekend to be surprised by
	firstGaps  = 3           // gaps before a key is judged at all
	minAge     = minute      // younger than this, a key may be a single burst
	sameTurn   = second      // two arrivals closer than this are one
	burst      = 10          // so are arrivals within a tenth of the usual gap, and a run followed by a silence ten times its length
	shortRun   = 2 * hour    // if the run is shorter than this: a longer one leaves its pauses on the attendance sheet
	clockSlack = 75 * minute // clocks move by an hour twice a year, and people are not clocks
	maxHiccups = 8
	maxLost    = 3    // more lost turns than this among 16: it has no rhythm
	sheetHours = 1024 // six weeks: a pause is still known after three weeks of holidays
)

type mood int8

const (
	moodLearning  mood = iota // too little is known: no verdict
	moodYoung                 // little is known: judged loosely
	moodRegular               // it has a rhythm: judged strictly
	moodIrregular             // it has none: judged loosely
)

// Two values of turn.late that are not a lateness.
const (
	notJudged = math.MinInt64     // nothing was expected yet
	afterHole = math.MinInt64 + 1 // something may have come before it that nobody heard: the gap before this turn is unknown
)

// A turn is one arrival, or a burst of arrivals that count as one.
type turn struct {
	at   int64 // its first arrival
	late int64 // how late it was, against what was expected at that moment
}

// rhythm is what noshow remembers about one key, and what it expects from it.
type rhythm struct {
	turns   []turn                  // the newest maxTurns, oldest first
	last    int64                   // the newest arrival
	born    int64                   // the first arrival ever
	run     int64                   // where the current run of close arrivals began
	runLen  int                     // how many they are
	sheet   [sheetHours / 64]uint64 // attendance: one bit for each of the last hours, 1 = it came in that hour
	sheetAt int64                   // the newest hour on the sheet
	hiccups []int64                 // when it last came back by itself, soon after being called missing
	steady  bool                    // it has had a rhythm before
	assumed int64                   // an arrival that may have come while nobody was listening; 0 = none
	skipped int                     // how many turns were assumed in a row
	doubt   doubt                   // whether it may have come without being heard, see blind.go

	// What follows is derived from the above by fit.
	mood     mood
	gap      int64 // the usual gap
	due      int64 // the next arrival is expected by this moment
	slot     int64 // of an arrival after a pause we know the hour, not the minute: due is the end of that hour
	patience int64 // how much later is still normal
}

func (k *rhythm) deadline() int64 { return k.due + k.patience }

// base is the moment from which the next arrival is expected.
func (k *rhythm) base() int64 {
	if k.assumed != 0 {
		return k.assumed
	}
	return k.turns[len(k.turns)-1].at
}

// arrive records an arrival and reports whether it opened a new turn. Time does not go back: t is later than k.last.
func (k *rhythm) arrive(t int64) bool {
	k.mark(t / hour)
	n := len(k.turns)
	if n == 0 {
		k.turns = append(k.turns, turn{t, notJudged})
		k.last, k.born, k.run, k.runLen = t, t, t, 1
		return true
	}
	near := max(sameTurn, k.gap/burst)
	if n <= firstGaps { // the usual gap may still be an accident: a device whose clock was not set, a test a year ago
		near = min(near, day)
	}
	if t-k.turns[n-1].at <= near {
		k.last = t
		k.runLen++
		k.doubt = doubt{}
		if k.assumed != 0 {
			k.assumed, k.skipped = 0, 0
			k.fit()
		}
		return false
	}
	run, silence := k.last-k.run, t-k.last
	if k.runLen >= 2 && silence >= burst*run && (run < shortRun || run < day && silence > week) { // the whole run was one turn
		k.foldRun(t)
		n = len(k.turns)
	}
	k.runLen++

	prev := k.turns[n-1]
	late := int64(notJudged)
	if k.gap > 0 {
		late = k.lateness(t, prev.at)
	}
	if k.assumed != 0 && !k.isTheAssumedOne(t) {
		late = afterHole
	}
	k.assumed, k.skipped, k.doubt = 0, 0, doubt{}

	if (k.mood == moodRegular || k.mood == moodIrregular) && t > k.deadline() && t <= k.deadline()+clockSlack {
		k.hiccups = push(k.hiccups, t, maxHiccups)
	}
	if k.mood == moodRegular && n >= 2 && k.lost(late) && k.lost(prev.late) {
		a, b := t-prev.at, prev.at-k.turns[n-2].at
		if a < 2*b && b < 2*a { // it lost two turns in a row, after waits about as long: this is its new rhythm
			k.turns = []turn{{k.turns[n-2].at, notJudged}, {prev.at, notJudged}}
			late = notJudged
		}
	}
	k.turns = push(k.turns, turn{t, late}, maxTurns)
	k.last = t
	k.fit()
	return true
}

// foldRun turns the arrivals since k.run into a single turn, because the silence that ends now is much longer than all of them together.
func (k *rhythm) foldRun(t int64) {
	n := len(k.turns)
	for n > 0 && k.turns[n-1].at > k.run {
		n--
	}
	k.turns = k.turns[:n]
	if n == 0 {
		k.turns = append(k.turns, turn{k.run, notJudged})
	}
	k.run, k.runLen = t, 0
	k.fit()
}

// lateness against the usual gap or against the expected pause, whichever is nearer.
func (k *rhythm) lateness(t, prev int64) int64 {
	due := k.due
	if k.assumed != 0 {
		due, _ = k.next(prev) // what was expected before the silence that excused it
	}
	a, b := t-(prev+k.gap), t-due
	if b < 0 {
		b = min(0, b+k.slot) // anywhere within the hour in which it usually comes back is on time
	}
	if abs(b) < abs(a) {
		return b
	}
	return a
}

func (k *rhythm) lost(late int64) bool { return late > afterHole && 4*late >= 3*k.gap }

// fit derives the expectation from what is remembered.
func (k *rhythm) fit() {
	k.mood, k.gap, k.due, k.slot, k.patience = moodLearning, 0, 0, 0, 0
	gaps := make([]int64, 0, maxTurns)
	for i := 1; i < len(k.turns); i++ {
		if k.turns[i].late != afterHole {
			gaps = append(gaps, k.turns[i].at-k.turns[i-1].at)
		}
	}
	n := len(gaps)
	if n < 1 {
		return
	}
	slices.Sort(gaps)
	k.gap = gaps[(n-1)/2] // the lower median: of 8h 16h 8h 16h it must say 8h
	base := k.base()
	k.due, k.slot = k.next(base)
	if n < firstGaps && !k.steady || k.last-k.born < minAge {
		return
	}

	c := k.conduct()
	doublings := c.hiccups
	need := enough
	if k.gap >= week {
		need = enoughSlow
	}
	most := max(k.gap, clockSlack)
	least := max(k.gap/10, min(2*k.gap, clockSlack))
	if k.slot > 0 { // it comes back from a pause
		least = max(least, clockSlack)
	}
	switch {
	case n < need && k.steady:
		k.mood, k.patience = moodRegular, most // a known key with a new rhythm
	case n >= need && 4*c.onTime >= 3*n && c.lost <= maxLost:
		k.mood, k.steady = moodRegular, true
		if n < enough { // four gaps are little evidence
			doublings++
		}
		k.patience = min(max(c.worst*3/2, least)<<doublings, most)
	default:
		k.mood = moodIrregular
		if n < need {
			k.mood = moodYoung
		}
		loose := c.longest * int64(2*n+8) / int64(n) // 2 + 8/n times the longest silence
		k.patience = max(k.due+least, base+loose<<min(doublings, 3)) - k.due
	}
}

// conduct sums up how the key has behaved, turn by turn.
type conduct struct {
	gaps, onTime, lost, hiccups int
	pauses                      int   // expected ones that were made
	worst, shortest, longest    int64 // the worst lateness, outages excluded; the shortest and the longest silence, expected pauses excluded
}

func (k *rhythm) conduct() conduct {
	c := conduct{shortest: k.gap, longest: k.gap}
	for i := 1; i < len(k.turns); i++ {
		t := k.turns[i]
		if t.late == afterHole {
			continue
		}
		c.gaps++
		g := t.at - k.turns[i-1].at
		asExpected := t.late != notJudged && 4*abs(t.late) <= k.gap
		if asExpected || 4*abs(g-k.gap) <= k.gap {
			c.onTime++
		}
		c.shortest = min(c.shortest, g)
		if !asExpected { // an expected pause says nothing about how long it may stay away otherwise
			c.longest = max(c.longest, g)
		} else if g > c.longest {
			c.pauses++
		}
		switch {
		case t.late == notJudged:
		case k.lost(t.late): // an outage teaches nothing about lateness
			c.lost++
		default:
			c.worst = max(c.worst, t.late)
		}
	}
	for _, h := range k.hiccups {
		if h > k.last-week {
			c.hiccups++
		}
	}
	return c
}

// next says when the arrival after one at t is expected: one usual gap later, or later still if at this point of the day, of the week or
// of the year it made a longer pause before.
func (k *rhythm) next(t int64) (due, slot int64) {
	due = t + k.gap
	if k.gap >= 2*week {
		return max(due, k.lastYear(t+k.gap/2)), 0
	}
	// Ask about the first whole hour that begins an hour, or half a usual gap, after t: nobody closes that punctually.
	margin := max(hour, k.gap/2)
	if back := max(k.pause(t+margin, 24), k.pause(t+margin, 168)); back > due {
		return back + hour, hour
	}
	// If the pause is too short for that, ask about the next whole hour, as long as an empty hour means something for this key.
	if 3*k.gap <= hour {
		if back := max(k.pause(t, 24), k.pause(t, 168)); back > due {
			return back + hour, hour
		}
	}
	return due, 0
}

// pause looks at the first whole hour from t on, one period ago, two periods ago, and so on. If the key was silent then too, the last two
// times, it returns the beginning of the hour in which it is likely to come back; if it was not, 0. Silences as long as a period do not
// count, neither for nor against: a weekend is not a daily habit, and holidays are not a weekly one.
func (k *rhythm) pause(t, period int64) int64 {
	from := (t + hour - 1) / hour
	back := int64(math.MaxInt64)
	for i, found := int64(1), 0; i <= 8 && found < 2; i++ {
		h := from - i*period
		if h <= k.born/hour || h <= k.sheetAt-sheetHours {
			break
		}
		if k.came(h) {
			return 0
		}
		a, b := h, h
		for a > k.sheetAt-sheetHours && !k.came(a) {
			a--
		}
		for b < k.sheetAt && !k.came(b) {
			b++
		}
		if b-a < period {
			back = min(back, b+i*period)
			found++
		}
	}
	if back == math.MaxInt64 {
		return 0
	}
	return back * hour
}

// lastYear returns the first turn after the same moment one or two years ago, moved to this year, the earlier of the two.
func (k *rhythm) lastYear(t int64) int64 {
	back := int64(math.MaxInt64)
	for i := int64(1); i <= 2 && t-i*year >= k.turns[0].at; i++ {
		for _, x := range k.turns {
			if x.at > t-i*year {
				back = min(back, x.at+i*year)
				break
			}
		}
	}
	if back == math.MaxInt64 {
		return 0
	}
	return back
}

// mark writes on the attendance sheet that the key came in hour h.
func (k *rhythm) mark(h int64) {
	if h <= k.sheetAt-sheetHours { // told too late to be of use
		return
	}
	k.turnPage(h)
	k.sheet[h%sheetHours/64] |= 1 << (h % 64)
}

// turnPage extends the sheet up to hour h; the new hours are absences.
func (k *rhythm) turnPage(h int64) {
	if h-k.sheetAt >= sheetHours {
		clear(k.sheet[:])
	} else {
		for x := k.sheetAt + 1; x <= h; x++ {
			k.sheet[x%sheetHours/64] &^= 1 << (x % 64)
		}
	}
	k.sheetAt = max(k.sheetAt, h)
}

func (k *rhythm) came(h int64) bool { return k.sheet[h%sheetHours/64]>>(h%64)&1 == 1 }

// push appends x and keeps only the newest n values, in place.
func push[T any](list []T, x T, n int) []T {
	if len(list) < n {
		return append(list, x)
	}
	copy(list, list[1:])
	list[len(list)-1] = x
	return list
}

func abs(x int64) int64 {
	if x < 0 {
		return -x
	}
	return x
}

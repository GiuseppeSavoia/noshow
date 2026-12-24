# How noshow decides

The numbers that matter are at the top of [rhythm.go](../internal/engine/rhythm.go), [roll.go](../internal/engine/roll.go) and [blind.go](../internal/engine/blind.go), and here with the reasons. They were chosen on made-up schedules, 37 of which are now [tests](../internal/engine/scenarios_test.go), and examined on [real data](../exam/PROTOCOL.md). `WHY key` shows them at work.

## The rhythm of a key

**Turns.** Arrivals that come close together count as one turn: those within a second of the first, or within a tenth of the usual gap (but not more than a day while fewer than four turns are known). So does a whole run of arrivals that is shorter than two hours, if the silence after it is ten times as long; and one that is shorter than a day, if that silence is also longer than a week. A job that reports its start and its end comes once, not twice. noshow remembers the last 17 turns, which is 16 gaps.

**The usual gap** is the lower median of those gaps. One outage does not change it. Of 8, 16, 8, 16 hours it is 8.

**When the next arrival is due:** one usual gap after the last, unless the key makes a pause here.

**Pauses.** For every key there is an attendance sheet with one bit for each hour of the last six weeks. noshow asks about the first whole hour that begins at least an hour, or half a usual gap, after the last arrival, and for keys faster than every 20 minutes also about the next whole hour. If the key was silent in that hour on the last two days, or on this day in the last two weeks, it is expected when it came back then, within that hour. A key that is too young for two needs only one. Silences as long as the period itself do not count, neither for nor against: a weekend is not a daily habit, and holidays are not a weekly one. Keys slower than two weeks are compared with the last two years instead, because quarters are not all equally long.

A break that does not contain a whole hour of the clock, such as 11:30 to 12:30, leaves no trace on this sheet. A key that comes every few minutes is reported at such breaks, again and again.

**Patience** is how much later is still normal: one and a half times the worst delay among the remembered turns, but

- at least a tenth of the usual gap;
- at least two usual gaps or 75 minutes, whichever is shorter, because clocks move by an hour twice a year; after a pause always 75 minutes, and they begin when the hour is over;
- at most one usual gap, or 75 minutes if that is longer;
- twice as much for keys slower than a week with fewer than 8 gaps.

**Hiccups.** A key that is reported missing and comes back by itself within 75 minutes was reported too early. For a week, its patience is doubled for every time that this has happened.

## Keys without a rhythm

A key has a rhythm if at least three gaps out of four are within a quarter of the usual one or end when expected, and at most 3 turns were lost. It needs 8 gaps for that, or 4 if it is slower than a week.

Between 3 gaps and that point, and for keys that never have a rhythm, there is a loose limit: 2 + 8/n times the longest silence among the last n gaps, expected pauses excluded. With 16 gaps this is two and a half times. Hiccups double it three times at most, and not at all while the key is young. Before 3 gaps, or if all the arrivals are within a minute, the key is `learning` and nobody judges it.

**A new schedule.** If a key with a rhythm loses two turns in a row, after waits of about the same length, that is its new rhythm. The old one is forgotten, and until there are 8 gaps of the new one (4 if it is slower than a week) its patience is a whole gap, or 75 minutes if that is longer.

## Groups

The group of a key is its name up to the last colon. If your keys follow different calendars, give them different prefixes: `prices:us:AAPL`, `prices:mi:ENI`.

**Incidents.** When a key goes missing, the keys of its group that are late at that moment probably have the same reason, and so have those that go missing later but were silent already. All of them are one incident. From the outside, a holiday and a dead feed look the same: both are incidents.

**The roll call** is for keys that have no rhythm but come together, such as forty servers that report after every release. When half of the usual attendance has come, the doors close after 20 times the time that the second quarter usually takes to come, and at least a minute. Whoever is absent then is missing, if it normally comes: to at least three rounds out of four, and often enough that this absence has a chance of less than one in a hundred. It takes 8 rounds, and at least 3 keys. Arrivals that are told more than a minute late take no part. Keys with a rhythm answer to their own rhythm instead.

## When noshow was not listening

noshow may have been down, or the machine asleep, or the clock moved forward. It notices all three. An arrival may have been lost then, and two mistakes are possible: to accuse a key that has come, and to excuse a dead key for ever, because something is always a little wrong at the moment when it is due.

So a key with a rhythm is excused if nobody listened for at least a twentieth of the time in which its arrival was likely. Its status is `unknown`, and it is awaited at its next turn. But every excuse has a price: during the rest of that time somebody did listen, and heard nothing. This adds up from one excuse to the next, and when it amounts to a whole turn there are no more excuses. For a key without a rhythm patience stands still while nobody listens, and if that was for longer than half a usual gap it gets two gaps more, once.

In 86,930 simulated outages, 12 healthy keys were accused. Of 19,200 jobs that died while noshow was restarted every hour, was asleep every night or for 15 hours a day, or had outages at random, none went unnoticed. The tests run a tenth of this; `SCALE=10 go test -v -run 'Outages|Death' ./internal/engine` runs it all.

If the clock goes back, the time of noshow stands still until the clock has caught up. If that would take more than an hour, it stops with an error.

## Limits set by hand

`EXPECT key EVERY d GRACE g` replaces all of the above with one rule: missing when silent for longer than `d + g`. It is a limit on silence, not a schedule.

`EXPECT key WITHIN d` and `BY time` wait for one arrival, and come before everything else until it is there. Send the `EXPECT` first: what was told before it does not count. What is told after it counts even if it happened up to a minute before, because two systems rarely agree on the time. These dates are not extended when noshow was not listening, because there is no next turn to wait for. But if one passes while noshow is down, there is up to a minute after the restart to say that the key has come.

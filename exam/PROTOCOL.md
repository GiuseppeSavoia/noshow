# The exam

noshow learns when things arrive. Rules like that are easy to tune until they look good on the data at hand, so the rules were frozen first and examined later, once, on data that had no part in designing them. `git log` shows the order: this page and the rules, then the data and the results.

What had been seen before the freeze, exactly: while looking for sources, an assistant opened these files to learn their formats (the first lines, the size, for the Rust list and the air monitors also the number of rows and of keys). It was told not to look for gaps, and what it knew about famous interruptions was kept from whoever wrote the rules. Nobody ran any rule, of ours or of others, on any of this data before the freeze.

## Data

Seven public sources of real arrival times, downloaded by `go run ./exam fetch`:

| Name | What arrives | Keys | Clock |
|---|---|---|---|
| `xkcd` | the comic | 1 | day |
| `rust` | nightly, beta and stable releases of Rust | 3 | day |
| `linux` | release candidates and releases of the kernel | 2 | second |
| `pm25` | readings of the air monitors of the United States, 2023 and 2024 | about 1,900 | day |
| `ecb` | euro exchange rates, 41 currencies | 41 | day |
| `buoys` | observations of 12 ocean buoys, 2024 | 12 | minute |
| `weather` | observations of 12 weather stations, 2024 | 12 | hour |

Buoys and stations are drawn at random with a fixed seed among all those available; the one buoy-year, the one station-year and the first month of the Rust list whose contents had been looked at are left out. `exam/data/SHA256SUMS` identifies every file.

These are the times at which things happened, not the times at which a server received them, except for the kernel (when the tag was signed).

In the first table every key is watched alone, so that rules are compared with rules: noshow gets an engine for each key, and cannot use what it knows about the others. In the second all keys share an engine, as they do in use.

## Two questions

**How often does it cry wolf?** Every rule watches the first 16 gaps of a key, then is scored on the rest. An alarm is *wrong* if the key was only late (it arrived less than one usual gap after the alarm), or if this key is regularly silent for that long: at least 1 of its gaps in 50, over its whole life, is about as long. The other alarms are *justified*. The second rule goes against noshow: silence for three days from a Tuesday is news for a job that rests on weekends, but here an alarm about it counts as wrong.

**How long does it take to notice?** 400 silences are made on purpose in each data set: a key drawn at random stops after an arrival drawn at random. The delay runs from the first arrival that did not come to the alarm, and is measured in usual gaps of that key. After 40 usual gaps the silence counts as missed.

## Rivals

Three simpler rules, each with one number `k` for its patience:

- `k x usual gap`: the timeout an attentive person would set.
- `k x longest gap so far`: the one-line SQL query in the README.
- `mean + k standard deviations`: the phi accrual failure detector, used by Akka and (in a variant) by Cassandra.

**The rivals are allowed to cheat and noshow is not.** For each data set, each rival gets the smallest `k` that raises no more wrong alarms than noshow *on the exam itself*. What is compared is then only how long they take to notice.

## What counts as success

For each data set the verdict is one of three, by the median delay. *Better*: noshow's is shorter than that of every rival so tuned by more than 0.1 usual gaps, or no `k` makes the rival as quiet as noshow. *Worse*: a rival's is shorter than noshow's by more than 0.1 usual gaps. *Equal*: anything else. The README reports every data set, including those on which noshow is worse.

Why 0.1: it is noshow's own least patience. Four of the sources know the day but not the hour, and on such data a rule with no patience at all looks perfect as long as the key never skips a day, although in practice it would cry every time something came a second late. A rehearsal of the scoring program on made-up data showed this, before the download.

A second table is about groups: a quarter of the keys of `pm25` and of `ecb` stop at once, 20 times, on days drawn at random between 30% and 90% of the way through the data. Only keys that were past their first 16 gaps, that were not missing already and that did come again are drawn. The table reports how many were found within 40 usual gaps, after how long, how many healthy keys got a wrong alarm in the 10 usual gaps after the stop, and how many separate alarms a person would have received about the keys that stopped.

## After the exam

Bugs found by the exam may be fixed, and the README says so. If a rule or a constant changes after this data has been seen, the numbers here are no longer an exam, and the README must say that too.

## What happened then

Everything above was written, and committed, before the data was downloaded. This part was written after the results. Four reviewers (AI agents, each with a part of the project and the task to break it) went through the code, the exam and the documentation.

**They found two mistakes in the scoring program.** The median delay left out the silences that a rule had never noticed, which flattered some rivals. And the thresholds of the rivals were tried in steps of 5%, now 1%, which had flattered noshow. [RESULTS.md](RESULTS.md) has the corrected numbers for the frozen rules; what the program had printed first is in the history of that file, at the commit "The results of the exam". No verdict has changed.

**They found choices that this page did not mention.**

- Keys with fewer than 40 arrivals take no part: 51 of the 2,026 air monitors.
- The buoys are drawn among the 281 with a five-digit name, out of 784 with data for 2024, and the stations among the 12,210 that were open from 2015 at the latest until the end of 2024. Stations that closed during that year could not be drawn.
- The first 44 comics are left out, because they were put online all together.
- The buoy file that had been opened to learn the format was not from 2024, so there was nothing to leave out.

**They found mistakes in the rules**, mostly by thinking of situations; one of them can also be seen in this data (a buoy that was not judged for a while). They are repaired in version 0.1.0:

- a daily key was never learned by a machine that sleeps for 12 hours a day or more;
- a single arrival long ago, or a long silence early in the life of a key, spoiled its rhythm for a long time;
- a break of one to three hours, such as lunch, was not recognized;
- arrivals that are told late could accuse healthy keys, and a key whose arrivals always come late was reported again and again;
- with an odd number of gaps, the usual gap was the one below the median.

So the case mentioned above has come true: rules have changed after the data had been seen, and **for version 0.1.0 these numbers are no longer an exam**. [RESULTS-v0.1.0.md](RESULTS-v0.1.0.md) has them all the same. Eight cells differ from the exam, all by very little, and no verdict does.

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

noshow passes on a data set if its median delay is shorter than that of every rival so tuned, or if no `k` makes the rival as quiet as noshow. The README reports every data set, including those that noshow fails.

A second table is about groups: a quarter of the keys of `pm25` and of `ecb` stop at once, 20 times, on days drawn at random. It reports how many were found, after how long, how many healthy keys were accused, and how many separate alarms a person would have received.

## After the exam

Bugs found by the exam may be fixed, and the README says so. If a rule or a constant changes after this data has been seen, the numbers here are no longer an exam, and the README must say that too.

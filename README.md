# noshow

[![tests](https://github.com/GiuseppeSavoia/noshow/actions/workflows/tests.yml/badge.svg)](https://github.com/GiuseppeSavoia/noshow/actions/workflows/tests.yml) [![release](https://img.shields.io/github/v/release/GiuseppeSavoia/noshow)](https://github.com/GiuseppeSavoia/noshow/releases) [![license: MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

**A database for missing arrivals.** Tell it what arrived. Ask it who should be here and isn't.

<!-- golden: server -->
```console
$ noshow missing
sensor:32
sensor:13
sensor:08
backup:db1
$ noshow why
missing since 2026-12-22T05:18:24Z: 3 of the 40 keys of sensor:*, silent since between 2026-12-22T03:11:25Z and 2026-12-22T04:03:24Z: sensor:08, sensor:13, sensor:32
missing since 2026-12-20T04:27:42Z: backup:db1, last seen 2026-12-19T02:03:45Z, it comes every 1d
43 keys: 39 ok, 4 missing
$ noshow why backup:db1
missing since 2026-12-20T04:27:42Z, for 2d 5h
last seen 2026-12-19T02:03:45Z, 3d 7h ago; 110 arrivals in all
it comes every 1d: on time 16 times out of the last 16
patience: 2h 24m, a tenth of the gap
```

When a backup stops running there is no error, no row, no log line: nothing to query. noshow learns when each thing usually arrives and notices when it doesn't. You never write a schedule. Its only input is "key X arrived".

> Version 0.1: experimental, one maintainer. Do not make it your only alarm yet.

## Try it

Start with the past. Would it have noticed? Give it any file with lines of `time,key`; no server is needed:

<!-- golden: replay -->
```console
$ go install github.com/GiuseppeSavoia/noshow@latest
$ noshow replay examples/backups.csv
2026-10-14T05:29:55Z  missing: backup:db2, last seen 2026-10-13T03:06:14Z, it comes every 1d
2026-10-15T03:13:13Z  back: backup:db2, 1d late
2026-12-20T04:27:42Z  missing: backup:db1, last seen 2026-12-19T02:03:45Z, it comes every 1d

302 arrivals of 3 keys from 2026-09-01T02:02:01Z to 2026-12-22T03:07:49Z: 2 absences, 1 not over
if nothing has come since then, 3 keys are missing now: backup:db2, report:sales, backup:db1
```

Then start the server, and add a few words to the jobs that matter:

```sh
noshow serve &
noshow load examples/backups.csv                    # optional: what it reads here, it need not learn
pg_dump shop > shop.sql && noshow seen backup:shop
```

It speaks the Redis protocol, so your language has a client already:

```python
db = redis.Redis(port=6674, decode_responses=True)
db.execute_command("SEEN", "orders:eu")
db.execute_command("MISSING", "orders:*")           # ['orders:us']
```

`noshow serve -webhook URL` posts the news as JSON, and `SUBSCRIBE missing cleared` pushes them to a client.

Binaries for macOS and Linux are in the [releases](https://github.com/GiuseppeSavoia/noshow/releases).

## How it decides

- Every key has its own rhythm, learned from its last 16 gaps, and its own patience: one and a half times its worst recent delay, but at least a tenth of the gap, and at least two gaps or 75 minutes, whichever is shorter.
- Nights and weekends are learned from six weeks of attendance. There is no calendar: a public holiday is reported, once.
- Keys without a rhythm get a loose limit, about two and a half times their longest silence.
- Keys with the same prefix, like `sensor:08` and `sensor:13`, are a group. Those that go silent together are one incident, not forty messages.
- If noshow itself was down, or the laptop asleep, it says `unknown` and accuses nobody.

`WHY key` shows the numbers behind every answer. All the rules are in [docs/rules.md](docs/rules.md).

## Does it work?

We froze the rules, downloaded seven public data sets, and ran the exam once. The rivals are three simple rules that were allowed to cheat: each got the best threshold for that very data. The table shows how long it took to notice that a key had stopped (median, in usual gaps) when each rival raised no more false alarms than noshow.

| Data | False alarms of noshow, per 1,000 arrivals | noshow | k × usual gap | k × longest gap | mean + k·σ | noshow is |
|---|---|---|---|---|---|---|
| Euro exchange rates (`ecb`) | 6.03 | 0.10 | 2.07 | 4.20 | 2.23 | better |
| Weather stations (`weather`) | 3.53 | 1.25 | 2.07 | 10.02 | 3.88 | better |
| A web comic (`xkcd`) | 5.49 | 0.10 | 0.55 | 1.10 | 0.52 | better |
| Air monitors (`pm25`) | 4.37 | 0.10 | 0.00 | 1.08 | 0.11 | equal |
| Linux releases (`linux`) | 105.26 | 0.17 | 1.53 | 0.20 | 0.46 | equal |
| Ocean buoys (`buoys`) | 0.05 | 2.00 | 6.04 | 1.08 | 0.78 | worse |
| Rust releases (`rust`) | 10.41 | 3.00 | 2.56 | 5.51 | 1.19 | worse |

So: it helps most when things pause at night or on weekends, and least when they are irregular. The [protocol](exam/PROTOCOL.md) was written first; the [full results](exam/RESULTS.md) include what each rule missed altogether.

## Commands

| | |
|---|---|
| `SEEN key [key ...] [AT time]` | these have arrived; with `AT`, repeating it is harmless |
| `MISSING [pattern]` | who should be here and isn't |
| `GET key` | `ok`, `late`, `missing`, `unknown` or `learning` |
| `WHY [key \| pattern]` | the reasons, in sentences |
| `NEXT key`, `NEXT [COUNT n]` | when somebody is due |
| `EXPECT key WITHIN 5d`, `BY time` | it must come once |
| `EXPECT key EVERY 1d [GRACE 2h]`, `AUTO` | set the limit by hand, or stop doing so |
| `DEL`, `KEYS`, `SUBSCRIBE`, `INFO`, `PING` | as in Redis |

Tested with redis-cli, redis-py, node-redis and ioredis. Details are in [docs/commands.md](docs/commands.md).

## When to use something else

- You know the schedule and want an e-mail: [Healthchecks.io](https://healthchecks.io).
- Your metrics are in Prometheus: `absent_over_time()`.
- Your arrivals are in SQL already: this query is the `k × longest gap` above, with k = 1.

```sql
SELECT key, max(at) AS last_seen
FROM (SELECT key, at, at - lag(at) OVER (PARTITION BY key ORDER BY at) AS gap FROM arrivals) AS gaps
GROUP BY key
HAVING now() - max(at) > max(gap);
```

## Limits

- It needs 4 arrivals before it judges a key, and 9 before it judges strictly. For something new, use `EXPECT`.
- It cannot miss a key that it has never seen.
- One process, one file, no replicas, no TLS. It listens on the loopback address unless you set a password.
- Nobody tells you when noshow itself is down. Watch it from another machine: `noshow ping`.

A reply means that the data is on disk. The tests cut the power of a simulated drive at any moment, and kill the real process; [docs/file.md](docs/file.md) says what is promised. With 100,000 keys noshow takes 160 MB of memory and 38 MB of disk, measured on an Apple laptop.

## Prior art

Learning when something should arrive is not new. The [phi accrual failure detector](https://doi.org/10.1109/reldis.2004.1353004) does it for heartbeats, [Dead Man's Snitch](https://deadmanssnitch.com) for cron jobs, [uplink-watchdog](https://github.com/geosensor-tech/uplink-watchdog) for LoRaWAN devices, and data observability tools for tables. [Riemann](https://riemann.io) made silence an event long ago, with limits set by hand. What we have not found, as of December 2026, is a small general server that you can query, whose only input is "key X arrived". If you know one, please open an issue.

## About

By Giuseppe Savoia. Most of the code, the tests and this page were written with an AI, Claude, which is why there is an exam. No telemetry. [MIT](LICENSE). noshow is not affiliated with Redis; it shares the protocol, not the purpose.

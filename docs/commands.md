# Commands

noshow speaks the Redis protocol, RESP2 and RESP3, on port 6674. Names of commands and options can be in upper or lower case. After an error, nothing has changed.

**Keys** have 1 to 255 bytes of UTF-8, without spaces, control characters or `*`. They cannot end with `:`, because that is usually an empty variable, and cannot be the word `AT`.

**Patterns** are those of Redis: `*`, `?`, `[a-z]`, `[^a]`, and `\` before a character that is meant literally. They have at most 1,024 bytes.

**Times** are written `2026-12-24T18:00:00Z`. As input, `2026-12-24`, `2026-12-24 18:00` and Unix time in seconds or milliseconds are accepted too; without a zone they are UTC. **Durations** are written `90s`, `15m`, `1h30m`, `5d`, `2w`.

| Command | Reply |
|---|---|
| `SEEN key [key ...] [AT time]` | How many of these arrivals were news. An arrival that is not newer than the last one of its key is ignored, so it is safe to repeat `SEEN key AT time`, and pointless to report the past of a key after its present. A time that is ahead of the server's clock is taken for the present, by a minute at most; beyond that it is an error. If one key is not valid, none is recorded. |
| `MISSING [pattern]` | The missing keys, the latest absence first. |
| `GET key` | One word: `learning`, `ok`, `late`, `missing` or `unknown`. Nil if there is no such key. |
| `WHY key` | Sentences. The first word is what `GET` says. |
| `WHY [pattern]` | One sentence for each open incident, 20 at most, then the number of keys by status. |
| `NEXT key` | When its next arrival is due; in the past if it is overdue. Nil if nothing is expected. |
| `NEXT [COUNT n]` | The next arrivals of all keys, as pairs of time and key, soonest first. 10 unless you say how many. |
| `EXPECT key WITHIN duration`, `EXPECT key BY time` | It must come once, after this command. The reply is the time after which it is missing. Typed again, it replaces the previous one. |
| `EXPECT key EVERY duration [GRACE duration]` | A limit on its silence, instead of what was learned. The grace is a twentieth of the duration, and at least a second, unless you say otherwise. If the key has never come, the silence is counted from now. |
| `EXPECT key AUTO` | Back to what was learned. |
| `DEL key [key ...]` | How many existed. A deleted key is forgotten altogether. |
| `KEYS [pattern]` | All the keys, sorted, also those that are expected and have never come. |
| `SUBSCRIBE missing cleared` | Messages, with the key as content. `cleared` means that it is no longer missing, whatever the reason. Subscribe first, then ask `MISSING` for what was there before. A client that reads nothing for a minute, or is a quarter of a million messages behind, is cut off. |
| `INFO` | Fields and values, as in Redis. |
| `PING [message]` | `PONG`, or the message. |

`HELLO`, `AUTH`, `SELECT 0`, `CLIENT ID`, `GETNAME`, `SETNAME` and `SETINFO`, `COMMAND`, `ECHO`, `MULTI`, `EXEC`, `DISCARD`, `UNSUBSCRIBE` and `QUIT` are there because client libraries use them. A transaction can have 100,000 commands and 8 MB, and among them 100 that look at all keys. A pipeline can be as long as you like, but when 64 MB of replies are waiting to be read, noshow does not read on.

## The words

| | |
|---|---|
| `learning` | It has come on fewer than four occasions, or for less than a minute, so its silence means nothing yet. Arrivals that come close together are one occasion. |
| `ok` | It has come, or it is not due yet. |
| `late` | Overdue, but not by more than is normal for it. Or its arrivals have just been told with a delay, as `noshow load` does: then noshow waits for up to a minute before it judges, because there may be more to come. |
| `missing` | It should be here and isn't. This ends when it comes, or when you say so with `DEL` or `EXPECT`; never by itself. |
| `unknown` | It may have come while noshow was not listening. |

## From the terminal

`noshow COMMAND ...` sends a command to 127.0.0.1:6674, or to the address in `NOSHOW_ADDR`, and prints one thing on each line; nil is `(nil)`. `noshow seen` prints nothing, so that cron has nothing to mail. The exit code is 0 if there was an answer, 1 if the server said no, 2 if there was no answer at all. It gives up after 10 seconds.

`noshow replay FILE` and `noshow load FILE` read lines of `time,key`, or of `time key`. The first line may be a header. `replay` needs no server. `load` sends the arrivals to it, and can be repeated. Load the past of a key before its first `SEEN`. `load` refuses a file in which every time is midnight: those are dates, and noshow would learn to expect everybody at midnight.

## The server

```
noshow serve [-addr 127.0.0.1:6674] [-db noshow.db] [-webhook URL] [-forget 400d] [-max-keys 1000000]
```

**Other machines.** noshow listens on the loopback address. To let others in, use `-addr 0.0.0.0:6674` and set a password of at least 16 characters in `NOSHOW_PASSWORD`, for the server and for `noshow COMMAND`; other clients use `AUTH`. There is no TLS: use a private network or a tunnel.

**Keeping it running.** `noshow serve &` ends with your terminal. `nohup noshow serve &` does not, and with systemd this is enough:

```ini
[Service]
ExecStart=/usr/local/bin/noshow serve -db /var/lib/noshow/noshow.db
StateDirectory=noshow
DynamicUser=yes
Restart=always
[Install]
WantedBy=multi-user.target
```

It cannot tell you that it is down itself. From another machine: `NOSHOW_ADDR=host:6674 NOSHOW_PASSWORD=... noshow ping || ...`.

**Forgotten keys.** Keys from which nothing is expected, such as orders that came once, are deleted after 400 days of silence. A missing key is never deleted.

**Webhook.** (Or `NOSHOW_WEBHOOK`, which does not show in the list of processes.) An incident is told after 2 seconds, once a minute at most. When more keys join it, noshow writes again when it has doubled, and when keys come back, when half of them have and when it is over; smaller changes wait for an hour at most. Every request contains everything that has not been told. If the other side does not answer with a status between 200 and 299, noshow tries again until it does, also after a restart, and then sends what is true at that moment. An absence that is over before the request leaves is not mentioned. Rarely, something is told twice.

```json
{"text": "missing since 2026-12-20T04:27:42Z: backup:db1, last seen 2026-12-19T02:03:45Z, it comes every 1d",
 "missing": ["backup:db1"], "cleared": [], "missing_count": 1, "cleared_count": 0}
```

The lists have at most 1,000 names; the counts are always right.

**Plain text.** You can talk to the port with `nc`. After a mistake noshow hangs up, because a web page in your browser can send plain text to a local port, too.

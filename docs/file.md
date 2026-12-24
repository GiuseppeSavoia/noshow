# The file

Everything is in one file, `noshow.db`, with mode 0600. Next to it there are `noshow.db.lock`, which keeps a second noshow away, and for a moment `noshow.db.tmp`, while the file is being rewritten.

## What is promised

- **A reply means that it is on disk.** There is no setting for this. Commands that arrive together share one write.
- **You are only told what is on disk.** Before anybody hears that a key is missing, this is written down. After a crash, noshow does not take it back.
- **The file is replaced, never edited.** A new one is written next to the old, synced, and put in its place. This happens at every start and whenever the log is longer than 64 MB and than twice the snapshot.
- **An unfinished write is cut off; a damaged file is refused.** noshow tells them apart, because once a minute it writes down how much is safe. It does not start on a damaged file, and says where the damage is. In what was written after the last such note, a minute at most, damage looks like an unfinished write: everything from there on is cut off, and the log says how much.
- **After an error of the disk noshow stops**, and says why. It does not go on with something that it cannot keep.

This is tested with a simulated drive that loses power, or fails, at any call: it keeps any part of what was not synced, in any order, with zeros, noise or pieces of old files in place of the rest. In 360,000 lives of the process nothing was lost that had been promised. Another test kills the real process.

It relies on what databases usually rely on: that a drive which says that data is safe tells the truth, and that a power cut does not harm bytes that were already there. Network file systems are not tested.

## Backups

Copy the file, also while noshow is running: whatever the copy contains is consistent. To restore, stop noshow and put the copy in place. The time since then counts as time in which nobody was listening.

noshow looks at the file before every write, at least once a minute. If it has been deleted, noshow writes it again, because it has everything in memory. If it has been replaced, or something was copied over it, noshow stops; what it had acknowledged is lost, because the file was. So stop it first.

With 100,000 keys the file has about 35 MB after a start, and grows to about 105 MB before it is rewritten. For a moment the new one is there, too.

## The clock

If the clock was ahead and has been set right, the file contains times that are still to come. By up to an hour, noshow puts up with it. Beyond that it does not start, and says from when it will; if that is too long, start from a backup.

## Format

All numbers are little-endian.

| | |
|---|---|
| header | `noshow1\n`, 8 random bytes that identify the file, CRC-32C of these 16 bytes |
| record | CRC-32C (4 bytes), length of the body (4), kind (1), body |

The checksum of a record covers the id of the file and the position of the record, then everything after the checksum. The first records are a snapshot of the state, ended by a record of kind `0xFF`. After that comes the log: arrivals, expectations, deletions, what the webhook has delivered, and ticks, which say that noshow was still listening. A record of kind `0xFE` contains a position before which everything is safe.

The state is nothing but the result of applying the records in order. The same file gives the same answers on every machine.

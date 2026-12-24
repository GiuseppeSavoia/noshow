package store

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
)

// The caller of the store in these tests keeps a history: a list of entries, each of which knows its number and the life of the process that
// wrote it. A snapshot is the length of the history and a sum of it; the log has one record for each new entry.
type history struct {
	lives []byte // of every entry
	sum   uint64
}

const (
	kindSnapshot = 1
	kindEntry    = 2
)

func (h *history) add(life byte) {
	h.lives = append(h.lives, life)
	h.sum = h.sum*31 + uint64(life) + 1
}

func entry(number int, life byte) Record {
	b := binary.LittleEndian.AppendUint32(nil, uint32(number))
	b = append(b, life)
	size := number * 7 % 60
	if number%23 == 0 {
		size = 1500
	}
	return Record{kindEntry, append(b, bytes.Repeat([]byte{byte(number)}, size)...)}
}

func (h *history) snapshot(emit func(Record)) {
	b := binary.LittleEndian.AppendUint64(nil, h.sum)
	emit(Record{kindSnapshot, append(b, h.lives...)})
}

func (h *history) read(r Record) error {
	switch r.Kind {
	case kindSnapshot:
		for _, life := range r.Body[8:] {
			h.add(life)
		}
		if h.sum != binary.LittleEndian.Uint64(r.Body) {
			return errors.New("the sum is wrong")
		}
	case kindEntry:
		if want := entry(len(h.lives), r.Body[4]); !bytes.Equal(want.Body, r.Body) {
			return fmt.Errorf("entry %d is not what was written", len(h.lives))
		}
		h.add(r.Body[4])
	default:
		return fmt.Errorf("unknown kind %d", r.Kind)
	}
	return nil
}

// live is one life of a process: it reads the file, puts a new one in its place, and works until something stops it. It returns how much was
// promised to be safe.
func live(d *disk, r *rand.Rand, life byte, work int) (h *history, promised int, err error) {
	h, promised = &history{}, -1
	defer func() {
		if x := recover(); x != nil {
			if x != (stopped{}) {
				panic(x)
			}
			err = errors.New("stopped")
		}
	}()
	if _, err := Load(d, "db", h.read); err != nil && !errors.Is(err, os.ErrNotExist) {
		return h, promised, err
	}
	s, err := Create(d, "db", h.snapshot)
	if err != nil {
		return h, promised, err
	}
	promised = len(h.lives)
	for range work {
		for range r.IntN(4) {
			s.Append(entry(len(h.lives), life))
			h.add(life)
		}
		switch r.IntN(12) {
		case 0:
			if err := s.Rewrite(h.snapshot); err != nil {
				return h, promised, err
			}
			promised = len(h.lives)
		case 1, 2:
			s.Vouch()
		}
		if err := s.Commit(); err != nil {
			return h, promised, err
		}
		promised = len(h.lives)
	}
	return h, promised, nil
}

// TestCrashes kills the process or cuts the power at any call, or makes any call fail, again and again on the same disk. What was promised
// must be there, and nothing that was not written.
func TestCrashes(t *testing.T) {
	seeds := 60000
	if testing.Short() {
		seeds = 3000
	}
	var cuts, kills, failures, torn int
	for seed := range seeds {
		r := rand.New(rand.NewPCG(uint64(seed), 1))
		d := newDisk(r)
		var truth []byte            // what the last life wrote, as far as it was promised
		var most []byte             // and all of it
		for life := range byte(7) { // the last one only looks
			d.stopAt, d.failAt = 0, 0
			before := &history{}
			if d.names["db"] != nil {
				rest, err := Load(d, "db", before.read)
				if err != nil {
					t.Fatalf("seed %d, life %d: %v", seed, life, err)
				}
				if rest > 0 {
					torn++
				}
				if len(before.lives) < len(truth) || !bytes.Equal(before.lives[:len(truth)], truth) {
					t.Fatalf("seed %d, life %d: promised %d entries, found %d", seed, life, len(truth), len(before.lives))
				}
				if len(before.lives) > len(most) || !bytes.Equal(before.lives, most[:len(before.lives)]) {
					t.Fatalf("seed %d, life %d: found something that was never written", seed, life)
				}
			} else if len(truth) > 0 {
				t.Fatalf("seed %d, life %d: the file is gone", seed, life)
			}
			if life == 6 {
				break
			}
			d.calls = 0
			if r.IntN(4) == 0 {
				d.failAt = 1 + r.IntN(60)
			} else {
				d.stopAt = 1 + r.IntN(100)
			}
			h, promised, err := live(d, r, life, 12)
			if promised < 0 { // it did not get as far as putting its own file in place
				most = before.lives
			} else {
				truth, most = h.lives[:promised], h.lives
			}
			switch {
			case err != nil && err.Error() != "stopped":
				failures++
				if r.IntN(2) == 0 {
					d.powerCut()
				}
			case r.IntN(3) == 0:
				kills++
			default:
				cuts++
				d.powerCut()
			}
		}
	}
	t.Logf("%d power cuts, %d kills, %d disk failures, %d unfinished writes found", cuts, kills, failures, torn)
}

func newFile(t *testing.T) (d *disk, file *inode, h *history, vouched int64) {
	d = newDisk(rand.New(rand.NewPCG(1, 2)))
	h = &history{}
	for range 5 {
		h.add(1)
	}
	s, err := Create(d, "db", h.snapshot)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 40 {
		s.Append(entry(len(h.lives), 1))
		h.add(1)
		if i%10 == 9 {
			vouched = s.size
			s.Vouch()
		}
		if err := s.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	return d, d.names["db"], h, vouched
}

// TestEveryBit changes every single bit of a file. The change must be refused, or, after the last record that vouches for the rest, taken for
// an unfinished write. It must never be read as something else.
func TestEveryBit(t *testing.T) {
	d, file, all, vouched := newFile(t)
	refused, cut := 0, 0
	for i := range file.data {
		for bit := range 8 {
			file.data[i] ^= 1 << bit
			h := &history{}
			torn, err := Load(d, "db", h.read)
			file.data[i] ^= 1 << bit
			var damage *Damage
			switch {
			case errors.As(err, &damage) || i < 8 && err != nil:
				refused++
			case err != nil:
				t.Fatalf("byte %d, bit %d: %v", i, bit, err)
			case int64(i) < vouched:
				t.Fatalf("byte %d, bit %d: the damage was not noticed", i, bit)
			case torn == 0 || !bytes.Equal(h.lives, all.lives[:len(h.lives)]):
				t.Fatalf("byte %d, bit %d: wrong data was read", i, bit)
			default:
				cut++
			}
		}
	}
	t.Logf("%d bits: %d refused, %d taken for an unfinished write", 8*len(file.data), refused, cut)
}

// TestEveryLength copies a file while it is being written, or cuts it anywhere: what is there is read, unless not even the snapshot is.
func TestEveryLength(t *testing.T) {
	d, file, all, _ := newFile(t)
	data, last := file.data, 0
	for n := range len(data) + 1 {
		file.data = data[:n]
		h := &history{}
		_, err := Load(d, "db", h.read)
		if err != nil {
			if last > 0 {
				t.Fatalf("%d bytes: %v", n, err)
			}
			continue
		}
		if len(h.lives) < last || !bytes.Equal(h.lives, all.lives[:len(h.lives)]) {
			t.Fatalf("%d bytes: wrong data was read", n)
		}
		last = len(h.lives)
	}
	if last != len(all.lives) {
		t.Fatalf("read %d of %d", last, len(all.lives))
	}
}

// TestMisplaced puts pieces of the file where other pieces were, as a drive does when it writes to the wrong place.
func TestMisplaced(t *testing.T) {
	d, file, all, _ := newFile(t)
	data := file.data
	r := rand.New(rand.NewPCG(3, 3))
	for i := range 20000 {
		file.data = bytes.Clone(data)
		size := 1 + r.IntN(200)
		from, to := r.IntN(len(data)-size), r.IntN(len(data)-size)
		copy(file.data[to:], data[from:from+size])
		h := &history{}
		if _, err := Load(d, "db", h.read); err == nil && !bytes.Equal(h.lives, all.lives[:len(h.lives)]) {
			t.Fatalf("%d: wrong data was read", i)
		} else if damage := (*Damage)(nil); err != nil && !errors.As(err, &damage) && to >= 8 {
			t.Fatalf("%d bytes from %d to %d: %v", size, from, to, err)
		}
	}
	// Two whole records of the same size change places: only their positions are wrong.
	file.data = bytes.Clone(data)
	s := &scanner{file: &handle{d, file}, end: int64(len(data)), at: headerSize, id: [8]byte(data[8:16])}
	seen := map[int]int64{}
	for {
		at := s.at
		if _, ok, _ := s.next(); !ok {
			t.Fatal("no two records of the same size")
		}
		size := int(s.at - at)
		if first, ok := seen[size]; ok && !bytes.Equal(data[first:first+int64(size)], data[at:s.at]) {
			copy(file.data[first:], data[at:s.at])
			copy(file.data[at:], data[first:first+int64(size)])
			break
		}
		seen[size] = at
	}
	if _, err := Load(d, "db", func(Record) error { return nil }); err == nil {
		t.Error("two records changed places and nobody noticed")
	}
}

func TestDamageSaysWhatToDo(t *testing.T) {
	d, file, _, _ := newFile(t)
	file.data[len(file.data)/2] ^= 1
	_, err := Load(d, "db", func(Record) error { return nil })
	var damage *Damage
	if !errors.As(err, &damage) || damage.Snapshot {
		t.Fatalf("got %v", err)
	}
	file.data = file.data[:damage.Offset] // head -c
	if torn, err := Load(d, "db", func(Record) error { return nil }); err != nil || torn != 0 {
		t.Fatalf("the advice does not work: %d %v", torn, err)
	}
}

func TestNotADatabase(t *testing.T) {
	d := newDisk(rand.New(rand.NewPCG(1, 1)))
	for _, s := range []string{"", "x", "noshow1", "REDIS0011 and something more"} {
		d.names["db"] = &inode{data: []byte(s)}
		if _, err := Load(d, "db", nil); err == nil || err.Error() != "db is not a noshow database" {
			t.Errorf("%q: %v", s, err)
		}
	}
	if _, err := Load(d, "other", nil); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("got %v", err)
	}
}

func TestRealFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "noshow.db")
	unlock, err := Lock(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Lock(path); err == nil || err.Error() != "another noshow is using "+path {
		t.Errorf("a second lock: %v", err)
	}
	h := &history{}
	s, err := Create(OS{}, path, h.snapshot)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 30 {
		s.Append(entry(i, 1))
		h.add(1)
		s.Vouch()
		if err := s.Commit(); err != nil {
			t.Fatal(err)
		}
		if i == 20 {
			if err := s.Rewrite(h.snapshot); err != nil {
				t.Fatal(err)
			}
		}
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 || info.Size() != s.Snapshot()+s.Log() {
		t.Errorf("%v %v, want %d bytes", info, err, s.Snapshot()+s.Log())
	}
	got := &history{}
	if torn, err := Load(OS{}, path, got.read); err != nil || torn != 0 || !bytes.Equal(got.lives, h.lives) {
		t.Errorf("read %d of %d, %d torn, %v", len(got.lives), len(h.lives), torn, err)
	}
	backup, _ := os.ReadFile(path)
	write := func() error { s.Vouch(); return s.Commit() }
	os.Remove(path)
	if err := write(); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("after the file was deleted: %v", err)
	}
	if err := errors.Join(s.Rewrite(h.snapshot), write()); err != nil {
		t.Errorf("after it was written again: %v", err)
	}
	os.WriteFile(path, backup, 0o600) // cp: the same file with something else in it
	if err := write(); !errors.Is(err, ErrReplaced) {
		t.Errorf("after a backup was copied over it: %v", err)
	}
	if err := errors.Join(s.Rewrite(h.snapshot), write()); err != nil {
		t.Errorf("after it was written again: %v", err)
	}
	os.Remove(path)
	os.WriteFile(path, nil, 0o600)
	if err := write(); !errors.Is(err, ErrReplaced) {
		t.Errorf("after the file was replaced: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Error(err)
	}
	unlock()
	if unlock, err := Lock(path); err != nil {
		t.Errorf("after unlocking: %v", err)
	} else {
		unlock()
	}
}

// TestLinks: a link at the place of the new file is not followed, and one that leads to the database is kept.
func TestLinks(t *testing.T) {
	dir := t.TempDir()
	in := func(name string) string { return filepath.Join(dir, name) }
	os.WriteFile(in("victim"), []byte("precious"), 0o644)
	os.Symlink(in("victim"), in("db.tmp"))
	s, err := Create(OS{}, in("db"), (&history{}).snapshot)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if b, _ := os.ReadFile(in("victim")); string(b) != "precious" {
		t.Error("another file was overwritten through a link")
	}
	os.WriteFile(in("db.tmp"), nil, 0o666)
	if err := s.Rewrite((&history{}).snapshot); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if info, _ := os.Stat(in("db")); info.Mode().Perm() != 0o600 {
		t.Errorf("the file has mode %v", info.Mode())
	}
	os.Symlink("db", in("a"))
	os.Symlink("a", in("b"))
	os.Symlink("not/there", in("c"))
	os.Symlink("loop", in("loop"))
	for from, to := range map[string]string{"db": "db", "a": "db", "b": "db", "c": "not/there", "nothing": "nothing"} {
		if got, err := Resolve(in(from)); got != in(to) || err != nil {
			t.Errorf("%s leads to %s, %v", from, got, err)
		}
	}
	if _, err := Resolve(in("loop")); err == nil {
		t.Error("a loop has an end")
	}
}

func TestTooLongToBeRead(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("a record that Load would not read was accepted")
		}
	}()
	(&Store{}).Append(Record{1, make([]byte, maxBody+1)})
}

// FuzzLoad: whatever the bytes are, Load neither panics nor asks for much memory, and what it accepts could have been written.
func FuzzLoad(f *testing.F) {
	d := newDisk(rand.New(rand.NewPCG(1, 2)))
	h := &history{}
	s, _ := Create(d, "db", h.snapshot)
	s.Append(entry(0, 1))
	s.Vouch()
	s.Commit()
	f.Add(d.names["db"].data)
	f.Fuzz(func(t *testing.T, data []byte) {
		d := newDisk(rand.New(rand.NewPCG(1, 2)))
		d.names["db"] = &inode{data: data}
		var size int64 = headerSize + recordHead
		torn, err := Load(d, "db", func(r Record) error { size += recordHead + int64(len(r.Body)); return nil })
		if err == nil && size+torn > int64(len(data)) {
			t.Fatalf("%d bytes were read out of %d", size+torn, len(data))
		}
	})
}

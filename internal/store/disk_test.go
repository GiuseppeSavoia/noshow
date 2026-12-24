package store

import (
	"errors"
	"io"
	"math/rand/v2"
	"os"
	"slices"
)

// disk is a drive together with the operating system in front of it. It can lose power at any call, in the middle of a write too, and then
// shows everything that a real one may show: some of the sectors written since the last sync, in any order; zeros, noise or pieces of
// deleted files in place of the others; files of any length in between; names as they were some changes ago.
type disk struct {
	r      *rand.Rand
	names  map[string]*inode // as the processes see them
	safe   map[string]*inode // as they are on the drive
	moves  []move            // changes of names that are not on the drive yet, in order
	graves [][]byte          // what was in deleted files

	calls  int
	stopAt int // the call during which everything stops; 0 = never
	failAt int // the call that returns an error; 0 = none
}

type inode struct {
	data  []byte // as the processes see it
	safe  []byte // as it is on the drive
	dirty []span // what the next sync will write
}

type span struct{ from, to int }

type move struct {
	from, to string // from = "": created; to = "": deleted
	created  *inode
}

type stopped struct{}

var errDisk = errors.New("input/output error")

func newDisk(r *rand.Rand) *disk {
	return &disk{r: r, names: map[string]*inode{}, safe: map[string]*inode{}}
}

// call counts, and reports whether this one has to fail.
func (d *disk) call() bool {
	d.calls++
	if d.calls == d.stopAt {
		panic(stopped{})
	}
	return d.calls == d.failAt
}

func (d *disk) Open(path string) (File, error) {
	if d.call() {
		return nil, errDisk
	}
	n := d.names[path]
	if n == nil {
		return nil, os.ErrNotExist
	}
	return &handle{d, n}, nil
}

func (d *disk) Create(path string) (File, error) {
	if d.call() {
		return nil, errDisk
	}
	if old := d.names[path]; old != nil {
		d.graves = append(d.graves, old.data)
	}
	n := &inode{}
	d.names[path] = n
	d.moves = append(d.moves, move{to: path, created: n})
	return &handle{d, n}, nil
}

func (d *disk) Rename(from, to string) error {
	if d.call() {
		return errDisk
	}
	if old := d.names[to]; old != nil {
		d.graves = append(d.graves, old.data)
	}
	d.names[to] = d.names[from]
	delete(d.names, from)
	d.moves = append(d.moves, move{from: from, to: to})
	return nil
}

func (d *disk) Remove(path string) error {
	if d.call() {
		return errDisk
	}
	delete(d.names, path)
	d.moves = append(d.moves, move{from: path})
	return nil
}

func (d *disk) SyncDir(string) error {
	if d.call() {
		return errDisk
	}
	d.settle(len(d.moves))
	return nil
}

func (d *disk) Same(path string, f File) (bool, error) {
	if d.call() {
		return false, errDisk
	}
	n := d.names[path]
	if n == nil {
		return false, os.ErrNotExist
	}
	return n == f.(*handle).n, nil
}

// settle writes the first n changes of names to the drive.
func (d *disk) settle(n int) {
	for _, m := range d.moves[:n] {
		switch {
		case m.from == "":
			d.safe[m.to] = m.created
		case m.to == "":
			delete(d.safe, m.from)
		default:
			d.safe[m.to] = d.safe[m.from]
			delete(d.safe, m.from)
		}
	}
	d.moves = slices.Clone(d.moves[n:])
}

// powerCut turns what the processes saw into what is found after a power cut.
func (d *disk) powerCut() {
	d.settle(d.r.IntN(len(d.moves) + 1))
	d.moves = nil
	d.names = map[string]*inode{}
	for name, n := range d.safe {
		n.data = d.torn(n)
		n.safe, n.dirty = slices.Clone(n.data), nil
		d.names[name] = n
	}
}

const sector = 512

func (d *disk) torn(n *inode) []byte {
	size := len(n.safe)
	if len(n.data) > size {
		size += []int{0, len(n.data) - size, d.r.IntN(len(n.data) - size + 1)}[d.r.IntN(3)]
	}
	out := make([]byte, size)
	copy(out, n.safe)
	keep := []float64{0, 0.5, 0.95}[d.r.IntN(3)]
	for at := 0; at < size; at += sector {
		end := min(at+sector, size)
		if at >= len(n.safe) || end > len(n.safe) {
			d.junk(out, max(at, len(n.safe)), end)
		}
		if d.r.Float64() < keep && !d.lost(n, at, end) {
			from, to := at, end
			if d.r.IntN(4) == 0 {
				to = from + d.r.IntN(to-from+1)
			}
			copy(out[from:to], n.data[from:min(to, len(n.data))])
		}
	}
	return out
}

// lost: after a failed sync, the operating system shows what it has, and forgets that it is not on the drive.
func (d *disk) lost(n *inode, from, to int) bool {
	for _, s := range n.dirty {
		if s.from < to && from < s.to {
			return false
		}
	}
	return true
}

func (d *disk) junk(b []byte, from, to int) {
	switch kind := d.r.IntN(3); {
	case kind == 1:
		for i := from; i < to; i++ {
			b[i] = byte(d.r.Uint32())
		}
	case kind == 2 && len(d.graves) > 0:
		if g := d.graves[d.r.IntN(len(d.graves))]; len(g) > from { // the worst place: the same as in the old file
			copy(b[from:to], g[from:])
		}
	}
}

type handle struct {
	d *disk
	n *inode
}

func (h *handle) Close() error { return nil }

func (h *handle) Size() (int64, error) {
	if h.d.call() {
		return 0, errDisk
	}
	return int64(len(h.n.data)), nil
}

func (h *handle) ReadAt(b []byte, at int64) (int, error) {
	if h.d.call() {
		return 0, errDisk
	}
	if at >= int64(len(h.n.data)) {
		return 0, io.EOF
	}
	n := copy(b, h.n.data[at:])
	if n < len(b) {
		return n, io.EOF
	}
	return n, nil
}

func (h *handle) WriteAt(b []byte, at int64) (int, error) {
	full, d := len(b), h.d
	d.calls++
	stop, fail := d.calls == d.stopAt, d.calls == d.failAt
	if stop || fail { // it stops halfway, or the drive is full
		b = b[:d.r.IntN(len(b)+1)]
	}
	from, to := int(at), int(at)+len(b)
	if to > len(h.n.data) {
		h.n.data = append(h.n.data, make([]byte, to-len(h.n.data))...)
	}
	copy(h.n.data[from:], b)
	h.n.dirty = append(h.n.dirty, span{from, to})
	if stop {
		panic(stopped{})
	}
	if fail {
		return len(b), errors.New("no space left on device")
	}
	return full, nil
}

func (h *handle) Sync() error {
	if h.d.call() {
		h.n.dirty = nil
		return errDisk
	}
	for _, s := range h.n.dirty {
		if s.to > len(h.n.safe) {
			was := len(h.n.safe)
			h.n.safe = append(h.n.safe, make([]byte, s.to-was)...)
			h.d.junk(h.n.safe, was, s.to)
		}
		copy(h.n.safe[s.from:s.to], h.n.data[s.from:s.to])
	}
	h.n.dirty = nil
	return nil
}

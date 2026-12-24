// Package store keeps the memory of noshow in a single file, and never lies about it: a record that Commit has accepted is on disk, and what
// is read back is exactly the beginning of what was written, up to somewhere after the last Commit.
//
// The file is a header, a snapshot of the state, a record that ends it, and then a log of what happened since:
//
//	header   8 bytes "noshow1\n", 8 bytes file id, 4 bytes CRC-32C of these 16
//	record   4 bytes CRC-32C, 4 bytes length of the body, 1 byte kind, the body; everything little-endian
//
// The checksum of a record also covers the id of its file and its position in it. After a power cut a file system may show blocks of files
// that no longer exist, and a record of such a file must not be taken for one of this.
//
// Load never writes, and there is only one way to write a file: Create makes a new one next to the old and puts it in its place when it is
// complete. That is how a database is born, how it is opened after a restart, and how its log is kept short.
package store

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
)

const (
	magic      = "noshow1\n"
	headerSize = 20
	recordHead = 9
	maxBody    = 1 << 20

	// Two kinds are used by the store itself. All the others belong to the caller.
	kindEnd  = 0xFF // the snapshot is complete; no body
	kindSafe = 0xFE // when this was written, everything before the position in its body was safely on disk
)

var castagnoli = crc32.MakeTable(crc32.Castagnoli)

// A Record is what the caller stores.
type Record struct {
	Kind byte
	Body []byte
}

// Damage is the error for a file in which something has changed after it had been safely written. A crash does not do that.
type Damage struct {
	Path         string
	Offset, Size int64
	Snapshot     bool // it is in the snapshot, without which the rest is worth nothing
}

func (d *Damage) Error() string {
	s := fmt.Sprintf("%s is damaged at byte %d of %d, where everything had been safely written: this is not the trace of a crash. ", d.Path, d.Offset, d.Size)
	if d.Snapshot {
		return s + "Put a backup in its place, or move it away to start from nothing"
	}
	return s + fmt.Sprintf("Put a backup in its place, or keep what comes before the damage: head -c %d %s > repaired.db", d.Offset, d.Path)
}

// Load hands every record of the file to read, in order. The body is only valid during the call. If the last write was interrupted by a
// crash, what is left of it is skipped, and torn is its size. If there is no file, the error is os.ErrNotExist.
func Load(fs FS, path string, read func(Record) error) (torn int64, err error) {
	file, err := fs.Open(path)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	size, err := file.Size()
	if err != nil {
		return 0, err
	}
	s := &scanner{file: file, end: size}
	if ok, err := s.fill(headerSize); err != nil {
		return 0, err
	} else if !ok || string(s.buf[:8]) != magic {
		return 0, fmt.Errorf("%s is not a noshow database", path)
	}
	if crc32.Checksum(s.buf[:16], castagnoli) != binary.LittleEndian.Uint32(s.buf[16:]) {
		return 0, &Damage{path, 0, size, true}
	}
	copy(s.id[:], s.buf[8:16])
	s.skip(headerSize)
	complete := false
	for {
		at := s.at
		r, ok, err := s.next()
		if err != nil {
			return 0, err
		}
		if !ok {
			break
		}
		switch r.Kind {
		case kindEnd:
			complete = true
		case kindSafe:
		default:
			if err := read(r); err != nil {
				return 0, fmt.Errorf("%s, at byte %d: %w", path, at, err)
			}
		}
	}
	damaged := !complete // Create puts no file in place without a complete snapshot
	if !damaged && s.at < size {
		damaged, err = s.wasSafe()
	}
	if err != nil {
		return 0, err
	}
	if damaged {
		return 0, &Damage{path, s.at, size, !complete}
	}
	return size - s.at, nil
}

// scanner reads records in order, through a buffer.
type scanner struct {
	file io.ReaderAt
	id   [8]byte
	at   int64  // position of the next record
	end  int64  // size of the file
	buf  []byte // what has been read from there on
}

// fill makes sure that n bytes are in the buffer, and reports whether the file has that many.
func (s *scanner) fill(n int) (bool, error) {
	if len(s.buf) >= n {
		return true, nil
	}
	if s.at+int64(n) > s.end {
		return false, nil
	}
	buf := make([]byte, min(max(int64(n), 256<<10), s.end-s.at))
	have := copy(buf, s.buf)
	if _, err := io.ReadFull(io.NewSectionReader(s.file, s.at+int64(have), int64(len(buf)-have)), buf[have:]); err != nil {
		return false, err
	}
	s.buf = buf
	return true, nil
}

func (s *scanner) skip(n int) { s.at, s.buf = s.at+int64(n), s.buf[n:] }

// next returns ok = false where no valid record begins.
func (s *scanner) next() (r Record, ok bool, err error) {
	if ok, err := s.fill(recordHead); !ok {
		return r, false, err
	}
	body := binary.LittleEndian.Uint32(s.buf[4:])
	if body > maxBody {
		return r, false, nil
	}
	size := recordHead + int(body)
	if ok, err := s.fill(size); !ok {
		return r, false, err
	}
	if checksum(s.id, s.at, s.buf[4:size]) != binary.LittleEndian.Uint32(s.buf) {
		return r, false, nil
	}
	r = Record{s.buf[8], s.buf[recordHead:size:size]}
	s.skip(size)
	return r, true, nil
}

// wasSafe reports whether the bytes at the present position, which do not make sense, had been safely written: somewhere behind them there is
// a record that says so. After a crash there is none, because such a record is only written when it is true.
func (s *scanner) wasSafe() (bool, error) {
	rest := make([]byte, s.end-s.at)
	if _, err := io.ReadFull(io.NewSectionReader(s.file, s.at, s.end-s.at), rest); err != nil {
		return false, err
	}
	const size = recordHead + 8
	for i := 1; i+size <= len(rest); i++ {
		x := rest[i : i+size]
		if x[8] == kindSafe && binary.LittleEndian.Uint32(x[4:]) == 8 && int64(binary.LittleEndian.Uint64(x[recordHead:])) > s.at &&
			checksum(s.id, s.at+int64(i), x[4:]) == binary.LittleEndian.Uint32(x) {
			return true, nil
		}
	}
	return false, nil
}

func checksum(id [8]byte, at int64, rest []byte) uint32 {
	var where [16]byte
	copy(where[:], id[:])
	binary.LittleEndian.PutUint64(where[8:], uint64(at))
	return crc32.Update(crc32.Checksum(where[:], castagnoli), castagnoli, rest)
}

func appendRecord(b []byte, id [8]byte, at int64, r Record) []byte {
	start := len(b)
	b = append(b, 0, 0, 0, 0)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(r.Body)))
	b = append(b, r.Kind)
	b = append(b, r.Body...)
	binary.LittleEndian.PutUint32(b[start:], checksum(id, at, b[start+4:]))
	return b
}

// Store is a file that is being written. It is not safe for concurrent use.
//
// After an error it must not be used any more, except to close it: nobody knows what is on the disk, and asking again would not tell. The
// next Load finds out.
type Store struct {
	fs       FS
	path     string
	file     File
	id       [8]byte
	size     int64  // of what is safely on disk
	snapshot int64  // the part of it that is not log
	pending  []byte // records that are not
}

// Create writes a new file that holds the records emitted by snapshot, and puts it in the place of the old one, if there is one. Whatever
// goes wrong, one of the two is there, and it is complete.
func Create(fs FS, path string, snapshot func(emit func(Record))) (*Store, error) {
	s := &Store{fs: fs, path: path}
	if _, err := rand.Read(s.id[:]); err != nil {
		return nil, err
	}
	temp := path + ".tmp"
	file, err := fs.Create(temp)
	if err != nil {
		return nil, err
	}
	s.file = file
	err = s.fill(snapshot)
	if err == nil {
		err = file.Sync()
	}
	if err != nil {
		file.Close()
		fs.Remove(temp) // it may be what fills the disk
		return nil, err
	}
	err = fs.Rename(temp, path)
	if err == nil {
		err = fs.SyncDir(path) // before this, a power cut could bring the old file back
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) fill(snapshot func(emit func(Record))) error {
	buf := append([]byte(magic), s.id[:]...)
	buf = binary.LittleEndian.AppendUint32(buf, crc32.Checksum(buf, castagnoli))
	var failed error
	flush := func() {
		if failed == nil {
			_, failed = s.file.WriteAt(buf, s.size)
		}
		s.size += int64(len(buf))
		buf = buf[:0]
	}
	emit := func(r Record) {
		buf = appendRecord(buf, s.id, s.size+int64(len(buf)), r)
		if len(buf) > 1<<20 {
			flush()
		}
	}
	snapshot(emit)
	emit(Record{Kind: kindEnd})
	flush()
	s.snapshot = s.size
	return failed
}

// Append adds a record to what the next Commit will write.
func (s *Store) Append(r Record) {
	if len(r.Body) > maxBody {
		panic("store: Load would not read a record as long as this") // better now than after the next restart
	}
	s.pending = appendRecord(s.pending, s.id, s.size+int64(len(s.pending)), r)
}

// Vouch adds a record that says that everything committed so far is safe. This is what lets Load tell a damaged file from an unfinished
// write, so it should be done now and then.
func (s *Store) Vouch() {
	s.Append(Record{kindSafe, binary.LittleEndian.AppendUint64(nil, uint64(s.size))})
}

// Pending reports whether there is anything to commit.
func (s *Store) Pending() bool { return len(s.pending) > 0 }

// Commit writes what was appended, and returns when it is safely on disk. If somebody has deleted the file, the error is os.ErrNotExist, and
// Rewrite puts things right.
func (s *Store) Commit() error {
	if len(s.pending) == 0 {
		return nil
	}
	if err := s.check(); err != nil {
		return err
	}
	if _, err := s.file.WriteAt(s.pending, s.size); err != nil {
		return err
	}
	if err := s.file.Sync(); err != nil {
		return err
	}
	s.size += int64(len(s.pending))
	s.pending = s.pending[:0]
	if cap(s.pending) > 1<<20 {
		s.pending = nil
	}
	return nil
}

// Rewrite replaces the log with a new snapshot, which must account for everything that was appended.
func (s *Store) Rewrite(snapshot func(emit func(Record))) error {
	next, err := Create(s.fs, s.path, snapshot)
	if err != nil {
		return err
	}
	s.file.Close()
	*s = *next
	return nil
}

// Snapshot and Log are the sizes of the two parts of the file, in bytes.
func (s *Store) Snapshot() int64 { return s.snapshot }
func (s *Store) Log() int64      { return s.size - s.snapshot }

// ErrReplaced means that the file is not the one that was being written: somebody has put another in its place, or copied one over it.
var ErrReplaced = errors.New("it has been replaced while noshow was using it: stop noshow first")

// check makes sure that the file is still there, and as it was left. Otherwise what is written would never be found, or would spoil a backup
// that somebody has just restored.
func (s *Store) check() error {
	same, err := s.fs.Same(s.path, s.file)
	if err != nil {
		return err
	}
	size, err := s.file.Size()
	if err != nil {
		return err
	}
	if !same || size != s.size {
		return fmt.Errorf("%s: %w", s.path, ErrReplaced)
	}
	return nil
}

// Close closes the file. What was not committed is lost.
func (s *Store) Close() error { return s.file.Close() }

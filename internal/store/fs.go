package store

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// FS is what the store needs from the operating system. The tests put a disk in its place that fails in every way that disks do.
type FS interface {
	Open(path string) (File, error)   // an existing file, to read it
	Create(path string) (File, error) // an empty file, to write it
	Rename(from, to string) error
	Remove(path string) error
	SyncDir(path string) error // makes a change of the name itself survive a power cut
	Same(path string, f File) (bool, error)
}

// File is an open file.
type File interface {
	io.ReaderAt
	io.WriterAt
	io.Closer
	Size() (int64, error)
	Sync() error // on macOS too, this waits for the drive and not only for its cache: Go asks for F_FULLFSYNC
}

// OS is the real thing.
type OS struct{}

type osFile struct{ *os.File }

func (f osFile) Size() (int64, error) {
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

func (OS) Open(path string) (File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	return osFile{f}, nil
}

func (OS) Create(path string) (File, error) {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600) // never through a link that somebody has left there
	if err != nil {
		return nil, err
	}
	return osFile{f}, nil
}

func (OS) Rename(from, to string) error { return os.Rename(from, to) }
func (OS) Remove(path string) error     { return os.Remove(path) }

func (OS) SyncDir(path string) error {
	d, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer d.Close()
	err = d.Sync()
	if errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOTSUP) { // some file systems have no such thing
		return nil
	}
	return err
}

func (OS) Same(path string, f File) (bool, error) {
	there, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	here, err := f.(osFile).Stat()
	if err != nil {
		return false, err
	}
	return os.SameFile(there, here), nil
}

// Resolve follows symbolic links, also those that lead to a file that is not there: otherwise the link would be replaced, and not the file.
func Resolve(path string) (string, error) {
	for range 40 {
		target, err := os.Readlink(path)
		if err != nil { // it is not a link
			return path, nil
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(path), target)
		}
		path = target
	}
	return "", fmt.Errorf("%s: too many symbolic links", path)
}

// Lock makes sure that only one process uses the database at path, until it ends or calls unlock. The lock is on a file of its own, because
// the database itself is replaced from time to time.
func Lock(path string) (unlock func(), err error) {
	f, err := os.OpenFile(path+".lock", os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("another noshow is using %s", path)
		}
		return nil, fmt.Errorf("cannot lock %s: %w", path, err)
	}
	return func() { f.Close() }, nil
}

package bordimport

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"strings"
	"syscall"
)

var errRefused = errors.New("file refused")

// uploads is the old uploads folder. os.Root keeps every access inside it; on
// top of that only plain names and regular files are accepted, never symlinks.
type uploads struct{ root *os.Root }

func openUploads(dir string) (*uploads, error) {
	if dir == "" {
		return &uploads{}, nil
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, wrapError(err, "uploads")
	}
	return &uploads{root}, nil
}

func (u *uploads) close() {
	if u.root != nil {
		u.root.Close()
	}
}

// open returns fs.ErrNotExist for a missing file and errRefused for anything
// that is there but is not a plain file.
func (u *uploads) open(name string) (*os.File, error) {
	if strings.HasPrefix(name, ".") || strings.ContainsAny(name, `/\:`) || strings.ContainsFunc(name, func(r rune) bool { return r < ' ' }) {
		return nil, errRefused
	}
	if u.root == nil {
		return nil, fs.ErrNotExist
	}
	before, err := u.root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, errRefused
	}
	// Nonblocking, so that a pipe swapped in meanwhile cannot hang the import.
	f, err := u.root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	if after, err := f.Stat(); err != nil || !os.SameFile(before, after) {
		f.Close()
		return nil, errRefused
	}
	return f, nil
}

// check reports nil, fs.ErrNotExist, errRefused or a real I/O error.
func (u *uploads) check(name string) error {
	f, err := u.open(name)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fs.ErrNotExist
		}
		return err
	}
	defer f.Close()
	head := make([]byte, 512)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return err
	}
	if !isMedia(head[:n]) {
		return errRefused
	}
	return nil
}

// isMedia knows the formats BORD let in. The core still decodes the file.
func isMedia(head []byte) bool {
	switch http.DetectContentType(head) {
	case "image/jpeg", "image/png", "image/gif", "video/mp4", "video/webm":
		return true
	}
	return len(head) >= 12 && bytes.Equal(head[4:8], []byte("ftyp"))
}

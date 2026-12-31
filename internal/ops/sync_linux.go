package ops

import (
	"os"

	"golang.org/x/sys/unix"
)

// syncDisk flushes the file system that holds f.
func syncDisk(f *os.File) error { return unix.Syncfs(int(f.Fd())) }

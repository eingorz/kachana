//go:build !linux

package ops

import "os"

func syncDisk(f *os.File) error { return f.Sync() }

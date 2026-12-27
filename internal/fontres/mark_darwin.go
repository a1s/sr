//go:build darwin

package fontres

import (
	"io/fs"
	"syscall"
)

// fileMark is what macOS records of a file besides its size
// and the time it was modified: which file it is, and when
// anything about it last changed.
//
// No program can set the second, so it shows a file
// that was rewritten in place with its other times kept.
type fileMark struct {
	inode   uint64
	changed int64
}

func markOf(info fs.FileInfo) fileMark {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		return fileMark{stat.Ino, stat.Ctimespec.Nano()}
	}
	return fileMark{}
}

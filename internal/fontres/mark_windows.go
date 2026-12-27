//go:build windows

package fontres

import (
	"io/fs"
	"syscall"
)

// fileMark is what Windows records of a file besides its size
// and the time it was modified: when it was created.
//
// A file put in the place of another has a time of its own.
type fileMark struct{ created int64 }

func markOf(info fs.FileInfo) fileMark {
	if data, ok := info.Sys().(*syscall.Win32FileAttributeData); ok {
		return fileMark{data.CreationTime.Nanoseconds()}
	}
	return fileMark{}
}

//go:build !windows && !linux && !darwin

package fontres

import "io/fs"

// fileMark is empty where the engine knows of nothing that the platform
// records of a file besides its size and the time it was modified.
type fileMark struct{}

func markOf(fs.FileInfo) fileMark { return fileMark{} }

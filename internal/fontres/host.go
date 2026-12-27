package fontres

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"sync"
)

// hostFace is one face of the machine, as its table lists it.
//
// The parsed font is not in it. The table lives as long as the process
// does, and a machine has hundreds of faces, of which a build uses a few.
type hostFace struct {
	file  string
	index int
}

// hostTable is every face the machine has, by family and style.
//
// It is never changed once made, since builds in several goroutines
// read one.
type hostTable struct {
	faces map[faceKey]hostFace
	// diagnostics describe the files that gave no face to the table.
	diagnostics []string
	// stamp is what the font files were just before they were read.
	stamp hostStamp
	// unread is the files that could not be read. A stamp does not
	// change when what kept a file from being read goes away.
	unread []string
}

// fileStamp is what the platform says of a font file without reading it.
type fileStamp struct {
	path string
	// failure is why nothing could be said of it.
	failure  string
	size     int64
	modified int64
	mode     fs.FileMode
	mark     fileMark
}

// hostStamp is every candidate font file, in the order they are read.
type hostStamp []fileStamp

// stampOf lists the machine's font files, or those in the override
// directories, and notes the state of each.
func stampOf(dirs []string) hostStamp {
	paths := enumerateFontFiles(dirs)
	stamp := make(hostStamp, len(paths))
	for index, path := range paths {
		stamp[index].path = path
		info, err := os.Stat(path)
		if err != nil {
			stamp[index].failure = err.Error()
			continue
		}
		stamp[index].size = info.Size()
		stamp[index].modified = info.ModTime().UnixNano()
		stamp[index].mode = info.Mode()
		stamp[index].mark = markOf(info)
	}
	return stamp
}

// hostKeeper keeps the table of the machine's faces between builds.
//
// Building the table reads every font file and takes seconds. Checking it
// lists the font directories and looks at each file without reading it.
// See doc/template.md#host-enumeration.
type hostKeeper struct {
	// scanning is held during a scan, so that builds
	// that begin together scan once between them.
	scanning sync.Mutex

	// lock guards what is below, and is held for a moment only.
	lock sync.Mutex
	kept *hostTable
	// forgotten counts the calls of forget. A scan that was in progress
	// during one may have read a file before the caller changed it,
	// and is not kept.
	forgotten int
}

// hosts is the keeper of this process.
var hosts hostKeeper

// ForgetHostFonts drops the table of the machine's fonts,
// so that the next build that needs it reads every font file.
//
// A build sees a font that was installed, removed, or replaced without it.
// It is for a program that rewrites a font file in place
// and keeps its size and its times.
func ForgetHostFonts() {
	hosts.lock.Lock()
	defer hosts.lock.Unlock()
	hosts.kept = nil
	hosts.forgotten++
}

// table returns the table that a scan would make now.
func (keeper *hostKeeper) table(dirs []string) *hostTable {
	if table := keeper.current(stampOf(dirs)); table != nil {
		return table
	}
	keeper.scanning.Lock()
	defer keeper.scanning.Unlock()
	// Another build may have scanned while this one waited.
	stamp := stampOf(dirs)
	if table := keeper.current(stamp); table != nil {
		return table
	}
	return keeper.scan(stamp)
}

// rescan returns a table to use in place of one that gave a face
// which is not there any more, though the stamp shows no change.
func (keeper *hostKeeper) rescan(dirs []string, wrong *hostTable) *hostTable {
	keeper.scanning.Lock()
	defer keeper.scanning.Unlock()
	stamp := stampOf(dirs)
	if table := keeper.current(stamp); table != nil && table != wrong {
		return table
	}
	return keeper.scan(stamp)
}

// current returns the kept table if it agrees with a stamp.
func (keeper *hostKeeper) current(stamp hostStamp) *hostTable {
	keeper.lock.Lock()
	table := keeper.kept
	keeper.lock.Unlock()
	if table == nil || !slices.Equal(table.stamp, stamp) {
		return nil
	}
	for _, path := range table.unread {
		if _, err := os.ReadFile(path); err == nil {
			return nil
		}
	}
	return table
}

// scan reads the font files and keeps the table they give.
// The caller holds the scanning lock.
func (keeper *hostKeeper) scan(stamp hostStamp) *hostTable {
	keeper.lock.Lock()
	forgotten := keeper.forgotten
	keeper.lock.Unlock()

	table := &hostTable{faces: map[faceKey]hostFace{}, stamp: stamp}
	for _, file := range stamp {
		table.addFile(file.path)
	}

	keeper.keep(table, forgotten)
	return table
}

// keep keeps a table, unless forget was called since its scan began,
// when the count of the calls was the one given.
func (keeper *hostKeeper) keep(table *hostTable, forgotten int) {
	keeper.lock.Lock()
	defer keeper.lock.Unlock()
	if keeper.forgotten == forgotten {
		keeper.kept = table
	}
}

// addFile reads every face in a file into the table.
//
// Collections are enumerated face by face: a .ttc holds several faces
// and every one is a separate entry. On macOS two thirds of the installed
// faces live in collections, so an enumeration that skips them does not work
// there at all.
//
// Every face is opened here, in full, and one that will not open does not
// enter the table.  So a damaged face does not hold a key against a good
// face found after it, and a lookup never reaches it: a copy of the same
// style answers, or else the next style, and the diagnostic says why.
func (table *hostTable) addFile(path string) {
	note := func(format string, args ...any) {
		table.diagnostics = append(table.diagnostics, fmt.Sprintf(format, args...))
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		table.unread = append(table.unread, path)
		note("%s: %v", path, err)
		return
	}
	// Neither branch is decided from the filename extension:
	// filtering on .ttf/.ttc/.otf would satisfy the rule by accident
	// while hiding real faces, which is the defect it exists to prevent.
	if !looksLikeSFNT(raw) {
		note("%s: not an sfnt font; skipped", path)
		return
	}
	loaders, err := loadersOf(raw)
	if err != nil {
		note("warning: %s: presents itself as a font and does not parse: %v",
			path, err)
		return
	}
	for index, ld := range loaders {
		info, err := describe(ld, index)
		if errors.Is(err, errBitmapOnly) {
			note("%s: face %d: %v; skipped", path, index, err)
			continue
		}
		if err != nil {
			note("warning: %s: face %d: %v", path, index, err)
			continue
		}
		if info.Family == "" {
			note("%s: face %d: no family name; skipped", path, index)
			continue
		}
		key := info.key()
		if prev, taken := table.faces[key]; taken {
			// The first found wins. This is not rare: a font installed in two
			// directories, or an ornament face declaring its parent's family,
			// will do it. So the loser is recorded rather than dropped.
			note("%s face %d claims %s, which %s face %d already holds; "+
				"the first is used",
				path, index, key.describe(), prev.file, prev.index)
			continue
		}
		table.faces[key] = hostFace{path, index}
	}
}

// key is what the host table holds a face under.
func (info *FaceInfo) key() faceKey {
	return faceKey{strings.ToLower(info.Family),
		info.Style.Bold, info.Style.Italic}
}

// open opens a listed face, and checks that it is still the one listed.
func (face hostFace) open(key faceKey) (*FaceInfo, error) {
	raw, err := os.ReadFile(face.file)
	if err != nil {
		return nil, err
	}
	info, err := opened.at(fontSource{name: face.file}, raw, face.index)
	if err != nil {
		return nil, fmt.Errorf("%s: face %d: %w", face.file, face.index, err)
	}
	if info.key() != key {
		return nil, fmt.Errorf("%s: face %d is no longer %s",
			face.file, face.index, key.describe())
	}
	return info, nil
}

// Machine is what one build sees of the fonts that no template names a file
// of: the faces the program registered, and the host's.
//
// The resolvers of one document share it.
// So every template in the document is set from the same faces,
// and the host is looked at once for all of them.
type Machine struct {
	registry registrations
	table    *hostTable
	// rescanned is true once a scan replaced a table that was wrong.
	rescanned bool
	// reported holds the diagnostics that a resolver has already.
	reported map[string]bool
}

// NewMachine begins a build. It holds the registrations made so far,
// and reads the host when a lookup first needs it.
func NewMachine() *Machine {
	return &Machine{registry: registered(), reported: map[string]bool{}}
}

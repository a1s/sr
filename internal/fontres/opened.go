package fontres

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"sync"

	ot "github.com/go-text/typesetting/font/opentype"
)

// The faces that builds opened are kept for the builds after them.
// See doc/template.md#font-resolution.
//
// A face is a function of the bytes of its file and of its index there.
// Each build still reads the bytes, and takes a kept face only
// where it read the same bytes from the same place. So a font file
// that was rewritten is seen, even with its size and its times kept.
const (
	// faceLimit is how many faces are kept at once, at most.
	// A family in four styles is four.
	faceLimit = 16
	// byteLimit is how many bytes of font files are kept at once, at most.
	byteLimit = 64 << 20
)

// fontSource is where the bytes of a font came from.
//
// The name is spelled as the build spells it, since the printout
// records the spelling: two spellings of one path are two sources.
type fontSource struct {
	// blob is true for a `data` node, whose name this is,
	// and false for a file, whose path it is.
	blob bool
	name string
}

// openedFile is a font file as it was read, and the faces opened from it.
type openedFile struct {
	source fontSource
	raw    []byte
	// faces are the faces that a build asked for, by index.
	faces map[int]*FaceInfo
	// picked is the index of the face that each style chose.
	picked map[Style]int
}

// shelf holds opened files, the one used last at the end.
//
// A face is opened outside the lock, so that builds in two goroutines
// do not wait for each other's fonts. Both may then open one face,
// and each uses its own, which are the same.
type shelf struct {
	lock  sync.Mutex
	files []*openedFile
}

// opened is the shelf of this process.
var opened shelf

// ForgetOpenedFaces drops every kept face, and the memory it holds.
//
// The answer of no build depends on it, since a kept face
// is used only for the bytes it was opened from.
func ForgetOpenedFaces() {
	opened.lock.Lock()
	defer opened.lock.Unlock()
	opened.files = nil
}

// pick chooses a face by its style, as pickFace does.
func (shelf *shelf) pick(
	source fontSource,
	raw []byte,
	want Style,
) (*FaceInfo, error) {
	if file := shelf.find(source, raw); file != nil {
		if info := shelf.pickedFrom(file, want); info != nil {
			return info, nil
		}
	}
	info, err := pickFace(raw, want)
	if err != nil {
		return nil, err
	}
	shelf.keep(source, raw, info, &want)
	return info, nil
}

// at opens the face at an index.
func (shelf *shelf) at(
	source fontSource,
	raw []byte,
	index int,
) (*FaceInfo, error) {
	if file := shelf.find(source, raw); file != nil {
		if info := shelf.faceOf(file, index); info != nil {
			return info, nil
		}
	}
	info, err := faceAt(raw, index)
	if err != nil {
		return nil, err
	}
	shelf.keep(source, raw, info, nil)
	return info, nil
}

// faceAt opens the face at an index of a font file.
func faceAt(raw []byte, index int) (*FaceInfo, error) {
	loaders, err := ot.NewLoaders(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	if index < 0 || index >= len(loaders) {
		return nil, fmt.Errorf("face %d of a font holding %d", index, len(loaders))
	}
	return describe(loaders[index], index)
}

// find returns the kept file that has these bytes from this source,
// and notes that it was used. It returns nil where none is kept.
func (shelf *shelf) find(source fontSource, raw []byte) *openedFile {
	shelf.lock.Lock()
	files := slices.Clone(shelf.files)
	shelf.lock.Unlock()
	// The bytes are compared outside the lock. They can be many,
	// and the bytes of a kept file never change.
	file := among(files, source, raw)
	if file == nil {
		return nil
	}
	shelf.lock.Lock()
	defer shelf.lock.Unlock()
	if at := slices.Index(shelf.files, file); at >= 0 {
		shelf.files = append(slices.Delete(shelf.files, at, at+1), file)
	}
	return file
}

// among returns the file with these bytes from this source, or nil.
func among(files []*openedFile, source fontSource, raw []byte) *openedFile {
	for _, file := range files {
		if file.source == source && bytes.Equal(file.raw, raw) {
			return file
		}
	}
	return nil
}

func (shelf *shelf) pickedFrom(file *openedFile, want Style) *FaceInfo {
	shelf.lock.Lock()
	defer shelf.lock.Unlock()
	index, ok := file.picked[want]
	if !ok {
		return nil
	}
	return file.faces[index]
}

func (shelf *shelf) faceOf(file *openedFile, index int) *FaceInfo {
	shelf.lock.Lock()
	defer shelf.lock.Unlock()
	return file.faces[index]
}

// keep puts a face on the shelf, and drops what no longer fits:
// the file used least recently first, with all its faces.
//
// A file larger than the limit is not kept. It would drop every other file.
func (shelf *shelf) keep(
	source fontSource,
	raw []byte,
	info *FaceInfo,
	picked *Style,
) {
	if len(raw) > byteLimit {
		return
	}
	shelf.lock.Lock()
	defer shelf.lock.Unlock()
	// Another build may have put the file here while this one opened
	// the face, so it is looked for again, with the lock held.
	file := among(shelf.files, source, raw)
	if file == nil {
		file = &openedFile{
			source: source,
			raw:    raw,
			faces:  map[int]*FaceInfo{},
			picked: map[Style]int{},
		}
		shelf.files = append(shelf.files, file)
	}
	if file.faces[info.Index] == nil {
		file.faces[info.Index] = info
	}
	if picked != nil {
		file.picked[*picked] = info.Index
	}
	var faces, size int
	for _, held := range shelf.files {
		faces += len(held.faces)
		size += len(held.raw)
	}
	for len(shelf.files) > 0 && (faces > faceLimit || size > byteLimit) {
		faces -= len(shelf.files[0].faces)
		size -= len(shelf.files[0].raw)
		shelf.files = slices.Delete(shelf.files, 0, 1)
	}
}

// loadersOf reads the faces of a file, or says why it is not a font.
func loadersOf(raw []byte) ([]*ot.Loader, error) {
	if !looksLikeSFNT(raw) {
		return nil, errors.New("not an sfnt font")
	}
	loaders, err := ot.NewLoaders(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	if len(loaders) == 0 {
		return nil, errors.New("the font collection holds no faces")
	}
	return loaders, nil
}

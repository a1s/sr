package fontres

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// registrations is the faces that the program registered, by the key that
// the host table would give each: the typeface it was registered for,
// and the style bits of the face.
//
// It is never changed once made. A registration makes a new one,
// so a build that holds this one reads the same faces until it ends.
type registrations map[faceKey]registeredFace

// registeredFace is where a registered face is.
type registeredFace struct {
	file  string
	index int
}

// typefaces is the registrations of this process.
var typefaces struct {
	lock  sync.Mutex
	faces registrations
}

// registered returns the registrations made so far.
func registered() registrations {
	typefaces.lock.Lock()
	defer typefaces.lock.Unlock()
	return typefaces.faces
}

// RegisterTypeface registers a font file as faces of a typeface,
// for every build that begins later.
//
// Each face in the file is registered under its own style bits,
// and replaces the one that an earlier call registered for that typeface
// and style. A collection may hold several families. Where some
// of its faces are of the family named, only those are registered,
// and where none is, all of them are. Of two faces with one style,
// the first in the file is kept.
//
// The file is read, and every face in it opened, so that one that
// will not serve is refused here. Nothing of it is registered then.
// See doc/template.md#registered-typefaces.
func RegisterTypeface(typeface, path string) error {
	if typeface == "" {
		return errors.New("a typeface is registered under a name")
	}
	file, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("typeface %q: %w", typeface, err)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return fmt.Errorf("typeface %q: %w", typeface, err)
	}
	loaders, err := loadersOf(raw)
	if err != nil {
		return fmt.Errorf("typeface %q: %s: %w", typeface, file, err)
	}
	name := strings.ToLower(typeface)
	var all, named []*FaceInfo
	for index, ld := range loaders {
		info, err := describe(ld, index)
		if err != nil {
			return fmt.Errorf(
				"typeface %q: %s: face %d: %w", typeface, file, index, err)
		}
		all = append(all, info)
		if strings.ToLower(info.Family) == name {
			named = append(named, info)
		}
	}
	if len(named) > 0 {
		all = named
	}
	found := registrations{}
	for _, info := range all {
		key := faceKey{name, info.Style.Bold, info.Style.Italic}
		if _, taken := found[key]; !taken {
			found[key] = registeredFace{file, info.Index}
		}
	}

	typefaces.lock.Lock()
	defer typefaces.lock.Unlock()
	faces := make(registrations, len(typefaces.faces)+len(found))
	maps.Copy(faces, typefaces.faces)
	maps.Copy(faces, found)
	typefaces.faces = faces
	return nil
}

// ForgetTypefaces drops every registration,
// so that later builds look on the host.
func ForgetTypefaces() {
	typefaces.lock.Lock()
	defer typefaces.lock.Unlock()
	typefaces.faces = nil
}

// holds reports whether any face is registered for a family.
func (faces registrations) holds(family string) bool {
	for key := range faces {
		if key.family == family {
			return true
		}
	}
	return false
}

// open returns the registered face that a lookup answers with.
//
// The style relaxes as it does on the host, but only within the faces
// registered for the family. With none it relaxes to, the answer is nil.
//
// A face that does not open is an error, and not a reason to look further.
// The program named the file, as a template names a `file`,
// and a face that neither of them named is not what they asked for.
func (faces registrations) open(
	typeface string,
	style Style,
) (*foundFace, error) {
	for _, key := range relaxations(typeface, style) {
		face, ok := faces[key]
		if !ok {
			continue
		}
		raw, err := os.ReadFile(face.file)
		var info *FaceInfo
		if err == nil {
			info, err = opened.at(fontSource{name: face.file}, raw, face.index)
		}
		if err != nil {
			return nil, fmt.Errorf("typeface %q is registered to %s: %w",
				typeface, face.file, err)
		}
		return &foundFace{info, face.file}, nil
	}
	return nil, nil
}

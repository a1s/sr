package printout

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// Join puts printouts together into one document, in the order given.
//
// The pages follow one another and are numbered anew from 1.
// The header is the first printout's, but for what it counts or collects.
// The first printout keeps every name it has. A later one keeps
// each name that the document does not hold for something else,
// and the rest are renamed, with every field that names them.
// The specification is doc/printout.md#joining-printouts.
//
// The printouts given are not changed. The joined one shares with them
// the marks and the data entries that are the same.
// It is an error to give none.
func Join(parts ...*Printout) (*Printout, error) {
	if len(parts) == 0 {
		return nil, errors.New("there are no printouts to join")
	}
	for index, part := range parts {
		if part == nil {
			return nil, fmt.Errorf("printout %d of the join is nil", index+1)
		}
	}
	join := newJoiner(parts[0])
	for index, part := range parts {
		// The first printout is what the tables start with.
		var renames renaming
		if index > 0 {
			renames = join.enter(part)
		}
		join.append(part, renames)
	}
	return join.finish(), nil
}

// renaming is the names one printout's entries have in the joined document,
// by the names they had. It holds only the names that changed.
type renaming struct {
	fonts, data, outlines map[string]string
}

// blobKey tells data entries apart by their content.
//
// The encoding is part of it, so that text and bytes
// are different entries, whatever they spell.
type blobKey struct{ encoding, content string }

func keyOf(blob *Blob) blobKey {
	if blob == nil {
		return blobKey{}
	}
	return blobKey{blob.Encoding, blob.Content}
}

// joiner is the joined document, as far as it has been put together.
type joiner struct {
	doc *Printout
	// fonts is the index of each font entry in the header, by name.
	fonts map[string]int
	// holders is the name of the data entry that holds each content.
	holders map[blobKey]string
	// outlines is every name that an outline entry carries.
	outlines map[string]bool
	// glyphs is the message of every glyph warning the header holds.
	glyphs map[string]bool
}

// newJoiner starts a document with the names of its first printout.
//
// The pages, the warnings, and the counts come later, by append.
func newJoiner(first *Printout) *joiner {
	header := first.Header
	if first.Header.Report != nil {
		report := *first.Header.Report
		header.Report = &report
	}
	header.StrictFonts = true
	header.GroupRuns, header.GroupKeys = nil, nil
	header.Warnings = nil
	header.Fonts = slices.Clone(first.Header.Fonts)
	header.Data = make(BlobTable, len(first.Header.Data))
	join := &joiner{
		doc:      &Printout{Header: header},
		fonts:    make(map[string]int, len(header.Fonts)),
		holders:  make(map[blobKey]string, len(header.Data)),
		outlines: map[string]bool{},
		glyphs:   map[string]bool{},
	}
	for index, entry := range header.Fonts {
		join.fonts[entry.Name] = index
	}
	for _, name := range sortedNames(first.Header.Data) {
		blob := first.Header.Data[name]
		header.Data[name] = blob
		if _, held := join.holders[keyOf(blob)]; !held {
			join.holders[keyOf(blob)] = name
		}
	}
	for _, page := range first.Pages {
		noteOutlines(page.Marks, join.outlines)
	}
	return join
}

// enter puts a later printout's names into the tables, and returns
// those that changed. Data entries come first, since a font can name one.
func (join *joiner) enter(part *Printout) renaming {
	data := join.enterData(part)
	return renaming{
		data:     data,
		fonts:    join.enterFonts(part, data),
		outlines: join.enterOutlines(part),
	}
}

// enterData puts in a printout's data entries, and returns those renamed.
//
// Entries are shared on their content across printouts, as they are
// in one. An entry whose content the document holds is that entry,
// under its own name where the document holds it there.
func (join *joiner) enterData(part *Printout) map[string]string {
	renamed := map[string]string{}
	table := join.doc.Header.Data
	taken := func(name string) bool {
		_, held := table[name]
		_, own := part.Header.Data[name]
		return held || own
	}
	for _, base := range sortedNames(part.Header.Data) {
		blob := part.Header.Data[base]
		key := keyOf(blob)
		held, clash := table[base]
		if clash && keyOf(held) == key {
			continue
		}
		name, shared := join.holders[key]
		if !shared {
			name = base
			if clash {
				name = suffixed(base, taken)
			}
			table[name] = blob
			join.holders[key] = name
		}
		if name != base {
			renamed[base] = name
		}
	}
	return renamed
}

// enterFonts puts in a printout's fonts, and returns those renamed.
//
// Two fonts with one name and every field equal are one entry.
// A font is never merged into an entry of another name,
// but a suffixed name may be one that the document holds already
// for the same entry. That entry can be the printout's own font
// of that name, and then two of its fonts are one entry.
func (join *joiner) enterFonts(
	part *Printout,
	data map[string]string,
) map[string]string {
	renamed := map[string]string{}
	own := make(map[string]bool, len(part.Header.Fonts))
	for _, entry := range part.Header.Fonts {
		own[entry.Name] = true
	}
	entries := slices.Clone(part.Header.Fonts)
	sort.SliceStable(entries, func(one, other int) bool {
		return entries[one].Name < entries[other].Name
	})
	for _, entry := range entries {
		if name, moved := data[entry.ResolvedData]; moved {
			entry.ResolvedData = name
		}
		base := entry.Name
		for suffix := 2; ; suffix++ {
			index, held := join.fonts[entry.Name]
			if held {
				if sameFont(join.doc.Header.Fonts[index], entry) {
					break
				}
			} else if entry.Name == base || !own[entry.Name] {
				join.fonts[entry.Name] = len(join.doc.Header.Fonts)
				join.doc.Header.Fonts = append(join.doc.Header.Fonts, entry)
				break
			}
			entry.Name = fmt.Sprintf("%s-%d", base, suffix)
		}
		if entry.Name != base {
			renamed[base] = entry.Name
		}
	}
	return renamed
}

// sameFont reports whether two entries are written the same.
//
// The files are compared by where they are. A path in an entry
// can be relative to the printout it was read from,
// and two printouts need not come from one directory.
func sameFont(one, other FontEntry) bool {
	if one.location() != other.location() {
		return false
	}
	one.ResolvedFile, other.ResolvedFile = "", ""
	one.absFile, other.absFile = "", ""
	return one == other
}

// fontLocation is where a font's file is, and how it is written.
type fontLocation struct {
	path string
	// relative is true where the template named the file,
	// so that it is written relative to the printout.
	relative bool
}

func (entry FontEntry) location() fontLocation {
	if entry.absFile == "" {
		return fontLocation{path: entry.ResolvedFile}
	}
	path := entry.absFile
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	return fontLocation{path: path, relative: true}
}

// enterOutlines notes a printout's outline names, and returns those renamed.
//
// An outline name is never shared. An xref goes to the first entry
// of its name in the document, and each printout's go to its own.
func (join *joiner) enterOutlines(part *Printout) map[string]string {
	own := map[string]bool{}
	for _, page := range part.Pages {
		noteOutlines(page.Marks, own)
	}
	taken := func(name string) bool { return join.outlines[name] || own[name] }
	renamed := map[string]string{}
	for _, base := range sortedNames(own) {
		name := base
		if join.outlines[base] {
			name = suffixed(base, taken)
			renamed[base] = name
		}
		join.outlines[name] = true
	}
	return renamed
}

// suffixed returns the first of -2, -3, and so on after a name that is free.
func suffixed(base string, taken func(name string) bool) string {
	for suffix := 2; ; suffix++ {
		name := fmt.Sprintf("%s-%d", base, suffix)
		if !taken(name) {
			return name
		}
	}
}

// noteOutlines adds the names of outline entries to a set,
// those inside an xref as well.
func noteOutlines(marks []Mark, names map[string]bool) {
	for _, mark := range marks {
		switch typed := mark.(type) {
		case *Outline:
			if typed.Name != "" {
				names[typed.Name] = true
			}
		case *Xref:
			noteOutlines(typed.Marks, names)
		}
	}
}

// append puts a printout's pages after the document's,
// with its warnings and its counts.
func (join *joiner) append(part *Printout, renames renaming) {
	header := &join.doc.Header
	for _, page := range part.Pages {
		copied := *page
		copied.Number = len(join.doc.Pages) + 1
		copied.SetGeometry(page.Geometry(part.Header.Page), header.Page)
		copied.Marks = renames.marks(page.Marks)
		join.doc.Pages = append(join.doc.Pages, &copied)
	}
	for _, warning := range part.Header.Warnings {
		join.warn(renames.warning(warning))
	}
	header.GroupRuns = added(header.GroupRuns, part.Header.GroupRuns)
	header.GroupKeys = added(header.GroupKeys, part.Header.GroupKeys)
	header.StrictFonts = header.StrictFonts && part.Header.StrictFonts
}

// warn adds a warning, unless it is a glyph warning held already.
//
// A glyph warning is raised once per font and character, and its message
// says those two and nothing else. Where two printouts share a font
// and both lack a character, the first one's warning stands.
func (join *joiner) warn(warning Warning) {
	if warning.Kind == WarnGlyph {
		if join.glyphs[warning.Message] {
			return
		}
		join.glyphs[warning.Message] = true
	}
	join.doc.AddWarning(warning)
}

// added returns counts by name with more counts added to them.
func added(total, counts CountTable) CountTable {
	if total == nil && len(counts) > 0 {
		total = make(CountTable, len(counts))
	}
	for name, count := range counts {
		total[name] += count
	}
	return total
}

// finish returns the joined document.
func (join *joiner) finish() *Printout {
	header := &join.doc.Header
	header.Pages = len(join.doc.Pages)
	// The table of fonts is in order of name.
	sort.SliceStable(header.Fonts, func(one, other int) bool {
		return header.Fonts[one].Name < header.Fonts[other].Name
	})
	return join.doc
}

// marks returns marks that name the entries by their new names.
//
// A mark that names none that changed is the same mark. One that does
// is a copy, since the printout it came from keeps its own.
func (renames renaming) marks(marks []Mark) []Mark {
	out := make([]Mark, len(marks))
	for index, mark := range marks {
		out[index] = renames.mark(mark)
	}
	return out
}

func (renames renaming) mark(mark Mark) Mark {
	switch typed := mark.(type) {
	case *Text:
		if name, moved := renames.fonts[typed.Font]; moved {
			copied := *typed
			copied.Font = name
			return &copied
		}
	case *Image:
		if name, moved := renames.data[typed.Data]; moved {
			copied := *typed
			copied.Data = name
			return &copied
		}
	case *Outline:
		if name, moved := renames.outlines[typed.Name]; moved {
			copied := *typed
			copied.Name = name
			return &copied
		}
	case *Xref:
		copied := *typed
		if typed.Type == "outline" {
			if name, moved := renames.outlines[typed.Target]; moved {
				copied.Target = name
			}
		}
		copied.Marks = renames.marks(typed.Marks)
		return &copied
	}
	return mark
}

// warning returns a warning that names its font by the font's new name.
//
// Only a glyph warning names an entry of the table. A font warning
// names the template's font node, which no join renames.
func (renames renaming) warning(warning Warning) Warning {
	if warning.Kind != WarnGlyph {
		return warning
	}
	for old, name := range renames.fonts {
		if rest, found := strings.CutPrefix(
			warning.Message, glyphOpening(old)); found {
			warning.Message = glyphOpening(name) + rest
			return warning
		}
	}
	return warning
}

// MissingGlyph is the message of a glyph warning: a font of the table,
// by its name there, has no glyph for a character.
//
// The wording is here because Join has to find the font's name in it.
func MissingGlyph(font string, char rune) string {
	return fmt.Sprintf("%s%q, so an empty box is drawn in its place",
		glyphOpening(font), char)
}

// glyphOpening is how a glyph warning about a font begins.
func glyphOpening(font string) string {
	return fmt.Sprintf("the font %q has no glyph for ", font)
}

// Package fontres implements the font resolution chain, metrics,
// and word wrap of doc/template.md#font-resolution.
package fontres

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
)

// Request is one `font` node: what the template asked for.
type Request struct {
	Name string
	// Node is the font node's path, for a warning to name.
	Node      string
	Typeface  string
	File      string
	Data      string
	Size      int
	Bold      bool
	Italic    bool
	Underline bool
}

// Resolver resolves font requests, caching what it finds.
type Resolver struct {
	// Strict stops resolution after an explicit file or data blob
	// and fails with the unresolved typeface named.
	Strict bool
	// BaseDir resolves a relative `font file=`.
	BaseDir string
	// Blob returns a named data blob's bytes, or why there are none.
	Blob func(name string) ([]byte, error)
	// Dirs overrides the machine's font directories. Empty means
	// the platform's own, which is what a build uses; a test points it
	// at a fixture directory so that the chain can be exercised without
	// depending on what is installed.
	Dirs []string

	// Diagnostics describe the machine rather than the document --
	// a font file that could not be used, or two faces claiming one key.
	// They are surfaced by validation and by the library's hook,
	// and never enter a printout's warning list.
	Diagnostics []string
	// Warnings describe the document: a typeface that reached the substitute,
	// or a candidate substitute that is not in fact monospaced.
	Warnings []Warning
	// Machine is the fonts that no template names a file of.
	// NewResolver makes one, and a build puts in its place
	// the one that all its resolvers share.
	Machine *Machine

	cache map[string]*Face
}

type faceKey struct {
	family string // lower case
	bold   bool
	italic bool
}

// NewResolver builds a resolver.
func NewResolver(baseDir string, strict bool) *Resolver {
	return &Resolver{BaseDir: baseDir, Strict: strict,
		Machine: NewMachine(), cache: map[string]*Face{}}
}

// aliases maps a family the machine may not have to one it probably does.
//
// The table is consulted after the host has been searched, never before: an
// alias is what to try when the machine has no family of that name, and a
// machine that has one must win. Helvetica, Times and Courier are all real
// families on macOS.
var aliases = map[string][]string{
	"helvetica":       {"Arial", "Liberation Sans", "Nimbus Sans"},
	"helvetica neue":  {"Arial", "Liberation Sans"},
	"arial":           {"Helvetica", "Liberation Sans", "Nimbus Sans"},
	"times":           {"Times New Roman", "Liberation Serif", "Nimbus Roman"},
	"times new roman": {"Times", "Liberation Serif", "Nimbus Roman"},
	"courier":         {"Courier New", "Liberation Mono", "Nimbus Mono PS"},
	"courier new":     {"Courier", "Liberation Mono", "Nimbus Mono PS"},
	"symbol":          {"Symbol", "OpenSymbol"},
	"zapfdingbats":    {"Zapf Dingbats", "Dingbats"},
	"palatino":        {"Palatino Linotype", "URW Palladio L"},
	"bookman":         {"Bookman Old Style", "URW Bookman L"},
	"avantgarde":      {"Century Gothic", "URW Gothic L"},
	"newcentury":      {"Century Schoolbook L", "New Century Schoolbook"},
	"sans-serif":      {"Arial", "Helvetica", "DejaVu Sans", "Liberation Sans"},
	"serif":           {"Times New Roman", "Times", "DejaVu Serif", "Liberation Serif"},
	"monospace":       {"Courier New", "Consolas", "DejaVu Sans Mono", "Liberation Mono"},
}

// Resolve produces a measurable face for a request.
func (resolver *Resolver) Resolve(req Request) (*Face, error) {
	key := fmt.Sprintf("%s|%s|%s|%s|%d|%t|%t|%t",
		req.Name, req.Typeface, req.File, req.Data,
		req.Size, req.Bold, req.Italic, req.Underline)
	if face, ok := resolver.cache[key]; ok {
		return face, nil
	}
	face, err := resolver.resolve(req)
	if err != nil {
		return nil, err
	}
	face.Name, face.Size = req.Name, req.Size
	face.Bold, face.Italic, face.Underline = req.Bold, req.Italic, req.Underline
	resolver.cache[key] = face
	return face, nil
}

func (resolver *Resolver) resolve(req Request) (*Face, error) {
	// Step 1: an explicit file or data blob. Resolution ends there, and
	// failure is an error rather than a fall-through.
	if req.Data != "" {
		if resolver.Blob == nil {
			return nil, fmt.Errorf("font %q: no data blobs are available", req.Name)
		}
		raw, err := resolver.Blob(req.Data)
		if err != nil {
			return nil, fmt.Errorf("font %q: %w", req.Name, err)
		}
		info, err := opened.pick(fontSource{blob: true, name: req.Data},
			raw, Style{Bold: req.Bold, Italic: req.Italic})
		if err != nil {
			return nil, fmt.Errorf("font %q: data blob %q: %w", req.Name, req.Data, err)
		}
		resolver.checkDeclaredStyle(req, info.Style, fmt.Sprintf("data blob %q", req.Data))
		face := newFace(info)
		face.ResolvedData, face.ResolvedFace, face.ResolvedBy =
			req.Data, info.Family, ByExplicit
		return face, nil
	}
	if req.File != "" {
		path := req.File
		if !filepath.IsAbs(path) {
			path = filepath.Join(resolver.BaseDir, path)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("font %q: %w", req.Name, err)
		}
		info, err := opened.pick(fontSource{name: path},
			raw, Style{Bold: req.Bold, Italic: req.Italic})
		if err != nil {
			return nil, fmt.Errorf("font %q: %s: %w", req.Name, path, err)
		}
		resolver.checkDeclaredStyle(req, info.Style, filepath.ToSlash(path))
		face := newFace(info)
		face.ResolvedFile, face.ResolvedFace, face.ResolvedBy =
			filepath.ToSlash(path), info.Family, ByExplicit
		return face, nil
	}

	if resolver.Strict {
		return nil, fmt.Errorf(
			"font %q: strict mode admits only a font the template names by file or data, and this one asks for typeface %q",
			req.Name, req.Typeface)
	}

	// Step 2: the faces the program registered for the family, or else the
	// machine's own, matched by family here rather than by a platform matcher
	// that answers every query. Step 3: the family-alias table,
	// each alias then looked for in the same way.
	style := Style{Bold: req.Bold, Italic: req.Italic}
	step := ByHost
	for _, family := range append(
		[]string{req.Typeface}, aliases[strings.ToLower(req.Typeface)]...) {
		found, err := resolver.lookup(family, style)
		if err != nil {
			return nil, fmt.Errorf("font %q: %w", req.Name, err)
		}
		if found != nil {
			face := newFace(found.info)
			face.Requested = req.Typeface
			face.ResolvedFile, face.ResolvedFace, face.ResolvedBy =
				filepath.ToSlash(found.file), found.info.Family, step
			return face, nil
		}
		step = ByAlias
	}

	// Step 4: the last resort.
	face, err := resolver.substitute()
	if err != nil {
		return nil, fmt.Errorf("font %q: typeface %q: %w", req.Name, req.Typeface, err)
	}
	face.Requested = req.Typeface
	resolver.Warnings = append(resolver.Warnings, Warning{
		Node: req.Node,
		Message: fmt.Sprintf(
			"typeface %q was not found; text is set in the substitute face %q and may overflow or overlap",
			req.Typeface, face.ResolvedFace),
	})
	return face, nil
}

// checkDeclaredStyle warns when a font named by file or data declares
// a style the face itself does not carry.
//
// The flags select nothing on this path -- the named file is the face --
// so a mismatch changes no measurement. It is still worth reporting,
// because the declaration is what reaches the printout's font entry,
// and a reader takes that entry as a description of the face.
//
// Only the declared-but-absent direction warns. A bold file named without
// bold=#true is ordinary: the flag is redundant there, and saying nothing
// is not a claim. Declaring a style the face lacks is a claim, and a false one.
func (resolver *Resolver) checkDeclaredStyle(req Request, actual Style, source string) {
	var wrong []string
	if req.Bold && !actual.Bold {
		wrong = append(wrong, "bold")
	}
	if req.Italic && !actual.Italic {
		wrong = append(wrong, "italic")
	}
	if len(wrong) == 0 {
		return
	}
	resolver.Warnings = append(resolver.Warnings, Warning{
		Node: req.Node,
		Message: fmt.Sprintf(
			"font %q declares %s, and the face taken from %s is not; no weight or slant is synthesized, and the printout records the declaration as it stands",
			req.Name, strings.Join(wrong, " and "), source),
	})
}

// foundFace is a face that a lookup answers with, and the file it is in.
type foundFace struct {
	info *FaceInfo
	file string
}

// lookup finds a face of a family, or returns nil where there is none.
//
// A family that the program registered faces for is looked up among those,
// and the host is not consulted for it.
//
// No rule here recovers a weight the format cannot express: bold is a boolean,
// so a family offering Semibold, Bold and Black is matched on the bit.
func (resolver *Resolver) lookup(
	family string,
	style Style,
) (*foundFace, error) {
	if resolver.Machine.registry.holds(strings.ToLower(family)) {
		return resolver.Machine.registry.open(family, style)
	}
	return resolver.lookupHost(family, style), nil
}

// lookupHost matches a family against the machine's table,
// case-insensitively. The answer is the first face that opens.
//
// The table lists only faces that opened, but it may be from
// before this build. So a listed face can turn out to be gone,
// or to be another, where its file changed and the platform
// did not show it. The files are then read again, once in a build.
func (resolver *Resolver) lookupHost(family string, style Style) *foundFace {
	table := resolver.scan()
	machine := resolver.Machine
	for _, key := range relaxations(family, style) {
		face, listed := table.faces[key]
		if !listed {
			continue
		}
		info, err := face.open(key)
		if err == nil {
			return &foundFace{info, face.file}
		}
		if !machine.rescanned {
			machine.rescanned = true
			resolver.adopt(hosts.rescan(resolver.Dirs, table))
			return resolver.lookupHost(family, style)
		}
		resolver.note(fmt.Sprintf("warning: %v", err))
	}
	return nil
}

// relaxations lists what a lookup tries, in order:
// the declared style, and then a style with less in it.
//
// A family that has no italic or no bold face still answers
// with its regular one rather than reporting a miss.
func relaxations(family string, style Style) []faceKey {
	name := strings.ToLower(family)
	keys := []faceKey{{name, style.Bold, style.Italic}}
	for _, key := range []faceKey{
		{name, style.Bold, false},
		{name, false, style.Italic},
		{name, false, false},
	} {
		if !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	return keys
}

// scan returns the table of the machine's fonts,
// which the resolvers of one build look at once between them.
func (resolver *Resolver) scan() *hostTable {
	if resolver.Machine.table == nil {
		resolver.adopt(hosts.table(resolver.Dirs))
	}
	return resolver.Machine.table
}

// adopt makes a table the one this build reads,
// and takes on what it says of the machine.
func (resolver *Resolver) adopt(table *hostTable) {
	resolver.Machine.table = table
	for _, diagnostic := range table.diagnostics {
		resolver.note(diagnostic)
	}
}

// note adds a diagnostic that no resolver of the build has yet.
func (resolver *Resolver) note(diagnostic string) {
	if !resolver.Machine.reported[diagnostic] {
		resolver.Machine.reported[diagnostic] = true
		resolver.Diagnostics = append(resolver.Diagnostics, diagnostic)
	}
}

func (key faceKey) describe() string {
	style := "regular"
	switch {
	case key.bold && key.italic:
		style = "bold italic"
	case key.bold:
		style = "bold"
	case key.italic:
		style = "italic"
	}
	return fmt.Sprintf("%s %s", key.family, style)
}

// substituteCandidates lists the last-resort faces per platform, in order.
func substituteCandidates() []substituteCandidate {
	switch runtime.GOOS {
	case "windows":
		return []substituteCandidate{{file: "cour.ttf"}, {file: "consola.ttf"}}
	case "darwin":
		return []substituteCandidate{
			{path: "/System/Library/Fonts/Monaco.ttf"},
			{path: "/System/Library/Fonts/Menlo.ttc"},
			{path: "/System/Library/Fonts/Supplemental/Courier New.ttf"},
		}
	default:
		return []substituteCandidate{
			{generic: "monospace"},
			{file: "DejaVuSansMono.ttf"},
			{file: "LiberationMono-Regular.ttf"},
			{file: "NotoSansMono-Regular.ttf"},
		}
	}
}

type substituteCandidate struct {
	// file is looked for in the enumerated directories.
	file string
	// path is an absolute location.
	path string
	// generic is a query to the platform for a generic family.
	generic string
}

// substitute finds the last-resort face.
//
// Every candidate is monospaced, and the engine verifies it:
// the bound on how much narrower the substitute can be than what
// it stands in for is the only reason this step prefers one face
// to another, and a uniform advance is what the bound rests on.
// The check warns rather than fails -- the substitute path is
// already the one where output is not to be trusted.
func (resolver *Resolver) substitute() (*Face, error) {
	var tried []string
	for _, candidate := range substituteCandidates() {
		var paths []string
		switch {
		case candidate.path != "":
			paths = []string{candidate.path}
			tried = append(tried, candidate.path)
		case candidate.file != "":
			for _, dir := range resolver.searchDirs() {
				paths = append(paths, filepath.Join(dir, candidate.file))
			}
			tried = append(tried, candidate.file)
		case candidate.generic != "":
			paths = genericFamilyFiles(candidate.generic)
			tried = append(tried, "the platform's "+candidate.generic)
		}
		for _, path := range paths {
			raw, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			info, err := opened.pick(fontSource{name: path}, raw, Style{})
			if err != nil {
				continue
			}
			face := newFace(info)
			face.ResolvedFile, face.ResolvedFace, face.ResolvedBy =
				filepath.ToSlash(path), info.Family, BySubstitute
			resolver.checkMonospaced(face)
			return face, nil
		}
	}
	return nil, fmt.Errorf("no substitute face was found; tried %s", strings.Join(tried, ", "))
}

// checkMonospaced verifies the property the substitute is chosen for.
//
// The range is part of the rule rather than a shortcut: over a full cmap
// two of the three recommended candidates fail a naive check, and each
// for a different reason. Over Latin-1, spacing glyphs only, every one
// of them is uniform to the last unit, and a proportional face is caught
// immediately.
func (resolver *Resolver) checkMonospaced(face *Face) {
	var width float64
	var have bool
	for ch := rune(0x20); ch <= 0xFF; ch++ {
		adv, ok := face.AdvanceUnits(ch)
		if !ok || adv == 0 {
			// A combining mark correctly has no advance, so zero-advance
			// glyphs are not compared.
			continue
		}
		if !have {
			width, have = adv, true
			continue
		}
		if adv != width {
			resolver.Warnings = append(resolver.Warnings, Warning{
				Message: fmt.Sprintf(
					"the substitute face %q is not monospaced over Latin-1 (%g against %g units), so text set in it may overlap rather than overflow visibly",
					face.ResolvedFace, adv, width),
			})
			return
		}
	}
}

// searchDirs is the directory list in force: an override if one was given,
// the platform's own otherwise.
func (resolver *Resolver) searchDirs() []string {
	if len(resolver.Dirs) > 0 {
		return resolver.Dirs
	}
	return fontDirs()
}

// HostFamilies lists the families the machine offers, for diagnostics.
func (resolver *Resolver) HostFamilies() []string {
	seen := map[string]bool{}
	var out []string
	for key := range resolver.scan().faces {
		if !seen[key.family] {
			seen[key.family] = true
			out = append(out, key.family)
		}
	}
	sort.Strings(out)
	return out
}

// Warning is a diagnostic about the document rather than the machine.
//
// Node is the font node it is about, as a printout warning names one;
// a warning about the substitute face itself has none, since it describes
// what the machine offered rather than what a template asked for.
type Warning struct {
	Node    string
	Message string
}

// String is the message, so that a report listing warnings reads them
// without knowing where each came from.
func (warning Warning) String() string { return warning.Message }

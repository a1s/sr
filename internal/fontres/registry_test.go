package fontres

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fixture is the absolute path of a font of this repository.
func fixture(test *testing.T, name string) string {
	test.Helper()
	path, err := filepath.Abs(filepath.Join(fontDir, name))
	if err != nil {
		test.Fatal(err)
	}
	return path
}

// placed writes a font file in a directory of its own.
func placed(test *testing.T, name string, raw []byte) string {
	test.Helper()
	path := filepath.Join(test.TempDir(), name)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		test.Fatal(err)
	}
	return path
}

// register registers a file, and drops every registration after the test.
func register(test *testing.T, typeface, path string) {
	test.Helper()
	test.Cleanup(ForgetTypefaces)
	if err := RegisterTypeface(typeface, path); err != nil {
		test.Fatal(err)
	}
}

// named resolves a typeface, and returns the face.
func named(
	test *testing.T,
	resolver *Resolver,
	typeface string,
	style Style,
) *Face {
	test.Helper()
	face, err := resolver.Resolve(Request{Name: "body", Typeface: typeface,
		Size: 9, Bold: style.Bold, Italic: style.Italic})
	if err != nil {
		test.Fatal(err)
	}
	return face
}

// from checks the step that found a face, and the file that it is in.
func from(test *testing.T, face *Face, step ResolvedBy, path string) {
	test.Helper()
	if face.ResolvedBy != step || face.ResolvedFile != filepath.ToSlash(path) {
		test.Errorf("resolved by %s to %s, want by %s to %s",
			face.ResolvedBy, face.ResolvedFile, step, filepath.ToSlash(path))
	}
}

// renamed is a font whose family is `Ox` in place of `Go`.
func renamed(test *testing.T, raw []byte) []byte {
	test.Helper()
	out := bytes.Clone(raw)
	renameAt(test, out, 0)
	return out
}

// renameAt changes `Go` to `Ox` in the names of the face at an offset.
// In a collection, the offset of a table counts from the start of the file.
func renameAt(test *testing.T, raw []byte, base int) {
	test.Helper()
	start, length := tableRange(test, raw[base:], "name")
	names := raw[start : start+length]
	copy(names, bytes.ReplaceAll(names, []byte("Go"), []byte("Ox")))
	copy(names, bytes.ReplaceAll(names,
		[]byte("\x00G\x00o"), []byte("\x00O\x00x")))
}

func TestARegisteredTypefaceResolvesWithoutTheHost(test *testing.T) {
	regular, bold := fixture(test, "Go-Regular.ttf"), fixture(test, "Go-Bold.ttf")
	register(test, "Corporate Sans", regular)
	register(test, "Corporate Sans", bold)
	resolver := NewResolver("", false)
	face := named(test, resolver, "CORPORATE sans", Style{})
	from(test, face, ByHost, regular)
	if face.Requested != "CORPORATE sans" || face.ResolvedFace != "Go" {
		test.Errorf("requested %q, resolved %q", face.Requested, face.ResolvedFace)
	}
	from(test, named(test, resolver, "Corporate Sans", Style{Bold: true}),
		ByHost, bold)
	if resolver.Machine.table != nil || len(resolver.Diagnostics) != 0 {
		test.Error("the lookup asked for the host's fonts")
	}
}

// The host has a bold Go, and the program registered the regular one alone.
// The faces it registered are the whole family.
func TestARegisteredFamilyIsNotCompletedFromTheHost(test *testing.T) {
	elsewhere := placed(test, "Go-Regular.ttf", mustReadFont(test))
	register(test, "Go", elsewhere)
	from(test, named(test, fixtureResolver(), "Go", Style{Bold: true}),
		ByHost, elsewhere)

	// Registered in bold alone, it has nothing that a regular node
	// relaxes to, and the host's regular face is not taken.
	ForgetTypefaces()
	register(test, "Go", fixture(test, "Go-Bold.ttf"))
	found, err := fixtureResolver().lookup("Go", Style{})
	if found != nil || err != nil {
		test.Errorf("the lookup found %v, %v", found, err)
	}
}

func TestARegisteredAliasResolvesAtTheAliasStep(test *testing.T) {
	regular := fixture(test, "Go-Regular.ttf")
	register(test, "Arial", regular)
	face := named(test, fixtureResolver(), "Helvetica", Style{})
	from(test, face, ByAlias, regular)
	if face.Requested != "Helvetica" {
		test.Errorf("requested = %q", face.Requested)
	}
}

// A program that registered an alias has said nothing about the typeface,
// and a machine that has the typeface must win.
func TestTheHostIsAskedBeforeARegisteredAlias(test *testing.T) {
	aliases["go"] = []string{"Body"}
	test.Cleanup(func() { delete(aliases, "go") })
	register(test, "Body", fixture(test, "Go-Bold.ttf"))
	from(test, named(test, fixtureResolver(), "Go", Style{}),
		ByHost, filepath.Join(fontDir, "Go-Regular.ttf"))
}

func TestALaterRegistrationOfAStyleReplacesTheEarlier(test *testing.T) {
	again := placed(test, "Again.ttf", mustReadFont(test))
	register(test, "Body", fixture(test, "Go-Regular.ttf"))
	register(test, "Body", fixture(test, "Go-Bold.ttf"))
	register(test, "Body", again)
	resolver := NewResolver("", false)
	from(test, named(test, resolver, "Body", Style{}), ByHost, again)
	from(test, named(test, resolver, "Body", Style{Bold: true}),
		ByHost, fixture(test, "Go-Bold.ttf"))
}

func TestARelativePathIsTakenFromWhereItWasRegistered(test *testing.T) {
	regular := fixture(test, "Go-Regular.ttf")
	test.Chdir(filepath.Dir(regular))
	register(test, "Body", "Go-Regular.ttf")
	test.Chdir(test.TempDir())
	from(test, named(test, NewResolver("", false), "Body", Style{}),
		ByHost, regular)
}

func TestHowACollectionIsRegistered(test *testing.T) {
	styles := placed(test, "Go.ttc",
		buildCollection(test, "Go-Regular.ttf", "Go-Bold.ttf"))
	register(test, "Go", styles)
	resolver := NewResolver("", false)
	if face := named(test, resolver, "Go", Style{}); face.FaceIndex() != 0 {
		test.Errorf("the regular face is face %d", face.FaceIndex())
	}
	face := named(test, resolver, "Go", Style{Bold: true})
	if face.FaceIndex() != 1 {
		test.Errorf("the bold face is face %d", face.FaceIndex())
	}

	// Of two families in one file, the one that is named is registered,
	// and the first face where none is.
	raw := buildCollection(test, "Go-Regular.ttf", "Go-Regular.ttf")
	renameAt(test, raw, int(binary.BigEndian.Uint32(raw[16:])))
	families := placed(test, "Two.ttc", raw)
	register(test, "ox", families)
	register(test, "Body", families)
	resolver = NewResolver("", false)
	face = named(test, resolver, "Ox", Style{})
	if face.FaceIndex() != 1 || face.ResolvedFace != "Ox" {
		test.Errorf("Ox is face %d, %s", face.FaceIndex(), face.ResolvedFace)
	}
	face = named(test, resolver, "Body", Style{})
	if face.FaceIndex() != 0 || face.ResolvedFace != "Go" {
		test.Errorf("Body is face %d, %s", face.FaceIndex(), face.ResolvedFace)
	}
}

func TestAFileThatWillNotServeIsRefusedWhenRegistered(test *testing.T) {
	test.Cleanup(ForgetTypefaces)
	damaged := buildCollection(test, "Go-Regular.ttf", "Go-Bold.ttf")
	shortenedIn(test, damaged, 1, "hmtx")
	cases := []struct{ name, typeface, path, want string }{
		{"no name", "", fixture(test, "Go-Regular.ttf"), "under a name"},
		{"not a font", "Body", placed(test, "notes.ttf", []byte("not a font")),
			"notes.ttf: not an sfnt font"},
		{"not there", "Body", filepath.Join(test.TempDir(), "absent.ttf"),
			"absent.ttf"},
		{"no character map", "Body", placed(test, "Unmapped.ttf",
			retagged(test, mustReadFont(test), "cmap", "xmap")),
			"no cmap table"},
		{"no faces", "Body", placed(test, "Empty.ttc",
			[]byte("ttcf\x00\x01\x00\x00\x00\x00\x00\x00")), "Empty.ttc: "},
		{"one face of two", "Body", placed(test, "Half.ttc", damaged),
			"Half.ttc: face 1: "},
	}
	for _, tt := range cases {
		err := RegisterTypeface(tt.typeface, tt.path)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			test.Errorf("%s: error = %v, want %q in it", tt.name, err, tt.want)
		}
	}
	if len(registered()) != 0 {
		test.Errorf("a refused file left %v", registered())
	}
}

// The host has Go too, and is not asked. The program named this file,
// and another face is not what it or the template asked for.
func TestARegisteredFaceThatWillNotOpenNowIsAnError(test *testing.T) {
	path := placed(test, "Go-Regular.ttf", mustReadFont(test))
	register(test, "Go", path)
	if err := os.Remove(path); err != nil {
		test.Fatal(err)
	}
	_, err := fixtureResolver().Resolve(
		Request{Name: "body", Typeface: "Go", Size: 9})
	if err == nil ||
		!strings.Contains(err.Error(), `typeface "Go" is registered to `+path) {
		test.Errorf("error = %v", err)
	}
}

func TestStrictModeStillRefusesARegisteredTypeface(test *testing.T) {
	register(test, "Body", fixture(test, "Go-Regular.ttf"))
	_, err := NewResolver("", true).Resolve(
		Request{Name: "body", Typeface: "Body", Size: 9})
	if err == nil || !strings.Contains(err.Error(), "strict mode") {
		test.Errorf("error = %v", err)
	}
}

func TestABuildReadsTheRegistrationsMadeBeforeItBegan(test *testing.T) {
	before := NewMachine()
	register(test, "Body", fixture(test, "Go-Regular.ttf"))
	during := NewMachine()
	ForgetTypefaces()
	if before.registry.holds("body") || !during.registry.holds("body") ||
		NewMachine().registry.holds("body") {
		test.Error("a build sees a registration made after it began, " +
			"or loses one made before")
	}
}

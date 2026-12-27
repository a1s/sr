package fontres

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// The tests here ask what a program that builds many reports asks:
// what does the next build read again? Two builds that use
// one parsed font, or one table, hold the same pointer.

// -- the host table ---------------------------------------------------------

// hostOf returns the table that a new build reads from a directory.
func hostOf(dir string) *hostTable { return hosts.table([]string{dir}) }

// write puts a file in a directory, with a time of its own,
// so that a rewrite shows whatever the platform's clock is.
func write(test *testing.T, path string, raw []byte, when time.Time) {
	test.Helper()
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		test.Fatal(err)
	}
	if err := os.Chtimes(path, when, when); err != nil {
		test.Fatal(err)
	}
}

func TestTheHostTableIsKeptWhileNothingChanges(test *testing.T) {
	stamp := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	dir := test.TempDir()
	path := filepath.Join(dir, "Go-Regular.ttf")
	write(test, path, mustReadFont(test), stamp)
	body := faceKey{family: "go"}

	first := hostOf(dir)
	if hostOf(dir) != first {
		test.Fatal("a second build read the fonts again")
	}
	changes := []struct {
		name   string
		change func()
		family string
		holds  bool
	}{
		{"a font installed", func() {
			write(test, filepath.Join(dir, "Ox.ttf"),
				renamed(test, mustReadFont(test)), stamp)
		}, "ox", true},
		{"a font installed in a new directory", func() {
			if err := os.Mkdir(filepath.Join(dir, "more"), 0o700); err != nil {
				test.Fatal(err)
			}
			write(test, filepath.Join(dir, "more", "Bold.ttf"),
				readFixture(test, "Go-Bold.ttf"), stamp)
		}, "go", true},
		{"a font removed", func() {
			if err := os.Remove(filepath.Join(dir, "Ox.ttf")); err != nil {
				test.Fatal(err)
			}
		}, "ox", false},
		{"a font rewritten", func() {
			write(test, path, renamed(test, mustReadFont(test)),
				stamp.Add(time.Second))
		}, "ox", true},
		{"a font renamed", func() {
			if err := os.Rename(path, filepath.Join(dir, "Other.ttf")); err != nil {
				test.Fatal(err)
			}
		}, "ox", true},
	}
	last := first
	for _, tt := range changes {
		tt.change()
		table := hostOf(dir)
		if table == last {
			test.Errorf("%s: the table is the one before it", tt.name)
		}
		if _, holds := table.faces[faceKey{family: tt.family}]; holds != tt.holds {
			test.Errorf("%s: the table holds %s: %v", tt.name, tt.family, holds)
		}
		if hostOf(dir) != table {
			test.Errorf("%s: the new table is not kept", tt.name)
		}
		last = table
	}
	if _, holds := first.faces[body]; !holds || len(first.faces) != 1 {
		test.Error("a table that a build holds has changed")
	}
}

func TestForgettingTheHostTableReadsItAgain(test *testing.T) {
	first := hostOf(fontDir)
	ForgetHostFonts()
	if hostOf(fontDir) == first {
		test.Error("the table was kept")
	}
}

// A scan that was in progress when the caller asked to forget
// may have read a file before the caller changed it.
func TestAScanThatForgettingInterruptsIsNotKept(test *testing.T) {
	var keeper hostKeeper
	stamp := stampOf([]string{fontDir})
	keeper.scan(stamp)
	if keeper.current(stamp) == nil {
		test.Fatal("a scan is not kept")
	}
	forgotten := keeper.forgotten
	keeper.kept = nil
	keeper.forgotten++
	keeper.keep(&hostTable{stamp: stamp}, forgotten)
	if keeper.current(stamp) != nil {
		test.Error("the interrupted scan is kept")
	}
}

// What the platform records of a file need not change when what kept it
// from being read goes away.
func TestAFileThatCouldNotBeReadIsTriedAgain(test *testing.T) {
	var keeper hostKeeper
	dir := test.TempDir()
	path := filepath.Join(dir, "Go-Regular.ttf")
	write(test, path, mustReadFont(test), time.Now())
	stamp := stampOf([]string{dir})

	locked := &hostTable{stamp: stamp, unread: []string{path}}
	keeper.kept = locked
	if keeper.current(stamp) != nil {
		test.Error("the table is used though its file can be read now")
	}
	locked.unread = []string{filepath.Join(dir, "absent.ttf")}
	if keeper.current(stamp) != locked {
		test.Error("the table is not used though its file still cannot be read")
	}
}

func TestBuildsThatBeginTogetherScanOnce(test *testing.T) {
	ForgetHostFonts()
	const builds = 8
	tables := make([]*hostTable, builds)
	var wait sync.WaitGroup
	for index := range builds {
		wait.Go(func() { tables[index] = hostOf(fontDir) })
	}
	wait.Wait()
	for _, table := range tables {
		if table != tables[0] {
			test.Fatal("two builds have two tables")
		}
	}
}

// A file can change and the platform not show it. The face that
// a lookup opens then is not the one listed, and the files are read again.
func TestAListedFaceThatIsAnotherNowIsLookedForAgain(test *testing.T) {
	dir := test.TempDir()
	path := filepath.Join(dir, "Go-Regular.ttf")
	stamp := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	write(test, path, mustReadFont(test), stamp)
	resolver := NewResolver("", false)
	resolver.Dirs = []string{dir}
	before := resolver.scan()

	write(test, path, renamed(test, mustReadFont(test)), stamp)
	copied := filepath.Join(dir, "Zz.ttf")
	write(test, copied, mustReadFont(test), stamp)
	from(test, named(test, resolver, "Go", Style{}), ByHost, copied)
	if resolver.Machine.table == before {
		test.Error("the build still holds the wrong table")
	}

	// The build looks once more, and no further: this one goes missing
	// after that, and the lookup is a miss that a diagnostic tells of.
	if err := os.Remove(copied); err != nil {
		test.Fatal(err)
	}
	if found := resolver.lookupHost("Go", Style{Bold: true}); found != nil {
		test.Errorf("the lookup found %v", found)
	}
	if said := about(resolver, "Zz.ttf"); len(said) != 1 {
		test.Errorf("diagnostics = %q, want one", said)
	}
}

// The templates of one document look at the host once between them,
// and what it says of the machine is reported once.
func TestTheResolversOfOneBuildShareTheHost(test *testing.T) {
	one, two := fixtureResolver(), fixtureResolver()
	two.Machine = one.Machine
	first, second := one.scan(), two.scan()
	if first != second {
		test.Error("the resolvers read two tables")
	}
	if len(one.Diagnostics) == 0 || len(two.Diagnostics) != 0 {
		test.Errorf("the resolvers say %q and %q", one.Diagnostics, two.Diagnostics)
	}
	// The next build is told as well, though it reads nothing again.
	next := fixtureResolver()
	next.scan()
	if len(next.Diagnostics) != len(one.Diagnostics) {
		test.Errorf("the next build says %q", next.Diagnostics)
	}
}

// -- opened faces -----------------------------------------------------------

// fontOf resolves a font node as a new build does.
func fontOf(test *testing.T, req Request) *Face {
	test.Helper()
	req.Name = "body"
	if req.Size == 0 {
		req.Size = 9
	}
	face, err := NewResolver("", true).Resolve(req)
	if err != nil {
		test.Fatal(err)
	}
	return face
}

func TestASecondBuildOpensNoFace(test *testing.T) {
	test.Cleanup(ForgetOpenedFaces)
	path := fixture(test, "Go-Regular.ttf")
	first := fontOf(test, Request{File: path})
	second := fontOf(test, Request{File: path, Size: 14})
	if first.font != second.font {
		test.Error("the second build opened the face again")
	}
	if first.face == second.face {
		test.Error("two builds measure with one face, which is not safe")
	}
	if first.Width("abc") == second.Width("abc") {
		test.Error("the size is part of what is kept")
	}

	register(test, "Body", path)
	for _, resolver := range []*Resolver{
		fixtureResolver(), NewResolver("", false)} {
		typeface := "Go"
		if len(resolver.Dirs) == 0 {
			typeface = "Body"
		}
		one := named(test, resolver, typeface, Style{})
		again := NewResolver("", false)
		again.Dirs = resolver.Dirs
		if named(test, again, typeface, Style{}).font != one.font {
			test.Errorf("a second build opened %s again", typeface)
		}
	}

	ForgetOpenedFaces()
	if fontOf(test, Request{File: path}).font == first.font {
		test.Error("a forgotten face was used")
	}
}

// The bytes are read by every build, so even a change that the platform
// does not show is seen.
func TestAKeptFaceIsUsedForTheSameBytesOnly(test *testing.T) {
	test.Cleanup(ForgetOpenedFaces)
	stamp := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	path := filepath.Join(test.TempDir(), "Body.ttf")
	write(test, path, mustReadFont(test), stamp)
	first := fontOf(test, Request{File: path})
	write(test, path, renamed(test, mustReadFont(test)), stamp)
	if face := fontOf(test, Request{File: path}); face.ResolvedFace != "Ox" {
		test.Errorf("the rewritten file is still %s", face.ResolvedFace)
	}
	write(test, path, mustReadFont(test), stamp)
	if fontOf(test, Request{File: path}).font != first.font {
		test.Error("the face of the first bytes was not kept beside the other")
	}
	if err := os.Remove(path); err != nil {
		test.Fatal(err)
	}
	if _, err := NewResolver("", true).Resolve(
		Request{Name: "body", File: path, Size: 9}); err == nil {
		test.Error("a file that is gone resolved from a kept face")
	}
}

func TestSourcesOfOneNameAreKeptApart(test *testing.T) {
	test.Cleanup(ForgetOpenedFaces)
	ForgetOpenedFaces()
	raw := mustReadFont(test)
	other := renamed(test, raw)
	file, blob := fontSource{name: "body"}, fontSource{blob: true, name: "body"}
	fonts := map[*FaceInfo]bool{}
	for range 2 {
		for _, given := range []struct {
			source fontSource
			raw    []byte
		}{{file, raw}, {blob, raw}, {blob, other}, {fontSource{name: "Body"}, raw}} {
			info, err := opened.pick(given.source, given.raw, Style{})
			if err != nil {
				test.Fatal(err)
			}
			fonts[info] = true
		}
	}
	if len(fonts) != 4 {
		test.Errorf("four sources gave %d faces over two builds", len(fonts))
	}
}

// Choosing a face by style looks at each face in turn.
// Only the one that was chosen is kept.
func TestACollectionKeepsOnlyTheFaceChosen(test *testing.T) {
	test.Cleanup(ForgetOpenedFaces)
	ForgetOpenedFaces()
	raw := buildCollection(test, "Go-Regular.ttf", "Go-Bold.ttf")
	source := fontSource{name: "Go.ttc"}
	bold, err := opened.pick(source, raw, Style{Bold: true})
	if err != nil {
		test.Fatal(err)
	}
	if faces := opened.files[0].faces; len(faces) != 1 || faces[1] != bold {
		test.Errorf("kept %v", faces)
	}
	byIndex, err := opened.at(source, raw, 1)
	if err != nil || byIndex != bold {
		test.Errorf("the face by its index is %v, %v", byIndex, err)
	}
	// None is bold italic, so the first face answers, and is kept as that.
	slanted := Style{Bold: true, Italic: true}
	first, err := opened.pick(source, raw, slanted)
	if err != nil || first.Index != 0 {
		test.Fatalf("picked %v, %v", first, err)
	}
	if again, _ := opened.pick(source, raw, slanted); again != first {
		test.Error("the face that no style matched was opened again")
	}
}

func TestAFaceThatDoesNotOpenIsNotKept(test *testing.T) {
	test.Cleanup(ForgetOpenedFaces)
	ForgetOpenedFaces()
	raw := shortened(test, mustReadFont(test), "hmtx")
	if _, err := opened.pick(fontSource{name: "bad"}, raw, Style{}); err == nil {
		test.Fatal("the damaged face opened")
	}
	if len(opened.files) != 0 {
		test.Errorf("kept %d files", len(opened.files))
	}
}

func TestWhatIsKeptIsBounded(test *testing.T) {
	info := &FaceInfo{}
	source := func(name string) fontSource { return fontSource{name: name} }
	kept := func(shelf *shelf) string {
		var names []string
		for _, file := range shelf.files {
			names = append(names, file.source.name)
		}
		return strings.Join(names, " ")
	}

	// Past the face limit, the file used least recently goes.
	var faces shelf
	letters := strings.Split("a b c d e f g h i j k l m n o p", " ")
	if len(letters) != faceLimit {
		test.Fatal("the test keeps as many faces as the limit")
	}
	for _, letter := range letters {
		faces.keep(source(letter), []byte(letter), info, nil)
	}
	if faces.find(source("a"), []byte("a")) == nil {
		test.Fatal("the first face is not kept")
	}
	faces.keep(source("q"), []byte("q"), info, nil)
	if got := kept(&faces); got != "c d e f g h i j k l m n o p a q" {
		test.Errorf("kept %s", got)
	}

	// Past the byte limit too, and a file that is larger than the limit
	// does not drop the ones that are kept.
	var sizes shelf
	half := make([]byte, byteLimit/2)
	sizes.keep(source("one"), half, info, nil)
	sizes.keep(source("two"), half, info, nil)
	if got := kept(&sizes); got != "one two" {
		test.Errorf("kept %s", got)
	}
	sizes.keep(source("three"), half, info, nil)
	if got := kept(&sizes); got != "two three" {
		test.Errorf("kept %s", got)
	}
	sizes.keep(source("huge"), make([]byte, byteLimit+1), info, nil)
	if got := kept(&sizes); got != "two three" {
		test.Errorf("kept %s", got)
	}
}

// Builds in many goroutines take faces from one shelf.
func TestManyBuildsUseTheShelfAtOnce(test *testing.T) {
	test.Cleanup(ForgetOpenedFaces)
	regular, bold := fixture(test, "Go-Regular.ttf"), fixture(test, "Go-Bold.ttf")
	var wait sync.WaitGroup
	for index := range 16 {
		wait.Go(func() {
			path := regular
			if index%2 == 1 {
				path = bold
			}
			for range 8 {
				face, err := NewResolver("", true).Resolve(
					Request{Name: "body", File: path, Size: 9})
				if err != nil {
					test.Error(err)
					return
				}
				face.Width("The same words, measured by every build")
				if index == 0 {
					ForgetOpenedFaces()
				}
			}
		})
	}
	wait.Wait()
}

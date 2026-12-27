package printout

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The printouts here are made by hand, so that
// each collision is the only thing a test is about.

// paper is the page geometry of the printouts here.
var paper = PageGeometry{Width: 300, Height: 200}

// bytesOf is a data entry that holds bytes.
func bytesOf(content string) *Blob {
	return &Blob{
		Encoding: "base64",
		Content:  base64.StdEncoding.EncodeToString([]byte(content)),
	}
}

// face is a font entry of a size.
func face(name string, size int) FontEntry {
	entry := FontEntry{
		Name: name, Size: size, ResolvedFace: "Go", ResolvedBy: "explicit"}
	entry.SetResolvedPath(filepath.FromSlash("/fonts/Go-Regular.ttf"), true)
	return entry
}

// dataFace is a font entry read from a data entry.
func dataFace(name, blob string) FontEntry {
	return FontEntry{Name: name, Size: 10, ResolvedData: blob,
		ResolvedFace: "Go", ResolvedBy: "explicit"}
}

// said is a text mark of one line.
func said(line, font string) *Text {
	mark := NewText()
	mark.Box = Box{Width: 100, Height: 12}
	mark.Font, mark.Color, mark.Align = font, "#000000", "left"
	mark.Leading, mark.Lines = 12, []string{line}
	return mark
}

// shows is an image mark of a data entry.
func shows(blob string) *Image {
	mark := NewImage()
	mark.Box = Box{Top: 20, Width: 10, Height: 10}
	mark.Data = blob
	return mark
}

// entryOf is an outline entry that carries a name.
func entryOf(name string) *Outline {
	mark := NewOutline()
	mark.Title, mark.Name, mark.Level = name, name, 1
	return mark
}

// linked is an xref of a type to a target, with marks in it.
func linked(kind, target string, marks ...Mark) *Xref {
	mark := NewXref()
	mark.Box = Box{Top: 40, Width: 100, Height: 12}
	mark.Type, mark.Target, mark.Marks = kind, target, marks
	return mark
}

// document is a printout of one page, whose font is `body` at 10 points.
func document(marks ...Mark) *Printout {
	return &Printout{
		Header: Header{
			SR: Version, Kind: "header", Built: "2026-08-04T09:12:44Z",
			Engine: "sr test", StrictFonts: true, Page: paper, Pages: 1,
			Fonts: []FontEntry{face("body", 10)},
			Data:  BlobTable{},
		},
		Pages: []*Page{{Kind: "page", Number: 1, Marks: marks}},
	}
}

// withFonts replaces a printout's fonts.
func withFonts(doc *Printout, fonts ...FontEntry) *Printout {
	doc.Header.Fonts = fonts
	return doc
}

// withData replaces a printout's data entries.
func withData(doc *Printout, data BlobTable) *Printout {
	doc.Header.Data = data
	return doc
}

// withWarnings replaces a printout's warnings.
func withWarnings(doc *Printout, warnings ...Warning) *Printout {
	doc.Header.Warnings = warnings
	return doc
}

// mustJoin joins printouts, and checks what every joined one has to be:
// valid, and made with no change to the ones it was made of.
func mustJoin(test *testing.T, parts ...*Printout) *Printout {
	test.Helper()
	before := make([]string, len(parts))
	for index, part := range parts {
		before[index] = written(test, part)
	}
	joined, err := Join(parts...)
	if err != nil {
		test.Fatal(err)
	}
	if err := joined.Validate(); err != nil {
		test.Errorf("the joined printout is not valid: %v", err)
	}
	for index, part := range parts {
		if written(test, part) != before[index] {
			test.Errorf("the join changed printout %d", index+1)
		}
	}
	return joined
}

// written is a printout as NDJSON.
func written(test *testing.T, doc *Printout) string {
	test.Helper()
	var out bytes.Buffer
	if err := doc.WriteNDJSON(&out, ""); err != nil {
		test.Fatal(err)
	}
	return out.String()
}

// named collects what the marks of each page name, in paint order:
// the pages are parted by a slash.
func named(doc *Printout, pick func(Mark) string) string {
	var pages []string
	for _, page := range doc.Pages {
		var found []string
		var walk func([]Mark)
		walk = func(marks []Mark) {
			for _, mark := range marks {
				if name := pick(mark); name != "" {
					found = append(found, name)
				}
				if xref, ok := mark.(*Xref); ok {
					walk(xref.Marks)
				}
			}
		}
		walk(page.Marks)
		pages = append(pages, strings.Join(found, " "))
	}
	return strings.Join(pages, " / ")
}

func fontName(mark Mark) string {
	if text, ok := mark.(*Text); ok {
		return text.Font
	}
	return ""
}

func dataName(mark Mark) string {
	if image, ok := mark.(*Image); ok {
		return image.Data
	}
	return ""
}

func outlineName(mark Mark) string {
	switch typed := mark.(type) {
	case *Outline:
		return typed.Name
	case *Xref:
		return typed.Target
	}
	return ""
}

// fontTable is the font entries of a header: names and sizes.
func fontTable(doc *Printout) string {
	var found []string
	for _, entry := range doc.Header.Fonts {
		text := fmt.Sprintf("%s:%d", entry.Name, entry.Size)
		if entry.ResolvedData != "" {
			text += ":" + entry.ResolvedData
		}
		found = append(found, text)
	}
	return strings.Join(found, " ")
}

// dataTable is the data entries of a header: names and contents.
func dataTable(doc *Printout) string {
	var found []string
	for _, name := range sortedNames(doc.Header.Data) {
		blob := doc.Header.Data[name]
		content := blob.Content
		if blob.Encoding != "" {
			raw, _ := base64.StdEncoding.DecodeString(content)
			content = "<" + string(raw) + ">"
		}
		found = append(found, name+":"+content)
	}
	return strings.Join(found, " ")
}

func equal(test *testing.T, what, got, want string) {
	test.Helper()
	if got != want {
		test.Errorf("%s = %q, want %q", what, got, want)
	}
}

// -- pages and the header --------------------------------------------------

func TestJoinedPagesFollowOneAnotherNumberedAnew(test *testing.T) {
	one := document(said("a", "body"))
	one.Pages = append(one.Pages,
		&Page{Kind: "page", Number: 2, Marks: []Mark{said("b", "body")}})
	two := document(said("c", "body"))
	two.Pages = append(two.Pages,
		&Page{Kind: "page", Number: 1, Marks: []Mark{said("d", "body")}})
	joined := mustJoin(test, one, two)
	for index, page := range joined.Pages {
		if page.Number != index+1 {
			test.Errorf("page %d has number %d", index+1, page.Number)
		}
	}
	equal(test, "the text", named(joined, func(mark Mark) string {
		return mark.(*Text).Lines[0]
	}), "a / b / c / d")
	if joined.Header.Pages != 4 {
		test.Errorf("the header counts %d pages", joined.Header.Pages)
	}
}

func TestAJoinedHeaderIsTheFirstButForWhatItCollects(test *testing.T) {
	one := withWarnings(document(said("a", "body")),
		Warning{Kind: WarnUnknown, Message: "first"})
	one.Header.Report = &ReportMeta{Name: "One"}
	one.Header.GroupRuns = CountTable{"g": 2, "h": 1}
	one.Header.GroupKeys = CountTable{"g": 2, "h": 1}
	two := withWarnings(document(said("b", "body")),
		Warning{Kind: WarnUnknown, Message: "second", Record: RecordIndex(3)})
	two.Header.Report = &ReportMeta{Name: "Two"}
	two.Header.Built = "2026-09-01T00:00:00Z"
	two.Header.Engine = "sr 0.0.1"
	two.Header.GroupRuns = CountTable{"g": 3, "k": 4}
	two.Header.GroupKeys = CountTable{"g": 1, "k": 4}

	header := mustJoin(test, one, two).Header
	equal(test, "the report", header.Report.Name, "One")
	equal(test, "the time", header.Built, one.Header.Built)
	equal(test, "the engine", header.Engine, one.Header.Engine)
	if header.Page != paper {
		test.Errorf("the geometry = %v", header.Page)
	}
	if !maps.Equal(header.GroupRuns, CountTable{"g": 5, "h": 1, "k": 4}) {
		test.Errorf("groupRuns = %v", header.GroupRuns)
	}
	if !maps.Equal(header.GroupKeys, CountTable{"g": 3, "h": 1, "k": 4}) {
		test.Errorf("groupKeys = %v", header.GroupKeys)
	}
	if len(header.Warnings) != 2 || header.Warnings[0].Message != "first" ||
		header.Warnings[1].Message != "second" ||
		*header.Warnings[1].Record != 3 {
		test.Errorf("the warnings = %v", header.Warnings)
	}
}

func TestJoinedFontsAreStrictOnlyWhereAllAre(test *testing.T) {
	for _, tt := range []struct{ first, second, want bool }{
		{true, true, true}, {true, false, false}, {false, true, false},
	} {
		one, two := document(said("a", "body")), document(said("b", "body"))
		one.Header.StrictFonts, two.Header.StrictFonts = tt.first, tt.second
		if got := mustJoin(test, one, two).Header.StrictFonts; got != tt.want {
			test.Errorf("%v and %v join to %v", tt.first, tt.second, got)
		}
	}
}

func TestAJoinedPageOfAnotherGeometryCarriesItsOwn(test *testing.T) {
	wide := PageGeometry{Width: 841.89, Height: 595.276}
	narrow := PageGeometry{Width: 300, Height: 400, RightMargin: 5}
	two := document()
	two.Header.Page = wide
	two.Pages = nil
	for _, geometry := range []PageGeometry{wide, paper, narrow} {
		page := &Page{Kind: "page", Marks: []Mark{said("b", "body")}}
		page.SetGeometry(geometry, wide)
		two.Pages = append(two.Pages, page)
	}
	two.Pages[1].Number, two.Pages[2].Number = 2, 3
	joined := mustJoin(test, document(said("a", "body")), two)
	want := []PageGeometry{paper, wide, paper, narrow}
	for index, page := range joined.Pages {
		if got := page.Geometry(joined.Header.Page); got != want[index] {
			test.Errorf("page %d runs at %v, want %v", index+1, got, want[index])
		}
	}
	if page := joined.Pages[2]; page.Width != 0 || page.Height != 0 {
		test.Error("a page of the document's own geometry overrides it")
	}
}

func TestThereIsNothingToJoinWithoutAPrintout(test *testing.T) {
	if _, err := Join(); err == nil {
		test.Error("a join of nothing is not an error")
	}
	if _, err := Join(document(), nil); err == nil ||
		err.Error() != "printout 2 of the join is nil" {
		test.Errorf("a join with nil: %v", err)
	}
}

func TestOnePrintoutJoinsToItself(test *testing.T) {
	one := withWarnings(withData(
		document(said("a", "body"), shows("logo"), entryOf("top"),
			linked("outline", "top", said("up", "body"))),
		BlobTable{"logo": bytesOf("logo")}),
		Warning{Kind: WarnGlyph, Message: MissingGlyph("body", '中')})
	equal(test, "the joined printout",
		written(test, mustJoin(test, one)), written(test, one))
}

// What the caller does to the joined printout's tables
// does not reach the printouts it was made of.
func TestTheTablesOfAJoinedPrintoutAreItsOwn(test *testing.T) {
	one := withData(document(said("a", "body"), shows("logo")),
		BlobTable{"logo": bytesOf("logo")})
	one.Header.Report = &ReportMeta{Name: "One"}
	one.Header.GroupRuns = CountTable{"g": 1}
	before := written(test, one)
	joined := mustJoin(test, one)
	joined.Header.Report.Name = "Joined"
	joined.Header.Data["extra"] = bytesOf("extra")
	joined.Header.GroupRuns["g"] = 7
	joined.Header.Fonts[0].Size = 99
	joined.Pages[0].Marks[0] = entryOf("other")
	joined.AddWarning(Warning{Kind: WarnUnknown})
	equal(test, "the printout", written(test, one), before)
}

// -- fonts -----------------------------------------------------------------

func TestHowJoinedFontsAreNamed(test *testing.T) {
	cases := []struct {
		name          string
		first, second *Printout
		fonts, marks  string
	}{
		{"shared",
			document(said("a", "body")), document(said("b", "body")),
			"body:10", "body / body"},
		{"another entry of the name",
			document(said("a", "body")),
			withFonts(document(said("b", "body")), face("body", 12)),
			"body:10 body-2:12", "body / body-2"},
		{"another name, however alike",
			document(said("a", "body")),
			withFonts(document(said("b", "copy")), face("copy", 10)),
			"body:10 copy:10", "body / copy"},
		{"around the later printout's names",
			document(said("a", "body")),
			withFonts(document(said("b", "body"), said("c", "body-2")),
				face("body", 12), face("body-2", 14)),
			"body:10 body-2:14 body-3:12", "body / body-3 body-2"},
		{"around the document's names",
			withFonts(document(said("a", "body"), said("b", "body-2")),
				face("body", 10), face("body-2", 12)),
			withFonts(document(said("c", "body")), face("body", 14)),
			"body:10 body-2:12 body-3:14", "body body-2 / body-3"},
		{"onto an entry the document holds",
			withFonts(document(said("a", "body"), said("b", "body-2")),
				face("body", 10), face("body-2", 12)),
			withFonts(document(said("c", "body")), face("body", 12)),
			"body:10 body-2:12", "body body-2 / body-2"},
		{"onto the printout's own entry",
			withFonts(document(said("a", "body"), said("b", "body-2")),
				face("body", 10), face("body-2", 12)),
			withFonts(document(said("c", "body"), said("d", "body-2")),
				face("body", 12), face("body-2", 12)),
			"body:10 body-2:12", "body body-2 / body-2 body-2"},
		{"in order of name",
			withFonts(document(said("a", "title")), face("title", 10)),
			withFonts(document(said("b", "body")), face("body", 10)),
			"body:10 title:10", "title / body"},
	}
	for _, tt := range cases {
		test.Run(tt.name, func(test *testing.T) {
			joined := mustJoin(test, tt.first, tt.second)
			equal(test, "the table", fontTable(joined), tt.fonts)
			equal(test, "the marks", named(joined, fontName), tt.marks)
		})
	}
}

// Every field that is written tells two entries apart,
// and a relative path is judged by the file it leads to.
func TestJoinedFontsAreComparedAsWritten(test *testing.T) {
	changes := map[string]func(*FontEntry){
		"bold":      func(entry *FontEntry) { entry.Bold = true },
		"requested": func(entry *FontEntry) { entry.Requested = "Go" },
		"index":     func(entry *FontEntry) { entry.ResolvedIndex = 1 },
		"file": func(entry *FontEntry) {
			entry.SetResolvedPath(filepath.FromSlash("/other/Go-Regular.ttf"), true)
		},
		"file as found on the host": func(entry *FontEntry) {
			entry.absFile = ""
		},
	}
	for name, change := range changes {
		entry := face("body", 10)
		change(&entry)
		joined := mustJoin(test, document(said("a", "body")),
			withFonts(document(said("b", "body")), entry))
		if len(joined.Header.Fonts) != 2 {
			test.Errorf("%s: the two fonts are one entry", name)
		}
	}

	fonts, err := filepath.Abs("fonts")
	if err != nil {
		test.Fatal(err)
	}
	build := func() *Printout {
		entry := face("body", 10)
		entry.SetResolvedPath(filepath.Join(fonts, "Go-Regular.ttf"), true)
		return withFonts(document(said("a", "body")), entry)
	}
	// Each is read back from a directory of its own, so the two spell
	// the one font file in two ways.
	reread := func(dir string) *Printout {
		var out bytes.Buffer
		if err := build().WriteNDJSON(&out, dir); err != nil {
			test.Fatal(err)
		}
		doc, err := ReadNDJSON(&out, dir)
		if err != nil {
			test.Fatal(err)
		}
		return doc
	}
	near, far := reread(filepath.Dir(fonts)), reread(filepath.Join(fonts, "deep"))
	if near.Header.Fonts[0].ResolvedFile == far.Header.Fonts[0].ResolvedFile {
		test.Fatal("the two printouts spell the path alike")
	}
	joined := mustJoin(test, near, far, build())
	equal(test, "the table", fontTable(joined), "body:10")
}

func TestAJoinedGlyphWarningNamesItsFontAndIsRaisedOnce(test *testing.T) {
	glyph := func(font string, char rune, record int) Warning {
		return Warning{Kind: WarnGlyph, Node: "report > layout",
			Record: RecordIndex(record), Message: MissingGlyph(font, char)}
	}
	declared := Warning{Kind: WarnFont, Message: `font "body" declares bold`}
	summary := func(doc *Printout) string {
		var found []string
		for _, warning := range doc.Header.Warnings {
			text := warning.Message
			if warning.Record != nil {
				text += fmt.Sprintf(" @%d", *warning.Record)
			}
			found = append(found, text)
		}
		return strings.Join(found, "\n")
	}

	joined := mustJoin(test, document(said("a", "body")), withWarnings(
		withFonts(document(said("b", "body"), said("c", "bold")),
			face("body", 12), face("bold", 10)),
		glyph("body", '中', 2), glyph("bold", '中', 3), declared))
	equal(test, "the renamed warnings", summary(joined), strings.Join([]string{
		MissingGlyph("body-2", '中') + " @2",
		MissingGlyph("bold", '中') + " @3",
		declared.Message,
	}, "\n"))

	one := withWarnings(document(said("a", "body")), glyph("body", '中', 1))
	equal(test, "the shared warning",
		summary(mustJoin(test, one, one)), MissingGlyph("body", '中')+" @1")

	// Two of the later printout's fonts become the one the document holds.
	one = withWarnings(withFonts(
		document(said("a", "body"), said("b", "body-2")),
		face("body", 10), face("body-2", 12)), glyph("body-2", '中', 1))
	two := withWarnings(withFonts(
		document(said("c", "body"), said("d", "body-2")),
		face("body", 12), face("body-2", 12)),
		glyph("body", '中', 3), glyph("body", '丁', 4), glyph("body-2", '中', 5))
	equal(test, "the merged warnings", summary(mustJoin(test, one, two)),
		MissingGlyph("body-2", '中')+" @1\n"+MissingGlyph("body-2", '丁')+" @4")
}

// -- data ------------------------------------------------------------------

func TestHowJoinedDataEntriesAreNamed(test *testing.T) {
	logo, seal := bytesOf("logo"), bytesOf("seal")
	cases := []struct {
		name          string
		first, second *Printout
		data, marks   string
	}{
		{"shared",
			withData(document(shows("logo")), BlobTable{"logo": logo}),
			withData(document(shows("logo")), BlobTable{"logo": bytesOf("logo")}),
			"logo:<logo>", "logo / logo"},
		{"other bytes of the name",
			withData(document(shows("logo")), BlobTable{"logo": logo}),
			withData(document(shows("logo")), BlobTable{"logo": seal}),
			"logo:<logo> logo-2:<seal>", "logo / logo-2"},
		{"the same bytes of another name",
			withData(document(shows("logo")), BlobTable{"logo": logo}),
			withData(document(shows("mark")), BlobTable{"mark": logo}),
			"logo:<logo>", "logo / logo"},
		{"the name its content has",
			withData(document(shows("logo"), shows("seal")),
				BlobTable{"logo": logo, "seal": seal}),
			withData(document(shows("logo"), shows("other")),
				BlobTable{"logo": seal, "other": logo}),
			"logo:<logo> seal:<seal>", "logo seal / seal logo"},
		{"text and bytes",
			withData(document(shows("note")),
				BlobTable{"note": {Content: "bG9nbw=="}}),
			withData(document(shows("note")), BlobTable{"note": logo}),
			"note:bG9nbw== note-2:<logo>", "note / note-2"},
		{"around the later printout's names",
			withData(document(shows("logo")), BlobTable{"logo": logo}),
			withData(document(shows("logo"), shows("logo-2")),
				BlobTable{"logo": seal, "logo-2": bytesOf("third")}),
			"logo:<logo> logo-2:<third> logo-3:<seal>",
			"logo / logo-3 logo-2"},
	}
	for _, tt := range cases {
		test.Run(tt.name, func(test *testing.T) {
			joined := mustJoin(test, tt.first, tt.second)
			equal(test, "the table", dataTable(joined), tt.data)
			equal(test, "the marks", named(joined, dataName), tt.marks)
		})
	}
}

func TestAJoinedFontNamesItsDataEntryByTheNewName(test *testing.T) {
	embedded := func(blob, content string) *Printout {
		return withData(withFonts(document(said("a", "embedded")),
			dataFace("embedded", blob)), BlobTable{blob: bytesOf(content)})
	}
	joined := mustJoin(test, embedded("face", "one"), embedded("face", "two"))
	equal(test, "the data", dataTable(joined), "face:<one> face-2:<two>")
	equal(test, "the fonts", fontTable(joined),
		"embedded:10:face embedded-2:10:face-2")

	joined = mustJoin(test, embedded("first", "one"), embedded("second", "one"))
	equal(test, "the shared data", dataTable(joined), "first:<one>")
	equal(test, "the shared font", fontTable(joined), "embedded:10:first")
}

// -- outline names ---------------------------------------------------------

func TestHowJoinedOutlineEntriesAreNamed(test *testing.T) {
	top := func() *Printout {
		return document(entryOf("top"),
			linked("outline", "top", said("up", "body")))
	}
	cases := []struct {
		name          string
		first, second *Printout
		want          string
	}{
		{"never shared", top(), top(), "top top / top-2 top-2"},
		{"around the later printout's names", top(),
			document(entryOf("top"), entryOf("top-2"),
				linked("outline", "top", said("up", "body")),
				linked("outline", "top-2", said("down", "body"))),
			"top top / top-3 top-2 top-3 top-2"},
		{"inside an xref", top(),
			document(entryOf("top"), linked("url", "https://example.com/",
				linked("outline", "top", said("up", "body")))),
			"top top / top-2 https://example.com/ top-2"},
		{"a url that spells the name", top(),
			document(entryOf("top"), linked("url", "top", said("up", "body"))),
			"top top / top-2 top"},
		{"an entry inside an xref", top(),
			document(linked("url", "https://example.com/", entryOf("top"))),
			"top top / https://example.com/ top-2"},
	}
	for _, tt := range cases {
		test.Run(tt.name, func(test *testing.T) {
			joined := mustJoin(test, tt.first, tt.second)
			equal(test, "the names", named(joined, outlineName), tt.want)
		})
	}
}

// -- three printouts -------------------------------------------------------

func TestAThirdPrintoutSeesWhatTheSecondOneTook(test *testing.T) {
	section := func(size int, logo string) *Printout {
		return withData(withFonts(
			document(said("a", "body"), shows("logo"), entryOf("top"),
				linked("outline", "top", said("up", "body"))),
			face("body", size)), BlobTable{"logo": bytesOf(logo)})
	}
	joined := mustJoin(test,
		section(10, "one"), section(12, "two"), section(14, "three"))
	equal(test, "the fonts", fontTable(joined), "body:10 body-2:12 body-3:14")
	equal(test, "the data", dataTable(joined),
		"logo:<one> logo-2:<two> logo-3:<three>")
	equal(test, "the text", named(joined, fontName),
		"body body / body-2 body-2 / body-3 body-3")
	equal(test, "the images", named(joined, dataName), "logo / logo-2 / logo-3")
	equal(test, "the outline", named(joined, outlineName),
		"top top / top-2 top-2 / top-3 top-3")

	joined = mustJoin(test,
		section(10, "one"), section(12, "two"), section(12, "two"))
	equal(test, "the shared fonts", fontTable(joined), "body:10 body-2:12")
	equal(test, "the shared data", dataTable(joined), "logo:<one> logo-2:<two>")
	equal(test, "the outline of the third",
		strings.Split(named(joined, outlineName), " / ")[2], "top-3 top-3")
}

// A renderer opens a font by where the printout was read from,
// whichever encoding it was read in.
func TestBothEncodingsPlaceARelativeFontFile(test *testing.T) {
	fonts, err := filepath.Abs("fonts")
	if err != nil {
		test.Fatal(err)
	}
	entry := face("body", 10)
	entry.SetResolvedPath(filepath.Join(fonts, "Go-Regular.ttf"), true)
	doc := withFonts(document(said("a", "body")), entry)
	dir := filepath.Join(fonts, "deep")

	var ndjson, cbor bytes.Buffer
	if err := doc.WriteNDJSON(&ndjson, dir); err != nil {
		test.Fatal(err)
	}
	if err := doc.WriteCBOR(&cbor, dir); err != nil {
		test.Fatal(err)
	}
	fromNDJSON, err := ReadNDJSON(&ndjson, dir)
	if err != nil {
		test.Fatal(err)
	}
	fromCBOR, err := ReadCBOR(&cbor, dir)
	if err != nil {
		test.Fatal(err)
	}
	if !slices.Equal(fromNDJSON.Header.Fonts, fromCBOR.Header.Fonts) {
		test.Errorf("the encodings read %+v and %+v",
			fromNDJSON.Header.Fonts, fromCBOR.Header.Fonts)
	}
	if got := fromCBOR.Header.Fonts[0].absFile; got != entry.absFile {
		test.Errorf("the font file is placed at %s, want %s", got, entry.absFile)
	}
}

// A path is absolute on the platform that wrote it, whichever reads it.
// Such a path is used, and written back, as it stands.
func TestAnAbsolutePathOfAnotherPlatformIsKept(test *testing.T) {
	encodings := map[string]struct {
		write func(*Printout, io.Writer, string) error
		read  func(io.Reader, string) (*Printout, error)
	}{
		"NDJSON": {(*Printout).WriteNDJSON, ReadNDJSON},
		"CBOR":   {(*Printout).WriteCBOR, ReadCBOR},
	}
	for name, encoding := range encodings {
		for _, path := range []string{"/usr/share/fonts/x.ttf",
			"C:/Windows/Fonts/x.ttf", "//server/fonts/x.ttf"} {
			entry := FontEntry{Name: "body", Size: 10,
				ResolvedFace: "Go", ResolvedBy: "host"}
			entry.SetResolvedPath(path, false)
			picture := shows("")
			picture.File = path
			// The document as it is after it was read from a directory.
			reread := func(doc *Printout, dir string) *Printout {
				var out bytes.Buffer
				if err := encoding.write(doc, &out, dir); err != nil {
					test.Fatal(err)
				}
				back, err := encoding.read(&out, dir)
				if err != nil {
					test.Fatal(err)
				}
				return back
			}
			read := func(dir string) *Printout {
				doc := withFonts(document(said("a", "body"), picture), entry)
				return reread(reread(doc, dir), dir)
			}
			one, two := read(test.TempDir()), read(test.TempDir())
			font := one.Header.Fonts[0]
			if font.ResolvedFile != path || font.ResolvedPath() != path {
				test.Errorf("%s: the font %s is now %s, at %s",
					name, path, font.ResolvedFile, font.ResolvedPath())
			}
			shown := one.Pages[0].Marks[1].(*Image)
			if shown.File != path || shown.ResolvedPath() != path {
				test.Errorf("%s: the image %s is now %s, at %s",
					name, path, shown.File, shown.ResolvedPath())
			}
			equal(test, name+" joined", fontTable(mustJoin(test, one, two)),
				"body:10")
		}
	}
}

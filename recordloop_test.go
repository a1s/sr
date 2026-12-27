package sr

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/a1s/sr/printout"
)

// loopTemplate returns a report on a page 200 by 100 with 5 pt margins.
//
// The frame is 90 pt tall, and size 5 sets a line 6 pt tall,
// which keeps the arithmetic whole.  The members go between the font
// and the layout, and the bands go under the layout's style.
func loopTemplate(members, bands string) string {
	return `report name="t" {
  font "body" file="Go-Regular.ttf" size=5
` + members + `
  layout width=200 height=100 leftmargin=5 rightmargin=5 \
         topmargin=5 bottommargin=5 {
    style font="body" color="black"
` + bands + `
  }
}`
}

// keyedMembers declares the one member the group tests read: a,
// the key of group A.
const keyedMembers = `  records { member "a" type="int" }
`

// groupMembers is keyedMembers with a total that group A resets.
const groupMembers = keyedMembers +
	`  variable "total" expr="1" calc="sum" reset="group" resetgrp="A"
`

// said returns a field one line tall that shows an expression.
//
// The expression must not contain a double quote.
func said(expr string) string {
	return `field expr="` + expr + `" left=0 top=0 width=90 height=6`
}

// shown returns a field one line tall that shows fixed text.
func shown(text string) string {
	return `field text="` + text + `" left=0 top=0 height=6`
}

// band returns a band node with these properties around this body.
func band(kind, props, body string) string {
	return "    " + kind + " " + props + " { " + body + " }\n"
}

// groupA returns group A, keyed on a, with these properties and bands.
func groupA(props string, bands ...string) string {
	return `    group "A" expr="a" ` + props + " {\n" +
		strings.Join(bands, "") + "    }\n"
}

// keyedRows returns one record for each key, in member a.
func keyedRows(keys ...int) []map[string]any {
	out := make([]map[string]any, len(keys))
	for index, key := range keys {
		out[index] = map[string]any{"a": key}
	}
	return out
}

// emptyRows returns this number of records that hold no member.
func emptyRows(count int) []map[string]any {
	out := make([]map[string]any, count)
	for index := range out {
		out[index] = map[string]any{}
	}
	return out
}

// pageTexts returns the first line of every text mark, a list per page.
func pageTexts(doc *Printout) [][]string {
	out := make([][]string, len(doc.Pages))
	for index, page := range doc.Pages {
		out[index] = []string{}
		for _, text := range texts(page) {
			out[index] = append(out[index], text.Lines[0])
		}
	}
	return out
}

// pageNumbers returns the number of every page in document order.
func pageNumbers(doc *Printout) []int {
	out := make([]int, len(doc.Pages))
	for index, page := range doc.Pages {
		out[index] = page.Number
	}
	return out
}

// textAt returns the text at this position on this page, or "" where
// there is none.  A negative position counts from the end of the page.
func textAt(pages [][]string, page, position int) string {
	if page >= len(pages) {
		return ""
	}
	if position < 0 {
		position += len(pages[page])
	}
	if position < 0 || position >= len(pages[page]) {
		return ""
	}
	return pages[page][position]
}

// wantPages compares every page's text with what a test expects.
func wantPages(test *testing.T, doc *Printout, want [][]string) {
	test.Helper()
	if got := pageTexts(doc); !reflect.DeepEqual(got, want) {
		test.Errorf("pages =\n%s\nwant\n%s", showPages(got), showPages(want))
	}
}

// showPages formats the pages' texts one page to a line.
func showPages(pages [][]string) string {
	var out strings.Builder
	for index, page := range pages {
		fmt.Fprintf(&out, "  %d: %q\n", index+1, page)
	}
	return out.String()
}

// loopRow is a detail band 20 pt tall that shows its item number,
// so four of them fill a frame with a header or footer 6 pt tall.
var loopRow = band("detail", "height=20", said("'r%d' % ITEM_NUMBER"))

// The title and the first page header read the first record ahead,
// so a field named bare evaluates there.  Only THIS and ITEM_NUMBER
// read ahead, and nothing has been counted yet.
// See doc/layout.md#before-the-first-record.
func TestTheTitleAndTheFirstHeaderReadTheFirstRecordAhead(test *testing.T) {
	const seen = "%d %d %d' % (a, ITEM_NUMBER, REPORT_COUNT)"
	src := loopTemplate(keyedMembers,
		band("header", "height=6", said("'H "+seen))+
			band("title", "height=6", said("'T "+seen))+
			band("detail", "height=6", said("'r%d %d' % (a, ITEM_NUMBER)")))
	doc := buildString(test, src, keyedRows(7, 8))
	wantPages(test, doc, [][]string{{"H 7 1 0", "T 7 1 0", "r7 1", "r8 2"}})
}

// With no records THIS is None, and nothing reads ahead.
func TestWithNoRecordsABareFieldHasNothingToRead(test *testing.T) {
	src := loopTemplate(keyedMembers,
		band("header", "height=6", said("'H %d' % a"))+loopRow)
	err := buildStringErr(test, src, []map[string]any{})
	if err == nil || !strings.Contains(err.Error(), "no record is current") {
		test.Fatalf("err = %v, want the bare field undefined", err)
	}
}

// A page that the first record never reaches has a footer
// that reads that record ahead.
//
// The report title leaves too little of the first page for the
// first group title, which moves on, so that page holds no record.
// Its footer is built against the context from before the record
// entered the loop: THIS is the first record and ITEM_NUMBER is 1.
func TestAPageTheFirstRecordNeverReachesReadsItAhead(test *testing.T) {
	footer := said("'F %d %s' % (ITEM_NUMBER, THIS.a if THIS else None)")
	tall := "rectangle left=0 top=0 width=1 height=1"
	src := loopTemplate(groupMembers,
		band("footer", "height=6", footer)+
			band("title", "height=80", tall)+
			groupA("", band("title", "height=10", shown("T")), loopRow))
	doc := buildString(test, src, keyedRows(1))
	if got := textAt(pageTexts(doc), 0, -1); got != "F 1 1" {
		test.Errorf("first page footer = %q, want %q", got, "F 1 1")
	}
}

// The footer of a page reads the last record on that page.
//
// The fifth record's band does not fit the first page,
// and nothing of that record is on it, so the footer is built
// against the context from before the record entered the loop:
// the fourth record, with the page total as the page left it.
// See doc/layout.md#what-a-header-or-footer-sees.
func TestTheFooterSeesTheLastRecordOnItsPage(test *testing.T) {
	footer := said("'F %d %s %d' % (ITEM_NUMBER, pt, PAGE_COUNT)")
	src := loopTemplate(`  variable "pt" expr="1" calc="sum" reset="page"`,
		band("footer", "height=6", footer)+
			band("detail", "height=20", said("'r%d %s' % (ITEM_NUMBER, pt)")))
	doc := buildString(test, src, emptyRows(5))
	wantPages(test, doc, [][]string{
		{"r1 1", "r2 2", "r3 3", "r4 4", "F 4 4 4"},
		{"r5 1", "F 5 1 1"},
	})
}

// An eject node on the detail ends the page before the record is on it.
//
// With no group, as at a group break, the footer and the page's
// FINAL.THIS read the record that the page holds, and the header
// of the next page reads the record that begins it.
func TestADetailEjectEndsThePageOfTheRecordBefore(test *testing.T) {
	header := `field expr="'H %s %s' % (THIS.n, FINAL.THIS.n)" ` +
		`evaltime="page" left=0 top=0 width=90 height=6`
	footer := said("'F %d %s' % (ITEM_NUMBER, THIS.n)")
	detail := `eject type="page" when="REPORT_COUNT > 0"; ` +
		said("'r%s' % n")
	src := loopTemplate(`  records { member "n" type="string" }`,
		band("header", "height=6", header)+
			band("footer", "height=6", footer)+
			band("detail", "height=10", detail))
	doc := buildString(test, src, rowsOf("a", "b", "c"))
	wantPages(test, doc, [][]string{
		{"H a a", "ra", "F 1 a"},
		{"H b b", "rb", "F 2 b"},
		{"H c c", "rc", "F 3 c"},
	})
}

// Once a band of the record is placed, an eject is built as any other.
//
// The second record's band splits, and its head is placed on the first
// page, so the footer of that page reads the second record.
func TestASplitBandPutsItsRecordOnThePage(test *testing.T) {
	field := `field text="a1\na2\na3\na4\na5\na6\na7\na8" stretch=#true ` +
		`left=0 top=0 width=100`
	src := loopTemplate("",
		band("footer", "height=6", said("'F %d' % ITEM_NUMBER"))+
			band("detail", "split=#true", field))
	doc := buildString(test, src, emptyRows(2))
	if got := textAt(pageTexts(doc), 0, -1); got != "F 2" {
		test.Errorf("first page footer = %q, want %q", got, "F 2")
	}
}

// A group that is still opening is not advanced by a page eject.
//
// The second group title does not fit the first page,
// so the group begins on the second page and reads 1 there.
// See doc/layout.md#sequence.
func TestAGroupPageNumberCountsFromItsTitle(test *testing.T) {
	src := loopTemplate(groupMembers, groupA("",
		band("title", "height=20", said("'T%d %d' % (a, A_PAGE_NUMBER)")),
		band("detail", "height=20", said("'d %d' % A_PAGE_NUMBER"))))
	doc := buildString(test, src, keyedRows(1, 1, 1, 2, 2))
	wantPages(test, doc, [][]string{
		{"T1 1", "d 1", "d 1", "d 1"},
		{"T2 1", "d 1", "d 1"},
	})
}

// A title that moves to the next page takes the group fold with it,
// so a reset="page" list reads only what that page holds.
// See doc/layout.md#rollback.
func TestATitleThatMovesTakesItsFoldWithIt(test *testing.T) {
	src := loopTemplate(groupMembers+`  variable "seen" expr="a" calc="list" \
    iter="group" itergrp="A" reset="page"`,
		groupA("",
			band("title", "height=20", said("'T %s' % seen")),
			band("detail", "height=20", shown("d"))))
	doc := buildString(test, src, keyedRows(1, 1, 1, 2, 2))
	if got := textAt(pageTexts(doc), 1, 0); got != "T [2]" {
		test.Errorf("second page title = %q, want %q", got, "T [2]")
	}
}

// edge returns a header or footer that shows what it sees of group A:
// the item number, the key, the group count, and the group total,
// after the initial of the band.
func edge(kind string) string {
	face := fmt.Sprintf("'%s %%d %%s %%d %%s' %% "+
		"(ITEM_NUMBER, THIS.a if THIS else None, A_COUNT, total)",
		strings.ToUpper(kind[:1]))
	return band(kind, "height=6", said(face))
}

// A page that ends at a group break shows both sides of it.
//
// The second group does not fit what the first leaves,
// and keeptogether moves it on.  The footer of the first page reads the
// group that ended there, with its last record, its count, and its total.
// The header of the second page reads the group that begins on it.
// See doc/layout.md#what-a-header-or-footer-sees.
func TestAPageEndingAtAGroupBreakShowsBothSidesOfIt(test *testing.T) {
	src := loopTemplate(groupMembers, edge("header")+edge("footer")+
		groupA("keeptogether=#true",
			band("title", "height=10", said("'T%d' % a")),
			band("detail", "height=10", shown("d"))))
	doc := buildString(test, src, keyedRows(1, 1, 1, 1, 1, 2, 2, 2))
	pages := pageTexts(doc)
	if len(pages) != 2 {
		test.Fatalf("pages =\n%s\nwant two", showPages(pages))
	}
	if got := textAt(pages, 0, -1); got != "F 5 1 5 5" {
		test.Errorf("first page footer = %q, want %q", got, "F 5 1 5 5")
	}
	if got := textAt(pages, 1, 0); got != "H 6 2 0 None" {
		test.Errorf("second page header = %q, want %q", got, "H 6 2 0 None")
	}
}

// A column that ends at a group break shows both sides of it,
// as a page does.
func TestAColumnEndingAtAGroupBreakShowsBothSidesOfIt(test *testing.T) {
	columns := "    columns count=2 gap=10 {\n  " + edge("header") +
		"  " + edge("footer") + "    }\n"
	src := loopTemplate(groupMembers, columns+
		groupA("keeptogether=#true",
			band("title", "height=10", said("'T%d' % a")),
			band("detail", "height=10", shown("d"))))
	doc := buildString(test, src, keyedRows(1, 1, 1, 1, 1, 2, 2, 2))
	page := pageTexts(doc)[0]
	moved := -1
	for index, text := range page {
		if text == "T2" {
			moved = index
		}
	}
	if moved < 2 {
		test.Fatalf("page = %q, want T2 after a column footer and header", page)
	}
	want := []string{"F 5 1 5 5", "H 6 2 0 None"}
	if got := page[moved-2 : moved]; !reflect.DeepEqual(got, want) {
		test.Errorf("before T2 = %q, want %q", got, want)
	}
}

// The first row of a new run is the band that the group break waits for.
//
// The group has no title, and the first row of the second run does not
// fit the first page.  The footer reads the run that ended, and the run
// that begins reads a page number of 1 on the page its row lands on.
func TestARunWithoutATitleBeginsWhereItsFirstRowLands(test *testing.T) {
	detail := said("'d%d %d' % (a, A_PAGE_NUMBER)")
	src := loopTemplate(groupMembers, edge("footer")+
		groupA("", band("detail", "height=20", detail)))
	pages := pageTexts(buildString(test, src, keyedRows(1, 1, 1, 1, 2)))
	if len(pages) != 2 {
		test.Fatalf("pages =\n%s\nwant two", showPages(pages))
	}
	if got := textAt(pages, 0, -1); got != "F 4 1 4 4" {
		test.Errorf("first page footer = %q, want %q", got, "F 4 1 4 4")
	}
	if got := textAt(pages, 1, 0); got != "d2 1" {
		test.Errorf("second page first row = %q, want %q", got, "d2 1")
	}
}

// A run with no title counts on the page it begins on.
//
// No title prints to carry the group fold of the second run,
// and its first row ejects.  The fold is rolled back around the eject,
// so the footer of the first page agrees with the summary above it,
// and the second run counts on the page its row lands on.
// See doc/layout.md#rollback.
func TestARunWithNoTitleCountsOnThePageItBeginsOn(test *testing.T) {
	folds := `  variable "runs" expr="1" calc="sum" iter="group" itergrp="A"
  variable "pr" expr="1" calc="sum" iter="group" itergrp="A" reset="page"
`
	detail := `eject type="page" when="ITEM_NUMBER == 3"; ` +
		said("'r%d %s %s' % (ITEM_NUMBER, runs, pr)")
	footer := said("'F %d %s %s' % (ITEM_NUMBER, runs, pr)")
	hidden := band("title", `height=6 printwhen="False"`, shown("T"))
	for name, title := range map[string]string{
		"no title":     "",
		"hidden title": hidden,
	} {
		test.Run(name, func(test *testing.T) {
			src := loopTemplate(groupMembers+folds,
				band("footer", "height=6", footer)+
					groupA("", title,
						band("summary", "", said("'S %s %s' % (runs, pr)")),
						band("detail", "height=20", detail)))
			doc := buildString(test, src, keyedRows(1, 1, 2))
			wantPages(test, doc, [][]string{
				{"r1 1 1", "r2 1 1", "S 1 1", "F 2 1 1"},
				{"r3 2 1", "S 2 1", "F 3 2 1"},
			})
		})
	}
}

// A warning raised before the record loop names no record.
//
// The title reads the first record ahead and sets a character
// that the face lacks, and the warning about it carries no record.
// Another such character, set by the first row, carries that row.
// See doc/printout.md#header-line.
func TestAWarningRaisedBeforeTheLoopNamesNoRecord(test *testing.T) {
	src := loopTemplate(`  records {
    member "s" type="string"
    member "t" type="string"
  }`,
		band("title", "height=6", said("s"))+
			band("detail", "height=6", said("t")))
	rows := []map[string]any{{"s": "\u4e00", "t": "\u4e01"}}
	doc := buildString(test, src, rows)
	var got []string
	for _, warning := range doc.Header.Warnings {
		if warning.Kind != printout.WarnGlyph {
			continue
		}
		if warning.Record == nil {
			got = append(got, "none")
		} else {
			got = append(got, fmt.Sprint(*warning.Record))
		}
	}
	if want := []string{"none", "0"}; !reflect.DeepEqual(got, want) {
		test.Errorf("glyph warnings name records %q, want %q", got, want)
	}
}

// resetMembers declares a variable for each of the record's own scopes.
//
// ir and dv hold the current record's number alone, since reset="item"
// fires once for each record and reset="detail" once for each printed
// detail band.  ds is seeded from init at each reset, so it is 100 plus
// that number.  See doc/expressions.md#iter-and-reset.
const resetMembers = `  variable "ir" expr="ITEM_NUMBER" calc="list" \
    iter="item" reset="item"
  variable "dv" expr="ITEM_NUMBER" calc="list" \
    iter="detail" reset="detail"
  variable "ds" expr="ITEM_NUMBER" calc="sum" \
    iter="detail" reset="detail" init="100"
`

// A variable that resets with the record or its detail band holds
// that record's fold alone.
func TestItemAndDetailResetsFireForEachRecord(test *testing.T) {
	src := loopTemplate(resetMembers, band("detail", "height=6",
		said("'r%d %s %s %s' % (ITEM_NUMBER, ir, dv, ds)")))
	doc := buildString(test, src, emptyRows(3))
	wantPages(test, doc, [][]string{
		{"r1 [1] [1] 101", "r2 [2] [2] 102", "r3 [3] [3] 103"},
	})
}

// A band that moves to the next page takes its resets with it.
//
// The fifth record's band does not fit the first page, so its item and
// detail folds roll back, and the resets they begin with roll back too:
// the footer reads what the fourth record left.
// See doc/layout.md#rollback.
func TestARollbackPutsBackWhatAResetCleared(test *testing.T) {
	src := loopTemplate(resetMembers,
		band("footer", "height=6", said("'F %s %s %s' % (ir, dv, ds)"))+
			band("detail", "height=20", said("'r%d %s' % (ITEM_NUMBER, ds)")))
	doc := buildString(test, src, emptyRows(5))
	wantPages(test, doc, [][]string{
		{"r1 101", "r2 102", "r3 103", "r4 104", "F [4] [4] 104"},
		{"r5 105", "F [5] [5] 105"},
	})
}

// A decimal and an equal int are one group key, as they are one dict key.
func TestADecimalKeyAndAnEqualIntAreOneRun(test *testing.T) {
	source := loopTemplate(keyedMembers,
		`    group "A" expr="decimal(a) if THIS.exact else a" {`+"\n"+
			band("title", "height=6", said("'run %d' % a"))+
			band("detail", "height=6", said("'row %d' % a"))+
			"    }\n")
	rows := keyedRows(1, 1, 2)
	for index, exact := range []bool{true, false, false} {
		rows[index]["exact"] = exact
	}
	doc := buildString(test, source, rows)
	got := joined(lines(doc.Pages[0]))
	if want := "run 1,row 1,row 1,run 2,row 2"; got != want {
		test.Errorf("got %s, want %s", got, want)
	}
}

package sr

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/a1s/sr/printout"
)

// nestedMembers declares the keys of two groups, B inside A.
const nestedMembers = `  records {
    member "a" type="int"
    member "b" type="int"
  }
`

// firstHeader takes 50 of the 90 pt that the first page offers.
var firstHeader = band("header",
	`height=50 printwhen="PAGE_NUMBER == 1"`, shown("H"))

// twoColumns splits the frame that the bands after it print in.
const twoColumns = "    columns count=2 gap=10\n"

// box returns a rectangle this tall, drawn for the record of this number.
// It cannot be cut.
func box(record, height int) string {
	return fmt.Sprintf(
		`rectangle printwhen="ITEM_NUMBER == %d" left=50 top=0 width=1 height=%d`,
		record, height)
}

// numbered returns a detail band that shows its item number,
// after these nodes.
func numbered(props string, nodes ...string) string {
	return band("detail", props,
		strings.Join(append(nodes, said("'r%d' % ITEM_NUMBER")), "; "))
}

// spacer returns a report title this tall that draws no text.
func spacer(height int) string {
	return band("title", fmt.Sprintf("height=%d", height),
		"rectangle left=0 top=0 width=1 height=1")
}

// tall returns a field of this many lines, each 6 pt tall.
func tall(count int) string {
	out := make([]string, count)
	for index := range out {
		out[index] = fmt.Sprintf("a%d", index+1)
	}
	return `field text="` + strings.Join(out, `\n`) +
		`" stretch=#true left=0 top=0 width=40`
}

// twoLevels returns group A with these properties around group B,
// each with a title and a summary, and rows that are all 6 pt tall.
func twoLevels(outer, inner string) string {
	return groupA(outer,
		band("title", "height=6", said("'A%d' % a")),
		band("summary", "height=6", said("'a%d' % a")),
		`group "B" expr="b" `+inner+" {\n",
		band("title", "height=6", said("'B%d' % b")),
		band("summary", "height=6", said("'b%d' % b")),
		numbered("height=6"),
		"}\n")
}

// nestedRows returns one record for each pair of keys, in members a and b.
func nestedRows(pairs ...[2]int) []map[string]any {
	out := make([]map[string]any, len(pairs))
	for index, pair := range pairs {
		out[index] = map[string]any{"a": pair[0], "b": pair[1]}
	}
	return out
}

// overflows returns the messages of a printout's overflow warnings.
func overflows(doc *Printout) []string {
	var out []string
	for _, warning := range doc.Header.Warnings {
		if warning.Kind == printout.WarnOverflow {
			out = append(out, warning.Message)
		}
	}
	return out
}

// wantOverflow checks that a printout has one overflow warning,
// and that it says how much room the largest frame offers.
func wantOverflow(test *testing.T, doc *Printout, room string) {
	test.Helper()
	got := overflows(doc)
	if len(got) != 1 || !strings.Contains(got[0], "offers "+room+" pt") {
		test.Errorf("overflows = %q, want one that offers %s pt", got, room)
	}
}

// topOf returns where a text begins on a page, or -1 where it is not there.
func topOf(page *printout.Page, text string) float64 {
	for _, mark := range texts(page) {
		if mark.Lines[0] == text {
			return mark.Box.Top
		}
	}
	return -1
}

// A band too tall for any frame, with no legal split point,
// is cut where it is, and not at the top of the next page.
// See doc/layout.md#placing-a-band.
func TestABandTooTallIsCutWhereItIs(test *testing.T) {
	src := loopTemplate("", spacer(20)+
		band("detail", "split=#true orphans=1 widows=30", tall(30)))
	doc := buildString(test, src, emptyRows(1))
	got := make([]int, len(doc.Pages))
	for index, page := range doc.Pages {
		for _, text := range texts(page) {
			got[index] += len(text.Lines)
		}
	}
	// 70 pt are left below the title, which is 11 lines of 6 pt.
	if want := []int{11, 15, 4}; !slices.Equal(got, want) {
		test.Errorf("the pages have %d lines, want %d", got, want)
	}
}

// A band that fits no frame is placed at the top of an empty column,
// and not below the bands before it.
func TestAnOverflowStartsAFrame(test *testing.T) {
	src := loopTemplate("", numbered("height=10", box(3, 120)))
	doc := buildString(test, src, emptyRows(4), AllowOverflow())
	wantPages(test, doc, [][]string{{"r1", "r2"}, {"r3"}, {"r4"}})
	wantOverflow(test, doc, "90")
	if got := topOf(doc.Pages[1], "r3"); got != 5 {
		test.Errorf("r3 is at %g, want the top of the frame", got)
	}

	src = loopTemplate("", loopRow+band("summary", "height=120", shown("S")))
	doc = buildString(test, src, emptyRows(1), AllowOverflow())
	wantPages(test, doc, [][]string{{"r1"}, {"S"}})
	wantOverflow(test, doc, "90")
}

// A band that fits nowhere on its page is tried once on the next one,
// where the header may take less. The eject is a page eject: no other
// column of the page offers more.
func TestABandIsCarriedToALaterPage(test *testing.T) {
	for _, row := range []struct {
		name    string
		columns string
		record  int
		want    [][]string
	}{
		{"first band", "", 1, [][]string{{"H"}, {"r1", "r2"}}},
		{"after a band", "", 2, [][]string{{"H", "r1"}, {"r2", "r3"}}},
		{"in columns", twoColumns, 1, [][]string{{"H"}, {"r1", "r2"}}},
		{"after a band in columns", twoColumns, 2,
			[][]string{{"H", "r1"}, {"r2", "r3"}}},
	} {
		test.Run(row.name, func(test *testing.T) {
			src := loopTemplate("", firstHeader+row.columns+
				numbered("height=6", box(row.record, 60)))
			doc := buildString(test, src, emptyRows(row.record+1))
			wantPages(test, doc, row.want)
		})
	}
}

// A band is not carried from a page that an eject has begun
// and that has nothing on it, since that page would be left blank.
func TestABandIsNotCarriedFromAPageWithNothingOnIt(test *testing.T) {
	huge := `rectangle printwhen="%s == 2" left=50 top=0 width=1 height=120; `
	row := fmt.Sprintf(huge, "ITEM_NUMBER") + said("'r%d' % ITEM_NUMBER")
	heading := fmt.Sprintf(huge, "a") + said("'T%d' % a")
	for _, one := range []struct {
		name  string
		bands string
		want  [][]string
	}{
		{"its own eject node",
			band("detail", "", `eject when="ITEM_NUMBER == 2"; `+row),
			[][]string{{"r1"}, {"r2"}}},
		{"an eject node of a group title",
			groupA("", band("title", "", `eject when="a == 2"; `+heading),
				band("detail", "height=6", shown("d"))),
			[][]string{{"T1", "d"}, {"T2"}, {"d"}}},
		{"mintailrows",
			groupA("", band("summary", "height=6", shown("S")),
				band("detail", "", row)),
			[][]string{{"r1", "S"}, {"r2"}, {"S"}}},
		{"an eject node of a swapped summary",
			loopRow + band("summary", "height=120 swapfooter=#true",
				"eject; "+shown("S")),
			[][]string{{"r1", "r2"}, {"S"}}},
	} {
		test.Run(one.name, func(test *testing.T) {
			doc := buildString(test, loopTemplate(keyedMembers, one.bands),
				keyedRows(1, 2), AllowOverflow())
			wantPages(test, doc, one.want)
			wantOverflow(test, doc, "90")
		})
	}
}

// No column below a swapped title is empty: the next page
// does not have the title, so a band that fits there moves there.
func TestAColumnBelowASwappedTitleIsNotEmpty(test *testing.T) {
	heading := band("title", "height=30 swapheader=#true", shown("T"))
	for _, row := range []struct {
		name, bands string
	}{
		{"a band", numbered("height=70")},
		{"a band in columns", twoColumns + numbered("height=70")},
		{"a require", numbered("height=10", "eject require=70")},
		{"keeptogether", groupA("keeptogether=#true", numbered("height=70"))},
	} {
		test.Run(row.name, func(test *testing.T) {
			doc := buildString(test, loopTemplate(keyedMembers,
				heading+row.bands), keyedRows(1))
			wantPages(test, doc, [][]string{{"T"}, {"r1"}})
		})
	}

	src := loopTemplate("", heading+numbered("height=100"))
	doc := buildString(test, src, emptyRows(1), AllowOverflow())
	wantOverflow(test, doc, "90")
}

// The room that an empty frame offers begins below the headers
// of the columns inside it.
func TestABandAcrossColumnsIsMeasuredBelowTheirHeaders(test *testing.T) {
	columns := "    columns count=2 gap=10 {\n" +
		band("header", "height=10", shown("C")) + "    }\n"
	src := loopTemplate("", columns+loopRow+
		band("summary", "height=85", shown("S")))
	doc := buildString(test, src, emptyRows(1), AllowOverflow())
	wantPages(test, doc, [][]string{{"C", "r1"}, {"C", "S"}})
	wantOverflow(test, doc, "80")
}

// An eject with a require never ejects from an empty column,
// to which no eject could give more room.
func TestARequireDoesNotEjectFromAnEmptyColumn(test *testing.T) {
	src := loopTemplate("", numbered("height=10", "eject require=200"))
	doc := buildString(test, src, emptyRows(2))
	wantPages(test, doc, [][]string{{"r1"}, {"r2"}})

	src = loopTemplate(keyedMembers, groupA("",
		band("title", "height=10", "eject require=200; "+said("'T%d' % a")),
		numbered("height=10")))
	doc = buildString(test, src, keyedRows(1, 2))
	wantPages(test, doc, [][]string{{"T1", "r1"}, {"T2", "r2"}})
}

// The when of an eject node reads the position where the band would begin.
func TestAnEjectConditionReadsWhereTheFrameIsFilled(test *testing.T) {
	src := loopTemplate("",
		numbered("height=10", `eject when="VERTICAL_POSITION >= 30"`))
	doc := buildString(test, src, emptyRows(4))
	wantPages(test, doc, [][]string{{"r1", "r2", "r3"}, {"r4"}})
}

// A band that does not print tests none of its eject nodes.
// See doc/layout.md#eject-nodes.
func TestASuppressedBandDoesNotEject(test *testing.T) {
	const never = `printwhen="False" height=10`
	node := "eject; " + shown("X")
	row := numbered("height=10")
	for _, one := range []struct {
		name, bands string
	}{
		{"title", band("title", never, node) + row},
		{"swapped title",
			band("title", never+" swapheader=#true", node) + row},
		{"summary", row + band("summary", never, node)},
		{"swapped summary",
			row + band("summary", never+" swapfooter=#true", node)},
		{"group title", groupA("", band("title", never, node), row)},
		{"group summary", groupA("", band("summary", never, node), row)},
	} {
		test.Run(one.name, func(test *testing.T) {
			doc := buildString(test,
				loopTemplate(keyedMembers, one.bands), keyedRows(1, 1))
			wantPages(test, doc, [][]string{{"r1", "r2"}})
		})
	}

	src := loopTemplate("", numbered(`height=10 printwhen="ITEM_NUMBER != 2"`,
		`eject when="ITEM_NUMBER == 2"`))
	wantPages(test, buildString(test, src, emptyRows(3)),
		[][]string{{"r1", "r3"}})
}

// A swapped title that prints tests its eject nodes after it is placed.
func TestASwappedTitleEjectsAfterItself(test *testing.T) {
	src := loopTemplate("", band("title", "height=10 swapheader=#true",
		"eject; "+shown("T"))+loopRow)
	wantPages(test, buildString(test, src, emptyRows(1)),
		[][]string{{"T"}, {"r1"}})
}

// The eject nodes of a swapped summary are tested before it is placed.
func TestASwappedSummaryTestsItsEjectNodes(test *testing.T) {
	src := loopTemplate("", loopRow+band("summary",
		"height=10 swapfooter=#true", "eject; "+shown("S")))
	wantPages(test, buildString(test, src, emptyRows(1)),
		[][]string{{"r1"}, {"S"}})
}

// A swapped band taller than a page is an overflow.
// Where that is allowed, it is placed where it would go
// if it were not swapped. See doc/layout.md#swapheader-and-swapfooter.
func TestASwappedBandTallerThanThePageOverflows(test *testing.T) {
	header := band("header", "height=10", shown("H"))
	for _, one := range []struct {
		name, bands, text, room string
		page                    int
	}{
		{"title", header + band("title", "height=120 swapheader=#true",
			shown("X")) + loopRow, "X", "90", 0},
		{"summary", header + loopRow + band("summary",
			"height=120 swapfooter=#true", shown("X")), "X", "80", 1},
	} {
		test.Run(one.name, func(test *testing.T) {
			src := loopTemplate("", one.bands)
			err := buildStringErr(test, src, emptyRows(1))
			if err == nil || !strings.Contains(err.Error(), "cannot be cut") {
				test.Errorf("err = %v, want an overflow", err)
			}
			doc := buildString(test, src, emptyRows(1), AllowOverflow())
			wantOverflow(test, doc, one.room)
			if got := topOf(doc.Pages[one.page], one.text); got != 15 {
				test.Errorf("the band is at %g, want it below the header", got)
			}
		})
	}
}

// A swapped summary moves the footers of the columns up with the page footer,
// and it needs room above them.
func TestASwappedSummaryGoesBelowTheColumnFooters(test *testing.T) {
	bands := band("footer", "height=6", shown("F")) +
		"    columns count=2 gap=10 {\n" +
		band("footer", "height=6", shown("C")) + "    }\n" +
		numbered("height=10") +
		band("summary", "height=10 swapfooter=#true", shown("S"))
	doc := buildString(test, loopTemplate("", bands), emptyRows(3))
	for _, one := range []struct {
		text string
		top  float64
	}{{"S", 85}, {"F", 79}, {"C", 73}} {
		if got := topOf(doc.Pages[0], one.text); got != one.top {
			test.Errorf("%s is at %g, want %g", one.text, got, one.top)
		}
	}

	// Seven rows leave 8 pt above the footers, and the summary needs 10.
	doc = buildString(test, loopTemplate("", bands), emptyRows(7))
	if got := len(doc.Pages); got != 2 {
		test.Errorf("pages = %d, want the summary on a second one", got)
	}
}

// Every open group is closed at the end of the report, innermost first.
func TestTheLastOuterGroupIsClosed(test *testing.T) {
	src := loopTemplate(nestedMembers, twoLevels("", "")+
		band("summary", "height=6", shown("END")))
	doc := buildString(test, src, nestedRows([2]int{1, 1}))
	wantPages(test, doc, [][]string{{"A1", "B1", "r1", "b1", "a1", "END"}})
}

// The rules that keep content together measure what the record loop
// would place: the titles, and the summaries, of the groups inside as well.
// See doc/layout.md#keeping-content-together.
func TestTheKeepRulesSeeNestedGroups(test *testing.T) {
	// The run of A is two runs of B, so it is 48 pt tall.
	run := nestedRows([2]int{1, 1}, [2]int{1, 2})
	all := []string{"A1", "B1", "r1", "b1", "B2", "r2", "b2", "a1"}
	for _, one := range []struct {
		name, outer string
		height      int
		want        [][]string
	}{
		{"keeptogether fits", "keeptogether=#true", 42, [][]string{all}},
		{"keeptogether moves", "keeptogether=#true", 43, [][]string{{}, all}},
		// Two rows, and the bands above the second of them, are 36 pt.
		{"minrows fits", "minrows=2", 54,
			[][]string{all[:6], all[6:]}},
		{"minrows moves", "minrows=2", 55, [][]string{{}, all}},
	} {
		test.Run(one.name, func(test *testing.T) {
			src := loopTemplate(nestedMembers, spacer(one.height)+
				twoLevels(one.outer+" mintailrows=0", "mintailrows=0"))
			wantPages(test, buildString(test, src, run), one.want)
		})
	}
}

// keeptogether folds the variables and restarts the groups as it looks ahead,
// and puts all of it back.
func TestALookaheadLeavesNothingBehind(test *testing.T) {
	src := loopTemplate(nestedMembers+
		`  variable "total" expr="1" calc="sum" reset="group" resetgrp="A"
  variable "runs" expr="1" calc="sum" iter="group" itergrp="B"
`, groupA("keeptogether=#true mintailrows=2",
		band("summary", "height=6",
			said("'a%d %s %s %d' % (a, total, runs, A_COUNT)")),
		`group "B" expr="b" keeptogether=#true {`+"\n",
		band("title", "height=6", said("'B%d %s %d' % (b, runs, B_COUNT)")),
		band("detail", "height=6",
			said("'r%d %s %d' % (ITEM_NUMBER, total, REPORT_COUNT)")),
		"}\n"))
	doc := buildString(test, src,
		nestedRows([2]int{1, 1}, [2]int{1, 2}, [2]int{2, 2}))
	wantPages(test, doc, [][]string{{
		"B1 1 0", "r1 1 0", "B2 2 0", "r2 2 1", "a1 2 2 2",
		"B2 3 0", "r3 1 2", "a2 1 3 1",
	}})
}

// mintailrows moves the last rows of a run onto the frame of its summary.
// The test is made once, at the first row from which no more are left.
// See doc/layout.md#group-minrows-and-mintailrows.
func TestMinTailRowsMovesRowsWithTheSummary(test *testing.T) {
	summary := band("summary", "height=10", shown("S"))
	hidden := numbered(`height=10 printwhen="ITEM_NUMBER % 2"`)
	for _, one := range []struct {
		name, props, row string
		count            int
		want             [][]string
	}{
		{"default", "", numbered("height=30"), 3,
			[][]string{{"r1", "r2"}, {"r3", "S"}}},
		{"two", "mintailrows=2", numbered("height=30"), 3,
			[][]string{{"r1"}, {"r2", "r3", "S"}}},
		{"none", "mintailrows=0", numbered("height=30"), 3,
			[][]string{{"r1", "r2", "r3"}, {"S"}}},
		{"more than an empty frame", "mintailrows=3", numbered("height=30"), 4,
			[][]string{{"r1"}, {"r2", "r3", "r4"}, {"S"}}},
		{"printed rows only", "mintailrows=2", hidden, 18,
			[][]string{{"r1", "r3", "r5", "r7", "r9", "r11", "r13"},
				{"r15", "r17", "S"}}},
	} {
		test.Run(one.name, func(test *testing.T) {
			src := loopTemplate(keyedMembers,
				groupA(one.props, summary, one.row))
			keys := make([]int, one.count)
			wantPages(test, buildString(test, src, keyedRows(keys...)), one.want)
		})
	}
}

// mintailrows counts the rows left in an outer run
// through the runs inside it, and measures their titles and summaries.
//
// From the first of the last two rows, the run is 36 pt tall.
func TestMinTailRowsSeesNestedGroups(test *testing.T) {
	run := nestedRows([2]int{1, 1}, [2]int{1, 1}, [2]int{1, 2})
	all := []string{"A1", "B1", "r1", "r2", "b1", "B2", "r3", "b2", "a1"}
	for _, one := range []struct {
		height int
		want   [][]string
	}{
		{36, [][]string{all}},
		{37, [][]string{all[:3], all[3:]}},
	} {
		src := loopTemplate(nestedMembers, spacer(one.height)+
			twoLevels("mintailrows=2", "mintailrows=0"))
		wantPages(test, buildString(test, src, run), one.want)
	}
}

// A row that its own eject node moves is not moved again by mintailrows:
// the column it lands in is empty, and no page is left blank.
func TestAnEjectNodeAndMinTailRowsEjectOnce(test *testing.T) {
	src := loopTemplate(keyedMembers, groupA("",
		band("summary", "height=10", shown("S")),
		numbered("height=60", `eject type="page" when="ITEM_NUMBER > 1"`)))
	doc := buildString(test, src, keyedRows(1, 1, 1))
	wantPages(test, doc, [][]string{{"r1"}, {"r2"}, {"r3", "S"}})
}

// A group whose title does not print keeps its rows together all the same.
func TestTheKeepRulesApplyToAGroupWithNoTitle(test *testing.T) {
	for _, title := range []string{
		"", band("title", `height=6 printwhen="False"`, shown("T")),
	} {
		src := loopTemplate(keyedMembers, spacer(70)+
			groupA("keeptogether=#true", title, numbered("height=10")))
		doc := buildString(test, src, keyedRows(1, 1, 1))
		wantPages(test, doc, [][]string{{}, {"r1", "r2", "r3"}})
	}
}

// inColumns returns the texts of a printout's first page,
// by the left edge that they share.
func inColumns(doc *Printout) map[float64][]string {
	out := map[float64][]string{}
	for _, mark := range texts(doc.Pages[0]) {
		out[mark.Box.Left] = append(out[mark.Box.Left], mark.Lines[0])
	}
	return out
}

// A group that prints no title, and that has columns of its own,
// is measured against the column that its rows go to,
// not against the deepest one. See doc/layout.md#group-keeptogether.
func TestAnUntitledGroupIsMeasuredInItsOwnColumns(test *testing.T) {
	hidden := band("title", `height=6 printwhen="False"`, shown("T"))
	long := []int{1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 2, 2}
	for _, one := range []struct {
		name, props, title string
		keys               []int
		left, right        int
	}{
		{"default", "", "", long, 9, 4},
		{"suppressed title", "", hidden, long, 9, 4},
		{"minrows", "minrows=2", "", long, 9, 4},
		{"keeptogether", "keeptogether=#true", "", long, 9, 4},
		// The second run does not fit below the first, and moves
		// to the next column, not to the next page.
		{"keeptogether moves", "keeptogether=#true", "",
			[]int{1, 1, 1, 1, 1, 2, 2, 2, 2, 2, 2}, 5, 6},
	} {
		test.Run(one.name, func(test *testing.T) {
			src := loopTemplate(keyedMembers, groupA(one.props,
				twoColumns, one.title, numbered("height=10")))
			doc := buildString(test, src, keyedRows(one.keys...))
			if got := len(doc.Pages); got != 1 {
				test.Errorf("pages = %d, want 1", got)
			}
			got := inColumns(doc)
			if len(got[5]) != one.left || len(got[105]) != one.right {
				test.Errorf("columns = %v, want %d rows and %d",
					got, one.left, one.right)
			}
		})
	}
}

// A row that no title and no summary prints beside is kept with nothing:
// it splits as any band does, and it does not stop the columns balancing.
// See doc/layout.md#group-minrows-and-mintailrows.
func TestARowAloneIsNotKeptTogether(test *testing.T) {
	never := func(kind string) string {
		return band(kind, `height=6 printwhen="False"`, shown("X"))
	}
	for _, one := range []struct {
		name, bands string
	}{
		{"none", ""},
		{"suppressed", never("title") + never("summary")},
	} {
		// The last row is the first of its run, or only the last of one.
		for _, last := range []int{1, 2} {
			name := fmt.Sprintf("%s/last key %d", one.name, last)
			test.Run(name, func(test *testing.T) {
				src := loopTemplate(keyedMembers, groupA("", one.bands,
					band("detail", "split=#true", tall(8))))
				doc := buildString(test, src, keyedRows(1, last))
				var lines []int
				for _, page := range doc.Pages {
					for _, mark := range texts(page) {
						lines = append(lines, len(mark.Lines))
					}
				}
				if want := []int{8, 7, 1}; !slices.Equal(lines, want) {
					test.Errorf("lines = %d, want %d", lines, want)
				}

				src = loopTemplate(keyedMembers,
					"    columns count=2 gap=10 balance=#true\n"+
						groupA("", one.bands, numbered("height=10")))
				doc = buildString(test, src,
					keyedRows(1, 1, 1, 1, 1, 1, 1, 1, 1, last))
				got := inColumns(doc)
				if len(got[5]) != 5 || len(got[105]) != 5 {
					test.Errorf("columns = %v, want 5 rows in each", got)
				}
			})
		}
	}
}

// grafted returns a template whose one detail band runs an inline subreport
// of these bands, in columns that begin this far down the page.
func grafted(height int, bands string) string {
	return loopTemplate("  records { member \"rows\" type=\"list\" }\n",
		"    embedded \"sub\" {\n"+keyedMembers+bands+"    }\n"+
			spacer(height-10)+band("detail", "height=10", shown("host")+
			`; subreport embedded="sub" data="rows" inline=#true seq=1`))
}

// graftedRows returns the one record of a grafted template,
// with this many rows of one key.
func graftedRows(count int) []map[string]any {
	rows := make([]any, count)
	for index := range rows {
		rows[index] = map[string]any{"a": 1}
	}
	return []map[string]any{{"rows": rows}}
}

// The columns of an inline subreport begin where the host is filled,
// and the next page offers them more. So none of them is empty there,
// and what belongs together moves to the next page where that holds it.
// See doc/layout.md#extent-and-fill.
func TestAGraftedColumnIsNotEmptyWhereItBegins(test *testing.T) {
	title, row := band("title", "height=10", shown("T")), numbered("height=10")
	for _, one := range []struct {
		name, bands string
		height      int
		rows        int
		want        []string
	}{
		{"a title with its first row", groupA("", title, row), 75, 3,
			[]string{"T", "r1", "r2", "r3"}},
		{"keeptogether", groupA("keeptogether=#true", title, row), 60, 4,
			[]string{"T", "r1", "r2", "r3", "r4"}},
		{"the last row with its summary", groupA("", row,
			band("summary", "height=10", shown("S"))), 75, 1,
			[]string{"r1", "S"}},
		{"a require", numbered("height=10",
			`eject when="ITEM_NUMBER == 1" require=50`), 60, 2,
			[]string{"r1", "r2"}},
		{"orphans and widows",
			band("detail", "split=#true orphans=5 widows=5", tall(8)), 60, 1,
			[]string{"a1"}},
	} {
		for _, columns := range []string{"    columns count=1\n", twoColumns} {
			name := one.name + "/" + strings.TrimSpace(columns)
			test.Run(name, func(test *testing.T) {
				doc := buildString(test, grafted(one.height,
					columns+one.bands), graftedRows(one.rows))
				wantPages(test, doc, [][]string{{"host"}, one.want})
			})
		}
	}
}

// A band that no page holds whole is still cut in a grafted column
// where it is.
func TestABandTooTallIsCutInAGraftedColumn(test *testing.T) {
	doc := buildString(test, grafted(60, "    columns count=1\n"+
		band("detail", "split=#true orphans=5 widows=15", tall(18))),
		graftedRows(1))
	wantPages(test, doc, [][]string{{"host", "a1"}, {"a6"}})
}

// What a later page offers a grafted column counts all that began it lower
// on this page: the host's bands, a swapped title, and the columns around it.
//
// The band is as tall as a page, so less than all of it would cut the band.
func TestTheLeadOfAGraftedColumnAddsUp(test *testing.T) {
	whole := "    columns count=1\n" +
		band("detail", "split=#true orphans=15", tall(15))
	swapped := strings.Replace(grafted(20, whole), "title height=10",
		"title swapheader=#true height=10", 1)
	inner := "    embedded \"inner\" {\n" + keyedMembers + whole + "    }\n"
	nested := grafted(50, inner+"    columns count=1\n"+
		band("detail", "height=10", shown("mid")+
			`; subreport embedded="inner" data="[{'a': 1}]" inline=#true seq=1`))
	for _, one := range []struct {
		name, src string
		first     []string
	}{
		{"below a swapped title", swapped, []string{"host"}},
		{"inside a grafted column", nested, []string{"host", "mid"}},
	} {
		test.Run(one.name, func(test *testing.T) {
			doc := buildString(test, one.src, graftedRows(1))
			wantPages(test, doc, [][]string{one.first, {"a1"}})
		})
	}
}

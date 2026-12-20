package sr

import (
	"reflect"
	"strings"
	"testing"
)

// The tests here hold doc/layout.md#pages: a page that ends
// with nothing drawn on it is left out of the document,
// and the page that follows takes its number.

// pagesTemplate returns a report on a page 200 by 60 with 5 pt margins.
//
// The frame is 50 pt tall, size 5 sets a line 6 pt tall,
// and every band here is one line, so the arithmetic is whole.
func pagesTemplate(members, bands string) string {
	return `report name="t" {
  font "body" file="Go-Regular.ttf" size=5
` + members + `
  layout width=200 height=60 leftmargin=5 rightmargin=5 \
         topmargin=5 bottommargin=5 {
    style font="body" color="black"
` + bands + `
  }
}`
}

// notesLayout is an embedded layout of one detail band that shows n.
const notesLayout = `
    embedded "notes" {
      records { member "n" type="int" }
      detail height=6 { field expr="'note %d' % n" left=0 top=0 height=6 }
    }
`

// sheetLayout is an embedded layout with no records of its own.
// Its one row shows what it is called with and the page it lands on.
const sheetLayout = `
    embedded "sheet" {
      parameter "tag" type="string"
      detail height=6 {
        field expr="'%s pn %d' % (tag, PAGE_NUMBER)" left=0 top=0 height=6
      }
    }
`

// keyedByG declares the one member g, a string.
const keyedByG = `  records { member "g" type="string" }`

// hostBands returns notesLayout and a detail band that runs a subreport.
func hostBands(subreport string) string {
	return notesLayout + `
    detail height=6 {
      field text="host" left=0 top=0 height=6
      ` + subreport + `
    }
`
}

// keyedByGRows returns one record for each value of g.
func keyedByGRows(keys ...string) []map[string]any {
	out := make([]map[string]any, len(keys))
	for index, key := range keys {
		out[index] = map[string]any{"g": key}
	}
	return out
}

// wantNumbers compares the page numbers with what a test expects.
func wantNumbers(test *testing.T, doc *Printout, want []int) {
	test.Helper()
	if got := pageNumbers(doc); !reflect.DeepEqual(got, want) {
		test.Errorf("page numbers = %v, want %v", got, want)
	}
}

// The page that the host resumes on after its last child holds nothing,
// so it is left out, and the document ends on the child's last page.
func TestNoPageFollowsTheLastChild(test *testing.T) {
	src := pagesTemplate("", hostBands(
		`subreport embedded="notes" seq=1 data="[{'n': 1}] * 9"`))
	doc := buildString(test, src, emptyRows(2))
	wantNumbers(test, doc, []int{1, 2, 3, 4, 5, 6})
	var heads []string
	for _, page := range pageTexts(doc) {
		heads = append(heads, textAt([][]string{page}, 0, 0))
	}
	want := []string{"host", "note 1", "note 1", "host", "note 1", "note 1"}
	if !reflect.DeepEqual(heads, want) {
		test.Errorf("first texts = %q, want %q", heads, want)
	}
}

// Two children with pages of their own follow each other.
//
// The page between them holds nothing of the host, so it is left out,
// and the pages of the second child take its number.
func TestTwoChildrenWithPagesOfTheirOwnFollowEachOther(test *testing.T) {
	src := pagesTemplate("", hostBands(
		`subreport embedded="notes" seq=1 data="[{'n': 1}]"
      subreport embedded="notes" seq=2 data="[{'n': 2}]"`)+`
    header height=6 {
      field expr="'header pn %d' % PAGE_NUMBER" left=0 top=0 height=6
    }
`)
	doc := buildString(test, src, emptyRows(2))
	wantNumbers(test, doc, []int{1, 2, 3, 4, 5, 6})
	wantPages(test, doc, [][]string{
		{"header pn 1", "host"},
		{"note 1"},
		{"note 2"},
		{"header pn 4", "host"},
		{"note 1"},
		{"note 2"},
	})
}

// A page eject from the page that the host resumed on leaves that page out.
//
// The band of each record asks for a page of its own, and the page
// that the host resumed on holds nothing yet, so the eject leaves it out
// rather than ending it empty.  The page after it is built in the context
// of the new record, and the page that a group run is on advances once,
// not twice.  FINAL.PAGE_NUMBER is the last page in the document.
func TestAPageEjectFromThePageResumedOnLeavesItOut(test *testing.T) {
	src := pagesTemplate(keyedByG, notesLayout+`
    group "g" expr="g" {
      detail height=6 {
        eject when="REPORT_COUNT > 0"
        field expr="'row %s gpn %d' % (g, g_PAGE_NUMBER)" \
              left=0 top=0 height=6
        subreport embedded="notes" seq=1 data="[{'n': 1}]"
      }
    }
    header height=6 {
      field expr="'header %s pn %d of %d' % \
                  (THIS.g, PAGE_NUMBER, FINAL.PAGE_NUMBER)" \
            evaltime="report" text="header x pn 9 of 9" \
            left=0 top=0 height=6
    }
`)
	doc := buildString(test, src, keyedByGRows("a", "a"))
	wantNumbers(test, doc, []int{1, 2, 3, 4})
	wantPages(test, doc, [][]string{
		{"header a pn 1 of 4", "row a gpn 1"},
		{"note 1"},
		{"header a pn 3 of 4", "row a gpn 2"},
		{"note 1"},
	})
}

// A host that draws nothing prints only the pages of its children.
//
// The host only runs the child, once for each group run that has rows
// for it.  A template converted from PythonReports does this where
// the subreport ran inline there.  The host's bands are placed and
// draw nothing, so every page of the host is left out.
func TestAHostThatDrawsNothingPrintsOnlyItsChildsPages(test *testing.T) {
	src := pagesTemplate(keyedByG, sheetLayout+`
    group "g" expr="g" {
      detail height=0
      summary height=0 printwhen="g != 'b'" {
        subreport embedded="sheet" seq=1 data="[{}]" {
          arg "tag" value="g"
        }
      }
    }
`)
	doc := buildString(test, src, keyedByGRows("a", "a", "b", "c"))
	wantNumbers(test, doc, []int{1, 2})
	wantPages(test, doc, [][]string{{"a pn 1"}, {"c pn 2"}})
}

// An empty last page is left out where a page comes before it.
//
// The title asks for a page of its own, and no record follows it,
// so the page after it holds nothing but its header and footer.
// A report with no band at all keeps its only page.
// See doc/layout.md#the-end-of-the-report.
func TestAnEmptyLastPageIsLeftOutWhereAPageComesBeforeIt(test *testing.T) {
	furniture := `
    header height=6 { field text="header" left=0 top=0 height=6 }
    footer height=6 { field text="footer" left=0 top=0 height=6 }
    detail height=6 { field text="row" left=0 top=0 height=6 }
`
	title := `
    title height=6 { eject; field text="title" left=0 top=0 height=6 }
`
	none := []map[string]any{}
	doc := buildString(test, pagesTemplate("", furniture+title), none)
	wantPages(test, doc, [][]string{{"header", "title", "footer"}})
	doc = buildString(test, pagesTemplate("", furniture), none)
	wantPages(test, doc, [][]string{{"header", "footer"}})
}

// An empty child leaves no page where the document has none yet.
//
// The host draws nothing, and its first page is left out as the first
// child runs.  That child has no rows, so its page is empty too,
// and the document has no page yet when it ends.  It is left out
// all the same, because the pages of the host are still to come.
func TestAnEmptyChildLeavesNoPageWhereTheDocumentHasNone(test *testing.T) {
	src := pagesTemplate(keyedByG, sheetLayout+`
    group "g" expr="g" {
      detail height=0
      summary height=0 {
        subreport embedded="sheet" seq=1 \
                  data="[] if g == 'a' else [{}]" {
          arg "tag" value="g"
        }
      }
    }
`)
	doc := buildString(test, src, keyedByGRows("a", "b", "c"))
	wantPages(test, doc, [][]string{{"b pn 1"}, {"c pn 2"}})
}

// A run begun on a page left out opens again on the page that follows,
// so its page number is 1 on its first page in the document.
//
// The title of run b draws nothing and lands on the page that the host
// resumed on, so the run has begun there.  Its detail's eject then
// leaves that page out, and the page that follows is the run's first.
func TestARunBegunOnAPageLeftOutOpensAgain(test *testing.T) {
	src := pagesTemplate(keyedByG, notesLayout+`
    group "g" expr="g" {
      title height=0
      detail height=6 {
        eject when="REPORT_COUNT > 0"
        field expr="'row %s gpn %d pn %d' % (g, g_PAGE_NUMBER, PAGE_NUMBER)" \
              left=0 top=0 height=6
        subreport embedded="notes" seq=1 data="[{'n': 1}]"
      }
    }
`)
	doc := buildString(test, src, keyedByGRows("a", "b"))
	wantPages(test, doc, [][]string{
		{"row a gpn 1 pn 1"},
		{"note 1"},
		{"row b gpn 1 pn 3"},
		{"note 1"},
	})
}

// A deferral on a page left out is never set.
//
// The page that the host resumes on after the first record's child
// has its header built for that record, with the deferred field second.
// On the page that takes its number the field is first and the row
// second, so to set the field where the first page had it would
// overwrite the row.
func TestADeferralOnAPageLeftOutIsNeverSet(test *testing.T) {
	members := `  records { member "name" type="string" }`
	src := pagesTemplate(members, notesLayout+`
    detail height=6 {
      eject when="REPORT_COUNT > 0"
      field expr="'row %s' % name" left=0 top=0 height=6
      subreport embedded="notes" seq=1 data="[{'n': 1}]"
    }
    header height=6 {
      field text="first" printwhen="name == 'a'" \
            left=0 top=0 width=20 height=6
      field expr="'pn %d' % FINAL.PAGE_NUMBER" evaltime="page" text="pn 9" \
            left=30 top=0 width=20 height=6
    }
`)
	rows := []map[string]any{{"name": "a"}, {"name": "b"}}
	doc := buildString(test, src, rows)
	wantPages(test, doc, [][]string{
		{"first", "pn 1", "row a"},
		{"note 1"},
		{"pn 3", "row b"},
		{"note 1"},
	})
}

// A deferral on a page left out is never evaluated.
//
// The header's second field prints only on the page that the host
// resumes on after the first record's child, which is left out.
// Its value cannot be evaluated, so the build fails if anything tries.
func TestADeferralOnAPageLeftOutIsNeverEvaluated(test *testing.T) {
	members := `  records { member "name" type="string" }`
	src := pagesTemplate(members, notesLayout+`
    detail height=6 {
      eject when="REPORT_COUNT > 0"
      field expr="'row %s' % name" left=0 top=0 height=6
      subreport embedded="notes" seq=1 data="[{'n': 1}]"
    }
    header height=6 {
      field expr="FINAL.PAGE_NUMBER // 0" evaltime="page" text="9" \
            printwhen="name == 'a' and PAGE_NUMBER == 3" \
            left=0 top=0 width=20 height=6
    }
`)
	rows := []map[string]any{{"name": "a"}, {"name": "b"}}
	doc := buildString(test, src, rows)
	wantPages(test, doc, [][]string{
		{"row a"}, {"note 1"}, {"row b"}, {"note 1"},
	})
}

// With ownpageno, the page numbers of the host are its own.
//
// The page that the host resumes on after the last child is left out,
// so the report ends on page 1 of the host however many the child takes.
func TestAChildsOwnNumbersLeaveTheHostItsLastPage(test *testing.T) {
	bands := strings.Replace(
		hostBands(`subreport embedded="notes" seq=1 `+
			`data="[{'n': 1}] * 9" ownpageno=#true`),
		`field text="host"`,
		`field expr="'host %d of %d' % (PAGE_NUMBER, FINAL.PAGE_NUMBER)" `+
			`evaltime="report" text="host 9 of 9"`, 1)
	doc := buildString(test, pagesTemplate("", bands), emptyRows(1))
	wantNumbers(test, doc, []int{1, 1, 2})
	if got := pageTexts(doc); len(got) == 0 ||
		!reflect.DeepEqual(got[0], []string{"host 1 of 1"}) {
		test.Errorf("pages =\n%s\nwant the first to hold \"host 1 of 1\"",
			showPages(got))
	}
}

// An xref on a page left out names nothing.
//
// Only the page that the host resumed on has the xref in its header,
// and the outline entry it names never prints.  The build would
// refuse the xref if that page stayed in.
func TestAnXrefOnAPageLeftOutNamesNothing(test *testing.T) {
	src := pagesTemplate("",
		hostBands(`subreport embedded="notes" seq=1 data="[{'n': 1}]"`)+`
    header height=6 printwhen="PAGE_NUMBER > 1" {
      xref type="outline" target="'gone'" height=5
    }
    summary height=6 printwhen="False" {
      outline title="'Gone'" name="'gone'"
    }
`)
	doc := buildString(test, src, emptyRows(1))
	wantPages(test, doc, [][]string{{"host"}, {"note 1"}})
}

// A page ended at a group break reads the run that ended.
//
// The child runs before the first band of each new record and ends
// the host's page, which holds nothing of that record.  So the footer
// reads the previous record, and the new run begins where the host
// resumes: its page number is 1 there.  The first page holds no band
// at all, so it is left out.
// See doc/layout.md#what-a-header-or-footer-sees.
func TestAPageEndedAtAGroupBreakReadsTheRunThatEnded(test *testing.T) {
	src := pagesTemplate(keyedByG, notesLayout+`
    group "g" expr="g" {
      detail height=6 {
        field expr="'row %s gpn %d' % (g, g_PAGE_NUMBER)" \
              left=0 top=0 height=6
        subreport embedded="notes" seq=-1 data="[{'n': 1}]"
      }
    }
    footer height=6 {
      field expr="'footer %s gpn %d' % \
                  (THIS.g if THIS else None, g_PAGE_NUMBER)" \
            left=0 top=0 height=6
    }
`)
	doc := buildString(test, src, keyedByGRows("a", "b"))
	wantPages(test, doc, [][]string{
		{"note 1"},
		{"row a gpn 1", "footer a gpn 1"},
		{"note 1"},
		{"row b gpn 1", "footer b gpn 1"},
	})
}

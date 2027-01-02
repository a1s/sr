package build

import (
	"github.com/a1s/sr/internal/expr"
	"github.com/a1s/sr/printout"
)

// The record loop decides two things that outlast one band:
// what a footer reads while nothing of a record is placed yet,
// and which pages are in the document at all.
//
// A record enters the loop before any band of it is placed, and an eject
// in between ends a page that holds none of it. That page's footers,
// and the deferred values its end resolves, read the record before:
// see doc/layout.md#what-a-header-or-footer-sees. And a page that no band
// draws on is left out where certain things end it: see doc/layout.md#pages.

// outgoing is what a footer reads of the record before the one entering,
// until a band of that one is placed.
//
// Only what the record's arrival changes is kept: the previous record,
// and at a group break every group of the break as its ended run left it.
// What an eject advances is not, so the footer of a second eject
// before the band reads the counters and the page's totals as they stand.
type outgoing struct {
	// record is the previous record, or nil before the first.
	record     *expr.Record
	itemNumber int
	// counts and pages are each breaking group's _COUNT and _PAGE_NUMBER.
	counts map[string]int
	pages  map[string]int
	// vars are the variables the break resets, as the ended runs left them.
	vars []savedVar
}

// leaving returns what a footer reads of the record before the one entering.
//
// It is taken once the break's summaries have been placed,
// and before the record advances or any group starts again. breakLevel is
// the outermost group the record breaks, or -1 where it breaks none.
func (eng *engine) leaving(breakLevel int) *outgoing {
	was := &outgoing{record: eng.ctx.record, itemNumber: eng.ctx.itemNumber}
	if breakLevel < 0 {
		return was
	}
	was.counts = map[string]int{}
	was.pages = map[string]int{}
	for _, group := range eng.groups[breakLevel:] {
		was.counts[group.Name] = eng.ctx.groupCount[group.Name]
		was.pages[group.Name] = eng.ctx.groupPageNumber[group.Name]
		was.vars = append(was.vars, eng.ctx.saveResets(group.Name)...)
	}
	return was
}

// beforeTheRecord builds what build builds reading the record before the one
// that entered the loop, where nothing of that one is placed yet.
//
// Only what outgoing keeps is put in place, and every other name reads
// as it stands, as an eject since the record entered the loop has left it.
// Everything is put back afterwards.
func (eng *engine) beforeTheRecord(build func() error) error {
	was := eng.outgoing
	if was == nil {
		return build()
	}
	ctx := eng.ctx
	record, item := ctx.record, ctx.itemNumber
	counts := make(map[string]int, len(was.counts))
	pages := make(map[string]int, len(was.pages))
	for name := range was.counts {
		counts[name] = ctx.groupCount[name]
		pages[name] = ctx.groupPageNumber[name]
	}
	live := make([]savedVar, len(was.vars))
	for index, one := range was.vars {
		live[index] = savedVar{
			state: one.state,
			saved: one.state.acc.Snapshot(),
		}
	}

	ctx.record, ctx.itemNumber = was.record, was.itemNumber
	for name, count := range was.counts {
		ctx.groupCount[name] = count
	}
	for name, number := range was.pages {
		ctx.groupPageNumber[name] = number
	}
	for _, one := range was.vars {
		one.state.acc.Restore(one.saved)
	}
	defer func() {
		ctx.record, ctx.itemNumber = record, item
		for name, count := range counts {
			ctx.groupCount[name] = count
		}
		for name, number := range pages {
			ctx.groupPageNumber[name] = number
		}
		for _, one := range live {
			one.state.acc.Restore(one.saved)
		}
	}()
	return build()
}

// begun notes that a band of the record that entered the loop is placed.
//
// An eject is built as any other from here on, and the first levels groups,
// which the band belongs to, have begun on this page with their folds.
func (eng *engine) begun(levels int) {
	eng.outgoing = nil
	for level := 0; level < levels; level++ {
		eng.groupOpening[level] = false
		eng.groupFold[level] = nil
	}
}

// placed notes a band committed to the fill of a frame.
//
// A band that draws anything makes the page one that is not empty. A band
// an inline subreport places is something of its host's band on the page
// too, so every engine printing on the page begins what its band begins.
func (eng *engine) placed(measured *measurement) {
	eng.drew(measured)
	eng.owner().sheet.carries = true
	for _, part := range eng.chain() {
		part.begun(part.beginning)
	}
}

// drew marks the page as one a band has drawn on, where the band drew
// anything: a mark, or an outline entry. A header or footer does not count.
func (eng *engine) drew(measured *measurement) {
	if len(measured.drafts) > 0 || measured.outline != nil {
		eng.owner().sheet.drawn = true
	}
}

// rolled returns the folds an eject rolls back, in the order they were applied.
//
// In each engine printing on the page, outermost first: the folds of its
// groups that are still opening with no title to carry them, then the folds
// of its band that is not placed yet while that band's negative-seq
// subreports run, and last the folds of the band that causes the eject.
// The eject undoes them in the reverse order, since each was taken
// with the ones before it applied, and applies them again in this one.
// See doc/layout.md#rollback.
func (eng *engine) rolled(band []*fold) []*fold {
	var out []*fold
	for _, part := range eng.chain() {
		for _, waiting := range part.groupFold {
			if waiting != nil {
				out = append(out, waiting)
			}
		}
		out = append(out, part.unplaced...)
	}
	return append(out, band...)
}

// pageState is how the page being built began, and whether a band has drawn
// on it, which is what leaving it out needs to know.
//
// Nothing but its headers is drawn on a page that is left out,
// so what opening it did to the engines' state is all there is to undo.
type pageState struct {
	page *printout.Page
	// drawn is whether a band placed on the page has drawn anything.
	drawn bool
	// carries is whether a band that fits nowhere on the page
	// is carried to the next one: a band has been placed on this page,
	// or it is the first. See doc/layout.md#placing-a-band.
	carries bool
	// resumed is whether a host resumed on the page after a subreport
	// with pages of its own.
	resumed bool
	// xrefs is how many outline xrefs the document had
	// before the page's headers were built, which may add more.
	xrefs int
	// advanced is each group page number opening the page advanced.
	advanced []advancedGroup
}

// advancedGroup is one group page number a page advanced, and what to.
type advancedGroup struct {
	eng    *engine
	name   string
	number int
}

// dropPage leaves out the page being built, which no band has drawn on.
//
// Its number is not used: PAGE_NUMBER goes back by one, and so does each
// group's _PAGE_NUMBER that the page advanced and no break has started again
// since, so the page that follows takes the number this one had.
// What its headers registered goes with them: their deferred values,
// and the outline xrefs they built. The scopes the page began stay begun,
// and what was counted on it stays counted.
//
// A group run whose first band was placed on the page, which drew nothing,
// is opening again: it is any run that is not one whose page number the page
// advanced. So the page that follows is not its second, and its number is 1
// there. See doc/layout.md#pages.
func (eng *engine) dropPage() {
	owner, chain := eng.owner(), eng.chain()
	sheet := owner.sheet
	pages := eng.out.Pages
	if count := len(pages); count > 0 && pages[count-1] == sheet.page {
		eng.out.Pages = pages[:count-1]
	}
	eng.doc.outlineXrefs = eng.doc.outlineXrefs[:sheet.xrefs]
	eng.doc.bands = withoutPage(eng.doc.bands, sheet.page,
		func(band bandSite) *printout.Page { return band.page })
	for _, part := range chain {
		part.dropDeferrals(sheet.page)
	}
	owner.ctx.pages.number--

	carried := map[*engine]map[string]bool{}
	for _, one := range sheet.advanced {
		if one.eng.ctx.groupPageNumber[one.name] != one.number {
			continue
		}
		one.eng.ctx.groupPageNumber[one.name] = one.number - 1
		if carried[one.eng] == nil {
			carried[one.eng] = map[string]bool{}
		}
		carried[one.eng][one.name] = true
	}
	for _, part := range chain {
		for level, group := range part.groups {
			if !carried[part][group.Name] {
				part.groupOpening[level] = true
			}
		}
	}
}

// dropDeferrals forgets every deferral placed on a page that is left out.
func (eng *engine) dropDeferrals(page *printout.Page) {
	for scope, waiting := range eng.pending {
		eng.pending[scope] = withoutPage(waiting, page,
			func(deferred *deferral) *printout.Page { return deferred.page })
	}
}

// withoutPage removes the items on a page from the end of a list.
//
// A band or a deferral notes the page it is placed on, which is
// always the last page opened. So the items on the page being built are
// at the end of each list, and the items before them are not examined.
// The items removed are cleared, so that the list does not keep them.
func withoutPage[Item any](
	items []Item, page *printout.Page, pageOf func(Item) *printout.Page,
) []Item {
	end := len(items)
	for end > 0 && pageOf(items[end-1]) == page {
		end--
	}
	clear(items[end:])
	return items[:end]
}

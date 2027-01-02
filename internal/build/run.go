package build

import (
	"fmt"

	"github.com/a1s/sr/internal/expr"
	"github.com/a1s/sr/internal/geom"
	"github.com/a1s/sr/internal/tmpl"
	"github.com/a1s/sr/printout"
	"go.starlark.net/starlark"
)

// run is the whole build: the title, the record loop, the summary,
// and the closing footers.
func (eng *engine) run() error {
	layout := eng.report.Layout
	if eng.frames == nil {
		eng.frames = buildFrames(eng, layout)
	}

	for group := layout.Body.Group; group != nil; group = group.Group {
		eng.groups = append(eng.groups, group)
		eng.groupKey = append(eng.groupKey, nil)
		eng.groupOpen = append(eng.groupOpen, false)
		eng.groupOpening = append(eng.groupOpening, false)
		eng.groupFold = append(eng.groupFold, nil)
		eng.groupTailed = append(eng.groupTailed, false)
	}
	if eng.fixedKeys = eng.keysAreFixed(); eng.fixedKeys {
		eng.keys = map[int][]starlark.Value{}
	}

	// Everything built before the first record enters the loop reads
	// that record ahead: see doc/layout.md#before-the-first-record.
	if len(eng.records) > 0 {
		eng.ctx.first = eng.records[0]
	}

	// Every variable is seeded from init, and iter="report" fires once,
	// before the title band is built, so both are available to it.
	if err := eng.ctx.begin(); err != nil {
		return err
	}

	// A swapheader title is placed above the page header,
	// so the page has to know about it before its frames are opened.
	// An inline subreport prints on a page that is already open,
	// with a header that is already reserved, so it has neither to do.
	if !eng.inline {
		if title := layout.Body.Title; title != nil && title.SwapHeader {
			eng.swapTitle = title
		}
		if err := eng.startPage(false, nil); err != nil {
			return err
		}
		// No eject began the first page, so a band that fits nowhere on it
		// is carried to the next one: see doc/layout.md#placing-a-band.
		eng.sheet.carries = true
	}
	if title := layout.Body.Title; title != nil {
		if err := eng.placeReportTitle(title); err != nil {
			return err
		}
	}

	for index := range eng.records {
		if err := eng.consume(index); err != nil {
			return err
		}
	}

	// The last record's detail is committed, then every remaining
	// group summary innermost-first, then the report's summary.
	if err := eng.closeGroups(0); err != nil {
		return err
	}

	// The frames have everything they are going to get, so a balanced one
	// spreads its last fragment now -- before the summary, which is placed
	// below it and has to start at the balanced bottom.
	eng.balanceOwn()

	if summary := layout.Body.Summary; summary != nil {
		if err := eng.placeSummary(summary); err != nil {
			return err
		}
	}

	// The closing footers are placed before anything is resolved,
	// because a footer registers deferrals of its own --
	// the page count in a page footer is one.
	//
	// A last page that no band has drawn on is left out instead, where
	// the document has a page before it: see doc/layout.md#pages.
	// A subreport's last page is left out whatever comes before it,
	// since its host may yet add pages, and the report's last page
	// is still to come either way.
	if !eng.inline {
		if !eng.sheet.drawn && (eng.depth > 0 || len(eng.out.Pages) > 1) {
			eng.dropPage()
		} else if err := eng.closePage(); err != nil {
			return err
		}
	}

	// The last page, column and group end without an eject,
	// so their deferrals resolve here. For an inline subreport that is every
	// deferral it still holds: its report scope ends with the invocation, and
	// its page and column scopes belong to a host it cannot see the end of --
	// once the invocation is over it has no band left to contribute, so
	// nothing it registered is still outstanding. A deferred value that
	// has to read the host's final page state belongs on a host band.
	if err := eng.resolveScope("column"); err != nil {
		return err
	}
	if err := eng.resolveScope("page"); err != nil {
		return err
	}
	for _, group := range eng.groups {
		if err := eng.resolveScope(group.Name); err != nil {
			return err
		}
	}
	if err := eng.resolveScope("report"); err != nil {
		return err
	}

	// The report-scoped reset is nominal: nothing is built after it.
	return eng.ctx.reset(tmpl.ScopeReport, "")
}

// startPage opens a page.
//
// Reserve the header and footer of every frame,
// and place the headers outermost first.
//
// resumed says whether the page is one a host resumes on after a subreport
// with pages of its own, and advanced is each group page number that
// opening it advanced: both are what leaving the page out needs.
func (eng *engine) startPage(resumed bool, advanced []advancedGroup) error {
	sheet := &printout.Page{Kind: "page", Number: eng.ctx.pages.number}
	sheet.SetGeometry(eng.pageGeometry(), eng.out.Header.Page)
	eng.doc.page = sheet
	eng.out.Pages = append(eng.out.Pages, sheet)
	eng.sheet = pageState{
		page:     sheet,
		resumed:  resumed,
		xrefs:    len(eng.doc.outlineXrefs),
		advanced: advanced,
	}

	page := eng.frames.page
	page.outerTop = eng.report.Layout.TopMargin
	eng.frames.walk(func(fr *frame) {
		fr.column = 0
		// A balanced fragment is what one page holds, so it starts here,
		// and a grafted frame is back at the top of the host's.
		fr.fragment = nil
		fr.graftTop = 0
		fr.lead = 0
		if fr.parent != nil {
			fr.left = fr.parent.left
			if fr.columnCount > 1 {
				fr.width = columnWidth(fr.parent.width, fr.columnCount, fr.columnGap)
			} else {
				fr.width = fr.parent.width
			}
		}
	})

	if title := eng.swapTitle; title != nil {
		eng.swapTitle = nil
		return eng.placeSwappedTitle(title)
	}
	return openFrames(page)
}

// placeSwappedTitle places a swapheader title, and opens the page's frames.
//
// The title goes at the top of the page frame, and that page's header is
// reserved below it. Content on page 1 starts that much lower than on a later
// page, so no column of the page counts as empty.
//
// A title taller than the page frame is an overflow. Where that is allowed,
// it is placed as a title that is not swapped would be, below the page header.
// See doc/layout.md#swapheader-and-swapfooter.
func (eng *engine) placeSwappedTitle(sec *tmpl.Section) error {
	page := eng.frames.page
	page.top, page.bottom = page.outerTop, page.outerBottom
	page.fillY = page.top
	room := geom.Round(page.outerBottom - page.outerTop)
	measured, err := eng.measureSection(sec, eng.frames.scopesOf[sec], page, room)
	if err != nil {
		return err
	}
	eng.swapPrinted = measured.printed
	if !measured.printed {
		return openFrames(page)
	}
	if !geom.Fits(measured.height, room) {
		if err := eng.tooTall(measured, room); err != nil {
			return err
		}
		if err := openFrames(page); err != nil {
			return err
		}
		eng.commit(measured, page, page.fillY)
		eng.placed(measured)
		return nil
	}
	eng.commit(measured, page, page.outerTop)
	eng.drew(measured)
	page.outerTop = geom.Round(page.outerTop + measured.height)
	eng.frames.walk(func(fr *frame) { fr.lead = measured.height })
	return openFrames(page)
}

// openFrames reserves header and footer space for a frame and its descendants,
// and places the headers.
//
// Both bands are measured against the context as it stands when the frame
// begins, and a header opens the frame it belongs to. The engine that measures
// them is the frame's own: a frame an inline subreport grafted on is opened by
// the host's page machinery and measured in the child's context, so the bands
// and their styles are read off the frame rather than out of one engine's tree.
func openFrames(fr *frame) error {
	if fr.parent != nil {
		fr.outerTop = fr.parent.top
		if fr.graftTop > fr.outerTop {
			// The invocation started part way down the host's frame,
			// and every column of this one starts there for this page.
			fr.outerTop = fr.graftTop
		}
		fr.outerBottom = fr.parent.bottom
	}
	return fr.open()
}

// open reserves and places a frame's own furniture, and then its children's.
//
// The outer bounds are already set, which is what lets an inline subreport's
// frames be opened where the host is filled rather than where it begins.
func (fr *frame) open() error {
	eng := fr.eng
	fr.top, fr.bottom = fr.outerTop, fr.outerBottom
	fr.fillY = fr.top

	if fr.footer != nil {
		measured, err := eng.measureSection(fr.footer,
			fr.footerScopes, fr, fr.outerBottom-fr.outerTop)
		if err != nil {
			return err
		}
		fr.footerHeight = measured.height
		fr.bottom = geom.Round(fr.outerBottom - measured.height)
	} else {
		fr.footerHeight = 0
	}
	if fr.top > fr.bottom {
		return fmt.Errorf("the header and footer reservations together exceed the frame")
	}

	if fr.header != nil {
		measured, err := eng.measureSection(fr.header,
			fr.headerScopes, fr, fr.bottom-fr.top)
		if err != nil {
			return err
		}
		if measured.printed {
			if geom.Round(fr.top+measured.height) > fr.bottom {
				return fmt.Errorf(
					"the header and footer reservations together exceed the frame")
			}
			eng.commit(measured, fr, fr.top)
			fr.top = geom.Round(fr.top + measured.height)
		}
	}
	fr.fillY = fr.top

	for _, child := range fr.children {
		if err := openFrames(child); err != nil {
			return err
		}
	}
	// A header drawn in a frame inside this one has moved this one's fill.
	fr.start = fr.fillY
	return nil
}

// openGrafted opens the frames an inline subreport just added to a host frame.
//
// They begin where the host is filled rather than where it begins, and stay
// there for the rest of the page: the space above belongs to the host.
// A later page has that space too, which is their lead on this one.
func openGrafted(host *frame, from int) error {
	lead := geom.Round(host.fillY - host.start + host.lead)
	for _, child := range host.children[from:] {
		child.graftTop = host.fillY
		child.outerTop = host.fillY
		child.outerBottom = host.bottom
		walkFrom(child, func(fr *frame) { fr.lead = lead })
		if err := child.open(); err != nil {
			return err
		}
	}
	return nil
}

// closePage places every frame's footer, innermost first.
func (eng *engine) closePage() error {
	return placeFooters(innermostFirst(eng.frames.page))
}

// innermostFirst lists a frame and every frame inside it, innermost first,
// which is the order their footers are placed in.
func innermostFirst(top *frame) []*frame {
	frames := []*frame{}
	var collect func(*frame)
	collect = func(fr *frame) {
		for _, child := range fr.children {
			collect(child)
		}
		frames = append(frames, fr)
	}
	collect(top)
	return frames
}

// placeFooters builds the footers of these frames and places them, in order.
//
// Each is built by the engine that owns its frame, against the outgoing
// context: where nothing of the record that entered the loop is placed yet,
// that reads the record before it.
// See doc/layout.md#what-a-header-or-footer-sees.
func placeFooters(frames []*frame) error {
	for _, fr := range frames {
		if fr.footer == nil {
			continue
		}
		owner := fr.eng
		err := owner.beforeTheRecord(func() error {
			measured, err := owner.measureSection(fr.footer,
				fr.footerScopes, fr, fr.footerHeight)
			if err != nil {
				return err
			}
			if !measured.printed {
				return nil
			}
			// A footer is placed flush against the frame's reserved bottom band.
			owner.commit(measured, fr, geom.Round(fr.outerBottom-measured.height))
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// consume runs the record loop for one record.
//
// From when the record enters the loop until a band of it is placed,
// an eject ends the page of the records before it: its footers read
// the previous record, and at a group break the runs that ended,
// as the break's summaries did, and its headers read the new record.
// See doc/layout.md#what-a-header-or-footer-sees.
func (eng *engine) consume(index int) error {
	// 2. Every group's expr, outermost first, against the new record.
	// The outermost that changed determines the break level,
	// and every group nested inside it breaks too.
	keys, breakLevel, err := eng.breaks(index)
	if err != nil {
		return err
	}
	delete(eng.keys, index-1)

	// 3. For each breaking group, innermost first: its summary,
	// built against the previous record's context, which is still
	// the current one, so it can print its own total.
	if breakLevel >= 0 {
		if err := eng.closeGroups(breakLevel); err != nil {
			return err
		}
	}
	eng.outgoing = eng.leaving(breakLevel)

	// 1. THIS and ITEM_NUMBER advance. For the first record that changes
	// nothing a band reads, since both have read it ahead.
	eng.ctx.record = eng.records[index]
	eng.ctx.itemNumber = index + 1

	if breakLevel >= 0 {
		// 4. Variables reset for the scopes that just ended,
		// and every breaking group's new run begins:
		// it is opening until a band of it is placed.
		if err := eng.restart(breakLevel, keys); err != nil {
			return err
		}
		for level := breakLevel; level < len(eng.groups); level++ {
			group := eng.groups[level]
			eng.groupOpen[level] = true
			eng.groupOpening[level] = true
			eng.groupTailed[level] = false
			eng.groupRuns[group.Name]++
			eng.groupKeys[group.Name][keys[level].String()] = true
		}
		// 5. For each breaking group, outermost first:
		// variables iterate for that scope, then its title.
		for level := breakLevel; level < len(eng.groups); level++ {
			if err := eng.openGroup(level, index); err != nil {
				return err
			}
		}
	}

	// iter="item" folds once per record, whether or not its detail prints,
	// which is what distinguishes it from iter="detail". reset="item" fires
	// first, once per record too.
	itemFold, err := eng.ctx.newFold(tmpl.ScopeItem, "")
	if err != nil {
		return err
	}

	// 6. The detail band's variables iterate, then the detail prints.
	if detail := eng.detailSection(); detail != nil {
		eng.beginning = len(eng.groups)
		err := eng.placeDetail(detail, index, itemFold)
		eng.beginning = 0
		if err != nil {
			return err
		}
	}

	// Whatever printed, the record's runs have begun once it is done.
	eng.begun(len(eng.groups))
	return nil
}

// restart resets the variables of the groups from a level in, innermost first,
// and begins a new run of each with its key and its counters.
func (eng *engine) restart(level int, keys []starlark.Value) error {
	for depth := len(eng.groups) - 1; depth >= level; depth-- {
		name := eng.groups[depth].Name
		if err := eng.ctx.reset(tmpl.ScopeGroup, name); err != nil {
			return err
		}
	}
	for depth := level; depth < len(eng.groups); depth++ {
		name := eng.groups[depth].Name
		eng.groupKey[depth] = keys[depth]
		eng.ctx.groupCount[name] = 0
		eng.ctx.groupPageNumber[name] = 1
	}
	return nil
}

// breaks evaluates every group's key for a record, outermost first,
// and finds the outermost group the record breaks, or -1 for none.
func (eng *engine) breaks(index int) ([]starlark.Value, int, error) {
	keys, err := eng.keysOf(index)
	if err != nil {
		return nil, -1, err
	}
	for level, key := range keys {
		if !eng.groupOpen[level] {
			return keys, level, nil
		}
		same, err := expr.Equal(eng.groupKey[level], key)
		if err != nil || !same {
			return keys, level, nil
		}
	}
	return keys, -1, nil
}

// detailSection is the innermost detail band.
func (eng *engine) detailSection() *tmpl.Section {
	if len(eng.groups) == 0 {
		return eng.report.Layout.Body.Detail
	}
	return eng.groups[len(eng.groups)-1].Detail
}

// closeGroups places the summary of every group from the innermost
// down to level, built against the outgoing record.
func (eng *engine) closeGroups(level int) error {
	if level < 0 {
		return nil
	}
	for depth := len(eng.groups) - 1; depth >= level; depth-- {
		group := eng.groups[depth]
		if !eng.groupOpen[depth] {
			continue
		}
		if group.Summary != nil {
			if err := eng.place(group.Summary); err != nil {
				return err
			}
		}
		// A group's deferrals resolve after its summary,
		// so both read the same final group totals.
		if err := eng.resolveScope(group.Name); err != nil {
			return err
		}
		eng.groupOpen[depth] = false
	}
	return nil
}

// placeReportTitle places the band directly under layout.
//
// A report's own title evaluates its ejects after it is placed,
// so an eject there gives the title a page of its own.
// A group's title is not the exception.
func (eng *engine) placeReportTitle(sec *tmpl.Section) error {
	fr := eng.frames.frameOf[sec]
	// A swapheader title was already placed when the page opened, and a
	// subreport on one is refused at load, so there is nothing to decide.
	prints := eng.swapPrinted
	if !sec.SwapHeader {
		var err error
		if prints, err = eng.bandPrints(sec, fr); err != nil {
			return err
		}
		if err := eng.placeAround(sec, fr, prints); err != nil {
			return err
		}
	}
	if !prints {
		return nil
	}
	return eng.ejects(sec, fr)
}

// placeSummary places the report summary.
//
// The summary may sit below the last page footer.
func (eng *engine) placeSummary(sec *tmpl.Section) error {
	if sec.SwapFooter {
		return eng.placeSwappedSummary(sec)
	}
	return eng.place(sec)
}

// placeSwappedSummary places a swapfooter summary.
//
// The summary goes into the page frame's reserved bottom band,
// and that page's footer and every column footer are placed
// immediately above it. So it needs room above all of them,
// and a page eject happens first where there is not enough.
//
// A summary that fits no page is an overflow. Where that is allowed,
// it is placed as a summary that is not swapped would be. Its page eject
// is the one carry that a band that fits nowhere gets, so it is not made
// from a page that an eject has begun and that has nothing on it.
// See doc/layout.md#swapheader-and-swapfooter.
//
// No subreport hooks here: a swapfooter band is placed outside
// the frame's own fill, and validation refuses a subreport on one.
func (eng *engine) placeSwappedSummary(sec *tmpl.Section) error {
	fr := eng.frames.frameOf[sec]
	prints, err := eng.bandPrints(sec, fr)
	if err != nil || !prints {
		return err
	}
	if err := eng.ejects(sec, fr); err != nil {
		return err
	}
	measured, err := eng.measurePrinting(sec)
	if err != nil {
		return err
	}
	fits := func() bool {
		return geom.Fits(measured.height, geom.Round(fr.contentEnd()-fr.fillY))
	}
	if !fits() && eng.owner().sheet.carries {
		if err := eng.eject(fr, tmpl.EjectPage, toFit); err != nil {
			return err
		}
		if measured, err = eng.measurePrinting(sec); err != nil {
			return err
		}
	}
	if !fits() {
		room := geom.Round(fr.contentEnd() - fr.start + fr.lead)
		if err := eng.tooTall(measured, room); err != nil {
			return err
		}
		eng.commit(measured, fr, fr.fillY)
		eng.placed(measured)
		return nil
	}
	// Placing it moves the frame's bottom up, and the bottom of each frame
	// inside it, so that every footer lands above it.
	fr.outerBottom = geom.Round(fr.outerBottom - measured.height)
	fr.bottom = geom.Round(fr.outerBottom - fr.footerHeight)
	fr.settleBottoms()
	eng.commit(measured, fr, fr.outerBottom)
	eng.drew(measured)
	return nil
}

// openGroup opens one group: its variables iterate, and its title is placed
// after the rules that keep content together have had their say.
//
// The title carries its group's fold, which every eject before it
// is placed rolls back, so the run counts on the page the title lands on.
// Where no title prints, the first band of the run carries the fold.
// See doc/layout.md#rollback.
func (eng *engine) openGroup(level, index int) error {
	group := eng.groups[level]
	groupFold, err := eng.ctx.newFold(tmpl.ScopeGroup, group.Name)
	if err != nil {
		return err
	}
	fr := eng.frames.groupFrame[group]
	prints, err := eng.bandPrints(group.Title, fr)
	if err != nil {
		return err
	}
	if err := eng.keepTogether(level, index, fr, prints, groupFold); err != nil {
		return err
	}
	if !prints {
		eng.groupFold[level] = groupFold
		return nil
	}
	// A band of the title, or of a subreport it runs,
	// begins this run and the runs around it.
	eng.beginning = level + 1
	defer func() { eng.beginning = 0 }()

	// keepTogether has tested the title's eject nodes with its own rules,
	// so that at most one eject results, and they are not tested again.
	return eng.placeAround(group.Title, fr, prints, groupFold)
}

// placeAround places a band between the subreports it carries.
//
// A negative seq puts a subreport's bands in the frame ahead of the band,
// which then follows them. The others go after the whole band, split or not:
// a subreport goes outside the split, not between its fragments.
//
// folds are the band's own folds: see placeMeasured.
func (eng *engine) placeAround(
	sec *tmpl.Section, fr *frame, prints bool, folds ...*fold,
) error {
	if !prints {
		return nil
	}
	if err := eng.runBefore(sec, prints, folds...); err != nil {
		return err
	}
	if err := eng.placeMeasured(sec, fr, folds...); err != nil {
		return err
	}
	return eng.runSubreports(sec, false, prints)
}

// runBefore runs the negative-seq subreports of a band whose folds
// are applied and which is not placed yet, so an eject one of them
// causes rolls those folds back as well.
// See doc/layout.md#where-a-subreports-bands-go.
func (eng *engine) runBefore(sec *tmpl.Section, prints bool, folds ...*fold) error {
	eng.unplaced = folds
	defer func() { eng.unplaced = nil }()
	// An eject since the printwhen was answered has moved the band.
	eng.stand(eng.frames.frameOf[sec])
	return eng.runSubreports(sec, true, prints)
}

// placeDetail iterates detail-scoped variables and places the band,
// rolling the fold back around every eject before it is placed.
//
// itemFold is the record's item-scoped fold, which an eject before the band
// is placed rolls back with the band's own: see doc/layout.md#rollback.
func (eng *engine) placeDetail(
	sec *tmpl.Section, index int, itemFold *fold,
) error {
	fr := eng.frames.frameOf[sec]
	prints, err := eng.detailPrints(sec, fr)
	if err != nil || !prints {
		// A band suppressed by printwhen does not fold or reset
		// detail-scoped variables, but does advance ITEM_NUMBER.
		return err
	}

	// Ejects are evaluated at the beginning of the section,
	// before the band's variables fold. The band's own nodes come first:
	// one that ejects leaves the column empty, and the rule for the tail
	// then ejects no second time from a column with nothing in it.
	if err := eng.ejects(sec, fr, itemFold); err != nil {
		return err
	}
	if err := eng.keepTail(index, fr, itemFold); err != nil {
		return err
	}

	// Step 6 iterates variables before placing because
	// the band's content usually depends on them.
	detailFold, err := eng.ctx.newFold(tmpl.ScopeDetail, "")
	if err != nil {
		return err
	}
	return eng.placeAround(sec, fr, prints, itemFold, detailFold)
}

// detailPrints answers the detail band's printwhen.
//
// The condition reads the detail-scoped variables with the record's fold
// applied. The fold is taken back once it has answered, since the eject nodes
// are tested before the band's variables fold.
func (eng *engine) detailPrints(sec *tmpl.Section, fr *frame) (bool, error) {
	if sec == nil || sec.PrintWhen == nil {
		return sec != nil, nil
	}
	detailFold, err := eng.ctx.newFold(tmpl.ScopeDetail, "")
	if err != nil {
		return false, err
	}
	defer detailFold.undo()
	return eng.bandPrints(sec, fr)
}

func (eng *engine) afterDetail() {
	eng.ctx.reportCount++
	eng.ctx.pageCount++
	eng.ctx.columnCount++
	for _, group := range eng.groups {
		eng.ctx.groupCount[group.Name]++
	}
}

// place measures a band and puts it where it fits.
//
// A band that does not print tests none of its eject nodes:
// see doc/layout.md#eject-nodes.
func (eng *engine) place(sec *tmpl.Section) error {
	fr := eng.frames.frameOf[sec]
	prints, err := eng.bandPrints(sec, fr)
	if err != nil || !prints {
		return err
	}
	if err := eng.ejects(sec, fr); err != nil {
		return err
	}
	return eng.placeAround(sec, fr, prints)
}

// measurePrinting measures a band that prints, where its frame is filled now.
func (eng *engine) measurePrinting(sec *tmpl.Section) (*measurement, error) {
	fr, prints := eng.frames.frameOf[sec], true
	return eng.measureDecided(
		sec, eng.frames.scopesOf[sec], fr, fr.available(), &prints)
}

// placeMeasured places a band that prints, by the branches of
// doc/layout.md#placing-a-band. Each is tried against the frame as it stands.
//
// The printwhen is not asked again on a retry: an eject between them moves
// the frame, and a band cannot appear or vanish part way through being placed.
//
// folds are the band's own folds, which an eject before any of it is placed
// rolls back. Once the head of a split band is placed, the fold belongs
// to that page, and nothing is rolled back after.
func (eng *engine) placeMeasured(
	sec *tmpl.Section, fr *frame, folds ...*fold,
) error {
	measured, err := eng.measurePrinting(sec)
	if err != nil {
		return err
	}
	whole := true
	// move ejects, and measures a band that is still whole where it lands.
	move := func(kind tmpl.EjectType) error {
		if err := eng.eject(fr, kind, toFit, folds...); err != nil {
			return err
		}
		if whole {
			measured, err = eng.measurePrinting(sec)
		}
		return err
	}
	// split commits the head above the cut, and goes on with the tail.
	split := func(cut float64) error {
		head, tail := splitAt(measured, cut)
		// The two halves of a split band belong at a column edge,
		// and moving either would put the cut somewhere else.
		fr.blockBalance()
		eng.commit(head, fr, fr.fillY)
		eng.placed(head)
		measured, whole, folds = tail, false, nil
		return move(tmpl.EjectColumn)
	}

	for !geom.Fits(measured.height, fr.available()) {
		if sec.Split {
			if cut, ok := legalSplit(measured, sec, fr.available()); ok {
				if err := split(cut); err != nil {
					return err
				}
				continue
			}
		}
		if geom.Fits(measured.height, fr.emptyHeight()) {
			if err := move(tmpl.EjectColumn); err != nil {
				return err
			}
			continue
		}
		// Taller than an empty frame: every split preference is given up.
		if sec.Split {
			if cut, ok := lastCutPoint(measured, fr.available()); ok {
				if err := split(cut); err != nil {
					return err
				}
				continue
			}
		}
		// A later page may offer more, where its headers take less.
		// No other column of this page does.
		if eng.owner().sheet.carries {
			if err := move(tmpl.EjectPage); err != nil {
				return err
			}
			continue
		}
		if err := eng.tooTall(measured, fr.emptyHeight()); err != nil {
			return err
		}
		for !fr.empty() {
			if err := move(tmpl.EjectColumn); err != nil {
				return err
			}
		}
		break
	}
	eng.commit(measured, fr, fr.fillY)
	eng.placed(measured)
	if sec.Kind == tmpl.BandDetail {
		eng.afterDetail()
	}
	return nil
}

// tooTall reports a band that fits no frame and cannot be cut into one.
//
// room is the most that any frame offers it. See doc/layout.md#errors.
func (eng *engine) tooTall(measured *measurement, room float64) error {
	return eng.overflow(measured.section.Node.Path(), fmt.Sprintf(
		"the band measures %g pt and the largest frame offers %g pt, and it cannot be cut",
		measured.height, room))
}

// stand sets VERTICAL_POSITION and VERTICAL_SPACE to where a frame is filled.
func (eng *engine) stand(fr *frame) {
	eng.ctx.verticalPosition = geom.Round(fr.fillY - fr.top)
	eng.ctx.verticalSpace = geom.Round(fr.available())
}

// selectEject returns the eject node that a band selects, or nil for none.
//
// The first node whose when is true is selected and the search stops there,
// whether or not it ejects.
func (eng *engine) selectEject(
	sec *tmpl.Section, fr *frame,
) (*tmpl.Eject, error) {
	if len(sec.Ejects) == 0 {
		return nil, nil
	}
	eng.stand(fr)
	for _, node := range sec.Ejects {
		ok, err := eng.ctx.truth(node.When)
		if err != nil {
			return nil, err
		}
		if ok {
			return node, nil
		}
	}
	return nil, nil
}

// ejects tests the eject nodes of a band that prints, and ejects where
// the selected one says.
//
// The selected node ejects unconditionally without a require. With one,
// it ejects only where less than that remains, and not from an empty column,
// to which no eject could give more room.
func (eng *engine) ejects(sec *tmpl.Section, fr *frame, folds ...*fold) error {
	node, err := eng.selectEject(sec, fr)
	if err != nil || node == nil {
		return err
	}
	if !node.Require.Set {
		return eng.eject(fr, node.Type, asTold, folds...)
	}
	if fr.empty() || geom.Fits(node.Require.Value, fr.available()) {
		return nil
	}
	return eng.eject(fr, node.Type, toKeep, folds...)
}

// purpose is what an eject is for.
type purpose int

const (
	// toFit ejects for a band that does not fit what its column has left.
	toFit purpose = iota
	// toKeep ejects for a rule that keeps content together,
	// an eject node with a require among them.
	toKeep
	// asTold ejects for an eject node with no require.
	// It is an instruction, and the others look for room.
	asTold
)

// eject ends the current page or column and starts the next.
//
// folds are the folds of the band that causes it, which are rolled back
// around it with every other fold of a band not placed yet: see rolled.
//
// Where the template asked for the eject, rather than a band that ran
// out of room, and the band stays on this page, the fragment it lands in
// is not balanced: packing by height would put the band back in the column
// the eject moved it out of. A page eject starts a fragment that nothing
// has decided yet, so it leaves that one alone.
func (eng *engine) eject(
	from *frame, kind tmpl.EjectType, why purpose, folds ...*fold,
) error {
	rolled := eng.rolled(folds)
	for index := len(rolled) - 1; index >= 0; index-- {
		rolled[index].undo()
	}
	done, err := eng.advance(from, kind, why != asTold)
	if err != nil {
		return err
	}
	for _, one := range rolled {
		if err := one.redo(); err != nil {
			return err
		}
	}
	if done == tmpl.EjectColumn && why != toFit {
		from.blockBalance()
	}
	return nil
}

// advance is an eject with nothing rolled back,
// and reports which kind it turned out to be.
//
// room says whether the eject looks for room. One that does passes over a frame
// whose next column begins no higher than this column is filled.
func (eng *engine) advance(
	from *frame, kind tmpl.EjectType, room bool,
) (tmpl.EjectType, error) {
	owner := eng.owner()

	// Which frames participate: for a column eject, the frame and
	// its ancestors, stopping at the first that still has an unused column.
	// If none does, the walk reaches the page frame and it becomes a page eject.
	target := owner.frames.page
	if kind == tmpl.EjectColumn {
		found := false
		for fr := from; fr != nil; fr = fr.parent {
			if fr.hasUnusedColumn() && (!room || from.fillY > from.start) {
				target, found = fr, true
				break
			}
		}
		if !found {
			kind = tmpl.EjectPage
		}
	}

	dropped, err := eng.endPage(target, kind, false)
	if err != nil {
		return kind, err
	}

	if kind == tmpl.EjectColumn {
		owner.ctx.pages.column++
		target.setColumn(target.column + 1)
		// Re-opening the frame re-places its own header in the new column
		// and re-reserves its footer.
		return kind, openFrames(target)
	}
	// The page after a page the host resumed on and left out
	// is the page the host resumes on in turn.
	return kind, eng.beginPage(dropped)
}

// endPage is the closing half of a break: footers, then the deferrals
// and the column-scoped variables of every engine printing on the page.
//
// An inline subreport is one of those engines. The break is the host's --
// the pages are the host's -- but the child's page-scoped variables reset
// with it and its deferrals for the ending scope resolve with it,
// because the scope that ended is the one both are printing in.
//
// A page that no band has drawn on is left out instead of ended where
// it is one a host resumed on, and where leaving says that any empty page is,
// as where a subreport with pages of its own ends it. It gets no footers,
// and its column scope restarts all the same. See doc/layout.md#pages.
// The answer says whether the page was left out.
func (eng *engine) endPage(target *frame, kind tmpl.EjectType, leaving bool) (bool, error) {
	owner, chain := eng.owner(), eng.chain()

	dropped := kind == tmpl.EjectPage && !owner.sheet.drawn &&
		(leaving || owner.sheet.resumed)
	if dropped {
		eng.dropPage()
	} else {
		// A page ends holding whatever its balanced frames were given, so
		// they spread it before the footers go against the frame bottoms.
		// A column eject is not the end of anything a frame balances --
		// the fragment is what the whole page holds.
		if kind == tmpl.EjectPage {
			owner.balancePage()
		}

		// 1. Footers, innermost first.
		if err := owner.closeFrameFooters(target, kind); err != nil {
			return false, err
		}

		// 2. Deferred values for the scopes that just ended,
		// against what the footers were built against.
		for _, part := range chain {
			if err := part.beforeTheRecord(func() error {
				return part.resolveScope("column")
			}); err != nil {
				return false, err
			}
		}
		if kind == tmpl.EjectPage {
			for _, part := range chain {
				if err := part.beforeTheRecord(func() error {
					return part.resolveScope("page")
				}); err != nil {
					return false, err
				}
			}
		}
	}

	// 3. The column scope restarts whichever kind of break this is.
	for _, part := range chain {
		part.ctx.columnCount = 0
		if err := part.ctx.reset(tmpl.ScopeColumn, ""); err != nil {
			return dropped, err
		}
		if err := part.ctx.iterate(tmpl.ScopeColumn, ""); err != nil {
			return dropped, err
		}
	}
	return dropped, nil
}

// beginPage is the opening half: the page scope restarts for every engine
// printing on it, and then the headers are placed, outermost first.
//
// Every group's page number goes up by one, except a group that is
// still opening, which begins on the page its first band lands on.
// resumed says whether the page is one the host resumes on.
func (eng *engine) beginPage(resumed bool) error {
	owner, chain := eng.owner(), eng.chain()
	owner.ctx.pages.number++
	owner.ctx.pages.column = 1
	var advanced []advancedGroup
	for _, part := range chain {
		part.ctx.pageCount = 0
		if err := part.ctx.reset(tmpl.ScopePage, ""); err != nil {
			return err
		}
		if err := part.ctx.iterate(tmpl.ScopePage, ""); err != nil {
			return err
		}
		for level, group := range part.groups {
			if part.groupOpening[level] {
				continue
			}
			part.ctx.groupPageNumber[group.Name]++
			advanced = append(advanced, advancedGroup{
				eng:    part,
				name:   group.Name,
				number: part.ctx.groupPageNumber[group.Name],
			})
		}
	}
	return owner.startPage(resumed, advanced)
}

// closeFrameFooters places the footer of the ejecting frame and its ancestors,
// innermost first, against the outgoing context.
func (eng *engine) closeFrameFooters(target *frame, kind tmpl.EjectType) error {
	if kind == tmpl.EjectPage {
		target = eng.frames.page
	}
	return placeFooters(innermostFirst(target))
}

// commit emits a measured band's marks at a page position and advances the frame.
func (eng *engine) commit(measured *measurement, fr *frame, top float64) {
	if !measured.printed {
		return
	}
	// A measurement carried across an eject was laid out against the column
	// the band started in -- the tail of a split band is the only one -- so
	// it moves to the column it is committed in as it is placed.
	across := geom.Round(fr.left - measured.left)
	measured.left = fr.left

	// The marks are kept as they are appended, so that a balanced frame
	// can move the band afterwards without going looking for them, and
	// so that the margin check can judge the band once its coordinates
	// are final.
	//
	// The check runs when the document ends, so the list is held until
	// then: a slice per band and a pointer per mark, for the length of
	// the run. Only a band a balanced frame could move used to pay for
	// it, and now every band does. The marks themselves are shared.
	placed := make([]printout.Mark, 0, len(measured.drafts)+1)
	for _, dft := range measured.drafts {
		translate(dft.mark, across, top)
		eng.doc.page.Marks = append(eng.doc.page.Marks, dft.mark)
		placed = append(placed, dft.mark)
	}
	if measured.outline != nil {
		measured.outline.Top = geom.Round(measured.outline.Top + top)
		eng.doc.page.Marks = append(eng.doc.page.Marks, measured.outline)
		placed = append(placed, measured.outline)
	}
	eng.recordBand(sectionNode(measured.section), placed)
	fr.record(measured.section, placed, top, measured.height)
	for _, deferred := range measured.defers {
		deferred.page = eng.doc.page
		eng.pending[deferred.scope] = append(eng.pending[deferred.scope], deferred)
		if deferred.scope == "column" {
			// Resolved when the column ends, against the column it ended in.
			// Moving the band would answer it from the wrong one.
			fr.blockBalance()
		}
	}
	if bottom := geom.Round(top + measured.height); bottom > fr.fillY {
		fr.advance(bottom)
	}
}

// translate moves a mark and everything nested in it across and down the page.
//
// Placing a band moves it down to where the frame is filled; balancing
// a column moves the band again, across to the column it was given.
// An outline is a position in the document rather than on the page,
// so it has nothing to move sideways.
func translate(mark printout.Mark, dx, dy float64) {
	switch typed := mark.(type) {
	case *printout.Text:
		typed.Box.Left = geom.Round(typed.Box.Left + dx)
		typed.Box.Top = geom.Round(typed.Box.Top + dy)
	case *printout.Line:
		typed.Box.Left = geom.Round(typed.Box.Left + dx)
		typed.Box.Top = geom.Round(typed.Box.Top + dy)
	case *printout.Rectangle:
		typed.Box.Left = geom.Round(typed.Box.Left + dx)
		typed.Box.Top = geom.Round(typed.Box.Top + dy)
	case *printout.Image:
		typed.Box.Left = geom.Round(typed.Box.Left + dx)
		typed.Box.Top = geom.Round(typed.Box.Top + dy)
	case *printout.Barcode:
		typed.Box.Left = geom.Round(typed.Box.Left + dx)
		typed.Box.Top = geom.Round(typed.Box.Top + dy)
	case *printout.Outline:
		typed.Top = geom.Round(typed.Top + dy)
	case *printout.Xref:
		typed.Box.Left = geom.Round(typed.Box.Left + dx)
		typed.Box.Top = geom.Round(typed.Box.Top + dy)
		for _, inner := range typed.Marks {
			translate(inner, dx, dy)
		}
	}
}

// resolveScope substitutes every deferred value registered against a scope.
func (eng *engine) resolveScope(scope string) error {
	pending := eng.pending[scope]
	if len(pending) == 0 {
		return nil
	}
	eng.pending[scope] = nil
	final := eng.ctx.finalNamespace()
	for _, deferred := range pending {
		if err := eng.resolveDeferral(deferred, final); err != nil {
			return err
		}
	}
	return nil
}

func (eng *engine) resolveDeferral(deferred *deferral, final *expr.Namespace) error {
	value, err := eng.ctx.callWithFinal(deferred.program, deferred.snapshot, final)
	if err != nil {
		return err
	}
	text, err := expr.Format(deferred.format, expr.FormatArgs(value))
	if err != nil {
		return fmt.Errorf("%s: %w", deferred.node, err)
	}

	if deferred.kind == "field" {
		lines := fontres_Wrap(deferred.face, text, deferred.boxWidth)
		if !deferred.stretch {
			lines = trimToBox(lines, deferred.text.Leading, deferred.reserved)
		}
		height := float64(len(lines)) * deferred.text.Leading
		if height > deferred.reserved+geom.Tolerance {
			return fmt.Errorf(
				"%s: the deferred value %q needs %g pt and its placeholder reserved %g pt; size the placeholder for the worst case",
				deferred.node, text, height, deferred.reserved)
		}
		deferred.text.Lines = lines
		// The box describes the resolved text, not the placeholder that
		// reserved room for it: it shrinks to the lines actually set,
		// and valign re-anchors it in the room reserved. A field's box
		// always spans the slot horizontally, so only the vertical can drift.
		settled := geom.Round(height)
		deferred.text.Box.Top = geom.AlignV(
			deferred.text.Box.Top, deferred.text.Box.Height, settled, deferred.valign)
		deferred.text.Box.Height = settled
		return nil
	}

	sym, metrics, err := encodeDeferredBarcode(deferred, text)
	if err != nil {
		return fmt.Errorf("%s: %w", deferred.node, err)
	}
	extent := metrics.Length
	reserved := deferred.barcode.Box.Width
	if deferred.vertical {
		reserved = deferred.barcode.Box.Height
	}
	if extent > reserved+geom.Tolerance {
		return fmt.Errorf(
			"%s: the deferred barcode value %q needs %g pt and its placeholder reserved %g pt; size the placeholder for the worst case",
			deferred.node, text, extent, reserved)
	}
	deferred.barcode.Value = sym.Value
	deferred.barcode.Stripes = sym.Stripes
	deferred.barcode.Rows = sym.Rows
	deferred.barcode.Module = metrics.Module
	// A matrix shrinks on both axes: its cross extent is the symbol's,
	// not the box's, so leaving the placeholder's would have the mark claim
	// room its rows no longer fill and have `paper` painted past the symbol.
	// A 1-D symbol's cross extent is its bar height, which the placeholder
	// settled and the value does not change.
	//
	// Both extents can only shrink -- a symbol needing more than the
	// placeholder reserved is rejected above -- so re-anchoring inside
	// the old box keeps the mark within the space the band already set aside,
	// and halign and valign mean the resolved symbol rather than the placeholder.
	box := deferred.barcode.Box
	width, height := box.Width, box.Height
	if deferred.vertical {
		height = extent
		if sym.TwoD {
			width = metrics.Cross
		}
	} else {
		width = extent
		if sym.TwoD {
			height = metrics.Cross
		}
	}
	deferred.barcode.Box = printout.Box{
		Left:   geom.AlignH(box.Left, box.Width, width, deferred.halign),
		Top:    geom.AlignV(box.Top, box.Height, height, deferred.valign),
		Width:  width,
		Height: height,
	}
	return nil
}

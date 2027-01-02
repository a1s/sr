package build

import (
	"fmt"
	"math"
	"slices"

	"github.com/a1s/sr/internal/expr"
	"github.com/a1s/sr/internal/geom"
	"github.com/a1s/sr/internal/tmpl"
	"go.starlark.net/starlark"
)

// The rules that keep content together,
// per doc/layout.md#keeping-content-together.
//
// Each rule asks how much room a run of bands needs, and ejects before
// the first of them where the column has less. The answer comes from
// a lookahead: it runs the record loop on from where the report stands,
// measures each band that the loop would place, and places none of them.

// ahead is a lookahead: what the record loop would place, measured.
type ahead struct {
	eng *engine
	// limit is the height at which it stops: an empty column holds no more.
	limit float64
	// most is the number of printed rows at which it stops,
	// or 0 where the rows do not limit it.
	most int
	// measuring is whether it measures the bands,
	// or only counts the rows that print.
	measuring bool

	// total is the height of the bands so far, and rows the printed rows.
	total float64
	rows  int
	// frame is the outermost frame that a measured band goes to,
	// and nil while there is none.
	frame *frame
	// enough is whether the lookahead has all that its question needs.
	enough bool
}

// look runs a lookahead, and puts back all that it changed.
//
// It evaluates what the record loop would: the variables fold, the counters
// count, and the groups break. Nothing that it measures is committed.
// A subreport is not run: see doc/layout.md#what-the-lookahead-does-not-see.
func (eng *engine) look(seen *ahead, walk func() error) error {
	ctx := eng.ctx
	seen.eng = eng
	saved := *ctx
	vars := ctx.snapshotVars()
	counts := make(map[string]int, len(ctx.groupCount))
	for name, count := range ctx.groupCount {
		counts[name] = count
	}
	pages := make(map[string]int, len(ctx.groupPageNumber))
	for name, number := range ctx.groupPageNumber {
		pages[name] = number
	}
	keys := slices.Clone(eng.groupKey)
	xrefs := len(eng.doc.outlineXrefs)
	defer func() {
		*ctx = saved
		ctx.restoreVars(vars)
		for name, count := range counts {
			ctx.groupCount[name] = count
		}
		for name, number := range pages {
			ctx.groupPageNumber[name] = number
		}
		copy(eng.groupKey, keys)
		eng.doc.outlineXrefs = eng.doc.outlineXrefs[:xrefs]
	}()
	return walk()
}

// band measures a band where it prints.
func (seen *ahead) band(sec *tmpl.Section) error {
	if sec == nil {
		return nil
	}
	prints, err := seen.eng.bandPrints(sec, seen.eng.frames.frameOf[sec])
	if err != nil || !prints {
		return err
	}
	return seen.add(sec)
}

// add measures a band that prints, and adds its height.
func (seen *ahead) add(sec *tmpl.Section) error {
	if !seen.measuring {
		return nil
	}
	measured, err := seen.eng.measurePrinting(sec)
	if err != nil {
		return err
	}
	fr := seen.eng.frames.frameOf[sec]
	if seen.frame == nil || seen.frame.inside(fr) {
		seen.frame = fr
	}
	seen.total = geom.Round(seen.total + measured.height)
	seen.enough = !geom.Fits(seen.total, seen.limit)
	return nil
}

// open opens the groups from a level in, outermost first.
func (seen *ahead) open(level int) error {
	for _, group := range seen.eng.groups[level:] {
		if seen.enough {
			return nil
		}
		err := seen.eng.ctx.iterate(tmpl.ScopeGroup, group.Name)
		if err != nil {
			return err
		}
		if err := seen.band(group.Title); err != nil {
			return err
		}
	}
	return nil
}

// close closes the groups from the innermost out to a level.
func (seen *ahead) close(level int) error {
	groups := seen.eng.groups
	for depth := len(groups) - 1; depth >= level && !seen.enough; depth-- {
		if err := seen.band(groups[depth].Summary); err != nil {
			return err
		}
	}
	return nil
}

// row goes through the current record's detail band.
//
// folded says whether the record's item variables have folded already.
func (seen *ahead) row(folded bool) error {
	if seen.enough {
		return nil
	}
	eng := seen.eng
	if !folded {
		if err := eng.ctx.enter(tmpl.ScopeItem); err != nil {
			return err
		}
	}
	detail := eng.detailSection()
	prints, err := eng.detailPrints(detail, eng.frames.frameOf[detail])
	if err != nil || !prints {
		// Rows means printed rows: a record whose detail is suppressed
		// occupies no space, so the lookahead goes on to the next one.
		return err
	}
	if err := eng.ctx.enter(tmpl.ScopeDetail); err != nil {
		return err
	}
	if err := seen.add(detail); err != nil || seen.enough {
		return err
	}
	eng.afterDetail()
	seen.rows++
	seen.enough = seen.most > 0 && seen.rows >= seen.most
	return nil
}

// rest goes on from the record at index to the end of a group's run,
// through the breaks of the groups inside it.
//
// summary says whether the summaries that close the run are measured too.
func (seen *ahead) rest(index, position int, summary bool) error {
	eng := seen.eng
	for later := index + 1; later < len(eng.records); later++ {
		if seen.enough {
			return nil
		}
		keys, level, err := eng.breaks(later)
		if err != nil {
			return err
		}
		if level >= 0 && level <= position {
			break
		}
		if level >= 0 {
			if err := seen.close(level); err != nil {
				return err
			}
		}
		eng.ctx.record = eng.records[later]
		eng.ctx.itemNumber = later + 1
		if level >= 0 {
			if err := eng.restart(level, keys); err != nil {
				return err
			}
			if err := seen.open(level); err != nil {
				return err
			}
		}
		if err := seen.row(false); err != nil {
			return err
		}
	}
	if !summary {
		return nil
	}
	return seen.close(position)
}

// keepTogether ejects before a group opens, where what must share a column
// with its title does not fit what the column has left.
//
// Each rule that applies says how much room it wants: keeptogether the whole
// run, minrows the title and that many rows, and a selected eject node on
// the title its require. The largest is compared with the room that is left,
// so at most one eject results. Only an eject node can ask for a page eject,
// and then it is one whichever rule wanted the most.
// See doc/layout.md#how-they-combine.
//
// prints says whether the title prints. A group with no title to print
// tests no eject node, and keeps its bands together in the frame they go to.
// A minrows of 1 then asks for nothing: it leaves one row, and no other band
// that the row could share a column with.
func (eng *engine) keepTogether(
	level, index int, fr *frame, prints bool, groupFold *fold,
) error {
	group := eng.groups[level]
	kind, wanted := tmpl.EjectColumn, 0.0
	if prints {
		node, err := eng.selectEject(group.Title, fr)
		if err != nil {
			return err
		}
		if node != nil {
			kind = node.Type
			if !node.Require.Set {
				return eng.eject(fr, kind, asTold, groupFold)
			}
			wanted = node.Require.Value
		}
	}
	if fr.empty() {
		// No eject could give the group more room.
		return nil
	}
	least := 1
	if !prints {
		least = 2
	}
	// The whole run holds its first rows,
	// so keeptogether wants at least what minrows does.
	if group.KeepTogether || group.MinRows >= least {
		rows := group.MinRows
		if group.KeepTogether {
			rows = 0
		}
		extent, within, err := eng.extent(level, index, fr, prints, rows)
		if err != nil {
			return err
		}
		// A title that prints is the outermost band, so this is its frame.
		fr, wanted = within, max(wanted, extent)
	}
	if fr.empty() || geom.Fits(wanted, fr.available()) {
		return nil
	}
	return eng.eject(fr, kind, toKeep, groupFold)
}

// extent measures a group from its title on, capped at an empty column.
//
// It goes to the end of the run and its summary, or, where rows is not 0,
// through that many printed rows, or all of them where the run has fewer.
//
// The frame it returns is the one whose column has to hold them:
// the outermost that a measured band goes to. That is fr, the group's own,
// for a title or a summary of the group. Rows alone go to the group's columns,
// where fr is filled as low as the deepest column and says nothing of the room
// in the current one.
func (eng *engine) extent(
	level, index int, fr *frame, prints bool, rows int,
) (float64, *frame, error) {
	seen := &ahead{limit: fr.emptyHeight(), most: rows, measuring: true}
	err := eng.look(seen, func() error {
		if prints {
			if err := seen.add(eng.groups[level].Title); err != nil {
				return err
			}
		}
		if err := seen.open(level + 1); err != nil {
			return err
		}
		if err := seen.row(false); err != nil {
			return err
		}
		return seen.rest(index, level, rows == 0)
	})
	if seen.frame != nil {
		fr = seen.frame
	}
	return min(seen.total, fr.emptyHeight()), fr, err
}

// keepTail ejects before a detail band where it is the first of the rows that
// must share a column with a group's summary, and they do not fit together.
//
// Each run is tested once, at the first printed row from which no more
// than mintailrows are left. What is measured goes from that row through
// the group's summary. A run whose summary does not print has nothing
// to keep its last rows with, and is left alone.
// See doc/layout.md#group-minrows-and-mintailrows.
//
// The record's item variables have folded, and itemFold is that fold.
func (eng *engine) keepTail(index int, fr *frame, itemFold *fold) error {
	for position, group := range eng.groups {
		if group.Summary == nil || group.MinTailRows < 1 ||
			eng.groupTailed[position] {
			continue
		}
		left, err := eng.rowsLeft(index, position, group.MinTailRows+1)
		if err != nil {
			return err
		}
		if left > group.MinTailRows {
			continue
		}
		eng.groupTailed[position] = true
		if fr.empty() {
			continue
		}
		prints, err := eng.summaryPrints(index, position)
		if err != nil {
			return err
		}
		if !prints {
			continue
		}
		seen := &ahead{limit: fr.emptyHeight(), measuring: true}
		err = eng.look(seen, func() error {
			if err := seen.row(true); err != nil {
				return err
			}
			return seen.rest(index, position, true)
		})
		if err != nil {
			return err
		}
		if !geom.Fits(min(seen.total, seen.limit), fr.available()) {
			return eng.eject(fr, tmpl.EjectColumn, toKeep, itemFold)
		}
	}
	return nil
}

// summaryPrints looks ahead to the end of a group's run,
// and answers the printwhen of its summary there.
//
// The record's item variables have folded, and its row prints.
func (eng *engine) summaryPrints(index, position int) (bool, error) {
	summary := eng.groups[position].Summary
	if summary == nil || summary.PrintWhen == nil {
		return summary != nil, nil
	}
	prints := false
	seen := &ahead{limit: math.Inf(1)}
	err := eng.look(seen, func() error {
		if err := seen.row(true); err != nil {
			return err
		}
		err := seen.rest(index, position, false)
		if err != nil {
			return err
		}
		prints, err = eng.bandPrints(summary, eng.frames.frameOf[summary])
		return err
	})
	return prints, err
}

// rowsLeft counts the printed rows left in a group's run, up to most.
// The current record's row, which prints, is the first.
//
// Where each record has a row, and its keys do not depend on the state
// of the report, the keys alone say where the run ends. Otherwise
// a lookahead finds the rows, and measures none of them.
func (eng *engine) rowsLeft(index, position, most int) (int, error) {
	if !eng.fixedKeys || eng.detailSection().PrintWhen != nil {
		seen := &ahead{limit: math.Inf(1), most: most}
		err := eng.look(seen, func() error {
			if err := seen.row(true); err != nil {
				return err
			}
			return seen.rest(index, position, false)
		})
		return seen.rows, err
	}
	before, err := eng.keysOf(index)
	if err != nil {
		return 0, err
	}
	rows := 1
	for later := index + 1; later < len(eng.records) && rows < most; later++ {
		keys, err := eng.keysOf(later)
		if err != nil {
			return 0, err
		}
		for level := 0; level <= position; level++ {
			same, err := expr.Equal(before[level], keys[level])
			if err != nil || !same {
				return rows, nil
			}
		}
		before = keys
		rows++
	}
	return rows, nil
}

// keysOf evaluates every group's key for a record, outermost first.
//
// The keys are taken against the record, as THIS and ITEM_NUMBER would read it
// once it entered the loop, and nothing else is changed. Where no state
// of the report can change a key, each record's are evaluated once and kept
// until the record loop has passed the record.
func (eng *engine) keysOf(index int) ([]starlark.Value, error) {
	if keys, ok := eng.keys[index]; ok {
		return keys, nil
	}
	record, item := eng.ctx.record, eng.ctx.itemNumber
	eng.ctx.record, eng.ctx.itemNumber = eng.records[index], index+1
	defer func() { eng.ctx.record, eng.ctx.itemNumber = record, item }()

	keys := make([]starlark.Value, len(eng.groups))
	for level, group := range eng.groups {
		value, err := eng.ctx.eval(group.Expr)
		if err != nil {
			return nil, fmt.Errorf("group %q: %w", group.Name, err)
		}
		keys[level] = value
	}
	if eng.fixedKeys {
		eng.keys[index] = keys
	}
	return keys, nil
}

// keysAreFixed reports whether every group's key is a function of its record
// alone: each name it reads is a field, a parameter, or a name that holds
// one value for the record.
//
// A variable moves as the report is built, in a lookahead as well,
// and so does a counter. The names resolve as scopeContext.lookup has it.
func (eng *engine) keysAreFixed() bool {
	for _, group := range eng.groups {
		if group.Expr == nil {
			continue
		}
		for _, name := range group.Expr.Params {
			switch name {
			case "THIS", "ITEM_NUMBER", "DATA_COUNT", "BUILD_TIME":
				continue
			}
			if slices.Contains(expr.PredefinedNames, name) {
				return false
			}
			if _, ok := eng.ctx.groupDerived(name); ok {
				return false
			}
			if _, ok := eng.ctx.params[name]; ok {
				continue
			}
			if _, ok := eng.ctx.varByName[name]; ok {
				return false
			}
		}
	}
	return true
}

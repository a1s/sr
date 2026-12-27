package tmpl

import (
	"path/filepath"
	"slices"
	"strconv"

	"github.com/a1s/sr/internal/expr"
	"github.com/a1s/sr/internal/geom"
	"github.com/a1s/sr/internal/kdl"
	"go.starlark.net/starlark"
)

// namespace is the set of names one layout defines
//
// An embedded layout is its own namespace for parameters, records,
// variables, and groups, and shares the enclosing report's fonts and data.
type namespace struct {
	params  map[string]*Parameter
	vars    map[string]*Variable
	groups  map[string]*Group
	records *Records
	order   []string // group names, outermost first
}

func (psr *parser) validate(report *Report) {
	psr.uniqueNames(report)

	shared := &sharedNames{
		fonts: report.FontByName,
		data:  report.DataByName,
	}

	ns := psr.namespaceFor(report.Params, report.Variables, report.Records, report.Layout)
	report.GroupNames = ns.order

	psr.validateFonts(report.Fonts, shared)

	if report.Layout != nil {
		psr.validateStyles(report.Layout.Styles, shared)
		psr.validateNamespace(ns, shared)
		psr.validateBody(&report.Layout.Body, ns, shared)
		if report.Layout.Body.Columns != nil {
			columns := report.Layout.Body.Columns
			width := report.Layout.Page.Width -
				report.Layout.LeftMargin - report.Layout.RightMargin
			if columns.Count > 0 {
				each := (width - float64(columns.Count-1)*columns.Gap) / float64(columns.Count)
				if each <= 0 {
					psr.errf(columns.Node, "count",
						"%d columns with a %g pt gap leave no width in a frame of %g pt",
						columns.Count, columns.Gap, width)
				}
			}
		}
		for _, embedded := range report.Layout.Embedded {
			psr.validateEmbedded(embedded, shared)
		}
	}

	psr.validateFinalUse(report, ns)
	psr.validateOutlineTargets(report)
	psr.validateSubreports(report)
}

type sharedNames struct {
	fonts map[string]*Font
	data  map[string]*DataBlob
}

func (psr *parser) uniqueNames(report *Report) {
	unique := func(kind string, nodes []*kdl.Node, names []string, into func(index int)) {
		seen := map[string]bool{}
		for index, name := range names {
			if name == "" {
				continue
			}
			if seen[name] {
				psr.errf(nodes[index], "",
					"a %s named '%s' is declared twice", kind, name)
				continue
			}
			seen[name] = true
			into(index)
		}
	}
	nodes := func(count int, at func(index int) *kdl.Node) []*kdl.Node {
		out := make([]*kdl.Node, count)
		for index := range out {
			out[index] = at(index)
		}
		return out
	}

	names := make([]string, len(report.Params))
	for index, param := range report.Params {
		names[index] = param.Name
	}
	unique("parameter",
		nodes(len(report.Params), func(index int) *kdl.Node { return report.Params[index].Node }),
		names,
		func(index int) { report.ParamByName[report.Params[index].Name] = report.Params[index] },
	)

	names = make([]string, len(report.Variables))
	for index, variable := range report.Variables {
		names[index] = variable.Name
	}
	unique("variable",
		nodes(len(report.Variables), func(index int) *kdl.Node { return report.Variables[index].Node }),
		names,
		func(index int) { report.VarByName[report.Variables[index].Name] = report.Variables[index] },
	)

	names = make([]string, len(report.Fonts))
	for index, font := range report.Fonts {
		names[index] = font.Name
	}
	unique("font", nodes(len(report.Fonts), func(index int) *kdl.Node { return report.Fonts[index].Node }), names,
		func(index int) { report.FontByName[report.Fonts[index].Name] = report.Fonts[index] })

	names = make([]string, len(report.Data))
	for index, blob := range report.Data {
		names[index] = blob.Name
	}
	unique("data", nodes(len(report.Data), func(index int) *kdl.Node { return report.Data[index].Node }), names,
		func(index int) { report.DataByName[report.Data[index].Name] = report.Data[index] })

	if report.Layout != nil {
		psr.uniqueEmbedded(report.Layout.Embedded, map[string]bool{})
	}
}

// uniqueEmbedded refuses a name two embedded layouts in one scope chain share.
//
// Siblings cannot repeat a name, and neither can a nested layout repeat one
// an enclosing layout already has: the search is outward, so a repeat would
// shadow, and a name that means one layout here and another layout one level
// down is the kind of thing a reader has to trace the nesting to resolve.
// Two unrelated layouts may each nest a private one of the same name,
// because neither is in the other's scope.
func (psr *parser) uniqueEmbedded(list []*Embedded, enclosing map[string]bool) {
	seen := map[string]bool{}
	for _, embedded := range list {
		switch {
		case seen[embedded.Name]:
			psr.errf(embedded.Node, "",
				"an embedded layout named '%s' is declared twice here",
				embedded.Name)
		case enclosing[embedded.Name]:
			psr.errf(embedded.Node, "",
				"an embedded layout named '%s' is declared in an enclosing layout, and the search for one runs outward, so this would shadow it",
				embedded.Name)
		}
		seen[embedded.Name] = true
	}
	for _, embedded := range list {
		inner := make(map[string]bool, len(enclosing)+len(seen))
		for name := range enclosing {
			inner[name] = true
		}
		for name := range seen {
			inner[name] = true
		}
		psr.uniqueEmbedded(embedded.Embedded, inner)
	}
}

// namespaceFor collects the names one layout level defines.
func (psr *parser) namespaceFor(params []*Parameter, vars []*Variable, records *Records, layout *Layout) *namespace {
	ns := &namespace{
		params:  map[string]*Parameter{},
		vars:    map[string]*Variable{},
		groups:  map[string]*Group{},
		records: records,
	}
	for _, param := range params {
		ns.params[param.Name] = param
	}
	for _, variable := range vars {
		ns.vars[variable.Name] = variable
	}
	if layout != nil {
		psr.collectGroups(&layout.Body, ns)
	}
	return ns
}

func (psr *parser) collectGroups(body *Body, ns *namespace) {
	for group := body.Group; group != nil; group = group.Group {
		if _, dup := ns.groups[group.Name]; dup {
			psr.errf(group.Node, "",
				"a group named '%s' is declared twice", group.Name)
			continue
		}
		ns.groups[group.Name] = group
		ns.order = append(ns.order, group.Name)
	}
}

// validateNamespace checks the names a layout level declares against the ones
// resolution puts first.
func (psr *parser) validateNamespace(ns *namespace, shared *sharedNames) {
	reserved := func(node *kdl.Node, kind, name string) {
		if name == "" {
			return
		}
		if expr.IsReserved(name) {
			psr.errf(node, "",
				"%s '%s' is a predefined name, a module, or a builtin, which resolution puts first",
				kind, name)
		}
	}
	// No expression reads a group by its own name, so only these two
	// give way to an application module, and a group's derived names below.
	hidden := func(node *kdl.Node, kind, name string) {
		if psr.opts.Runtime.IsModule(name) {
			psr.errf(node, "",
				"%s '%s' is an application module, which resolution puts first",
				kind, name)
		}
	}
	for _, param := range ns.params {
		reserved(param.Node, "parameter", param.Name)
		hidden(param.Node, "parameter", param.Name)
	}
	for _, variable := range ns.vars {
		reserved(variable.Node, "variable", variable.Name)
		hidden(variable.Node, "variable", variable.Name)
	}
	for _, group := range ns.groups {
		reserved(group.Node, "group", group.Name)
		// The derived names count too: a group called PAGE would produce
		// a PAGE_COUNT that already exists.
		for _, suffix := range []string{"_COUNT", "_PAGE_NUMBER"} {
			if expr.IsReserved(group.Name + suffix) {
				psr.errf(group.Node, "",
					"a group named '%s' derives '%s', which already exists",
					group.Name, group.Name+suffix)
			}
			if psr.opts.Runtime.IsModule(group.Name + suffix) {
				psr.errf(group.Node, "",
					"a group named '%s' derives '%s', which is an application module",
					group.Name, group.Name+suffix)
			}
		}
	}
	for _, variable := range ns.vars {
		if variable.Iter == ScopeGroup && variable.IterGrp != "" {
			if _, ok := ns.groups[variable.IterGrp]; !ok {
				psr.errf(variable.Node, "itergrp",
					"no group named '%s'", variable.IterGrp)
			}
		}
		if variable.Reset == ScopeGroup && variable.ResetGrp != "" {
			if _, ok := ns.groups[variable.ResetGrp]; !ok {
				psr.errf(variable.Node, "resetgrp",
					"no group named '%s'", variable.ResetGrp)
			}
		}
	}
}

func (psr *parser) validateEmbedded(embedded *Embedded, shared *sharedNames) {
	seen := map[string]bool{}
	for _, param := range embedded.Params {
		if seen[param.Name] {
			psr.errf(param.Node, "",
				"a parameter named '%s' is declared twice", param.Name)
			continue
		}
		seen[param.Name] = true
		embedded.ParamByName[param.Name] = param
	}
	seen = map[string]bool{}
	for _, variable := range embedded.Variables {
		if seen[variable.Name] {
			psr.errf(variable.Node, "",
				"a variable named '%s' is declared twice", variable.Name)
			continue
		}
		seen[variable.Name] = true
		embedded.VarByName[variable.Name] = variable
	}
	ns := psr.namespaceFor(embedded.Params, embedded.Variables, embedded.Records, nil)
	psr.collectGroups(&embedded.Body, ns)
	embedded.GroupNames = ns.order
	psr.validateNamespace(ns, shared)
	psr.validateStyles(embedded.Styles, shared)
	psr.validateBody(&embedded.Body, ns, shared)
	for _, inner := range embedded.Embedded {
		psr.validateEmbedded(inner, shared)
	}
}

func (psr *parser) validateBody(body *Body, ns *namespace, shared *sharedNames) {
	for _, section := range []*Section{
		body.Title, body.Summary, body.Header, body.Footer, body.Detail,
	} {
		psr.validateSection(section, ns, shared)
	}
	if body.Columns != nil {
		psr.validateStyles(body.Columns.Styles, shared)
		psr.validateSection(body.Columns.Header, ns, shared)
		psr.validateSection(body.Columns.Footer, ns, shared)
	}
	for group := body.Group; group != nil; group = group.Group {
		psr.validateStyles(group.Styles, shared)
		psr.validateSection(group.Title, ns, shared)
		psr.validateSection(group.Summary, ns, shared)
		psr.validateSection(group.Detail, ns, shared)
		if group.Columns != nil {
			psr.validateStyles(group.Columns.Styles, shared)
			psr.validateSection(group.Columns.Header, ns, shared)
			psr.validateSection(group.Columns.Footer, ns, shared)
		}
	}
}

func (psr *parser) validateSection(section *Section, ns *namespace, shared *sharedNames) {
	if section == nil {
		return
	}
	psr.validateStyles(section.Styles, shared)
	for _, sub := range section.Subreports {
		if section.Kind == BandHeader || section.Kind == BandFooter {
			psr.errf(sub.Node, "",
				"a subreport belongs on a detail, a title or a summary: a %s band is measured and reserved before the page it belongs to is filled",
				section.Kind)
		}
		// swapheader and swapfooter place a band outside the frame's ordinary
		// fill -- above the page header, below the page footer -- and a
		// subreport takes frame space, which there is none of on either side.
		if section.SwapHeader || section.SwapFooter {
			swap := "swapheader"
			if section.SwapFooter {
				swap = "swapfooter"
			}
			psr.errf(sub.Node, "",
				"%s sits beyond the frame's own reservation, and a subreport takes frame space of its own, so the two cannot be combined",
				swap)
		}
	}
	for _, el := range section.Elements {
		psr.validateElement(el, ns, shared)
	}
	psr.warnCollapsingBand(section)
}

func (psr *parser) validateElement(el Element, ns *namespace, shared *sharedNames) {
	psr.validateStyles(el.Base().Styles, shared)
	switch typed := el.(type) {
	case *Field:
		psr.validateContent(typed.Node, &typed.Content, ns, shared)
		if typed.Float && !typed.Stretch && !typed.Vert.Size.Set {
			psr.errf(typed.Node, "float",
				"a floating element's height must come from the element: give it a height, or stretch=#true")
		}
	case *Barcode:
		psr.validateContent(typed.Node, &typed.Content, ns, shared)
	case *Image:
		if typed.Data != "" {
			if _, ok := shared.data[typed.Data]; !ok {
				psr.errf(typed.Node, "data", "no data blob named %q", typed.Data)
			}
		}
		if typed.Float && !typed.Vert.Size.Set && typed.Scale != ScaleGrow {
			psr.errf(typed.Node, "float",
				"a floating element's height must come from the element: give it a height, or scale=\"grow\"")
		}
	case *Xref:
		for _, inner := range typed.Elements {
			psr.validateElement(inner, ns, shared)
		}
	case *Line, *Rectangle:
		if el.Base().Float && !el.Base().Vert.Size.Set {
			psr.errf(el.Base().Node, "float",
				"a floating element's height must come from the element, not from the band")
		}
	}
}

func (psr *parser) validateContent(node *kdl.Node, content *Content, ns *namespace, shared *sharedNames) {
	if content.Data != "" {
		if _, ok := shared.data[content.Data]; !ok {
			psr.errf(node, "data",
				"no data node named '%s'", content.Data)
		}
	}
	if content.EvalTime == "" {
		return
	}
	switch content.EvalTime {
	case "report", "page", "column":
	default:
		if _, ok := ns.groups[content.EvalTime]; !ok {
			psr.errf(node, "evaltime",
				"'%s' is not a scope: name report, page, column, or a group defined here",
				content.EvalTime)
		}
	}
}

// validateFonts reports a font whose data names no data node.
func (psr *parser) validateFonts(fonts []*Font, shared *sharedNames) {
	for _, font := range fonts {
		if font.Data == "" {
			continue
		}
		if _, ok := shared.data[font.Data]; !ok {
			psr.errf(font.Node, "data", "no data node named '%s'", font.Data)
		}
	}
}

func (psr *parser) validateStyles(styles []*Style, shared *sharedNames) {
	for _, style := range styles {
		if style.HasFont {
			if _, ok := shared.fonts[style.Font]; !ok {
				psr.errf(style.Node, "font", "no font named '%s'", style.Font)
			}
		}
	}
}

// validateFinalUse enforces that FINAL and evaltime require each other and that
// FINAL appears in no property but a deferred expr.
func (psr *parser) validateFinalUse(report *Report, ns *namespace) {
	known := map[string]bool{}
	for _, name := range expr.PredefinedNames {
		known[name] = true
	}
	for _, name := range ns.order {
		known[name+"_COUNT"] = true
		known[name+"_PAGE_NUMBER"] = true
	}
	for name := range report.VarByName {
		known[name] = true
	}
	// An embedded layout's own variables and groups are reachable from within
	// it, so admit them too.
	if report.Layout != nil {
		var admit func(list []*Embedded)
		admit = func(list []*Embedded) {
			for _, embedded := range list {
				for _, variable := range embedded.Variables {
					known[variable.Name] = true
				}
				for _, name := range embedded.GroupNames {
					known[name+"_COUNT"] = true
					known[name+"_PAGE_NUMBER"] = true
				}
				admit(embedded.Embedded)
			}
		}
		admit(report.Layout.Embedded)
	}

	for _, site := range psr.programs {
		if site.prog == nil {
			continue
		}
		if !site.deferrable {
			if site.prog.UsesFinal {
				psr.errf(site.node, site.prop,
					"FINAL belongs in the expr of a field or barcode with an evaltime, and nowhere else: everything here is evaluated when the band is measured, before the scope ends")
			}
			continue
		}
		if !site.prog.UsesFinal {
			psr.errf(site.node, "evaltime",
				"evaltime defers an expr that never names FINAL, so it would give the same answer in place")
		}
		for _, name := range site.prog.FinalNames {
			// Three predefined names are not in FINAL, and each is a
			// different kind of absence. The two vertical ones describe
			// a band being measured, and when a scope ends no band is;
			// FINAL is not a variable at all.
			// See doc/expressions.md#final.
			switch name {
			case "VERTICAL_POSITION", "VERTICAL_SPACE":
				psr.errf(site.node, "expr",
					"FINAL holds no %s: it describes a band being measured, and when a scope ends no band is",
					name)
				continue
			case "FINAL":
				psr.errf(site.node, "expr",
					"FINAL holds no FINAL: it is the namespace, not a value in it")
				continue
			}
			if !known[name] {
				psr.errf(site.node, "expr",
					"FINAL holds a predefined variable or a declared variable, and '%s' is neither; a parameter is constant and a record field belongs to a record, so reach one through FINAL.THIS", name)
			}
		}
	}
}

// validateOutlineTargets checks that every xref type="outline" has a reachable
// target. Both sides are expressions; the check applies where they are
// constant, which is the normal case and the only one decidable at load.
func (psr *parser) validateOutlineTargets(report *Report) {
	names := map[string]bool{}
	dynamic := false
	forEachSection(report, func(section *Section) {
		for _, outline := range section.Outlines {
			if outline.Name == nil {
				continue
			}
			if text, ok := constantString(outline.Name); ok {
				names[text] = true
			} else {
				dynamic = true
			}
		}
	})
	forEachSection(report, func(section *Section) {
		var walk func(els []Element)
		walk = func(els []Element) {
			for _, el := range els {
				xref, ok := el.(*Xref)
				if !ok {
					continue
				}
				walk(xref.Elements)
				if xref.Type != "outline" || xref.Target == nil {
					continue
				}
				target, ok := constantString(xref.Target)
				if !ok || dynamic {
					continue
				}
				if !names[target] {
					psr.errf(xref.Node, "target",
						"no outline is named '%s'", target)
				}
			}
		}
		walk(section.Elements)
	})
}

// subTarget is the layout a subreport runs, whichever way it was named.
type subTarget struct {
	// what names it in a diagnostic: the embedded layout's name, or the file.
	what   string
	params []*Parameter
	byName map[string]*Parameter
	body   *Body
	// page is the child's own page size, nil for an embedded layout,
	// which has none of its own and takes the enclosing report's.
	page *geom.PageSize
}

// validateSubreports binds each subreport to the layout it names
// and checks the two against each other.
//
// The scope of an `embedded` reference is lexical: the layouts declared beside
// the one the subreport is written in -- which includes that one, so a layout
// can invoke itself and walk a tree -- and then those declared in each layout
// enclosing it, out to the report's own. A layout nested in a sibling is not
// in scope, which is what makes a nested one private to its parent.
func (psr *parser) validateSubreports(report *Report) {
	if report.Layout == nil {
		return
	}
	var walk func(body *Body, scope [][]*Embedded)
	walk = func(body *Body, scope [][]*Embedded) {
		visitBody(body, func(section *Section) {
			for _, sub := range section.Subreports {
				target := psr.subreportTarget(sub, scope)
				if target == nil {
					continue
				}
				psr.checkSubreportTarget(sub, target, report)
			}
		})
		for _, embedded := range scope[0] {
			walk(&embedded.Body, append([][]*Embedded{embedded.Embedded}, scope...))
		}
	}
	walk(&report.Layout.Body, [][]*Embedded{report.Layout.Embedded})
}

// lookupEmbedded searches a scope chain, innermost first.
func lookupEmbedded(scope [][]*Embedded, name string) *Embedded {
	for _, level := range scope {
		for _, embedded := range level {
			if embedded.Name == name {
				return embedded
			}
		}
	}
	return nil
}

// subreportTarget resolves a subreport to the layout it runs,
// or nil when the reference is broken and has already been reported.
func (psr *parser) subreportTarget(sub *Subreport, scope [][]*Embedded) *subTarget {
	if sub.Embedded != "" {
		found := lookupEmbedded(scope, sub.Embedded)
		if found == nil {
			psr.errf(sub.Node, "embedded",
				"no embedded layout named '%s' is in scope here", sub.Embedded)
			return nil
		}
		sub.EmbeddedLayout = found
		return &subTarget{
			what:   strconv.Quote(sub.Embedded),
			params: found.Params,
			byName: found.ParamByName,
			body:   &found.Body,
		}
	}
	if sub.Report == nil {
		// The template did not load, and that was reported where it failed.
		return nil
	}
	page := sub.Report.Layout.Page
	return &subTarget{
		what:   strconv.Quote(filepath.Base(sub.Template)),
		params: sub.Report.Params,
		byName: sub.Report.ParamByName,
		body:   &sub.Report.Layout.Body,
		page:   &page,
	}
}

// checkSubreportTarget applies the rules that need both sides:
// what inline forbids, and that the arguments and the parameters agree.
func (psr *parser) checkSubreportTarget(sub *Subreport, target *subTarget, report *Report) {
	if sub.Inline {
		psr.checkInlineBands(sub, target.body)
		if target.page != nil && report.Layout != nil {
			mine := report.Layout.Page
			if target.page.Width != mine.Width || target.page.Height != mine.Height {
				psr.errf(sub.Node, "inline",
					"an inline subreport prints on the host's pages; %s is %g by %g pt and this report is %g by %g pt",
					target.what, target.page.Width, target.page.Height,
					mine.Width, mine.Height)
			}
		}
	}
	supplied := map[string]bool{}
	for _, arg := range sub.Args {
		if _, ok := target.byName[arg.Name]; !ok {
			psr.errf(arg.Node, "", "the subreport declares no parameter named '%s'", arg.Name)
			continue
		}
		if supplied[arg.Name] {
			psr.errf(arg.Node, "", "'%s' is supplied twice", arg.Name)
		}
		supplied[arg.Name] = true
	}
	// A subreport has no command line to fall back on, so a parameter
	// with neither an arg nor a default has nothing left to be bound from.
	for _, param := range target.params {
		if supplied[param.Name] || !param.Required() {
			continue
		}
		psr.errf(sub.Node, "",
			"the subreport requires '%s', which has no default and no arg here",
			param.Name)
	}
}

// checkInlineBands reports the bands an inline subreport's layout
// may not have.
//
// Such a subreport prints on the host's pages, so the page header
// and footer are the host's.  Its layout defines neither,
// and swaps neither its title nor its summary with one.
func (psr *parser) checkInlineBands(sub *Subreport, body *Body) {
	if body.Header != nil {
		psr.bandNotOwned(sub, body.Header,
			"an inline subreport does not own the pages it prints on, so its layout defines no header")
	}
	if body.Footer != nil {
		psr.bandNotOwned(sub, body.Footer,
			"an inline subreport does not own the pages it prints on, so its layout defines no footer")
	}
	if body.Title != nil && body.Title.SwapHeader {
		psr.bandNotOwned(sub, body.Title,
			"an inline subreport's title cannot swap with a page header it does not own")
	}
	if body.Summary != nil && body.Summary.SwapFooter {
		psr.bandNotOwned(sub, body.Summary,
			"an inline subreport's summary cannot swap with a page footer it does not own")
	}
}

// bandNotOwned reports one band that an inline subreport's layout
// may not have.
//
// The band is wrong only because this report runs the layout inline.
// An embedded layout is in this report's own file, so the error is
// at the band.  A `template=` layout is a valid template in a file
// of its own, so the error is at the subreport node that runs it,
// and the message names the band and the file it is in.
//
// More than one subreport can run an embedded layout inline.
// The error at the band is the same for all of them, so it is given once.
func (psr *parser) bandNotOwned(sub *Subreport, band *Section, rule string) {
	if sub.Report == nil {
		diag := psr.diagnostic(band.Node, "", "%s", rule)
		if !slices.Contains(psr.diags, diag) {
			psr.diags = append(psr.diags, diag)
		}
		return
	}
	psr.errf(sub.Node, "template", "%s; this one is at %s:%d: %s",
		rule, sub.Report.File, band.Node.Line, band.Node.Path())
}

// warnCollapsingBand reports a band that declares no height and holds only
// elements whose vertical extent comes from the band, which collapses to zero.
func (psr *parser) warnCollapsingBand(section *Section) {
	if section.Height.Set || len(section.Elements) == 0 {
		return
	}
	for _, el := range section.Elements {
		if hasOwnHeight(el) {
			return
		}
	}
	psr.warnf(section.Node, "",
		"this band declares no height and every element in it takes its "+
			"height from the band, so the band collapses to nothing")
}

// hasOwnHeight reports whether an element brings a height of its own, either
// declared or from its content.
func hasOwnHeight(el Element) bool {
	if el.Base().Vert.Size.Set {
		return true
	}
	switch typed := el.(type) {
	case *Field:
		return typed.Stretch
	case *Barcode:
		return true
	case *Image:
		return typed.Scale == ScaleGrow
	case *Xref:
		for _, inner := range typed.Elements {
			if hasOwnHeight(inner) {
				return true
			}
		}
	}
	return false
}

// constantString evaluates an expression that needs no names, which is how a
// literal target or outline name is read at load.
func constantString(prog *expr.Program) (string, bool) {
	if prog == nil || len(prog.Params) > 0 {
		return "", false
	}
	value, err := prog.Call(newThread(), nil)
	if err != nil {
		return "", false
	}
	return expr.Str(value), true
}

// ForEachSection visits every band in the report, including those in embedded
// layouts.
func ForEachSection(report *Report, fn func(*Section)) { forEachSection(report, fn) }

// forEachSection visits every band in the report, including those in embedded
// layouts.
func forEachSection(report *Report, fn func(*Section)) {
	if report.Layout == nil {
		return
	}
	visitBody(&report.Layout.Body, fn)
	var visitEmbedded func(list []*Embedded)
	visitEmbedded = func(list []*Embedded) {
		for _, embedded := range list {
			visitBody(&embedded.Body, fn)
			visitEmbedded(embedded.Embedded)
		}
	}
	visitEmbedded(report.Layout.Embedded)
}

func visitBody(body *Body, fn func(*Section)) {
	for _, section := range []*Section{body.Title, body.Summary, body.Header, body.Footer, body.Detail} {
		if section != nil {
			fn(section)
		}
	}
	if body.Columns != nil {
		for _, section := range []*Section{body.Columns.Header, body.Columns.Footer} {
			if section != nil {
				fn(section)
			}
		}
	}
	for group := body.Group; group != nil; group = group.Group {
		for _, section := range []*Section{group.Title, group.Summary, group.Detail} {
			if section != nil {
				fn(section)
			}
		}
		if group.Columns != nil {
			for _, section := range []*Section{group.Columns.Header, group.Columns.Footer} {
				if section != nil {
					fn(section)
				}
			}
		}
	}
}

// newThread makes a Starlark thread for load-time evaluation of constant
// expressions.
func newThread() *starlark.Thread { return &starlark.Thread{Name: "load"} }

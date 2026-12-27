// Package sr applies a banded report template to a sequence of records
// and produces a paginated document.
//
// A template is a KDL v2 document; records are Go maps or structs, or JSON
// on the way in; the result is a printout -- pages of absolutely-positioned
// marks with nothing evaluable left in them.
//
//	tpl, err := sr.LoadTemplate("sakila.kdl")
//	out, err := tpl.Build(rows, sr.StrictFonts())
//
// The specification the implementation follows is in the doc directory:
// template.md, expressions.md, layout.md and printout.md.
package sr

import (
	"io"
	"time"

	"github.com/a1s/sr/internal/build"
	"github.com/a1s/sr/internal/data"
	"github.com/a1s/sr/internal/host"
	"github.com/a1s/sr/internal/tmpl"
	"github.com/a1s/sr/meta"
	"github.com/a1s/sr/pdf"
	"github.com/a1s/sr/printout"
	"github.com/shopspring/decimal"
	"go.starlark.net/starlark"
)

// Printout is the document a build produces. See package printout.
type Printout = printout.Printout

// Template is a loaded, validated template.
type Template struct {
	report *tmpl.Report
}

// LoadTemplate reads and validates a template file.
//
// Validation runs once, here, before any data is read: node nesting,
// required properties, name collisions, geometry over-specification,
// content sources, and expression syntax are all load-time diagnostics
// rather than surprises mid-report.
func LoadTemplate(path string, options ...LoadOption) (*Template, error) {
	opts, err := loadOptions(options)
	if err != nil {
		return nil, err
	}
	report, err := tmpl.LoadWith(path, opts)
	if err != nil {
		return nil, err
	}
	return &Template{report: report}, nil
}

// LoadOption configures a load.
//
// StrictNames and AcceptName are about names the format does not define,
// which is the one thing a template can carry that an engine has to decide
// what to do with rather than simply read. WithModule gives the template's
// expressions functions and constants of the program's own.
type LoadOption func(*loadSettings)

// loadSettings is what the options of one load ask for.
type loadSettings struct {
	tmpl.LoadOptions
	modules []host.Module
}

// StrictNames makes every unknown node or property an error.
//
// An `x-` name and one the template or AcceptName registers stay silent:
// each is already a statement that the name is deliberate, which is the
// only question strictness asks.
func StrictNames() LoadOption {
	return func(opts *loadSettings) { opts.StrictNames = true }
}

// AcceptName takes the named node or property in silence, in every
// template of the build, as a template's own `accept` node does.
func AcceptName(names ...string) LoadOption {
	return func(opts *loadSettings) {
		opts.Accept = append(opts.Accept, names...)
	}
}

// WithModule gives every expression of the template a module
// of the program's own, with these functions and constants:
//
//	sr.WithModule("units", map[string]any{
//		"twice": func(number int) int { return number * 2 },
//		"KINDS": []string{"length", "mass"},
//	})
//
// An expression then calls units.twice(count), and reads units.KINDS.
// The module reaches the templates that a subreport names, too.
//
// A function is a Go function that returns a value, or a value
// and an error. Its arguments are converted to the types it declares,
// and its result as a record's value is. It must give the same answer for
// the same arguments, since a build calls it any number of times and in any
// order, and it must be safe for concurrent use where builds run concurrently.
// A *starlark.Builtin is a function too. It reads its own arguments,
// so it can take them by name, and it can call a lambda.
//
// Any other member is a constant, converted when the template loads.
// See doc/template.md#modules-from-the-library.
func WithModule(name string, members map[string]any) LoadOption {
	return func(opts *loadSettings) {
		opts.modules = append(opts.modules,
			host.Module{Name: name, Members: members})
	}
}

// GoValue returns a value of an expression as a Go value.
//
// It is for a *starlark.Builtin in a module, whose arguments are
// the engine's own. A decimal becomes a decimal.Decimal, a time a time.Time,
// a record a map[string]any, and a list a []any. A value with no plain
// Go type, such as a function, comes back as it is.
func GoValue(value starlark.Value) (any, error) { return data.ToGo(value) }

// StarlarkValue returns a Go value as an expression holds it.
//
// It is for a *starlark.Builtin in a module: what it returns, and what
// it passes to a lambda. The conversion is that of a record's value,
// and a value with no counterpart is an error.
func StarlarkValue(value any) (starlark.Value, error) {
	return data.FromGo(value)
}

// loadOptions settles what a load was asked for.
//
// It converts the modules, so a mistake in one is reported
// before any file is read.
func loadOptions(options []LoadOption) (tmpl.LoadOptions, error) {
	var settings loadSettings
	for _, option := range options {
		option(&settings)
	}
	runtime, err := host.Runtime(settings.modules)
	if err != nil {
		return tmpl.LoadOptions{}, err
	}
	settings.Runtime = runtime
	return settings.LoadOptions, nil
}

// ParseTemplate reads a template from memory.
//
// name is used in diagnostics and as the base for relative paths.
func ParseTemplate(name, source string, options ...LoadOption) (*Template, error) {
	opts, err := loadOptions(options)
	if err != nil {
		return nil, err
	}
	report, err := tmpl.LoadStringWith(source, name, opts)
	if err != nil {
		return nil, err
	}
	return &Template{report: report}, nil
}

// Warnings are load-time diagnostics that did not stop the template loading.
func (tpl *Template) Warnings() []string {
	out := make([]string, 0, len(tpl.report.Warnings))
	for _, diag := range tpl.report.Warnings {
		out = append(out, diag.Error())
	}
	return out
}

// Name is the template's report name.
func (tpl *Template) Name() string { return tpl.report.Name }

// Option configures a build.
type Option func(*build.Options)

// WithParam supplies a report parameter as a Go value.
//
// A string is text, and is parsed as WithTextParam's value is. Any other
// value is read by the declared type as a record member's value is:
// a time.Time for a date parameter becomes the start of its day, in its own
// location, and a struct or a map an object. A value that does not read
// as the declared type is an error of the build, and so are nil
// and a duration. See doc/template.md#parameter-values-from-the-library.
func WithParam(name string, value any) Option {
	return func(opts *build.Options) {
		if opts.Values == nil {
			opts.Values = map[string]any{}
		}
		opts.Values[name] = value
	}
}

// WithTextParam supplies a report parameter as text,
// parsed per the parameter's declared type -- the form the command line uses.
func WithTextParam(name, value string) Option {
	return func(opts *build.Options) {
		if opts.TextParams == nil {
			opts.TextParams = map[string]string{}
		}
		opts.TextParams[name] = value
	}
}

// WithBuildTime fixes BUILD_TIME.
//
// With it, and with StrictFonts, the same template over the same data
// produces a byte-identical printout on any machine.
func WithBuildTime(when time.Time) Option {
	return func(opts *build.Options) { opts.BuildTime = when }
}

// StrictFonts resolves only fonts the template names by file or data.
//
// It fails with the unresolved typeface named.
// Tests run this way, so no outcome depends on what is installed.
func StrictFonts() Option {
	return func(opts *build.Options) { opts.StrictFonts = true }
}

// AllowOverflow downgrades oversized-band errors to warnings
// recorded in the printout header, so an overflowing document
// is identifiable from the artifact.
func AllowOverflow() Option {
	return func(opts *build.Options) { opts.AllowOverflow = true }
}

// WithDiagnostics receives messages about the machine:
// a font file that could not be read, two faces claiming one family and style.
//
// They describe the host rather than the document, so they are not printout warnings.
func WithDiagnostics(fn func(string)) Option {
	return func(opts *build.Options) { opts.Diagnostics = fn }
}

// FontCheck is what checking a template's fonts found out. See CheckFonts.
type FontCheck = build.FontCheck

// CheckFonts resolves every font the template declares, without any data.
//
// Loading a template validates everything a document can settle on its own.
// Font resolution is what it cannot: it reads the machine. So a check that
// wants to say more than "this file parses" runs this, which is what
// sr validate does.
//
// A font that does not resolve is reported in the result rather than as an
// error, so that one missing typeface does not hide the next. Parameters are
// not required here -- one with no value and no default is simply left unbound.
//
// It covers the templates a subreport names by file as well as this one:
// a template half of whose fonts resolve is not a template that resolves.
func (tpl *Template) CheckFonts(options ...Option) (*FontCheck, error) {
	opts := build.Options{Engine: "sr " + meta.Version}
	for _, opt := range options {
		opt(&opts)
	}
	return build.Fonts(tpl.report, opts)
}

// Info is what a template says about itself.
//
// It is what a front end needs to describe or check a template
// without building anything: the report's identification, its page
// geometry, and the names it declares. The engine reads none of it.
type Info struct {
	Name        string
	Description string
	Version     string
	Author      string
	// Page is the page size and margins, in points.
	Page printout.PageGeometry
	// Columns is the column count, 1 for a template with no columns node.
	Columns int
	// Names declared, in declaration order.
	Parameters []Parameter
	Variables  []string
	Fonts      []string
	Data       []string
	Groups     []string
	// Members are the record members the template declares,
	// empty for a template that declares none.
	Members []string
	// Subreports names the subreport nodes the template carries, in the
	// order they are reached, so a front end can say what a build will
	// pull in without loading anything itself.
	Subreports []string
}

// Parameter is one declared parameter.
type Parameter struct {
	Name string
	// Type is the declared type: "string", "int", "decimal",
	// "float", "bool", "datetime", "date", "object" or "list".
	Type string
	// Default is the declared default text, absent for a parameter
	// that has none or computes one.
	Default string
	// HasDefault distinguishes a declared empty default from none.
	HasDefault bool
	// HasDefaultExpr reports a computed default.
	HasDefaultExpr bool
	// Required reports that the caller must supply a value.
	Required bool
	// Prompt is the template's hint that an interactive front end
	// should ask for this one. The engine ignores it.
	Prompt bool
}

// Info describes the loaded template.
func (tpl *Template) Info() Info {
	report := tpl.report
	layout := report.Layout
	info := Info{
		Name:        report.Name,
		Description: report.Description,
		Version:     report.Version,
		Author:      report.Author,
		Page: printout.PageGeometry{
			Width:        layout.Page.Width,
			Height:       layout.Page.Height,
			LeftMargin:   layout.LeftMargin,
			RightMargin:  layout.RightMargin,
			TopMargin:    layout.TopMargin,
			BottomMargin: layout.BottomMargin,
		},
		Columns: 1,
		Groups:  report.GroupNames,
	}
	if layout.Body.Columns != nil {
		info.Columns = layout.Body.Columns.Count
	}
	for _, param := range report.Params {
		info.Parameters = append(info.Parameters, Parameter{
			Name:           param.Name,
			Type:           param.Type.String(),
			Default:        param.Default,
			HasDefault:     param.HasDefault,
			HasDefaultExpr: param.DefaultExpr != nil,
			Required:       param.Required(),
			Prompt:         param.Prompt,
		})
	}
	for _, variable := range report.Variables {
		info.Variables = append(info.Variables, variable.Name)
	}
	for _, font := range report.Fonts {
		info.Fonts = append(info.Fonts, font.Name)
	}
	for _, blob := range report.Data {
		info.Data = append(info.Data, blob.Name)
	}
	info.Members = report.Records.Names()
	tmpl.ForEachSection(report, func(section *tmpl.Section) {
		for _, sub := range section.Subreports {
			info.Subreports = append(info.Subreports, sub.Node.Path())
		}
	})
	return info
}

// Build applies the template to records.
//
// records may be a []map[string]any or a slice of structs;
// struct fields map to declared members by name, or by an `sr:"..."` tag.
// Pass nil for a template with no records.
func (tpl *Template) Build(records any, options ...Option) (*Printout, error) {
	opts := build.Options{Engine: "sr " + meta.Version}
	for _, opt := range options {
		opt(&opts)
	}
	rows, err := data.Rows(records)
	if err != nil {
		return nil, err
	}
	return build.Build(tpl.report, rows, opts)
}

// BuildJSON applies the template to records read from a JSON array document
// or from NDJSON.
//
// The whole dataset is buffered: DATA_COUNT, report-scoped aggregates,
// and keep-together lookahead all need the full sequence.
func (tpl *Template) BuildJSON(reader io.Reader, options ...Option) (*Printout, error) {
	rows, err := data.ReadJSON(reader)
	if err != nil {
		return nil, err
	}
	return tpl.Build(rows, options...)
}

// WritePDF renders a printout to a PDF file.
//
// It is package pdf's WriteFile, re-exported for the common case
// where a caller builds and renders in one place.
//
// The renderer does no layout: everything it draws is already positioned
// in the printout, so rendering a printout read back from a file
// gives the same PDF as rendering the one that was just built.
func WritePDF(doc *Printout, path string, options ...pdf.Option) error {
	return pdf.WriteFile(doc, path, options...)
}

// Decimal builds an exact decimal value,
// the type a member declared type="decimal" produces.
func Decimal(text string) decimal.Decimal {
	dec, err := decimal.NewFromString(text)
	if err != nil {
		panic("sr.Decimal: " + err.Error())
	}
	return dec
}

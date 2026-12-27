package sr

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/shopspring/decimal"
	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
)

// moduleHead is a report whose members and bands the tests give.
const moduleHead = `report name="Modules" {
  font "body" file="FACE" size=5
MEMBERS
  layout width=200 height=60 leftmargin=5 rightmargin=5 topmargin=5 bottommargin=5 {
    style font="body" color="black"
BANDS
  }
}`

// weightMember declares the record that most tests here print.
const weightMember = `  records { member "weight" type="decimal" }`

// errUnit is what toUnit returns for a unit that it does not know.
var errUnit = errors.New("no such unit")

// toUnit returns an exact weight in kilograms in another unit.
func toUnit(amount decimal.Decimal, unit string) (decimal.Decimal, error) {
	switch unit {
	case "lb":
		return amount.Mul(decimal.RequireFromString("2.20462262")), nil
	case "g":
		return amount.Mul(decimal.NewFromInt(1000)), nil
	}
	return decimal.Decimal{}, errUnit
}

// withUnits gives a load the module that most tests here use.
func withUnits() LoadOption {
	return WithModule("units", map[string]any{
		"convert": toUnit,
		"twice":   func(number int) int { return number * 2 },
		"DEFAULT": "lb",
		"KINDS":   []string{"mass", "length"},
	})
}

// moduleDetail is a detail band of one field.
func moduleDetail(expr, extra string) string {
	return `    detail height=6 { field expr="` + expr +
		`" left=0 top=0 width=150 height=6 ` + extra + ` }`
}

// moduleSource writes a report with these members and bands.
func moduleSource(members, bands string) string {
	return strings.NewReplacer("FACE", "Go-Regular.ttf",
		"MEMBERS", members, "BANDS", bands).Replace(moduleHead)
}

// printedWith loads a report with modules, builds it,
// and returns the text of each page.
func printedWith(
	test *testing.T,
	members, bands string,
	rows []map[string]any,
	options ...LoadOption,
) []string {
	test.Helper()
	tpl, err := ParseTemplate("example/fonts/test.kdl",
		moduleSource(members, bands), options...)
	if err != nil {
		test.Fatalf("loading the template:\n%v", err)
	}
	return printedFrom(test, tpl, rows)
}

// printedFrom builds a loaded report and returns the text of each page.
func printedFrom(
	test *testing.T,
	tpl *Template,
	rows []map[string]any,
) []string {
	test.Helper()
	if rows == nil {
		rows = []map[string]any{{}}
	}
	out, err := tpl.Build(rows, StrictFonts(), WithBuildTime(fixedTime))
	if err != nil {
		test.Fatalf("building:\n%v", err)
	}
	pages := make([]string, 0, len(out.Pages))
	for _, page := range out.Pages {
		pages = append(pages, joined(lines(page)))
	}
	return pages
}

func TestAModuleReachesEveryExpression(test *testing.T) {
	weights := []map[string]any{{"weight": "1.5"}, {"weight": "2"}}
	numbers := []map[string]any{{"n": 1}, {"n": 2}, {"n": 3}}
	cases := []struct {
		name, members, bands string
		rows                 []map[string]any
		want                 string
	}{
		{"band", weightMember,
			moduleDetail("units.convert(weight, units.DEFAULT)", ""),
			weights, "3.306933930,4.40924524"},
		{"defaultexpr",
			"  parameter \"unit\" defaultexpr=\"units.DEFAULT\"\n" + weightMember,
			moduleDetail("units.convert(weight, unit)", ""),
			weights[1:], "4.40924524"},
		{"format", weightMember,
			moduleDetail("units.convert(weight, 'g')", `format="%.1f"`),
			weights, "1500.0,2000.0"},
		{"lambda", weightMember,
			moduleDetail("(lambda ww: units.convert(ww, 'g'))(weight)", ""),
			weights[1:], "2000"},
		{"deferred field", "",
			moduleDetail("units.twice(FINAL.PAGE_COUNT)",
				`evaltime="report" text="00"`),
			[]map[string]any{{}, {}, {}}, "6,6,6"},
		{"group key and variable",
			"  records { member \"n\" type=\"int\" }\n" +
				`  variable "total" expr="units.twice(n)" calc="sum" reset="report"`,
			`    group "g" expr="units.twice(n) > 2" {
      title height=6 { field expr="str(units.twice(n) > 2)" left=0 top=0 height=6 }
      detail height=6 { field expr="n" left=0 top=0 height=6 }
    }
    summary height=6 { field expr="total" left=0 top=0 height=6 }`,
			numbers, "False,1,True,2,3,12"},
		{"group with the module's name", "",
			`    group "units" expr="1" {
      title height=6 { field expr="units.DEFAULT" left=0 top=0 height=6 }
      detail height=6 { field expr="type(units)" left=0 top=0 height=6 }
    }`,
			nil, "lb,module"},
		{"record field with the module's name",
			`  records { member "units" type="int" }`,
			moduleDetail("str(THIS.units) + ' ' + type(units)", ""),
			[]map[string]any{{"units": 7}}, "7 module"},
	}
	for _, tt := range cases {
		test.Run(tt.name, func(test *testing.T) {
			got := printedWith(test, tt.members, tt.bands, tt.rows, withUnits())
			if strings.Join(got, "/") != tt.want {
				test.Errorf("printed %q, want %q", got, tt.want)
			}
		})
	}
}

// What a function returns can be the records of a subreport.
func TestASubreportRunsOverWhatAFunctionReturns(test *testing.T) {
	type row struct {
		Number int `sr:"n"`
	}
	got := printedWith(test, "", `
    embedded "notes" {
      records { member "n" type="int" }
      detail height=6 { field expr="'note %d' % n" left=0 top=0 height=6 }
    }
    detail height=6 {
      field text="host" left=0 top=0 height=6
      subreport embedded="notes" seq=1 data="rows.some()" inline=#true
    }`, nil, WithModule("rows", map[string]any{
		"some": func() []row { return []row{{1}, {2}} },
	}))
	if strings.Join(got, "/") != "host,note 1,note 2" {
		test.Errorf("printed %q", got)
	}
}

func TestADataBlobIsReadFromAModule(test *testing.T) {
	var calls int
	got := printedWith(test, `  data "made" expr="blobs.made()"`,
		`    detail height=6 { field data="made" left=0 top=0 width=150 height=6 }`,
		nil, WithModule("blobs", map[string]any{
			"made": func() []byte { calls++; return []byte("bytes") },
		}))
	if strings.Join(got, "/") != "bytes" || calls != 1 {
		test.Errorf("printed %q after %d calls", got, calls)
	}
}

// An image can come from the program, as the bytes of its file.
func TestAnImageIsReadFromAModule(test *testing.T) {
	raw, err := os.ReadFile("example/invoices/logo.png")
	if err != nil {
		test.Fatal(err)
	}
	source := moduleSource(`  data "logo" expr="files.logo()"`,
		`    detail height=6 { image data="logo" left=0 top=0 width=6 height=6 }`)
	tpl, err := ParseTemplate("example/fonts/test.kdl", source,
		WithModule("files", map[string]any{
			"logo": func() []byte { return raw },
		}))
	if err != nil {
		test.Fatal(err)
	}
	out, err := tpl.Build([]map[string]any{{}},
		StrictFonts(), WithBuildTime(fixedTime))
	if err != nil {
		test.Fatal(err)
	}
	entry := out.Header.Data["logo"]
	if entry == nil || entry.Encoding != "base64" ||
		entry.Content != base64.StdEncoding.EncodeToString(raw) {
		test.Errorf("the data table does not hold the image's bytes")
	}
}

// sheetSource is a template that another one names.
const sheetSource = `report name="Sheet" {
MEMBERS
  font "body" file="FACE" size=5
  layout width=200 height=60 leftmargin=5 rightmargin=5 topmargin=5 bottommargin=5 {
    style font="body" color="black"
    detail height=6 { field expr="units.KINDS[0]" left=0 top=0 height=6 }
  }
}`

// writeFile writes a text file that a test reads.
func writeFile(test *testing.T, path, text string) {
	test.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		test.Fatal(err)
	}
}

// writeSheets writes a report and the sheet that its subreport names.
func writeSheets(test *testing.T, members string) string {
	test.Helper()
	face, err := filepath.Abs("example/fonts/Go-Regular.ttf")
	if err != nil {
		test.Fatal(err)
	}
	dir := test.TempDir()
	fill := func(source, members, bands string) string {
		return strings.NewReplacer("FACE", filepath.ToSlash(face),
			"MEMBERS", members, "BANDS", bands).Replace(source)
	}
	writeFile(test, filepath.Join(dir, "sheet.kdl"),
		fill(sheetSource, members, ""))
	report := filepath.Join(dir, "report.kdl")
	writeFile(test, report, fill(moduleHead, "", `    detail height=6 {
      field text="host" left=0 top=0 height=6
      subreport template="sheet.kdl" seq=1 data="[{}]"
    }`))
	return report
}

func TestASubreportsOwnTemplateSeesTheModules(test *testing.T) {
	tpl, err := LoadTemplate(writeSheets(test, ""), withUnits())
	if err != nil {
		test.Fatal(err)
	}
	if got := printedFrom(test, tpl, nil); strings.Join(got, "/") != "host/mass" {
		test.Errorf("printed %q", got)
	}
}

func TestADeclarationNamedLikeAModuleIsALoadError(test *testing.T) {
	const parameter = `  parameter "units" type="int" default="1"`
	const hidden = "is an application module, which resolution puts first"
	embedded := `    embedded "inner" {
      parameter "units" type="int" default="1"
      detail height=6 { field expr="1" left=0 top=0 height=6 }
    }
` + moduleDetail("1", "")
	group := `    group "g" expr="1" {
      detail height=6 { field expr="1" left=0 top=0 height=6 }
    }`
	counter := WithModule("g_COUNT", nil)
	cases := []struct {
		name, members, bands string
		option               LoadOption
		want                 string
	}{
		{"parameter", parameter, moduleDetail("1", ""), withUnits(),
			"parameter 'units' " + hidden},
		{"variable", `  variable "units" expr="1" calc="sum"`,
			moduleDetail("1", ""), withUnits(), "variable 'units' " + hidden},
		{"embedded parameter", "", embedded, withUnits(),
			"parameter 'units' " + hidden},
		{"derived name", "", group, counter,
			"a group named 'g' derives 'g_COUNT', which is an application module"},
	}
	for _, tt := range cases {
		test.Run(tt.name, func(test *testing.T) {
			source := moduleSource(tt.members, tt.bands)
			_, err := ParseTemplate("example/fonts/test.kdl", source, tt.option)
			if err == nil || strings.Count(err.Error(), tt.want) != 1 {
				test.Errorf("error = %v\nwant one %s", err, tt.want)
			}
			if _, err := ParseTemplate("example/fonts/test.kdl", source); err != nil {
				test.Errorf("without the module: %v", err)
			}
		})
	}

	test.Run("subreport template", func(test *testing.T) {
		_, err := LoadTemplate(writeSheets(test, parameter), withUnits())
		if err == nil || !strings.Contains(err.Error(), "sheet.kdl") ||
			!strings.Contains(err.Error(), "parameter 'units' "+hidden) {
			test.Errorf("error = %v", err)
		}
	})
}

// The mistake is the program's, so the load reports it
// before it looks for the file.
func TestABadModuleIsReportedBeforeTheFileIsRead(test *testing.T) {
	_, err := LoadTemplate("missing.kdl", WithModule("math", nil))
	if err == nil || err.Error() !=
		`module "math": every expression has that name already` {
		test.Errorf("LoadTemplate: %v", err)
	}
	_, err = ParseTemplate("missing.kdl", "not a template",
		WithModule("units", map[string]any{"BAD": make(chan int)}))
	if err == nil || err.Error() != `module "units": member "BAD": `+
		"want a value a record can hold, got chan int" {
		test.Errorf("ParseTemplate: %v", err)
	}
}

func TestAConstantIsConvertedOnceWhenTheTemplateLoads(test *testing.T) {
	kinds := []string{"mass", "length"}
	members := map[string]any{"KINDS": kinds, "DEFAULT": "lb"}
	tpl, err := ParseTemplate("example/fonts/test.kdl", moduleSource("",
		moduleDetail("str(units.KINDS) + ' ' + units.DEFAULT", "")),
		WithModule("units", members))
	if err != nil {
		test.Fatal(err)
	}
	kinds[0] = "time"
	members["DEFAULT"] = "g"
	if got := printedFrom(test, tpl, nil); got[0] != `["mass", "length"] lb` {
		test.Errorf("printed %q", got)
	}
}

// A template that is loaded once builds from many goroutines,
// and each build calls the functions itself.
func TestBuildsShareAModule(test *testing.T) {
	var calls atomic.Int64
	tpl, err := ParseTemplate("example/fonts/test.kdl", moduleSource("",
		moduleDetail("m.counted() > 0 and m.KINDS[0]", "")),
		WithModule("m", map[string]any{
			"counted": func() int64 { return calls.Add(1) },
			"KINDS":   []string{"mass"},
		}))
	if err != nil {
		test.Fatal(err)
	}
	const builds = 8
	done := make(chan error, builds)
	for range builds {
		go func() {
			out, err := tpl.Build([]map[string]any{{}},
				StrictFonts(), WithBuildTime(fixedTime))
			if err == nil && joined(lines(out.Pages[0])) != "mass" {
				err = errors.New("printed " + joined(lines(out.Pages[0])))
			}
			done <- err
		}()
	}
	for range builds {
		if err := <-done; err != nil {
			test.Error(err)
		}
	}
	if calls.Load() < builds {
		test.Errorf("the function was called %d times", calls.Load())
	}
}

func TestAFunctionsErrorNamesTheNodeAndTheRecord(test *testing.T) {
	tpl, err := ParseTemplate("example/fonts/test.kdl",
		moduleSource(weightMember, moduleDetail("units.convert(weight, 'oz')", "")),
		withUnits())
	if err != nil {
		test.Fatal(err)
	}
	_, err = tpl.Build([]map[string]any{{"weight": "1"}},
		StrictFonts(), WithBuildTime(fixedTime))
	if !errors.Is(err, errUnit) {
		test.Fatalf("errors.Is does not find the function's error in %v", err)
	}
	for _, part := range []string{"units.convert: no such unit", "field", "expr"} {
		if !strings.Contains(err.Error(), part) {
			test.Errorf("%q does not say %q", err, part)
		}
	}
}

// The font is what fails, and the function is why.
func TestAFontsDataNamesTheFunctionThatFailed(test *testing.T) {
	members := `  data "face" expr="files.face()"
  font "other" data="face" size=5`
	tpl, err := ParseTemplate("example/fonts/test.kdl",
		moduleSource(members, moduleDetail("1", `{ style font="other"; }`)),
		WithModule("files", map[string]any{
			"face": func() ([]byte, error) { return nil, errUnit },
		}))
	if err != nil {
		test.Fatal(err)
	}
	_, err = tpl.Build([]map[string]any{{}},
		StrictFonts(), WithBuildTime(fixedTime))
	if !errors.Is(err, errUnit) {
		test.Fatalf("errors.Is does not find the function's error in %v", err)
	}
	for _, part := range []string{
		`font "other"`, `data "face"`, "expr", "files.face: no such unit"} {
		if !strings.Contains(err.Error(), part) {
			test.Errorf("%q does not say %q", err, part)
		}
	}
	check, err := tpl.CheckFonts(StrictFonts())
	if err != nil {
		test.Fatal(err)
	}
	if len(check.Failures) != 1 ||
		!strings.Contains(check.Failures[0], "files.face: no such unit") {
		test.Errorf("the check says %q", check.Failures)
	}
}

// A slice of the program's own byte type takes bytes too.
func TestAFunctionTakesBytesByItsOwnType(test *testing.T) {
	type octet uint8
	got := printedWith(test, "", moduleDetail("raw.size(b'ab')", ""), nil,
		WithModule("raw", map[string]any{
			"size": func(given []octet) int { return len(given) },
		}))
	if strings.Join(got, "/") != "2" {
		test.Errorf("printed %q", got)
	}
}

func TestAModuleTheLoadWasNotGivenFailsAtTheBuild(test *testing.T) {
	err := buildStringErr(test,
		moduleSource("", moduleDetail("units.twice(1)", "")), []map[string]any{{}})
	const want = "units is not a parameter, a variable, or a declared field"
	if err == nil || !strings.Contains(err.Error(), want) {
		test.Errorf("error = %v\nwant %s", err, want)
	}
}

// A builtin converts the values itself, with the two exported functions.
func TestABuiltinConvertsWithGoValueAndStarlarkValue(test *testing.T) {
	total := func(
		thread *starlark.Thread,
		builtin *starlark.Builtin,
		args starlark.Tuple,
		kwargs []starlark.Tuple,
	) (starlark.Value, error) {
		var rows, key starlark.Value
		if err := starlark.UnpackArgs(builtin.Name(), args, kwargs,
			"rows", &rows, "key", &key); err != nil {
			return nil, err
		}
		plain, err := GoValue(rows)
		if err != nil {
			return nil, err
		}
		sum := decimal.Zero
		for _, row := range plain.([]any) {
			given, err := StarlarkValue(row)
			if err != nil {
				return nil, err
			}
			held, err := starlark.Call(thread, key, starlark.Tuple{given}, nil)
			if err != nil {
				return nil, err
			}
			amount, err := GoValue(held)
			if err != nil {
				return nil, err
			}
			sum = sum.Add(amount.(decimal.Decimal))
		}
		return StarlarkValue(sum)
	}
	got := printedWith(test, `  records { member "rows" type="list" }`,
		moduleDetail("m.total(rows, key=lambda row: decimal(row.price))", ""),
		[]map[string]any{{"rows": []any{
			map[string]any{"price": "1.10"}, map[string]any{"price": "2.20"},
		}}},
		WithModule("m", map[string]any{
			"total": starlark.NewBuiltin("total", total),
		}))
	if strings.Join(got, "/") != "3.30" {
		test.Errorf("printed %q", got)
	}
}

// ending is a value of a program that has an operator.
type ending string

func (tag ending) String() string       { return string(tag) }
func (tag ending) Type() string         { return "ending" }
func (tag ending) Freeze()              {}
func (tag ending) Truth() starlark.Bool { return tag != "" }
func (tag ending) Hash() (uint32, error) {
	return starlark.String(tag).Hash()
}

// Binary puts a string or the first item of a tuple before the ending.
func (tag ending) Binary(
	op syntax.Token, other starlark.Value, side starlark.Side,
) (starlark.Value, error) {
	if op != syntax.PIPE || side != starlark.Right {
		return nil, nil
	}
	switch typed := other.(type) {
	case starlark.String:
		return typed + "+" + starlark.String(tag), nil
	case starlark.Tuple:
		return typed[0].(starlark.String) + "/" + starlark.String(tag), nil
	}
	return nil, nil
}

// A type of the program has its operators beside a string and a tuple.
func TestAnOperatorOfAProgramsTypeTakesTheValues(test *testing.T) {
	named := func(
		_ *starlark.Thread, fn *starlark.Builtin,
		args starlark.Tuple, kwargs []starlark.Tuple,
	) (starlark.Value, error) {
		var text string
		err := starlark.UnpackArgs(fn.Name(), args, kwargs, "text", &text)
		return ending(text), err
	}
	app := WithModule("app", map[string]any{
		"label": starlark.NewBuiltin("label", named),
	})
	members := `  records { member "code" type="string" }`
	rows := []map[string]any{{"code": "x"}}
	for source, want := range map[string]string{
		"code | app.label('y')":    "x+y",
		"(code,) | app.label('y')": "x/y",
	} {
		got := printedWith(test, members, moduleDetail(source, ""), rows, app)
		if strings.Join(got, ",") != want {
			test.Errorf("%s printed %q, want %q", source, got, want)
		}
	}
}

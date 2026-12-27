package sr

import (
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	startime "go.starlark.net/lib/time"
	"go.starlark.net/starlark"
)

// oneParamSource prints one parameter, which the tests declare and supply.
const oneParamSource = `report name="Shown" {
  font "body" file="Go-Regular.ttf" size=8
  parameter "value" DECLARED
  layout width=400 height=200 {
    style font="body" color="black"
    detail height=20 { field expr=#"EXPR"# left=0 top=0 width=380 height=12 }
  }
}`

// stamp is a date format that writes a time with its offset.
const stamp = "%Y-%m-%dT%H:%M:%S%z"

// withValue builds a template that prints one parameter, and returns the text.
func withValue(
	test *testing.T,
	declared, expr string,
	given any,
) (string, error) {
	test.Helper()
	source := strings.NewReplacer("DECLARED", declared, "EXPR", expr).
		Replace(oneParamSource)
	tpl, err := ParseTemplate("example/fonts/test.kdl", source)
	if err != nil {
		test.Fatalf("loading the template:\n%v", err)
	}
	out, err := tpl.Build([]map[string]any{{}}, StrictFonts(),
		WithBuildTime(fixedTime), WithParam("value", given))
	if err != nil {
		return "", err
	}
	return joined(lines(out.Pages[0])), nil
}

// person is an object with fields, as a program holds one.
type person struct {
	First string
	Last  string `sr:"last"`
}

// label is a string type of the program's own.
type label string

// A value that is not text is read as a declared record member's is,
// and text is parsed as a --param value is.
func TestAParameterTakesTheProgramsValues(test *testing.T) {
	east := time.FixedZone("", 2*60*60)
	late := time.Date(2026, 1, 2, 23, 30, 0, 0, east)
	written := `value.format("` + stamp + `")`
	cases := []struct {
		name           string
		declared, expr string
		given          any
		want           string
	}{
		// The format reads text, and a time is not text.
		{"time beside a format",
			`type="date" format="%d.%m.%Y" default="31.12.2005"`,
			`value.format("%Y-%m-%d")`,
			time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC), "2026-01-02"},
		{"text by a format", `type="date" format="%d.%m.%Y"`,
			`value.format("%Y-%m-%d")`, "02.01.2026", "2026-01-02"},
		{"text with no format", `type="date"`,
			`value.format("%Y-%m-%d")`, "2026-01-02", "2026-01-02"},
		{"number by a format", `type="date" format="%Y%m%d"`,
			`value.format("%Y-%m-%d")`, 20260102, "2026-01-02"},
		{"datetime keeps its offset", `type="datetime"`,
			written, late, "2026-01-02T23:30:00+0200"},
		{"date takes the start of the day", `type="date"`,
			written, late, "2026-01-02T00:00:00+0200"},
		{"a Starlark time does too", `type="date"`,
			written, startime.Time(late), "2026-01-02T00:00:00+0200"},
		{"pointer to a time", `type="date"`,
			written, &late, "2026-01-02T00:00:00+0200"},
		{"decimal", `type="decimal"`, "str(value * 3)",
			decimal.RequireFromString("0.10"), "0.30"},
		{"decimal from text", `type="decimal"`, "str(value * 3)",
			"0.10", "0.30"},
		{"decimal from an integer", `type="decimal"`, "str(value * 3)",
			7, "21"},
		{"decimal from a float32", `type="decimal"`, "str(value)",
			float32(19.99), "19.99"},
		{"integer from a decimal with zeros", `type="int"`, "str(value)",
			decimal.RequireFromString("5.00"), "5"},
		{"integer", `type="int"`, "str(value + 1)", 7, "8"},
		{"small integer", `type="int"`, "str(value + 1)", uint8(7), "8"},
		{"large integer", `type="int"`, "str(value + 1)",
			new(big.Int).Lsh(big.NewInt(1), 70), "1180591620717411303425"},
		{"Starlark integer", `type="int"`, "str(value + 1)",
			starlark.MakeInt(7), "8"},
		{"float from an integer", `type="float"`, "type(value)", 7, "float"},
		{"boolean", `type="bool"`, "str(value)", true, "True"},
		{"boolean from text", `type="bool"`, "str(value)", "0", "False"},
		{"text from a number", `type="string"`, "value", 7, "7"},
		{"text from a decimal keeps its zeros", `type="string"`, "value",
			decimal.RequireFromString("0.10"), "0.10"},
		{"text of the program's own type", `type="string"`, "value",
			label("Alpha"), "Alpha"},
		{"object from a map", `type="object"`,
			`value.name + " " + ",".join(value.tags)`,
			map[string]any{"name": "Alpha", "tags": []string{"x", "y"}},
			"Alpha x,y"},
		{"object from a struct", `type="object"`,
			"value.First + value.last", person{"Mary", "Smith"}, "MarySmith"},
		{"object from a map with integer keys", `type="object"`,
			"str(value)", map[int]string{2026: "a"}, `record(2026="a")`},
		{"such a map inside an object", `type="object"`, "str(value)",
			map[string]any{"by_year": map[int]string{2026: "a"}},
			`record(by_year=record(2026="a"))`},
		{"such a map inside a list", `type="list"`, "str(value)",
			[]any{map[int]string{2026: "a"}}, `[record(2026="a")]`},
		{"object from JSON", `type="object"`, "value.name",
			`{"name": "Alpha"}`, "Alpha"},
		{"list of structs", `type="list"`,
			`",".join([one.last for one in value])`,
			[]person{{"Mary", "Smith"}, {"Pat", "Jones"}}, "Smith,Jones"},
	}
	for _, testCase := range cases {
		test.Run(testCase.name, func(test *testing.T) {
			got, err := withValue(test, testCase.declared, testCase.expr, testCase.given)
			if err != nil {
				test.Fatal(err)
			}
			if got != testCase.want {
				test.Errorf("got %q, want %q", got, testCase.want)
			}
		})
	}
}

// A value that does not read as the declared type names the parameter.
func TestAParameterRefusesWhatItCannotRead(test *testing.T) {
	const absent = `parameter "value": a parameter is never nil`
	var nobody *person
	cases := []struct {
		name     string
		declared string
		given    any
		want     string
	}{
		{"nil with a default", `type="date" default="2005-01-01"`, nil,
			absent + "; leave the name out to take the default"},
		{"nil with a computed default", `type="date" defaultexpr="BUILD_TIME"`,
			nil, absent + "; leave the name out to take the default"},
		{"nil with no default", `type="date"`, nil,
			absent + ", and this one has no default"},
		{"nil pointer", `type="object"`, nobody,
			absent + ", and this one has no default"},
		{"None", `type="int"`, starlark.None,
			absent + ", and this one has no default"},
		{"duration", `type="int"`, 24 * time.Hour,
			`parameter "value" declared int: no parameter type holds a duration`},
		{"Starlark duration", `type="int"`, startime.Duration(time.Hour),
			`parameter "value" declared int: no parameter type holds a duration`},
		{"fraction as an integer", `type="int"`, 1.5,
			`parameter "value" declared int: "1.5" is not an integer`},
		{"boolean as an integer", `type="int"`, true,
			`parameter "value" declared int: "true" is not an integer`},
		{"float as text", `type="string"`, 1.5,
			`parameter "value" declared string: want text, got float64`},
		{"struct as an integer", `type="int"`, person{},
			`parameter "value" declared int: want a number, got sr.person`},
		{"map as a list", `type="list"`, map[string]any{"name": "Alpha"},
			`parameter "value" declared list: ` +
				"want an array, got map[string]interface {}"},
		{"boolean as an object", `type="object"`, true,
			`parameter "value" declared object: want an object, got bool`},
		{"bytes as text", `type="string"`, []byte("raw"),
			`parameter "value" declared string: want text, got []uint8`},
		{"function inside an object", `type="object"`,
			map[string]any{"call": func() {}},
			`parameter "value" declared object: ` +
				"want a value a record can hold, got func()"},
		{"number with no format", `type="date"`, 20260102,
			`parameter "value" declared date: `},
		{"text beside a format", `type="date" format="%d.%m.%Y"`, "2026-01-02",
			`parameter "value" declared date: `},
	}
	for _, testCase := range cases {
		test.Run(testCase.name, func(test *testing.T) {
			_, err := withValue(test, testCase.declared, "1", testCase.given)
			if err == nil {
				test.Fatal("want an error")
			}
			if !strings.HasPrefix(err.Error(), testCase.want) {
				test.Errorf("got  %q\nwant %q", err, testCase.want)
			}
		})
	}
}

// A declared member takes every Go type that doc/template.md lists,
// and a nil pointer is the null of a nullable member.
func TestADeclaredMemberTakesGoTypes(test *testing.T) {
	type row struct {
		Count   int32      `sr:"count"`
		Rate    float32    `sr:"rate"`
		Code    int        `sr:"code"`
		Paid    *time.Time `sr:"paid"`
		Refused *time.Time `sr:"refused"`
		Tags    []string   `sr:"tags"`
		Buyer   person     `sr:"buyer"`
	}
	const source = `report name="Types" {
  font "body" file="Go-Regular.ttf" size=8
  records {
    member "count" type="int"
    member "rate" type="float"
    member "code" type="string"
    member "paid" type="date" nullable=#true
    member "refused" type="date" nullable=#true
    member "tags" type="list"
    member "buyer" type="object"
  }
  layout width=400 height=200 {
    style font="body" color="black"
    detail height=20 {
      field left=0 top=0 width=380 height=12 \
            expr=#"[count + 1, rate, code, paid.format("%Y-%m-%d"), refused, tags, buyer.last]"#
    }
  }
}`
	paid := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	tpl, err := ParseTemplate("example/fonts/test.kdl", source)
	if err != nil {
		test.Fatal(err)
	}
	rows := []row{{
		Count: 7, Rate: 1.5, Code: 42, Paid: &paid,
		Tags: []string{"x"}, Buyer: person{"Mary", "Smith"},
	}}
	out, err := tpl.Build(rows, StrictFonts(), WithBuildTime(fixedTime))
	if err != nil {
		test.Fatal(err)
	}
	want := `[8, 1.5, "42", "2026-01-02", None, ["x"], "Smith"]`
	if got := joined(lines(out.Pages[0])); got != want {
		test.Errorf("got  %s\nwant %s", got, want)
	}
}

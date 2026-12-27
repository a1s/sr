package data

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"strings"
	"testing"
	gotime "time"

	"github.com/a1s/sr/internal/expr"
	"github.com/a1s/sr/internal/tmpl"
	"github.com/shopspring/decimal"
	startime "go.starlark.net/lib/time"
	"go.starlark.net/starlark"
)

// stamp is late in its day, and is in no zone that a machine has.
var stamp = gotime.Date(2005, 5, 24, 22, 53, 30, 0, gotime.FixedZone("", 7200))

// spelled shows a result with its type, or the error in its place.
func spelled(value starlark.Value, err error) string {
	if err != nil {
		return err.Error()
	}
	return value.Type() + " " + value.String()
}

// goSamples has a value of every type that has a row in a Go table.
var goSamples = []any{
	true, "7", json.Number("7"), 7.0, decimal.RequireFromString("7"), stamp,
	map[string]any{"a": 1}, []any{1}, gotime.Second, []byte("raw"),
}

// The compiler checks the type that a row reads.
// This checks the type that a row gives,
// which is the one its declared type has.
func TestEveryRowGivesItsDeclaredType(test *testing.T) {
	samples := map[reflect.Type]any{}
	for _, sample := range goSamples {
		samples[reflect.TypeOf(sample)] = sample
	}
	for name, table := range map[string]goRows{
		"toExpression": toExpression, "toParameter": toParameter} {
		for pair, row := range table.rows {
			sample, ok := samples[pair.source]
			if !ok {
				test.Errorf("%s: no sample of %s", name, pair.source)
				continue
			}
			got, err := row.by(sample, target{kind: pair.kind})
			if err != nil {
				continue // The text of the sample is not of every type.
			}
			want := declaredTypes[pair.kind].holds
			if !reflect.TypeOf(got).AssignableTo(want) {
				test.Errorf("%s: %s as %s gives %T, want %s",
					name, pair.source, pair.kind, got, want)
			}
		}
	}
}

func TestEveryRowGivesItsGoType(test *testing.T) {
	number := starlark.MakeInt(7)
	record := expr.NewRecord([]string{"a"},
		map[string]starlark.Value{"a": number})
	samples := map[reflect.Type]starlark.Value{}
	for _, sample := range []starlark.Value{
		starlark.None, starlark.True, starlark.String("a"),
		starlark.Bytes("raw"), number, starlark.Float(2.5),
		expr.NewDecimal(decimal.RequireFromString("1.50")),
		expr.NewTime(stamp), startime.Time(stamp),
		startime.Duration(gotime.Second),
		starlark.NewList([]starlark.Value{number}), starlark.Tuple{number},
		starlark.NewSet(0), record, starlark.NewDict(0),
	} {
		samples[reflect.TypeOf(sample)] = sample
	}
	for _, table := range []exprRows{fromExpression, fromData} {
		for pair, row := range table.rows {
			sample, ok := samples[pair.source]
			if !ok {
				test.Errorf("no sample of %s", pair.source)
				continue
			}
			got, holds := row.by(sample)
			if !holds {
				test.Errorf("%s does not hold %s", pair.result, sample)
			}
			if pair.result != anyType && reflect.TypeOf(got) != pair.result {
				test.Errorf("%s gives %T, want %s",
					pair.source, got, pair.result)
			}
		}
	}
}

func TestWhatAGoValueBecomes(test *testing.T) {
	type word string
	type rate float32
	cases := []struct {
		raw    any
		kind   tmpl.ValueType
		format string
		want   string
	}{
		{true, tmpl.TypeString, "", `string "true"`},
		{true, tmpl.TypeInt, "", "int 1"},
		{true, tmpl.TypeDate, "", "want a timestamp as text, got bool"},
		{word("7"), tmpl.TypeInt, "", "int 7"},
		{json.Number("1.10"), tmpl.TypeDecimal, "", "decimal 1.10"},
		{json.Number("1.10"), untyped, "", "float 1.1"},
		{json.Number("1e999"), untyped, "", `string "1e999"`},
		{json.Number("2"), tmpl.TypeBool, "", "bool True"},
		{int8(-7), tmpl.TypeString, "", `string "-7"`},
		{uint64(1 << 63), untyped, "", "int 9223372036854775808"},
		{20050524, tmpl.TypeDate, "%Y%m%d",
			"time.time 2005-05-24 00:00:00 +0000 UTC"},
		{new(big.Int).Lsh(big.NewInt(1), 80), tmpl.TypeInt, "",
			"int 1208925819614629174706176"},
		{2.5, tmpl.TypeDecimal, "", "decimal 2.5"},
		{2.5, tmpl.TypeString, "", "want text, got float64"},
		{float32(19.99), tmpl.TypeDecimal, "", "decimal 19.99"},
		{float32(19.99), tmpl.TypeFloat, "", "float 19.99"},
		{float32(19.99), untyped, "", "float 19.99"},
		{rate(0.1), untyped, "", "float 0.1"},
		{[]float32{0.1}, untyped, "", "list [0.1]"},
		{float32(math.Inf(-1)), untyped, "", "float -inf"},
		{decimal.RequireFromString("0.10"), tmpl.TypeString, "",
			`string "0.10"`},
		{decimal.RequireFromString("5.00"), tmpl.TypeInt, "", "int 5"},
		{decimal.RequireFromString("5.50"), tmpl.TypeInt, "",
			`"5.5" is not an integer`},
		{decimal.RequireFromString("1.00"), tmpl.TypeBool, "", "bool True"},
		{decimal.RequireFromString("0.00"), tmpl.TypeBool, "", "bool False"},
		{decimal.RequireFromString("20260102.0"), tmpl.TypeDate, "%Y%m%d",
			"time.time 2026-01-02 00:00:00 +0000 UTC"},
		{decimal.RequireFromString("20260102.0"), tmpl.TypeDatetime, "%Y%m%d",
			"time.time 2026-01-02 00:00:00 +0000 UTC"},
		{stamp, tmpl.TypeDate, "",
			"time.time 2005-05-24 00:00:00 +0200 +0200"},
		{stamp, tmpl.TypeString, "", `string "2005-05-24T22:53:30+02:00"`},
		{[2]int{1, 2}, tmpl.TypeList, "", "list [1, 2]"},
		{map[int]string{1: "a"}, untyped, "", `record record(1="a")`},
		{map[int]string{1: "a"}, tmpl.TypeObject, "",
			"want an object, got map[int]string"},
		{func() {}, untyped, "", "NoneType None"},
		{uintptr(7), untyped, "", "NoneType None"},
	}
	for _, tt := range cases {
		got := spelled(Convert(tt.raw, tt.kind, tt.format))
		if got != tt.want {
			test.Errorf("%T as %s\n got %s\nwant %s",
				tt.raw, tt.kind, got, tt.want)
		}
	}
}

// A field that the template does not declare
// keeps the type it arrived with, as a decimal and a time do.
func TestAnUndeclaredFieldKeepsADurationAndBytes(test *testing.T) {
	type raws []byte
	for _, tt := range []struct {
		raw  any
		want string
	}{
		{90 * gotime.Second, "time.duration 1m30s"},
		{[]byte("raw"), `bytes b"raw"`},
		{raws("raw"), `bytes b"raw"`},
		{[3]byte{1, 2, 3}, "list [1, 2, 3]"},
		{map[string]any{"at": gotime.Second}, "record record(at=1s)"},
	} {
		rec, err := Record(map[string]any{"field": tt.raw}, nil, 0)
		if err != nil {
			test.Fatal(err)
		}
		held, _ := rec.Attr("field")
		if got := spelled(held, nil); got != tt.want {
			test.Errorf("%T became %s, want %s", tt.raw, got, tt.want)
		}
	}
	for _, raw := range []any{gotime.Second, []byte("raw")} {
		got := spelled(Convert(raw, tmpl.TypeInt, ""))
		if want := fmt.Sprintf("want a number, got %T", raw); got != want {
			test.Errorf("a declared member: %s, want %s", got, want)
		}
	}
}

// What a parameter reads in its own way is in toParameter.
func TestWhatDiffersForAParameter(test *testing.T) {
	var none *starlark.List
	cases := []struct {
		raw  any
		kind tmpl.ValueType
		want string
	}{
		{`{"a":[1]}`, tmpl.TypeObject, "record record(a=[1])"},
		{`[1.5]`, tmpl.TypeList, "list [1.5]"},
		{true, tmpl.TypeInt, `"true" is not an integer`},
		{2, tmpl.TypeBool, `"2" is not a boolean`},
		{gotime.Second, tmpl.TypeString,
			"no parameter type holds a duration"},
		{none, tmpl.TypeList, "a parameter is never nil"},
	}
	for _, tt := range cases {
		if got := spelled(ParamValue(tt.raw, tt.kind, "")); got != tt.want {
			test.Errorf("%T as %s\n got %s\nwant %s",
				tt.raw, tt.kind, got, tt.want)
		}
	}
}

// A dict names the members of a record, so its keys are strings.
// One that is deeper in the data names them by the text of its keys.
func TestTheKeysOfASubreportsData(test *testing.T) {
	numbered := starlark.NewDict(1)
	if err := numbered.SetKey(starlark.MakeInt(1),
		starlark.String("a")); err != nil {
		test.Fatal(err)
	}
	named := starlark.NewDict(1)
	if err := named.SetKey(starlark.String("inner"), numbered); err != nil {
		test.Fatal(err)
	}
	rows, err := Sequence(starlark.Tuple{named})
	if err != nil {
		test.Fatal(err)
	}
	rec, err := Record(rows[0], nil, 0)
	if err != nil {
		test.Fatal(err)
	}
	if got := rec.String(); got != `record(inner=record(1="a"))` {
		test.Errorf("the record is %s", got)
	}
	want := "element 1 has a key that is int, and a record's names are strings"
	_, err = Sequence(starlark.Tuple{named, numbered})
	if err == nil || err.Error() != want {
		test.Errorf("got %v\nwant %s", err, want)
	}
}

// loop is a pointer that can lead to itself.
type loop *loop

// owner and order refer to each other,
// as the two ends of a relationship that a database library loads do.
type owner struct{ Orders []*order }

type order struct{ Owner *owner }

// Go cannot recover from a full stack,
// so a walk that does not end would end the program that builds the report.
func TestAValueThatHoldsItselfIsRefused(test *testing.T) {
	customer := &owner{}
	customer.Orders = []*order{{Owner: customer}}
	var around any
	around = &around
	var itself loop
	itself = &itself
	const deep = "nested more than 100 deep"

	for _, raw := range []any{customer, around, itself} {
		_, err := Record(map[string]any{"field": raw}, nil, 0)
		want := `record 0: member "field": ` + deep
		if err == nil || err.Error() != want {
			test.Errorf("a field with %T: %v", raw, err)
		}
		for name, convert := range map[string]func() (starlark.Value, error){
			"a member": func() (starlark.Value, error) {
				return Convert(raw, tmpl.TypeObject, "")
			},
			"a parameter": func() (starlark.Value, error) {
				return ParamValue(raw, tmpl.TypeObject, "")
			},
			"a constant": func() (starlark.Value, error) {
				return FromGo(raw)
			},
		} {
			if got := spelled(convert()); got != deep {
				test.Errorf("%s with %T: %s", name, raw, got)
			}
		}
	}

	pairs := starlark.NewDict(1)
	if err := pairs.SetKey(starlark.String("self"), pairs); err != nil {
		test.Fatal(err)
	}
	_, err := Sequence(starlark.Tuple{pairs})
	if err == nil || err.Error() != "element 0: "+deep {
		test.Errorf("a subreport's data: %v", err)
	}
	_, err = ToType(pairs, reflect.TypeFor[map[string]any]())
	if err == nil || err.Error() != deep {
		test.Errorf("an argument: %v", err)
	}
}

// The limit is the same for JSON, and a value just inside it is read.
func TestHowDeepAValueMayNest(test *testing.T) {
	for levels, ok := range map[int]bool{100: true, 101: false} {
		text := `{"field":` + strings.Repeat("[", levels) +
			strings.Repeat("]", levels) + "}"
		rows, err := ReadJSON(strings.NewReader(text))
		if err != nil {
			test.Fatal(err)
		}
		if _, err := Records(rows, nil); (err == nil) != ok {
			test.Errorf("%d levels: %v", levels, err)
		}
		nested := starlark.NewList(nil)
		for range levels - 1 {
			nested = starlark.NewList([]starlark.Value{nested})
		}
		if _, err := ToGo(nested); (err == nil) != ok {
			test.Errorf("%d levels to Go: %v", levels, err)
		}
	}
	_, err := ToType(starlark.None, reflect.TypeFor[loop]())
	if err != nil {
		test.Errorf("None as a pointer to itself: %v", err)
	}
	_, err = ToType(starlark.True, reflect.TypeFor[loop]())
	if err == nil || err.Error() != "nested more than 100 deep" {
		test.Errorf("a type that is a pointer to itself: %v", err)
	}
}

// What a program declares is fitted from the plain types of the table.
func TestWhatAValueOfAnExpressionBecomes(test *testing.T) {
	type (
		word  string
		small int8
		octet uint8
		raws  []octet
		size  struct {
			Width small `sr:"width"`
			Unit  *word
		}
	)
	number := func(value int) starlark.Value { return starlark.MakeInt(value) }
	pair := starlark.NewDict(2)
	for name, value := range map[string]starlark.Value{
		"width": number(3), "Unit": starlark.String("mm"), "more": number(1),
	} {
		if err := pair.SetKey(starlark.String(name), value); err != nil {
			test.Fatal(err)
		}
	}
	huge := starlark.MakeBigInt(new(big.Int).Lsh(big.NewInt(1), 80))
	vast := starlark.MakeBigInt(new(big.Int).Lsh(big.NewInt(1), 2000))
	list := starlark.NewList([]starlark.Value{number(1), number(2)})
	unit := word("mm")
	cases := []struct {
		value starlark.Value
		want  any
		fails string
	}{
		{starlark.String("a"), word("a"), ""},
		{starlark.True, true, ""},
		{number(7), small(7), ""},
		{number(7), uint16(7), ""},
		{number(7), float32(7), ""},
		{number(300), small(0), "300 does not fit data.small"},
		{number(-1), uint8(0), "-1 does not fit uint8"},
		{number(300), uint8(0), "300 does not fit uint8"},
		{vast, 0.0, vast.String() + " does not fit float64"},
		{starlark.Float(1e300), float32(0), "1e+300 does not fit float32"},
		{starlark.Float(2.5), 0, "want int, got float"},
		{starlark.Bytes("ab"), []byte("ab"), ""},
		{starlark.Bytes("ab"), []octet("ab"), ""},
		{starlark.Bytes("ab"), raws("ab"), ""},
		{starlark.Bytes(""), []octet{}, ""},
		{starlark.Tuple{starlark.Bytes("ab")}, []raws{raws("ab")}, ""},
		{list, []octet{1, 2}, ""},
		{list, []byte{1, 2}, ""},
		{starlark.Bytes("ab"), []int{}, "want []int, got bytes"},
		{list, []small{1, 2}, ""},
		{starlark.Tuple{list}, [][]string{},
			"element 0: element 0: want string, got int"},
		{pair, size{3, &unit}, ""},
		{pair, map[word]int{}, "Unit: want int, got string"},
		{starlark.None, (*int)(nil), ""},
		{starlark.None, 0, "want int, got NoneType"},
		{number(7), uintptr(0), "want uintptr, got int"},
		{number(7), [1]int{}, "want [1]int, got int"},
	}
	for _, tt := range cases {
		want := reflect.TypeOf(tt.want)
		got, err := ToType(tt.value, want)
		switch {
		case tt.fails != "" && err == nil:
			test.Errorf("%s as %s: want the error %s",
				tt.value, want, tt.fails)
		case err != nil && err.Error() != tt.fails:
			test.Errorf("%s as %s: %v, want %s",
				tt.value, want, err, tt.fails)
		case err == nil && !reflect.DeepEqual(got.Interface(), tt.want):
			test.Errorf("%s as %s = %v, want %v",
				tt.value, want, got, tt.want)
		}
	}

	for _, tt := range []struct {
		value starlark.Value
		want  any
	}{
		{starlark.None, nil}, {number(7), int64(7)}, {huge, huge.BigInt()},
		{list, []any{int64(1), int64(2)}},
		{pair, map[string]any{
			"width": int64(3), "Unit": "mm", "more": int64(1)}},
	} {
		got, err := ToGo(tt.value)
		if err != nil || !reflect.DeepEqual(got, tt.want) {
			test.Errorf("%s = %#v, %v, want %#v", tt.value, got, err, tt.want)
		}
	}
}

// A module that has a function with such a parameter does not load.
func TestWhatNoParameterCanBe(test *testing.T) {
	for want, ok := range map[reflect.Type]bool{
		reflect.TypeFor[any]():             true,
		reflect.TypeFor[starlark.Value]():  true,
		reflect.TypeFor[*starlark.List]():  true,
		reflect.TypeFor[*int]():            true,
		reflect.TypeFor[[]func()]():        true,
		reflect.TypeFor[map[string]any]():  true,
		reflect.TypeFor[gotime.Duration](): true,
		reflect.TypeFor[map[int]any]():     false,
		reflect.TypeFor[[2]int]():          false,
		reflect.TypeFor[uintptr]():         false,
		reflect.TypeFor[complex128]():      false,
		reflect.TypeFor[func()]():          false,
		reflect.TypeFor[error]():           false,
	} {
		if Receivable(want) != ok {
			test.Errorf("Receivable(%s) = %t", want, !ok)
		}
	}
}

// A record given to a map whose keys are not strings is refused.
func TestAMapThatNoRecordFits(test *testing.T) {
	record := expr.NewRecord([]string{"a"},
		map[string]starlark.Value{"a": starlark.String("x")})
	_, err := ToType(starlark.Tuple{record},
		reflect.TypeFor[[]map[int]string]())
	want := "element 0: want map[int]string, got record"
	if err == nil || err.Error() != want {
		test.Errorf("got %v\nwant %s", err, want)
	}
}

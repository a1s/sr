package data

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"reflect"
	"sort"
	"strconv"
	gotime "time"

	"github.com/a1s/sr/internal/expr"
	"github.com/a1s/sr/internal/tmpl"
	"github.com/shopspring/decimal"
	startime "go.starlark.net/lib/time"
	"go.starlark.net/starlark"
)

// This file converts Go values to the values of an expression.
// fromexpr.go converts the other way.

// untyped is the declared type of a value that has none: an undeclared
// field, what is inside an object or a list, and what a module gives.
const untyped tmpl.ValueType = -1

// kinds are the declared types that one conversion serves.
type kinds = []tmpl.ValueType

// toExpression lists every conversion of a Go value.
//
// A row has the Go type, the declared types, and the procedure
// that converts the one to the others. Before a row is looked for,
// plain reduces the value to a type that has rows: a struct to a map,
// an int32 to a json.Number. A pair that has no row is an error.
var toExpression = goTable(
	from[bool](kinds{untyped, tmpl.TypeBool}, toBool),
	from[bool](kinds{tmpl.TypeString}, viaText(strconv.FormatBool)),
	from[bool](kinds{tmpl.TypeInt, tmpl.TypeDecimal, tmpl.TypeFloat},
		viaText(oneOrZero)),

	from[string](kinds{untyped, tmpl.TypeString, tmpl.TypeInt,
		tmpl.TypeDecimal, tmpl.TypeFloat, tmpl.TypeBool,
		tmpl.TypeDate, tmpl.TypeDatetime}, viaText(itself)),

	from[json.Number](kinds{untyped}, toNumber),
	from[json.Number](kinds{tmpl.TypeBool}, isNotZero),
	from[json.Number](kinds{tmpl.TypeString, tmpl.TypeInt,
		tmpl.TypeDecimal, tmpl.TypeFloat,
		tmpl.TypeDate, tmpl.TypeDatetime}, viaText(json.Number.String)),

	from[float64](kinds{untyped}, toFloat),
	from[float64](kinds{tmpl.TypeInt, tmpl.TypeDecimal, tmpl.TypeFloat},
		viaText(plainDigits)),

	from[decimal.Decimal](kinds{untyped, tmpl.TypeDecimal}, toDecimal),
	from[decimal.Decimal](kinds{tmpl.TypeString, tmpl.TypeFloat},
		viaText(exactDigits)),
	from[decimal.Decimal](kinds{tmpl.TypeInt, tmpl.TypeBool,
		tmpl.TypeDate, tmpl.TypeDatetime}, viaText(decimal.Decimal.String)),

	from[gotime.Time](kinds{untyped, tmpl.TypeDatetime}, toTime),
	from[gotime.Time](kinds{tmpl.TypeDate}, toStartOfDay),
	from[gotime.Time](kinds{tmpl.TypeString, tmpl.TypeInt,
		tmpl.TypeDecimal, tmpl.TypeFloat, tmpl.TypeBool}, viaText(timestamp)),

	from[map[string]any](kinds{untyped, tmpl.TypeObject}, toRecord),
	from[[]any](kinds{untyped, tmpl.TypeList}, toList),

	// No declared type holds one of these.
	from[gotime.Duration](kinds{untyped}, toDuration),
	from[[]byte](kinds{untyped}, toBytes),
)

// toParameter lists what differs for the value of a parameter.
//
// Text may be JSON there, and a boolean or a number
// is read as the text that spells it is.
var toParameter = goTable(
	from[string](kinds{tmpl.TypeObject}, jsonToRecord),
	from[string](kinds{tmpl.TypeList}, jsonToList),
	from[bool](kinds{tmpl.TypeInt, tmpl.TypeDecimal, tmpl.TypeFloat,
		tmpl.TypeDate, tmpl.TypeDatetime}, viaText(strconv.FormatBool)),
	from[json.Number](kinds{tmpl.TypeBool}, viaText(json.Number.String)),
	from[gotime.Duration](kinds{tmpl.TypeString, tmpl.TypeInt,
		tmpl.TypeDecimal, tmpl.TypeFloat, tmpl.TypeBool,
		tmpl.TypeDate, tmpl.TypeDatetime,
		tmpl.TypeObject, tmpl.TypeList}, refuseDuration),
)

// declaredTypes says which type holds a value of each declared type
// in an expression, and what an error calls such a value.
var declaredTypes = map[tmpl.ValueType]struct {
	holds reflect.Type
	noun  string
}{
	untyped: {reflect.TypeFor[starlark.Value](),
		"a value a record can hold"},
	tmpl.TypeString:   {reflect.TypeFor[starlark.String](), "text"},
	tmpl.TypeInt:      {reflect.TypeFor[starlark.Int](), "a number"},
	tmpl.TypeDecimal:  {reflect.TypeFor[expr.Decimal](), "a number"},
	tmpl.TypeFloat:    {reflect.TypeFor[starlark.Float](), "a number"},
	tmpl.TypeBool:     {reflect.TypeFor[starlark.Bool](), "a boolean"},
	tmpl.TypeDate:     {reflect.TypeFor[expr.Time](), "a timestamp as text"},
	tmpl.TypeDatetime: {reflect.TypeFor[expr.Time](), "a timestamp as text"},
	tmpl.TypeObject:   {reflect.TypeFor[*expr.Record](), "an object"},
	tmpl.TypeList:     {reflect.TypeFor[*starlark.List](), "an array"},
}

// The procedures of the tables.

// toBool converts a boolean.
func toBool(raw bool, _ target) (starlark.Value, error) {
	return starlark.Bool(raw), nil
}

// isNotZero reads a number as a boolean.
func isNotZero(raw json.Number, _ target) (starlark.Value, error) {
	return starlark.Bool(raw != "0"), nil
}

// toNumber makes an integer where the digits are one, and a float otherwise.
//
// A number too large for a float stays text.
func toNumber(raw json.Number, _ target) (starlark.Value, error) {
	if whole, ok := new(big.Int).SetString(raw.String(), 10); ok {
		return starlark.MakeBigInt(whole), nil
	}
	num, err := raw.Float64()
	if err != nil {
		return starlark.String(raw), nil
	}
	return starlark.Float(num), nil
}

// toFloat converts a float.
func toFloat(raw float64, _ target) (starlark.Value, error) {
	return starlark.Float(raw), nil
}

// toDecimal keeps every digit of a decimal.
func toDecimal(raw decimal.Decimal, _ target) (starlark.Value, error) {
	return expr.NewDecimal(raw), nil
}

// toTime keeps a time in its own location.
func toTime(raw gotime.Time, _ target) (starlark.Value, error) {
	return expr.NewTime(raw), nil
}

// toStartOfDay gives the start of a time's day in the time's own location.
func toStartOfDay(raw gotime.Time, _ target) (starlark.Value, error) {
	return expr.NewTime(gotime.Date(raw.Year(), raw.Month(), raw.Day(),
		0, 0, 0, 0, raw.Location())), nil
}

// toDuration converts a duration.
func toDuration(raw gotime.Duration, _ target) (starlark.Value, error) {
	return startime.Duration(raw), nil
}

// refuseDuration says why no parameter is a duration.
func refuseDuration(gotime.Duration, target) (starlark.Value, error) {
	return nil, errors.New("no parameter type holds a duration")
}

// toBytes converts bytes, which are one value and not a list of numbers.
func toBytes(raw []byte, _ target) (starlark.Value, error) {
	return starlark.Bytes(raw), nil
}

// toRecord converts a map to a frozen record.
//
// The keys are sorted, because a Go map has no order
// and the printout must not depend on one.
func toRecord(raw map[string]any, want target) (starlark.Value, error) {
	if err := checkDepth(want.depth + 1); err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(raw))
	for key := range raw {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	values := make(map[string]starlark.Value, len(raw))
	for _, key := range keys {
		value, err := want.inside(raw[key])
		if err != nil {
			return nil, err
		}
		values[key] = value
	}
	rec := expr.NewRecord(keys, values)
	rec.Freeze()
	return rec, nil
}

// toList converts a slice to a frozen list.
func toList(raw []any, want target) (starlark.Value, error) {
	if err := checkDepth(want.depth + 1); err != nil {
		return nil, err
	}
	held := make([]starlark.Value, len(raw))
	for index, item := range raw {
		value, err := want.inside(item)
		if err != nil {
			return nil, err
		}
		held[index] = value
	}
	out := starlark.NewList(held)
	out.Freeze()
	return out, nil
}

// jsonToRecord reads the JSON object that a text holds.
func jsonToRecord(raw string, want target) (starlark.Value, error) {
	obj, err := tmpl.DecodeObject(raw)
	if err != nil {
		return nil, err
	}
	return toRecord(obj, want)
}

// jsonToList reads the JSON array that a text holds.
func jsonToList(raw string, want target) (starlark.Value, error) {
	array, err := tmpl.DecodeList(raw)
	if err != nil {
		return nil, err
	}
	return toList(array, want)
}

// viaText makes a procedure that writes a value as text,
// and reads the text by the declared type.
func viaText[Source any](
	spell func(Source) string,
) func(Source, target) (starlark.Value, error) {
	return func(raw Source, want target) (starlark.Value, error) {
		if want.kind == untyped {
			return starlark.String(spell(raw)), nil
		}
		return want.kind.ParseScalar(spell(raw), want.format)
	}
}

// itself spells text.
func itself(raw string) string { return raw }

// oneOrZero spells a boolean as a number.
func oneOrZero(raw bool) string {
	if raw {
		return "1"
	}
	return "0"
}

// plainDigits spells a float with no exponent.
func plainDigits(raw float64) string {
	return strconv.FormatFloat(raw, 'f', -1, 64)
}

// exactDigits spells a decimal with the zeros at its end, as 0.10.
//
// decimal.Decimal's own String leaves them out.
// The types that take no fraction are read from that: a column
// of a database that has two places gives the integer 5 as 5.00.
func exactDigits(raw decimal.Decimal) string {
	return expr.NewDecimal(raw).String()
}

// timestamp spells a time as RFC 3339.
func timestamp(raw gotime.Time) string { return raw.Format(gotime.RFC3339) }

// What reads the tables.

// goRow is one conversion of a Go type.
type goRow struct {
	source reflect.Type
	serves kinds
	by     func(any, target) (starlark.Value, error)
}

// goPair is what a row is found by.
type goPair struct {
	source reflect.Type
	kind   tmpl.ValueType
}

// goRows is a table that is ready to be looked up.
type goRows struct {
	rows map[goPair]goRow
	// sources are the types that have a row.
	sources map[reflect.Type]bool
}

// from makes a row.
//
// The compiler checks that the procedure reads the type the row names.
func from[Source any](
	serves kinds,
	by func(Source, target) (starlark.Value, error),
) goRow {
	return goRow{reflect.TypeFor[Source](), serves,
		func(raw any, want target) (starlark.Value, error) {
			return by(raw.(Source), want)
		}}
}

// goTable makes rows ready to be looked up.
//
// Two rows for one pair are a mistake in the table,
// and the program does not start with one.
func goTable(rows ...goRow) goRows {
	out := goRows{map[goPair]goRow{}, map[reflect.Type]bool{}}
	for _, row := range rows {
		out.sources[row.source] = true
		for _, kind := range row.serves {
			pair := goPair{row.source, kind}
			if _, twice := out.rows[pair]; twice {
				panic(fmt.Sprintf("two conversions of %s to %s", row.source, kind))
			}
			out.rows[pair] = row
		}
	}
	return out
}

// target is what a conversion has to give, and how it treats its value.
type target struct {
	kind   tmpl.ValueType
	format string
	// strict refuses a value that has no counterpart. Without it,
	// such a value reads as None: a struct that a program passes
	// as a record may have fields of any type, most of which
	// the template never reads.
	strict bool
	// parameter looks for a row in toParameter first,
	// and takes a map whose keys are not strings.
	parameter bool
	// depth is how many objects and lists the value is in.
	depth int
}

// convertInside is target.convert.
//
// A table cannot name a procedure that reads the table,
// so toRecord and toList reach it by this name, which init sets.
var convertInside func(target, any) (starlark.Value, error)

func init() { convertInside = target.convert }

// inside converts what an object or a list holds.
func (want target) inside(raw any) (starlark.Value, error) {
	return convertInside(target{kind: untyped, strict: want.strict,
		parameter: want.parameter, depth: want.depth + 1}, raw)
}

// convert finds the row for a value, and converts the value by it.
func (want target) convert(given any) (starlark.Value, error) {
	raw, err := want.plain(given)
	switch {
	case err != nil:
		return nil, err
	case raw == nil && want.kind == untyped:
		return starlark.None, nil
	case raw == nil && want.parameter:
		return nil, ErrNilParam
	}
	if value, ok := given.(starlark.Value); ok && want.kind == untyped {
		return expr.OwnTimes(value), nil
	}
	pair := goPair{reflect.TypeOf(raw), want.kind}
	if want.parameter {
		if row, ok := toParameter.rows[pair]; ok {
			return row.by(raw, want)
		}
	}
	if row, ok := toExpression.rows[pair]; ok {
		return row.by(raw, want)
	}
	if want.kind == untyped && !want.strict {
		return starlark.None, nil
	}
	return nil, fmt.Errorf("want %s, got %T",
		declaredTypes[want.kind].noun, given)
}

// plain reduces a Go value to a type that has rows, where it can.
//
// A pointer is what it points to, and a nil pointer is nil.
// A type of the program's own, such as a named string,
// is the type under it, a struct is a map, and an integer
// of any size is a json.Number. Any other value is returned as it is,
// and convert refuses it by its type.
func (want target) plain(given any) (any, error) {
	raw, err := pointed(given)
	if err != nil || raw == nil {
		return nil, err
	}
	if toExpression.sources[reflect.TypeOf(raw)] {
		return raw, nil
	}
	switch typed := raw.(type) {
	case *big.Int:
		return json.Number(typed.String()), nil
	case expr.Decimal:
		return typed.Val, nil
	case starlark.Value:
		if when, ok := expr.AsTime(typed); ok {
			return when, nil
		}
		return raw, nil
	}
	held := reflect.ValueOf(raw)
	switch {
	case held.Kind() == reflect.Struct:
		fields := StructFields(raw)
		if len(fields) == 0 && want.kind == untyped && want.strict {
			return nil, fmt.Errorf("want a value a record can hold, "+
				"got %T, which has no exported fields", raw)
		}
		return fields, nil
	case held.Kind() == reflect.Map:
		return want.plainMap(held)
	case held.Kind() == reflect.Slice &&
		held.Type().Elem().Kind() == reflect.Uint8:
		return held.Bytes(), nil
	case held.Kind() == reflect.Slice, held.Kind() == reflect.Array:
		return elements(held), nil
	case held.Kind() == reflect.Uintptr:
		// CanUint takes it, and it is an address and not a number.
		return raw, nil
	case held.CanInt():
		return json.Number(strconv.FormatInt(held.Int(), 10)), nil
	case held.CanUint():
		return json.Number(strconv.FormatUint(held.Uint(), 10)), nil
	case held.Kind() == reflect.Float32:
		return widened(float32(held.Float())), nil
	case held.CanFloat():
		return held.Float(), nil
	case held.Kind() == reflect.Bool:
		return held.Bool(), nil
	case held.Kind() == reflect.String:
		return held.String(), nil
	}
	return raw, nil
}

// widened returns the float64 that has the digits of a float32.
//
// The same number as a float64 has more digits, which the program
// never wrote: 19.99 would become 19.989999771118164.
func widened(raw float32) float64 {
	text := strconv.FormatFloat(float64(raw), 'g', -1, 32)
	num, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return float64(raw)
	}
	return num
}

// plainMap returns a map by the text of its keys.
//
// Keys that are not strings are refused in two places:
// in a declared member of a record, and in what a module gives.
func (want target) plainMap(held reflect.Value) (any, error) {
	named := held.Type().Key().Kind() == reflect.String
	switch {
	case named || want.parameter:
	case want.kind != untyped:
		return held.Interface(), nil
	case want.strict:
		return nil, fmt.Errorf(
			"a name in %s is not a string, and a record's names are strings",
			held.Type())
	}
	out := make(map[string]any, held.Len())
	for _, key := range held.MapKeys() {
		name := key.String()
		if !named {
			name = fmt.Sprint(key.Interface())
		}
		out[name] = held.MapIndex(key).Interface()
	}
	return out, nil
}

// elements returns the elements of a slice or an array.
func elements(held reflect.Value) []any {
	out := make([]any, held.Len())
	for index := range out {
		out[index] = held.Index(index).Interface()
	}
	return out
}

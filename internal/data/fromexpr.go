package data

import (
	"fmt"
	"maps"
	"math"
	"math/big"
	"reflect"
	"slices"
	gotime "time"

	"github.com/a1s/sr/internal/expr"
	"github.com/shopspring/decimal"
	startime "go.starlark.net/lib/time"
	"go.starlark.net/starlark"
)

// This file converts the values of an expression to Go values.
// toexpr.go converts the other way.

// fromExpression lists every conversion of an expression's value.
//
// A row has the type in the expression, the Go type,
// and the procedure that converts the one to the other.
// A row made by usual gives what a program that asks for any gets.
// A value whose type has no such row is given to that program as it is.
//
// The Go types are the plain ones. What a program declares
// is reduced to one of them by plainType, and the result
// is then fitted to it: an int64 to an int8,
// the members of a record to a struct.
var fromExpression = exprTable(
	usual[starlark.NoneType, any](nothing),
	usual[starlark.Bool, bool](same),
	usual[starlark.String, string](same),
	usual[starlark.Bytes, []byte](same),

	usual[starlark.Int, any](wholeNumber),
	also[starlark.Int, int64](starlark.Int.Int64),
	also[starlark.Int, uint64](starlark.Int.Uint64),
	also[starlark.Int, float64](nearestFloat),
	also[starlark.Int, *big.Int](bigNumber),
	also[starlark.Int, decimal.Decimal](wholeDecimal),

	usual[starlark.Float, float64](same),
	usual[expr.Decimal, decimal.Decimal](exactDecimal),
	usual[expr.Time, gotime.Time](same),
	usual[startime.Time, gotime.Time](same),
	usual[startime.Duration, gotime.Duration](same),

	usual[*starlark.List, items](listItems),
	usual[starlark.Tuple, items](tupleItems),
	also[*starlark.Set, items](setItems),
	usual[*expr.Record, members](recordMembers),
	usual[*starlark.Dict, members](dictMembers),
)

// fromData lists what differs for the data of a subreport.
//
// A dict inside a record of it is a record, whatever its keys are.
var fromData = fromExpression.with(
	usual[*starlark.Dict, members](dictMembersByText),
)

// items are the elements of a list, which become those of a slice.
type items []starlark.Value

// members are the members of a record,
// which become those of a map or the fields of a struct.
type members struct {
	names  []string
	values map[string]starlark.Value
}

// The procedures of the tables.
//
// Each reports false for a value that the Go type does not hold.

// same converts between two types that Go holds in the same way.
func same[Source starlark.Value, Result any](raw Source) (Result, bool) {
	want := reflect.TypeFor[Result]()
	return reflect.ValueOf(raw).Convert(want).Interface().(Result), true
}

// nothing converts None to nil.
func nothing(starlark.NoneType) (any, bool) { return nil, true }

// wholeNumber gives an int64, or a *big.Int where the number is larger.
func wholeNumber(raw starlark.Int) (any, bool) {
	if num, fits := raw.Int64(); fits {
		return num, true
	}
	return raw.BigInt(), true
}

// nearestFloat gives a float, unless the number is larger than any.
func nearestFloat(raw starlark.Int) (float64, bool) {
	num := float64(raw.Float())
	return num, !math.IsInf(num, 0)
}

// bigNumber keeps an integer of any size.
func bigNumber(raw starlark.Int) (*big.Int, bool) { return raw.BigInt(), true }

// wholeDecimal gives a decimal with no fraction.
func wholeDecimal(raw starlark.Int) (decimal.Decimal, bool) {
	return decimal.NewFromBigInt(raw.BigInt(), 0), true
}

// exactDecimal keeps every digit of a decimal.
func exactDecimal(raw expr.Decimal) (decimal.Decimal, bool) {
	return raw.Val, true
}

// listItems gives the elements of a list.
func listItems(raw *starlark.List) (items, bool) {
	return slices.Collect(raw.Elements()), true
}

// tupleItems gives the elements of a tuple.
func tupleItems(raw starlark.Tuple) (items, bool) { return items(raw), true }

// setItems gives the elements of a set.
func setItems(raw *starlark.Set) (items, bool) {
	return slices.Collect(raw.Elements()), true
}

// recordMembers gives the members of a record.
func recordMembers(raw *expr.Record) (members, bool) {
	out := members{raw.Keys(), map[string]starlark.Value{}}
	for _, name := range out.names {
		// The name is one that the record has, and there is no other error.
		out.values[name], _ = raw.Attr(name)
	}
	return out, true
}

// dictMembers gives the members of a dict whose keys are all strings.
func dictMembers(raw *starlark.Dict) (members, bool) {
	for key := range raw.Entries() {
		if _, ok := key.(starlark.String); !ok {
			return members{}, false
		}
	}
	return dictMembersByText(raw)
}

// dictMembersByText gives the members of a dict by the text of its keys.
func dictMembersByText(raw *starlark.Dict) (members, bool) {
	out := members{values: map[string]starlark.Value{}}
	for key, value := range raw.Entries() {
		name, ok := starlark.AsString(key)
		if !ok {
			name = key.String()
		}
		if _, twice := out.values[name]; !twice {
			out.names = append(out.names, name)
		}
		out.values[name] = value
	}
	return out, true
}

// ToGo returns a value of an expression as a Go program holds it.
//
// An integer is an int64, or a *big.Int where it does not fit,
// a record or a dict of names is a map[string]any,
// and a list or a tuple is a []any. A value that Go has no plain type for,
// such as a function, a module, or a set, is the starlark.Value itself.
func ToGo(value starlark.Value) (any, error) {
	return reading{rows: fromExpression}.usual(value)
}

// ToType converts a value of an expression to the Go type
// that a program declares.
//
// It is as exact as FromGo: text is not read as a number,
// and a float is not made a decimal. An integer is taken
// for a decimal or a float, as arithmetic takes it.
// None is nil, for a pointer or an any.
func ToType(value starlark.Value, want reflect.Type) (reflect.Value, error) {
	return reading{rows: fromExpression}.as(value, want)
}

// Receivable reports whether a parameter of a type can take any value.
//
// It judges the type alone, not what is inside it:
// a list of a type that no value has is refused when a call passes one.
func Receivable(want reflect.Type) bool {
	return want.Implements(valueType) || want == anyType ||
		want.Kind() == reflect.Pointer || plainType(nil, want) != nil
}

// What reads the tables.

var (
	anyType   = reflect.TypeFor[any]()
	valueType = reflect.TypeFor[starlark.Value]()
	intType   = reflect.TypeFor[starlark.Int]()
	bytesType = reflect.TypeFor[starlark.Bytes]()
)

// exprRow is one conversion of a type of an expression.
type exprRow struct {
	exprPair
	usual bool
	by    func(starlark.Value) (any, bool)
}

// exprPair is what a row is found by.
type exprPair struct{ source, result reflect.Type }

// exprRows is a table that is ready to be looked up.
type exprRows struct {
	rows map[exprPair]exprRow
	// usual are the rows that say what an any gets, by the source.
	usual map[reflect.Type]exprRow
	// results are the Go types that have a row.
	results map[reflect.Type]bool
}

// usual makes a row that also says what an any gets.
//
// The compiler checks that the procedure has the types the row names.
func usual[Source starlark.Value, Result any](
	by func(Source) (Result, bool),
) exprRow {
	row := also(by)
	row.usual = true
	return row
}

// also makes a row for a program that declares the Go type.
func also[Source starlark.Value, Result any](
	by func(Source) (Result, bool),
) exprRow {
	pair := exprPair{reflect.TypeFor[Source](), reflect.TypeFor[Result]()}
	return exprRow{exprPair: pair, by: func(value starlark.Value) (any, bool) {
		return by(value.(Source))
	}}
}

// exprTable makes rows ready to be looked up.
//
// Two rows for one pair are a mistake in the table,
// and the program does not start with one.
func exprTable(rows ...exprRow) exprRows {
	out := exprRows{map[exprPair]exprRow{}, map[reflect.Type]exprRow{},
		map[reflect.Type]bool{}}
	for _, row := range rows {
		if _, twice := out.rows[row.exprPair]; twice {
			panic(fmt.Sprintf(
				"two conversions of %s to %s", row.source, row.result))
		}
		out.add(row)
	}
	return out
}

// add puts a row in the table, in place of one for the same pair.
func (table exprRows) add(row exprRow) {
	table.rows[row.exprPair] = row
	table.results[row.result] = true
	if row.usual {
		table.usual[row.source] = row
	}
}

// with returns a table where some rows are in place of others.
func (table exprRows) with(rows ...exprRow) exprRows {
	out := exprRows{maps.Clone(table.rows), maps.Clone(table.usual),
		maps.Clone(table.results)}
	for _, row := range rows {
		out.add(row)
	}
	return out
}

// plainType is the Go type of the table that a program's type is fitted from.
//
// It is nil for a type that no value of an expression becomes.
func plainType(source, want reflect.Type) reflect.Type {
	zero := reflect.Zero(want)
	switch {
	case want.Kind() == reflect.Slice:
		// A slice of bytes takes bytes, and a list of numbers as well.
		if want.Elem().Kind() == reflect.Uint8 && source == bytesType {
			return reflect.TypeFor[[]byte]()
		}
		return reflect.TypeFor[items]()
	case fromExpression.results[want]:
		return want
	case want.Kind() == reflect.Uintptr:
		// CanUint takes it, and it is an address and not a number.
		return nil
	case zero.CanInt():
		return reflect.TypeFor[int64]()
	case zero.CanUint():
		return reflect.TypeFor[uint64]()
	case zero.CanFloat():
		return reflect.TypeFor[float64]()
	case want.Kind() == reflect.Bool:
		return reflect.TypeFor[bool]()
	case want.Kind() == reflect.String:
		return reflect.TypeFor[string]()
	case want.Kind() == reflect.Struct,
		want.Kind() == reflect.Map && want.Key().Kind() == reflect.String:
		return reflect.TypeFor[members]()
	}
	return nil
}

// reading converts one value and what is inside it, by a table.
type reading struct {
	rows exprRows
	// depth is how many lists and records the value is in.
	depth int
}

// inside is the reading of what a list or a record holds.
func (read reading) inside() reading {
	read.depth++
	return read
}

// usual gives what a program that asks for any gets.
func (read reading) usual(value starlark.Value) (any, error) {
	row, ok := read.rows.usual[reflect.TypeOf(value)]
	if !ok {
		return value, nil
	}
	got, holds := row.by(value)
	if !holds {
		return value, nil
	}
	want := reflect.TypeFor[[]any]()
	switch got.(type) {
	case items:
	case members:
		want = reflect.TypeFor[map[string]any]()
	default:
		return got, nil
	}
	out, err := read.fit(got, want)
	if err != nil {
		return nil, err
	}
	return out.Interface(), nil
}

// as gives a value of the type that a program declares.
func (read reading) as(
	value starlark.Value,
	want reflect.Type,
) (reflect.Value, error) {
	none := reflect.Value{}
	source := reflect.TypeOf(value)
	switch {
	case want == anyType:
		got, err := read.usual(value)
		if err != nil || got == nil {
			return reflect.Zero(want), err
		}
		return reflect.ValueOf(got), nil
	case source.AssignableTo(want):
		return reflect.ValueOf(value), nil
	}
	row, ok := read.rows.rows[exprPair{source, plainType(source, want)}]
	switch {
	case ok:
		if got, holds := row.by(value); holds {
			return read.fit(got, want)
		}
		if source == intType {
			return none, notFitting(value, want)
		}
	case want.Kind() == reflect.Pointer && value == starlark.None:
		return reflect.Zero(want), nil
	// A *starlark.List is a value itself, not a pointer to one.
	case want.Kind() == reflect.Pointer && !want.Implements(valueType):
		// A type can be a pointer to itself, so a pointer counts too.
		if err := checkDepth(read.depth + 1); err != nil {
			return none, err
		}
		held, err := read.inside().as(value, want.Elem())
		if err != nil {
			return none, err
		}
		out := reflect.New(want.Elem())
		out.Elem().Set(held)
		return out, nil
	}
	return none, fmt.Errorf("want %s, got %s", want, value.Type())
}

// fit gives a result of the table the type that the program declares.
func (read reading) fit(got any, want reflect.Type) (reflect.Value, error) {
	out := reflect.New(want).Elem()
	overflows := false
	switch typed := got.(type) {
	case items:
		if err := checkDepth(read.depth + 1); err != nil {
			return out, err
		}
		return out, read.fillSlice(out, typed)
	case members:
		if err := checkDepth(read.depth + 1); err != nil {
			return out, err
		}
		if want.Kind() == reflect.Map {
			return out, read.fillMap(out, typed)
		}
		return out, read.fillStruct(out, typed)
	case []byte:
		// Go converts bytes to no slice of the program's own byte type.
		out.SetBytes(typed)
		return out, nil
	case int64:
		overflows = out.OverflowInt(typed)
	case uint64:
		overflows = out.OverflowUint(typed)
	case float64:
		overflows = out.OverflowFloat(typed)
	}
	if overflows {
		return out, notFitting(got, want)
	}
	return reflect.ValueOf(got).Convert(want), nil
}

// fillSlice converts the elements of a list to those of a slice.
func (read reading) fillSlice(out reflect.Value, given items) error {
	want := out.Type()
	out.Set(reflect.MakeSlice(want, len(given), len(given)))
	for index, item := range given {
		held, err := read.inside().as(item, want.Elem())
		if err != nil {
			return within(fmt.Sprintf("element %d", index), err)
		}
		out.Index(index).Set(held)
	}
	return nil
}

// fillMap converts the members of a record to those of a map.
func (read reading) fillMap(out reflect.Value, given members) error {
	want := out.Type()
	out.Set(reflect.MakeMapWithSize(want, len(given.names)))
	for _, name := range given.names {
		held, err := read.inside().as(given.values[name], want.Elem())
		if err != nil {
			return within(name, err)
		}
		out.SetMapIndex(reflect.ValueOf(name).Convert(want.Key()), held)
	}
	return nil
}

// fillStruct converts the members of a record to the fields of a struct.
//
// A member that the struct lacks is left out,
// and a field that the record lacks is its zero value.
func (read reading) fillStruct(out reflect.Value, given members) error {
	for index := range out.NumField() {
		field := out.Type().Field(index)
		name, ok := FieldName(field)
		value, has := given.values[name]
		if !ok || !has {
			continue
		}
		held, err := read.inside().as(value, field.Type)
		if err != nil {
			return within(name, err)
		}
		out.Field(index).Set(held)
	}
	return nil
}

// notFitting refuses a number that is too large for its type.
func notFitting(value any, want reflect.Type) error {
	return fmt.Errorf("%v does not fit %s", value, want)
}

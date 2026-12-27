// Package data loads input records and coerces them to their declared types.
//
// Coercion happens once, at load, which is what turns "19.99" into an
// exact decimal and "2005-05-24T22:53:30Z" into a time value, rather than
// making every expression do it.
package data

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"reflect"
	"strings"

	"github.com/a1s/sr/internal/expr"
	"github.com/a1s/sr/internal/tmpl"
	"go.starlark.net/starlark"
)

// ReadJSON reads records from a JSON array document or from NDJSON,
// one record per line.
//
// The whole dataset is buffered: DATA_COUNT, report-scoped aggregates,
// and keep-together lookahead all need the full sequence.
// NDJSON exists so that a large dataset is not one giant JSON value,
// not to enable streaming.
//
// Byte order marks at the start are skipped, and so are those at the start
// of each NDJSON line: Windows PowerShell 5.1 writes one or two, and files
// that each open with one can be joined. See doc/template.md#data-input.
func ReadJSON(reader io.Reader) ([]map[string]any, error) {
	raw, err := io.ReadAll(reader)
	if err != nil {
		return nil, err
	}
	text := strings.TrimLeft(string(raw), byteOrderMark)
	if strings.HasPrefix(text, "\xff\xfe") || strings.HasPrefix(text, "\xfe\xff") {
		return nil, errors.New("not JSON: it is UTF-16; write it as UTF-8")
	}
	// White space that JSON does not have, such as a form feed,
	// is no error around the records either.
	records := strings.TrimSpace(withoutLineMarks(text))
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, nil
	}
	if text[0] == '[' {
		dec := json.NewDecoder(strings.NewReader(text))
		dec.UseNumber()
		var rows []map[string]any
		if err := dec.Decode(&rows); err != nil {
			return nil, fmt.Errorf("reading the JSON array: %w", err)
		}
		return rows, nil
	}
	var rows []map[string]any
	dec := json.NewDecoder(strings.NewReader(records))
	dec.UseNumber()
	for line := 1; ; line++ {
		var row map[string]any
		if err := dec.Decode(&row); err == io.EOF {
			break
		} else if err != nil {
			return nil, fmt.Errorf("record %d: %w", line, err)
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// byteOrderMark is U+FEFF, which some programs put before UTF-8 text.
const byteOrderMark = "\ufeff"

// withoutLineMarks removes the byte order marks at the start of each line.
//
// A string in JSON has no line break in it, so none of these marks
// is in a string.
func withoutLineMarks(text string) string {
	for strings.Contains(text, "\n"+byteOrderMark) {
		text = strings.ReplaceAll(text, "\n"+byteOrderMark, "\n")
	}
	return text
}

// Records converts loaded rows into the frozen records expressions see.
func Records(rows []map[string]any, decl *tmpl.Records) ([]*expr.Record, error) {
	out := make([]*expr.Record, 0, len(rows))
	for index, row := range rows {
		rec, err := Record(row, decl, index)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, nil
}

// Record converts one row.
//
// A member present in the data but not declared is not an error — data often
// carries members a report does not use. It is not reachable as a bare name,
// but it stays reachable as THIS["name"].
func Record(row map[string]any, decl *tmpl.Records, index int) (*expr.Record, error) {
	values := make(map[string]starlark.Value, len(row))
	var keys []string

	declared := map[string]bool{}
	if decl != nil {
		for _, member := range decl.Members {
			declared[member.Name] = true
			raw, present := row[member.Name]
			value, err := coerce(raw, present, member)
			if err != nil {
				return nil, fmt.Errorf("record %d: member %q: %w",
					index, member.Name, err)
			}
			keys = append(keys, member.Name)
			values[member.Name] = value
		}
	}
	for name, raw := range row {
		if declared[name] {
			continue
		}
		value, err := target{kind: untyped}.convert(raw)
		if err != nil {
			return nil, fmt.Errorf("record %d: member %q: %w", index, name, err)
		}
		keys = append(keys, name)
		values[name] = value
	}
	rec := expr.NewRecord(keys, values)
	rec.Freeze()
	return rec, nil
}

func coerce(raw any, present bool, member *tmpl.RecordMember) (starlark.Value, error) {
	if !present || isNil(raw) {
		if member.Nullable {
			return starlark.None, nil
		}
		if !present {
			return nil, fmt.Errorf(
				"the record has no such field, and the member is not nullable")
		}
		return nil, fmt.Errorf("null in a member that is not nullable")
	}
	return Convert(raw, member.Type, member.Format)
}

// Convert coerces one value to a declared type.
//
// The value may have come from JSON or straight from Go, since the library API
// takes records as maps or structs: a decimal.Decimal and a time.Time arrive
// as themselves rather than as text.
func Convert(raw any, kind tmpl.ValueType, format string) (starlark.Value, error) {
	return target{kind: kind, format: format}.convert(raw)
}

// ErrNilParam refuses nil as the value of a parameter.
//
// A record member may be nullable. A parameter may not, and a caller
// that wants the default leaves the name out.
var ErrNilParam = errors.New("a parameter is never nil")

// ParamValue reads a parameter value that a Go program supplied.
//
// A string is text, and ParamText parses it. Any other value is read
// as the value of a declared record member is: a time in a date parameter
// is the start of its day in its own location, and a number is written
// as text, which format reads in a date or a datetime.
//
// A Starlark value of the declared type is used as it is.
func ParamValue(
	raw any,
	kind tmpl.ValueType,
	format string,
) (starlark.Value, error) {
	if isNil(raw) {
		return nil, ErrNilParam
	}
	if value, ok := raw.(starlark.Value); ok {
		value = expr.OwnTimes(value)
		// A time has the type of a date, but may be later in the day.
		if kind != tmpl.TypeDate && MatchesType(value, kind) {
			return value, nil
		}
		plain, err := ToGo(value)
		if err != nil {
			return nil, err
		}
		raw = plain
	}
	want := target{kind: kind, format: format, strict: true, parameter: true}
	return want.convert(raw)
}

// FromGo returns a Go value as an expression holds it.
//
// It is for what a program gives an application module: a constant,
// or the result of a function. The conversion is that of a record's
// value, but a value with no counterpart is an error and not None.
// A duration and bytes, which no record member declares, are kept.
// A Starlark value comes back as it is.
func FromGo(raw any) (starlark.Value, error) {
	return target{kind: untyped, strict: true}.convert(raw)
}

// deepest is how deep lists and records may nest, in either direction.
//
// It is more than the data of a report need, and it ends
// the walk of a value that leads back to itself. Without an end,
// such a walk would end the program: Go cannot recover
// from a stack that is full.
const deepest = 100

// errDeep refuses a value that nests deeper than that.
var errDeep = fmt.Errorf("nested more than %d deep", deepest)

// checkDepth refuses a list or a record that is too many deep,
// counting itself.
func checkDepth(depth int) error {
	if depth > deepest {
		return errDeep
	}
	return nil
}

// within names the place of an error.
//
// A value nested too deep has a hundred places,
// and none is the mistake, so its error keeps the words it has.
func within(place string, err error) error {
	if errors.Is(err, errDeep) {
		return err
	}
	return fmt.Errorf("%s: %w", place, err)
}

// pointed follows pointers to the value they lead to.
//
// A nil pointer is nil. A pointer that is a value itself,
// such as a *big.Int or a *starlark.List, is not followed.
func pointed(raw any) (any, error) {
	for hops := 0; ; hops++ {
		if err := checkDepth(hops); err != nil {
			return nil, err
		}
		pointer := reflect.ValueOf(raw)
		if pointer.Kind() != reflect.Pointer {
			return raw, nil
		}
		if pointer.IsNil() {
			return nil, nil
		}
		switch raw.(type) {
		case *big.Int, starlark.Value:
			return raw, nil
		}
		raw = pointer.Elem().Interface()
	}
}

// isNil reports whether a value is nil, or a pointer that leads to nil.
//
// A struct has a nil pointer in a field that has no value.
func isNil(raw any) bool {
	held, err := pointed(raw)
	return held == nil && err == nil
}

// StructFields maps a struct's exported fields to member names,
// by an `sr` tag where one is given and by field name otherwise.
func StructFields(value any) map[string]any {
	out := map[string]any{}
	held, err := pointed(value)
	if err != nil {
		return out
	}
	rv := reflect.ValueOf(held)
	if rv.Kind() != reflect.Struct {
		return out
	}
	rt := rv.Type()
	for index := 0; index < rt.NumField(); index++ {
		if name, ok := FieldName(rt.Field(index)); ok {
			out[name] = rv.Field(index).Interface()
		}
	}
	return out
}

// FieldName is the member name a struct's field has in a record.
//
// It reports false for a field that no record has: one that is
// not exported, or one whose tag is `sr:"-"`.
func FieldName(field reflect.StructField) (string, bool) {
	if !field.IsExported() {
		return "", false
	}
	tag := strings.Split(field.Tag.Get("sr"), ",")[0]
	switch tag {
	case "-":
		return "", false
	case "":
		return field.Name, true
	}
	return tag, true
}

// Rows normalises the library API's input — a slice of maps,
// or of structs — into the map form the coercion path takes.
func Rows(records any) ([]map[string]any, error) {
	switch typed := records.(type) {
	case nil:
		return nil, nil
	case []map[string]any:
		return typed, nil
	}
	rv := reflect.ValueOf(records)
	if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
		return nil, fmt.Errorf("records must be a slice, got %T", records)
	}
	out := make([]map[string]any, rv.Len())
	for index := range out {
		item := rv.Index(index).Interface()
		switch typed := item.(type) {
		case map[string]any:
			out[index] = typed
		default:
			fields := StructFields(typed)
			if len(fields) == 0 {
				return nil, fmt.Errorf(
					"record %d: want a map or a struct, got %T", index, item)
			}
			out[index] = fields
		}
	}
	return out, nil
}

// ParamText parses a parameter value supplied as text, from the command
// line or from a `default`, according to its declared type.
//
// The text is read by the functions the template package holds
// a `default` to when the template loads, so a default that loads
// is one the build accepts.
func ParamText(text string, kind tmpl.ValueType, format string) (starlark.Value, error) {
	want := target{kind: kind, format: format, strict: true, parameter: true}
	return want.convert(text)
}

// MatchesType reports whether a value already has the declared type,
// which is what a defaultexpr result and a subreport arg must satisfy.
func MatchesType(value starlark.Value, kind tmpl.ValueType) bool {
	return reflect.TypeOf(value) == declaredTypes[kind].holds
}

// Sequence converts an expression's result into rows.
//
// This is how a subreport reads the nested sequence its `data` names.
//
// The elements arrive as Starlark values, already generic: a member declared
// type="list" holds whatever JSON put there, untyped. Turning them back into
// the plain Go shape a record is read from means the subreport's `records`
// coerces them exactly as a top-level `records` coerces the input file,
// rather than through a second path that could disagree with it.
func Sequence(value starlark.Value) ([]map[string]any, error) {
	if value == nil || value == starlark.None {
		return nil, nil
	}
	seq, ok := value.(starlark.Iterable)
	if !ok {
		return nil, fmt.Errorf("want a sequence of records, got %s", value.Type())
	}
	iter := seq.Iterate()
	defer iter.Done()
	var rows []map[string]any
	var item starlark.Value
	for index := 0; iter.Next(&item); index++ {
		if dict, ok := item.(*starlark.Dict); ok {
			for _, key := range dict.Keys() {
				if _, ok := key.(starlark.String); !ok {
					return nil, fmt.Errorf("element %d has a key that is %s, "+
						"and a record's names are strings", index, key.Type())
				}
			}
		}
		plain, err := reading{rows: fromData}.usual(item)
		if err != nil {
			return nil, fmt.Errorf("element %d: %w", index, err)
		}
		row, ok := plain.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("element %d is %s, and a record is an object",
				index, item.Type())
		}
		rows = append(rows, row)
	}
	return rows, nil
}

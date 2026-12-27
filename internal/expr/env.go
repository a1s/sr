package expr

import (
	"fmt"
	"math"
	gotime "time"

	"github.com/a1s/sr/internal/datefmt"
	starmath "go.starlark.net/lib/math"
	"go.starlark.net/starlark"
)

// PredefinedNames are the names the engine supplies to every expression,
// per doc/expressions.md#predefined-variables. Per-group names --
// <group>_COUNT and <group>_PAGE_NUMBER -- are added by the template.
var PredefinedNames = []string{
	"THIS",
	"ITEM_NUMBER",
	"DATA_COUNT",
	"REPORT_COUNT",
	"PAGE_COUNT",
	"COLUMN_COUNT",
	"PAGE_NUMBER",
	"COLUMN_NUMBER",
	"VERTICAL_POSITION",
	"VERTICAL_SPACE",
	"BUILD_TIME",
	"FINAL",
}

// FinalName is the namespace through which end-of-scope values are read.
const FinalName = "FINAL"

// PositionNames are the two predefined names whose value depends on where in
// the frame a band lands. A band whose expressions read either is not cached.
var PositionNames = []string{"VERTICAL_POSITION", "VERTICAL_SPACE"}

// Predeclared is the fixed part of every expression's environment: the modules
// and the engine's own builtins. Names here resolve ahead of parameters,
// variables, and record fields, which is why a template may not reuse one.
var Predeclared = starlark.StringDict{
	"math":     starmath.Module,
	"time":     timeModule,
	"regex":    regexModule,
	"strftime": starlark.NewBuiltin("strftime", builtinStrftime),
	"format":   starlark.NewBuiltin("format", builtinFormat),
	"decimal":  starlark.NewBuiltin("decimal", builtinDecimal),
	"quantize": starlark.NewBuiltin("quantize", builtinQuantize),
	"round":    starlark.NewBuiltin("round", builtinRound),
	// The rest shadow the universals. These also accept a decimal.
	"abs":   starlark.NewBuiltin("abs", builtinAbs),
	"float": starlark.NewBuiltin("float", builtinFloat),
	"int":   starlark.NewBuiltin("int", builtinInt),
	// These count a string in codepoints, and compare a decimal with an int.
	"dict":    starlark.NewBuiltin("dict", builtinDict),
	"dir":     starlark.NewBuiltin("dir", viewFirst),
	"getattr": starlark.NewBuiltin("getattr", viewFirst),
	"hasattr": starlark.NewBuiltin("hasattr", viewFirst),
	"len":     starlark.NewBuiltin("len", builtinLen),
	"max":     starlark.NewBuiltin("max", builtinExtremum),
	"min":     starlark.NewBuiltin("min", builtinExtremum),
	"set":     starlark.NewBuiltin("set", builtinSet),
	"sorted":  starlark.NewBuiltin("sorted", builtinSorted),
}

// blockedUniversals are Starlark universals the dialect does not offer.
// A template has nowhere to print to, so naming `print` is a compile error
// rather than a call that goes nowhere.
var blockedUniversals = map[string]string{
	"print": "print is not available: a template has nowhere to print to",
}

// IsPredeclared reports whether a name is supplied by the fixed environment.
func IsPredeclared(name string) bool {
	_, ok := Predeclared[name]
	return ok
}

// IsUniversal reports whether a name is a Starlark builtin the dialect keeps.
func IsUniversal(name string) bool {
	if _, blocked := blockedUniversals[name]; blocked {
		return false
	}
	_, ok := starlark.Universe[name]
	return ok
}

// IsReserved reports whether a name is unavailable for a parameter, variable,
// or group because resolution puts something else first.
func IsReserved(name string) bool {
	if IsPredeclared(name) || IsUniversal(name) {
		return true
	}
	for _, predefined := range PredefinedNames {
		if predefined == name {
			return true
		}
	}
	_, blocked := blockedUniversals[name]
	return blocked
}

func builtinFormat(
	thread *starlark.Thread,
	fn *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
) (starlark.Value, error) {
	if len(kwargs) > 0 {
		return nil, fmt.Errorf("format: unexpected keyword argument")
	}
	if len(args) == 0 {
		return nil, fmt.Errorf("format: missing format specification")
	}
	spec, ok := starlark.AsString(args[0])
	if !ok {
		return nil, fmt.Errorf("format: specification must be a string, got %s", args[0].Type())
	}
	text, err := Format(spec, args[1:])
	if err != nil {
		return nil, err
	}
	return starlark.String(text), nil
}

func builtinDecimal(
	thread *starlark.Thread,
	fn *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
) (starlark.Value, error) {
	var value starlark.Value
	if err := starlark.UnpackPositionalArgs("decimal", args, kwargs, 1, &value); err != nil {
		return nil, err
	}
	switch typed := value.(type) {
	case Decimal:
		return typed, nil
	case starlark.String:
		return ParseDecimal(string(typed))
	case starlark.Int:
		return ParseDecimal(typed.String())
	case starlark.Float:
		return nil, fmt.Errorf("decimal(): a float is not exact; write decimal(str(f)) to accept the conversion")
	}
	return nil, fmt.Errorf("decimal(): cannot convert %s", value.Type())
}

func builtinQuantize(
	thread *starlark.Thread,
	fn *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
) (starlark.Value, error) {
	var value starlark.Value
	var places int
	err := starlark.UnpackPositionalArgs("quantize", args, kwargs, 2, &value, &places)
	if err != nil {
		return nil, err
	}
	dec, ok := value.(Decimal)
	if !ok {
		return nil, fmt.Errorf("quantize(): want a decimal, got %s", value.Type())
	}
	// Quantize takes an int32, and converting a larger count would wrap
	// it to a different one.
	if places < math.MinInt32 || places > math.MaxInt32 {
		return nil, fmt.Errorf("quantize(): %d places is out of range", places)
	}
	return dec.Quantize(int32(places)), nil
}

// builtinRound rounds a number to a whole one, half away from zero.
//
// The result is an int, where math.round gives a float.
func builtinRound(
	thread *starlark.Thread,
	fn *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
) (starlark.Value, error) {
	var value starlark.Value
	err := starlark.UnpackPositionalArgs("round", args, kwargs, 1, &value)
	if err != nil {
		return nil, err
	}
	switch typed := value.(type) {
	case starlark.Int:
		return typed, nil
	case Decimal:
		return starlark.MakeBigInt(typed.Quantize(0).BigInt()), nil
	case starlark.Float:
		num := float64(typed)
		if math.IsInf(num, 0) || math.IsNaN(num) {
			return nil, fmt.Errorf("round(): want a finite number, got %v", typed)
		}
		return starlark.NumberToInt(starlark.Float(math.Round(num)))
	}
	return nil, fmt.Errorf("round(): want a number, got %s", value.Type())
}

func builtinAbs(
	thread *starlark.Thread,
	fn *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
) (starlark.Value, error) {
	if len(args) == 1 && len(kwargs) == 0 {
		if dec, ok := args[0].(Decimal); ok {
			return Decimal{Val: dec.Val.Abs()}, nil
		}
	}
	return starlark.Call(thread, starlark.Universe["abs"], args, kwargs)
}

func builtinFloat(
	thread *starlark.Thread,
	fn *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
) (starlark.Value, error) {
	if len(args) == 1 {
		if dec, ok := args[0].(Decimal); ok {
			return starlark.Float(dec.Float()), nil
		}
	}
	return starlark.Call(thread, starlark.Universe["float"], args, kwargs)
}

func builtinInt(
	thread *starlark.Thread,
	fn *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
) (starlark.Value, error) {
	if len(args) == 1 {
		if dec, ok := args[0].(Decimal); ok {
			return starlark.MakeBigInt(dec.BigInt()), nil
		}
	}
	return starlark.Call(thread, starlark.Universe["int"], args, kwargs)
}

func builtinStrftime(
	thread *starlark.Thread,
	fn *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
) (starlark.Value, error) {
	var value starlark.Value
	var spec string
	err := starlark.UnpackPositionalArgs("strftime", args, kwargs, 2, &value, &spec)
	if err != nil {
		return nil, err
	}
	when, ok := value.(Time)
	if !ok {
		return nil, fmt.Errorf("strftime(): want a time, got %s", value.Type())
	}
	text, err := datefmt.Write(spec, gotime.Time(when))
	if err != nil {
		return nil, err
	}
	return starlark.String(text), nil
}

// Truth applies the truth rules of doc/expressions.md#truth-values.
//
// The one rule that is not Starlark's own is for a record, which is
// true whenever it is not None. Everything else -- including a time value,
// which is false only when it is the zero time -- follows the host dialect.
func Truth(value starlark.Value) bool {
	if value == nil {
		return false
	}
	return bool(value.Truth())
}

package expr

import (
	"fmt"
	gotime "time"

	"github.com/a1s/sr/internal/datefmt"
	startime "go.starlark.net/lib/time"
	"go.starlark.net/starlark"
	"go.starlark.net/starlarkstruct"
	"go.starlark.net/syntax"
)

// Time is the time value of every expression.
//
// It is Starlark's time.time, but for the date format its .format takes:
// doc/expressions.md#date-formats gives it strftime directives, where
// go.starlark.net/lib/time takes a Go reference-time layout. That method
// is bound to the library's type, so the engine has a type of its own.
// It keeps the library's name, its string form, and the rest of its
// behaviour, and works with the library's durations unchanged.
type Time gotime.Time

var (
	_ starlark.HasAttrs       = Time{}
	_ starlark.HasBinary      = Time{}
	_ starlark.TotallyOrdered = Time{}
)

// NewTime returns a Go time as an expression's time value.
func NewTime(when gotime.Time) Time { return Time(when) }

// AsTime returns the Go time a time value holds, whichever
// of the engine's type and Starlark's library type it is.
func AsTime(value starlark.Value) (gotime.Time, bool) {
	switch typed := value.(type) {
	case Time:
		return gotime.Time(typed), true
	case startime.Time:
		return gotime.Time(typed), true
	}
	return gotime.Time{}, false
}

// String writes the time as Starlark's time.time does.
func (when Time) String() string {
	return startime.Time(when).String()
}

// Type is Starlark's name for a time, so type() answers as it did.
func (when Time) Type() string { return "time.time" }

// Freeze does nothing: a time is immutable.
func (when Time) Freeze() {}

// Truth is false for the zero time only.
func (when Time) Truth() starlark.Bool { return startime.Time(when).Truth() }

// Hash agrees with Starlark's time.time, so equal times hash alike.
func (when Time) Hash() (uint32, error) { return startime.Time(when).Hash() }

// Cmp orders two times.
func (when Time) Cmp(other starlark.Value, depth int) (int, error) {
	that, ok := AsTime(other)
	if !ok {
		return 0, fmt.Errorf("cannot compare %s with %s",
			when.Type(), other.Type())
	}
	return gotime.Time(when).Compare(that), nil
}

// Binary implements time + duration, time - duration and time - time.
//
// A duration is the library's. Its own Binary knows only the library's
// time, so `duration + time` comes here, with the time on the right.
func (when Time) Binary(
	op syntax.Token,
	other starlark.Value,
	side starlark.Side,
) (starlark.Value, error) {
	this := gotime.Time(when)
	switch op {
	case syntax.PLUS:
		if span, ok := other.(startime.Duration); ok {
			return Time(this.Add(gotime.Duration(span))), nil
		}
	case syntax.MINUS:
		if span, ok := other.(startime.Duration); ok && side == starlark.Left {
			return Time(this.Add(-gotime.Duration(span))), nil
		}
		if that, ok := AsTime(other); ok {
			if side == starlark.Right {
				return startime.Duration(that.Sub(this)), nil
			}
			return startime.Duration(this.Sub(that)), nil
		}
	}
	return nil, nil
}

// Attr returns a field of the time, or one of its two methods.
func (when Time) Attr(name string) (starlark.Value, error) {
	switch name {
	case "format":
		method := starlark.NewBuiltin(name, timeFormat)
		return method.BindReceiver(when), nil
	case "in_location":
		method := starlark.NewBuiltin(name, timeInLocation)
		return method.BindReceiver(when), nil
	}
	return startime.Time(when).Attr(name)
}

// AttrNames lists the methods and then the fields,
// as Starlark's time.time does.
func (when Time) AttrNames() []string {
	return startime.Time(when).AttrNames()
}

// timeFormat is a time's .format: the time written by a date format.
func timeFormat(
	thread *starlark.Thread,
	fn *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
) (starlark.Value, error) {
	var spec string
	err := starlark.UnpackPositionalArgs("format", args, kwargs, 1, &spec)
	if err != nil {
		return nil, err
	}
	text, err := datefmt.Write(spec, gotime.Time(fn.Receiver().(Time)))
	if err != nil {
		return nil, err
	}
	return starlark.String(text), nil
}

// timeInLocation is a time's .in_location: the same instant elsewhere.
func timeInLocation(
	thread *starlark.Thread,
	fn *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
) (starlark.Value, error) {
	var name string
	err := starlark.UnpackPositionalArgs(
		"in_location", args, kwargs, 1, &name)
	if err != nil {
		return nil, err
	}
	location, err := gotime.LoadLocation(name)
	if err != nil {
		return nil, err
	}
	return Time(gotime.Time(fn.Receiver().(Time)).In(location)), nil
}

// timeModule is Starlark's time module with `now` removed, since
// expressions are hermetic and BUILD_TIME is the only clock, and with
// the engine's own time in place of the library's: `parse_time` reads
// a date format, and every other function's time is converted.
var timeModule = func() *starlarkstruct.Module {
	members := make(starlark.StringDict, len(startime.Module.Members))
	for name, value := range startime.Module.Members {
		switch name {
		case "now":
			continue
		case "parse_time":
			members[name] = starlark.NewBuiltin(name, builtinParseTime)
			continue
		}
		if builtin, ok := value.(*starlark.Builtin); ok {
			members[name] = ownTimes(builtin)
			continue
		}
		members[name] = value
	}
	return &starlarkstruct.Module{Name: "time", Members: members}
}()

// ownTimes wraps a function of Starlark's time module
// so that a time it returns is the engine's.
func ownTimes(library *starlark.Builtin) *starlark.Builtin {
	return starlark.NewBuiltin(library.Name(), func(
		thread *starlark.Thread,
		_ *starlark.Builtin,
		args starlark.Tuple,
		kwargs []starlark.Tuple,
	) (starlark.Value, error) {
		result, err := library.CallInternal(thread, args, kwargs)
		if err != nil {
			return nil, err
		}
		if when, ok := result.(startime.Time); ok {
			return Time(when), nil
		}
		return result, nil
	})
}

// builtinParseTime is time.parse_time.
//
// With no format the text is an RFC 3339 timestamp, offset and all.
// A format is read by its strftime directives, and a time
// whose format names no zone is in location, UTC unless it is given.
func builtinParseTime(
	thread *starlark.Thread,
	fn *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
) (starlark.Value, error) {
	var text string
	var spec starlark.Value = starlark.None
	locationName := "UTC"
	err := starlark.UnpackArgs("parse_time", args, kwargs,
		"x", &text, "format?", &spec, "location?", &locationName)
	if err != nil {
		return nil, err
	}
	location := gotime.UTC
	if locationName != "UTC" {
		if location, err = gotime.LoadLocation(locationName); err != nil {
			return nil, err
		}
	}
	switch typed := spec.(type) {
	case starlark.NoneType:
		// The offset is the text's, so the location is not needed.
		// Read in UTC, an offset is fixed rather than named after a zone
		// that shares it, which would depend on the machine's own zone.
		when, err := gotime.ParseInLocation(gotime.RFC3339, text, gotime.UTC)
		if err != nil {
			return nil, err
		}
		return Time(when), nil
	case starlark.String:
		when, err := datefmt.Read(string(typed), text, location)
		if err != nil {
			return nil, err
		}
		return Time(when), nil
	}
	return nil, fmt.Errorf("parse_time(): want a string format, got %s",
		spec.Type())
}

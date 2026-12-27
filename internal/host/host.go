// Package host makes modules of the language from the functions
// and constants of the program that loads a template.
//
// The specification is doc/template.md#modules-from-the-library
// and doc/expressions.md#application-modules.
package host

import (
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/a1s/sr/internal/data"
	"github.com/a1s/sr/internal/expr"
	"go.starlark.net/starlark"
)

// Module is one application module as the program gives it.
type Module struct {
	Name string
	// Members are its functions and constants, by name.
	Members map[string]any
}

// Runtime makes the environment of a load that was given modules.
//
// Each constant is converted here, once, so that every build
// of the template reads what it became. With no modules
// there is nothing to add, and the answer is nil.
func Runtime(given []Module) (*expr.Runtime, error) {
	if len(given) == 0 {
		return nil, nil
	}
	modules := make([]*expr.Module, 0, len(given))
	taken := make(map[string]bool, len(given))
	for _, module := range given {
		if err := checkName(module.Name); err != nil {
			return nil, err
		}
		if taken[module.Name] {
			return nil, fmt.Errorf("module %q is given twice", module.Name)
		}
		taken[module.Name] = true
		made, err := makeModule(module)
		if err != nil {
			return nil, err
		}
		modules = append(modules, made)
	}
	return expr.NewRuntime(modules), nil
}

// checkName refuses a name that a module may not have.
func checkName(name string) error {
	switch {
	case !expr.IsIdentifier(name):
		return fmt.Errorf(
			"module %q: a module's name is an identifier and not a keyword",
			name)
	case strings.HasPrefix(name, "_"):
		return fmt.Errorf(
			"module %q: a module's name may not begin with '_'", name)
	case expr.IsReserved(name):
		return fmt.Errorf(
			"module %q: every expression has that name already", name)
	}
	return nil
}

// makeModule converts the members of one module.
func makeModule(module Module) (*expr.Module, error) {
	names := make([]string, 0, len(module.Members))
	for name := range module.Members {
		names = append(names, name)
	}
	// In order, so that of two mistakes the same one is always reported.
	sort.Strings(names)
	members := make(starlark.StringDict, len(names))
	for _, name := range names {
		value, err := makeMember(module.Name, name, module.Members[name])
		if err != nil {
			return nil, fmt.Errorf(
				"module %q: member %q: %w", module.Name, name, err)
		}
		members[name] = value
	}
	return expr.NewModule(module.Name, members), nil
}

// makeMember converts one member: a function or a constant.
func makeMember(module, name string, given any) (starlark.Value, error) {
	if !expr.IsIdentifier(name) {
		return nil, fmt.Errorf(
			"a member's name is an identifier and not a keyword")
	}
	if builtin, ok := given.(*starlark.Builtin); ok && builtin != nil {
		return wrapBuiltin(module, name, builtin), nil
	}
	if fn := reflect.ValueOf(given); fn.Kind() == reflect.Func {
		return wrapFunction(module, name, fn)
	}
	return data.FromGo(given)
}

// wrapBuiltin gives a program's Starlark builtin its member's name.
//
// The builtin reads its own arguments, by position or by name.
// A result that holds a time of go.starlark.net has the engine's instead.
func wrapBuiltin(
	module, name string,
	given *starlark.Builtin,
) *starlark.Builtin {
	return starlark.NewBuiltin(name, func(
		thread *starlark.Thread,
		_ *starlark.Builtin,
		args starlark.Tuple,
		kwargs []starlark.Tuple,
	) (result starlark.Value, err error) {
		defer caught(module+"."+name, &err)
		result, err = given.CallInternal(thread, args, kwargs)
		if err != nil || result == nil {
			return nil, err
		}
		return expr.OwnTimes(result), nil
	})
}

// caught makes an error of a panic in the program's function.
//
// A deferred call to it names the function. Without it, a mistake
// in one function would end a program that builds many reports.
// text/template does the same for the functions it calls.
func caught(function string, err *error) {
	if reason := recover(); reason != nil {
		*err = fmt.Errorf("%s: panic: %v", function, reason)
	}
}

// errorType is the type of a function's second result.
var errorType = reflect.TypeFor[error]()

// wrapFunction makes a builtin that calls a Go function by reflection.
//
// The function returns a value, or a value and an error,
// as the functions of text/template do.
func wrapFunction(
	module, name string,
	fn reflect.Value,
) (*starlark.Builtin, error) {
	if fn.IsNil() {
		return nil, fmt.Errorf("the function is nil")
	}
	shape := fn.Type()
	results := shape.NumOut()
	if results < 1 || results > 2 || shape.Out(0) == errorType ||
		results == 2 && shape.Out(1) != errorType {
		return nil, fmt.Errorf(
			"%s: a function returns a value, or a value and an error", shape)
	}
	for index := range shape.NumIn() {
		want := shape.In(index)
		if shape.IsVariadic() && index == shape.NumIn()-1 {
			want = want.Elem()
		}
		if !data.Receivable(want) {
			return nil, fmt.Errorf(
				"%s: an expression has no value of type %s", shape, want)
		}
	}
	full := module + "." + name
	return starlark.NewBuiltin(name, func(
		_ *starlark.Thread,
		_ *starlark.Builtin,
		args starlark.Tuple,
		kwargs []starlark.Tuple,
	) (result starlark.Value, err error) {
		defer caught(full, &err)
		if len(kwargs) > 0 {
			keyword, _ := starlark.AsString(kwargs[0][0])
			return nil, fmt.Errorf(
				"function %s got an unexpected keyword argument %q: "+
					"it takes its arguments by position",
				name, keyword)
		}
		given, err := arguments(name, full, shape, args)
		if err != nil {
			return nil, err
		}
		returned := fn.Call(given)
		if len(returned) == 2 && !returned[1].IsNil() {
			return nil, fmt.Errorf("%s: %w",
				full, returned[1].Interface().(error))
		}
		result, err = data.FromGo(returned[0].Interface())
		if err != nil {
			return nil, fmt.Errorf("result of %s: %w", full, err)
		}
		return result, nil
	}), nil
}

// arguments converts the arguments of a call to the function's types.
//
// The messages about their number are the ones a lambda gives.
// Go does not keep the names of parameters, so none is named.
func arguments(
	name, full string,
	shape reflect.Type,
	args starlark.Tuple,
) ([]reflect.Value, error) {
	least := shape.NumIn()
	if shape.IsVariadic() {
		least--
	}
	switch {
	case len(args) < least:
		missing := least - len(args)
		return nil, fmt.Errorf(
			"function %s missing %d argument%s", name, missing, plural(missing))
	case len(args) > least && !shape.IsVariadic():
		if least == 0 {
			return nil, fmt.Errorf(
				"function %s accepts no arguments (%d given)", name, len(args))
		}
		return nil, fmt.Errorf(
			"function %s accepts %d positional argument%s (%d given)",
			name, least, plural(least), len(args))
	}
	out := make([]reflect.Value, len(args))
	for index, arg := range args {
		var want reflect.Type
		if index < least {
			want = shape.In(index)
		} else {
			want = shape.In(least).Elem()
		}
		value, err := data.ToType(arg, want)
		if err != nil {
			return nil, fmt.Errorf("%s: argument %d: %w", full, index+1, err)
		}
		out[index] = value
	}
	return out, nil
}

// plural is the ending of a noun that a count precedes.
func plural(count int) string {
	if count == 1 {
		return ""
	}
	return "s"
}

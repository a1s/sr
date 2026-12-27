package expr

import (
	"unicode/utf8"

	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
)

// The functions of this file shadow universals of the interpreter,
// where those count a string in bytes or compare two values.
// Each one calls the universal, which so gives the errors too.

// builtinLen returns the length of a value, a string's in codepoints.
func builtinLen(
	thread *starlark.Thread,
	fn *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
) (starlark.Value, error) {
	if len(args) == 1 && len(kwargs) == 0 {
		if text, ok := args[0].(starlark.String); ok {
			return starlark.MakeInt(utf8.RuneCountInString(string(text))), nil
		}
	}
	return starlark.Call(thread, starlark.Universe["len"], args, kwargs)
}

// viewFirst calls the universal with the view of its first argument.
//
// It is for the functions that read the attributes of a value.
func viewFirst(
	thread *starlark.Thread,
	fn *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
) (starlark.Value, error) {
	if len(args) > 0 {
		args = append(starlark.Tuple{view(args[0])}, args[1:]...)
	}
	return starlark.Call(thread, starlark.Universe[fn.Name()], args, kwargs)
}

// builtinDict makes a dict, where a decimal and an equal int are one key.
func builtinDict(
	thread *starlark.Thread,
	fn *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
) (starlark.Value, error) {
	return callOnKeys(thread, fn, args, kwargs, alignsPairs)
}

// builtinSet makes a set, where a decimal and an equal int are one member.
func builtinSet(
	thread *starlark.Thread,
	fn *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
) (starlark.Value, error) {
	return callOnKeys(thread, fn, args, kwargs, alignsKeys)
}

// callOnKeys calls the universal with one spelling for each key
// of its first argument.
func callOnKeys(
	thread *starlark.Thread,
	fn *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
	how alignment,
) (starlark.Value, error) {
	if len(args) == 1 {
		keys, err := alignArgument(new(starlark.Set), args[0], how)
		if err != nil {
			return nil, err
		}
		args = starlark.Tuple{keys}
	}
	return starlark.Call(thread, starlark.Universe[fn.Name()], args, kwargs)
}

// ordered is a sort key that compares as the dialect does.
type ordered struct{ starlark.Value }

// Type gives every key one type, so that the interpreter
// asks CompareSameType about any two of them.
func (key ordered) Type() string { return "ordered" }

// CompareSameType compares the values of two keys.
func (key ordered) CompareSameType(
	op syntax.Token,
	other starlark.Value,
	depth int,
) (bool, error) {
	return compareDepth(op, key.Value, other.(ordered).Value, depth)
}

var _ starlark.Comparable = ordered{}

// orderedBy returns the key function of a sort, giving ordered keys.
//
// A nil function takes each value as its own key.
func orderedBy(key starlark.Callable) *starlark.Builtin {
	return starlark.NewBuiltin("key", func(
		thread *starlark.Thread,
		fn *starlark.Builtin,
		args starlark.Tuple,
		kwargs []starlark.Tuple,
	) (starlark.Value, error) {
		if key == nil {
			return ordered{args[0]}, nil
		}
		value, err := starlark.Call(thread, key, args, kwargs)
		if err != nil {
			return nil, err
		}
		return ordered{value}, nil
	})
}

// builtinSorted sorts a sequence, comparing as the dialect does.
func builtinSorted(
	thread *starlark.Thread,
	fn *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
) (starlark.Value, error) {
	var items starlark.Iterable
	var key starlark.Callable
	var reverse bool
	err := starlark.UnpackArgs("sorted", args, kwargs,
		"iterable", &items, "key?", &key, "reverse?", &reverse)
	if err != nil {
		return nil, err
	}
	return starlark.Call(thread, starlark.Universe["sorted"],
		starlark.Tuple{items, orderedBy(key), starlark.Bool(reverse)}, nil)
}

// builtinExtremum is min and max, comparing as the dialect does.
func builtinExtremum(
	thread *starlark.Thread,
	fn *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
) (starlark.Value, error) {
	universal := starlark.Universe[fn.Name()]
	if len(args) == 0 {
		return starlark.Call(thread, universal, args, kwargs)
	}
	var key starlark.Callable
	err := starlark.UnpackArgs(fn.Name(), nil, kwargs, "key?", &key)
	if err != nil {
		return nil, err
	}
	return starlark.Call(thread, universal, args, []starlark.Tuple{
		{starlark.String("key"), orderedBy(key)},
	})
}

package expr

import (
	"errors"
	"fmt"

	"github.com/a1s/sr/internal/regex"
	"go.starlark.net/starlark"
	"go.starlark.net/starlarkstruct"
)

// regexModule is the regex module of doc/expressions.md#regex.
//
// The pattern comes first in every function, and every argument
// may also be given by name. Each must be a string.
// internal/regex checks the pattern and matches it.
var regexModule = &starlarkstruct.Module{
	Name: "regex",
	Members: starlark.StringDict{
		"test":        starlark.NewBuiltin("test", regexTest),
		"extract":     starlark.NewBuiltin("extract", regexExtract),
		"extract_all": starlark.NewBuiltin("extract_all", regexExtractAll),
		"replace":     starlark.NewBuiltin("replace", regexReplace),
		"split":       starlark.NewBuiltin("split", regexSplit),
		"escape":      starlark.NewBuiltin("escape", regexEscape),
	},
}

// regexTest is regex.test: whether the pattern matches somewhere.
func regexTest(
	thread *starlark.Thread,
	fn *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
) (starlark.Value, error) {
	pattern, text, err := patternAndText(fn.Name(), args, kwargs, nil)
	if err != nil {
		return nil, err
	}
	return starlark.Bool(pattern.Test(text)), nil
}

// regexExtract is regex.extract: the first match, or None.
func regexExtract(
	thread *starlark.Thread,
	fn *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
) (starlark.Value, error) {
	pattern, text, err := patternAndText(fn.Name(), args, kwargs, nil)
	if err != nil {
		return nil, err
	}
	spans := pattern.First(text)
	if spans == nil {
		return starlark.None, nil
	}
	return shapedMatch(text, spans, pattern.Groups()), nil
}

// regexExtractAll is regex.extract_all: every match, as a list.
func regexExtractAll(
	thread *starlark.Thread,
	fn *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
) (starlark.Value, error) {
	pattern, text, err := patternAndText(fn.Name(), args, kwargs, nil)
	if err != nil {
		return nil, err
	}
	matches := pattern.All(text)
	items := make([]starlark.Value, len(matches))
	for index, spans := range matches {
		items[index] = shapedMatch(text, spans, pattern.Groups())
	}
	return starlark.NewList(items), nil
}

// regexReplace is regex.replace: the text with every match replaced.
//
// The replacement is read against the pattern whether the text has
// a match or not, so a wrong one fails on the first call.
func regexReplace(
	thread *starlark.Thread,
	fn *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
) (starlark.Value, error) {
	var given starlark.Value
	pattern, text, err := patternAndText(fn.Name(), args, kwargs, &given)
	if err != nil {
		return nil, err
	}
	spelled, err := stringArgument(fn.Name(), "replacement", given)
	if err != nil {
		return nil, err
	}
	replacement, err := pattern.Replacement(spelled)
	if err != nil {
		return nil, fmt.Errorf("regex.%s(): %v in the replacement %s",
			fn.Name(), err, starlark.String(spelled))
	}
	return starlark.String(pattern.Replace(text, replacement)), nil
}

// regexSplit is regex.split: the pieces between the matches, as a list.
func regexSplit(
	thread *starlark.Thread,
	fn *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
) (starlark.Value, error) {
	pattern, text, err := patternAndText(fn.Name(), args, kwargs, nil)
	if err != nil {
		return nil, err
	}
	pieces := pattern.Split(text)
	items := make([]starlark.Value, len(pieces))
	for index, piece := range pieces {
		items[index] = starlark.String(piece)
	}
	return starlark.NewList(items), nil
}

// regexEscape is regex.escape: a pattern that matches the text literally.
func regexEscape(
	thread *starlark.Thread,
	fn *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
) (starlark.Value, error) {
	var given starlark.Value
	err := starlark.UnpackArgs("regex."+fn.Name(), args, kwargs,
		"text", &given)
	if err != nil {
		return nil, err
	}
	text, err := stringArgument(fn.Name(), "text", given)
	if err != nil {
		return nil, err
	}
	return starlark.String(regex.Escape(text)), nil
}

// patternAndText returns a call's pattern, compiled, and its text.
//
// The replacement, when the function takes one, is unpacked
// into the value it points at, and checked by the caller.
// The order of the checks is the order of the arguments,
// so a call wrong in two ways is said to be wrong in the first.
// The pattern is compiled before the text is looked at,
// so a refused pattern gives the same error on every record.
func patternAndText(
	function string,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
	replacement *starlark.Value,
) (*regex.Pattern, string, error) {
	var givenPattern, givenText starlark.Value
	pairs := []any{"pattern", &givenPattern, "text", &givenText}
	if replacement != nil {
		pairs = append(pairs, "replacement", replacement)
	}
	err := starlark.UnpackArgs("regex."+function, args, kwargs, pairs...)
	if err != nil {
		return nil, "", err
	}
	spelled, err := stringArgument(function, "pattern", givenPattern)
	if err != nil {
		return nil, "", err
	}
	pattern, err := regex.Compile(spelled)
	if err != nil {
		var refusal *regex.Refusal
		if errors.As(err, &refusal) {
			return nil, "", fmt.Errorf(
				"regex.%s(): %s, at offset %d of the pattern %s",
				function, refusal.Message, refusal.Offset,
				starlark.String(spelled))
		}
		return nil, "", fmt.Errorf("regex.%s(): %v, in the pattern %s",
			function, err, starlark.String(spelled))
	}
	text, err := stringArgument(function, "text", givenText)
	if err != nil {
		return nil, "", err
	}
	return pattern, text, nil
}

// stringArgument returns an argument that must be a string.
//
// For any other value, the error names the function, the argument,
// and the value's type.
func stringArgument(
	function, argument string,
	value starlark.Value,
) (string, error) {
	text, ok := value.(starlark.String)
	if !ok {
		return "", fmt.Errorf("regex.%s() wants a string %s, got %s",
			function, argument, value.Type())
	}
	return string(text), nil
}

// shapedMatch returns a match in the shape its pattern decides.
//
// That is the match's text when the pattern has no group,
// the group's text when it has one, and a tuple of the groups' texts
// when it has more. A group that took no part in the match is None.
func shapedMatch(text string, spans []int, groups int) starlark.Value {
	group := func(index int) starlark.Value {
		if spans[2*index] < 0 {
			return starlark.None
		}
		return starlark.String(text[spans[2*index]:spans[2*index+1]])
	}
	switch groups {
	case 0:
		return group(0)
	case 1:
		return group(1)
	}
	items := make(starlark.Tuple, groups)
	for index := range items {
		items[index] = group(index + 1)
	}
	return items
}

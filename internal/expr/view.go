package expr

import (
	"unicode/utf8"

	"go.starlark.net/starlark"
)

// A view is a value of the interpreter with the answers of this dialect.
//
// The interpreter counts a string in bytes, and finds no int
// equal to a decimal. The engine does not change the interpreter:
// the compiler puts a view in the place of what is indexed, sliced,
// or asked for an attribute, and the interpreter then asks the view.
// A view exists for that one step.  No expression gets one as a value,
// and neither does a type of a program.
// See rewrite, which says where the compiler puts them.

// view returns the view of a value, or the value where it needs none.
func view(value starlark.Value) starlark.Value {
	switch typed := value.(type) {
	case starlark.String:
		return textView{typed}
	case *starlark.List:
		return listView{typed}
	case *starlark.Dict:
		return dictView{typed}
	case *starlark.Set:
		return setView{typed}
	}
	return value
}

// textView is a string as a sequence of codepoints.
//
// See doc/expressions.md#strings.
type textView struct{ hostString }

// hostString is the interpreter's string, under a name
// that does not hide its String method where it is embedded.
type hostString = starlark.String

// Len returns the number of codepoints.
func (text textView) Len() int {
	return utf8.RuneCountInString(string(text.hostString))
}

// Index returns one character.
func (text textView) Index(index int) starlark.Value {
	return text.Slice(index, index+1, 1)
}

// Slice returns the characters from start to end, one in every step.
//
// The interpreter has already put the bounds in the range of the string.
func (text textView) Slice(start, end, step int) starlark.Value {
	if step == 1 {
		from := byteOffset(string(text.hostString), start)
		size := byteOffset(string(text.hostString)[from:], end-start)
		return text.hostString[from : from+size]
	}
	var starts []int
	for offset := range string(text.hostString) {
		starts = append(starts, offset)
	}
	starts = append(starts, len(text.hostString))
	var out []byte
	for index := start; (step > 0 && index < end) ||
		(step < 0 && index > end); index += step {
		out = append(out, text.hostString[starts[index]:starts[index+1]]...)
	}
	return starlark.String(out)
}

// Attr returns a method, with its positions in codepoints.
//
// `elems` and `elem_ords` go through a string by its bytes,
// so a string of codepoints does not have them.
func (text textView) Attr(name string) (starlark.Value, error) {
	if instead, dropped := droppedStringMethods[name]; dropped {
		return nil, starlark.NoSuchAttrError("string has no ." + name +
			" method: it holds codepoints and not bytes, so use ." + instead)
	}
	if positioned[name] {
		method := starlark.NewBuiltin(name, callPositioned)
		return method.BindReceiver(text.hostString), nil
	}
	return text.hostString.Attr(name)
}

// AttrNames lists the methods that a string has in this dialect.
func (text textView) AttrNames() []string {
	var names []string
	for _, name := range text.hostString.AttrNames() {
		if _, dropped := droppedStringMethods[name]; !dropped {
			names = append(names, name)
		}
	}
	return names
}

// droppedStringMethods are the methods that go through a string by its
// bytes, and for each the method that goes through it by codepoints.
var droppedStringMethods = map[string]string{
	"elems":     "codepoints",
	"elem_ords": "codepoint_ords",
}

// positioned are the string methods that take or return a position.
var positioned = map[string]bool{
	"count":      true,
	"endswith":   true,
	"find":       true,
	"index":      true,
	"rfind":      true,
	"rindex":     true,
	"startswith": true,
}

// callPositioned calls a method of a string
// with its positions in codepoints.
//
// It gives the interpreter's own method the same positions in bytes,
// and turns the position that the method returns back into codepoints.
func callPositioned(
	thread *starlark.Thread,
	fn *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
) (starlark.Value, error) {
	text := fn.Receiver().(starlark.String)
	method, err := text.Attr(fn.Name())
	if err != nil {
		return nil, err
	}
	size := utf8.RuneCountInString(string(text))
	if size == len(text) {
		return starlark.Call(thread, method, args, kwargs)
	}
	inBytes := append(starlark.Tuple(nil), args...)
	for index := 1; index < len(inBytes) && index <= 2; index++ {
		position, err := starlark.AsInt32(inBytes[index])
		if err != nil {
			continue // None, or not a position, which the method refuses
		}
		if position < 0 {
			position += size
		}
		position = max(0, min(position, size))
		inBytes[index] = starlark.MakeInt(byteOffset(string(text), position))
	}
	result, err := starlark.Call(thread, method, inBytes, kwargs)
	if err != nil || fn.Name() == "count" {
		return result, err
	}
	if found, ok := result.(starlark.Int); ok && found.Sign() > 0 {
		offset, err := starlark.AsInt32(found)
		if err != nil {
			return nil, err
		}
		return starlark.MakeInt(
			utf8.RuneCountInString(string(text[:offset]))), nil
	}
	return result, nil
}

// byteOffset returns where in a string a codepoint starts.
//
// It is the length of the string for a codepoint after the last one.
// A byte that is not part of a valid sequence counts as one codepoint.
func byteOffset(text string, codepoint int) int {
	if codepoint <= 0 {
		return 0
	}
	for offset := range text {
		if codepoint == 0 {
			return offset
		}
		codepoint--
	}
	return len(text)
}

// listView is a list whose methods find a decimal by an equal int.
type listView struct{ *starlark.List }

// Attr returns a method, which compares items as the dialect does.
func (list listView) Attr(name string) (starlark.Value, error) {
	switch name {
	case "index":
		return starlark.NewBuiltin(name, callIndex).BindReceiver(list.List), nil
	case "remove":
		return starlark.NewBuiltin(name, callRemove).BindReceiver(list.List), nil
	}
	return list.List.Attr(name)
}

// dictView is a dict that finds a decimal key by an equal int.
type dictView struct{ *starlark.Dict }

// Get returns the value of a key.
func (dict dictView) Get(
	key starlark.Value,
) (starlark.Value, bool, error) {
	return lookup(dict.Dict, key)
}

// Attr returns a method, which finds a key as the dialect does.
func (dict dictView) Attr(name string) (starlark.Value, error) {
	return alignedMethod(dict.Dict, name)
}

// setView is a set whose methods find a decimal by an equal int.
type setView struct{ *starlark.Set }

// Attr returns a method, which finds a member as the dialect does.
func (set setView) Attr(name string) (starlark.Value, error) {
	if _, found := combining[name]; found {
		return starlark.NewBuiltin(name, callCombining).
			BindReceiver(set.Set), nil
	}
	return alignedMethod(set.Set, name)
}

// alignment says what the arguments of a method or a function are.
type alignment int

const (
	alignsKey   alignment = iota + 1 // the first is a key
	alignsKeys                       // each is a sequence of keys
	alignsPairs                      // each is a dict or a sequence of pairs
)

// alignedMethods are the methods that take keys of their receiver.
var alignedMethods = map[string]map[string]alignment{
	"dict": {
		"get":        alignsKey,
		"pop":        alignsKey,
		"setdefault": alignsKey,
		"update":     alignsPairs,
	},
	"set": {
		"add":     alignsKey,
		"discard": alignsKey,
		"remove":  alignsKey,
		"union":   alignsKeys,
		"update":  alignsKeys,
	},
}

// alignedMethod returns a method of a dict or a set.
//
// One that takes keys gets them in the spelling of the receiver.
func alignedMethod(
	receiver starlark.HasAttrs,
	name string,
) (starlark.Value, error) {
	if _, aligned := alignedMethods[receiver.Type()][name]; !aligned {
		return receiver.Attr(name)
	}
	return starlark.NewBuiltin(name, callAligned).BindReceiver(receiver), nil
}

// callAligned calls the interpreter's own method with its keys
// in the spelling of the receiver.
func callAligned(
	thread *starlark.Thread,
	fn *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
) (starlark.Value, error) {
	receiver := fn.Receiver().(starlark.HasAttrs)
	method, err := receiver.Attr(fn.Name())
	if err != nil {
		return nil, err
	}
	how := alignedMethods[receiver.Type()][fn.Name()]
	args = alignedArguments(receiver.(keyed), args, how)
	return starlark.Call(thread, method, args, kwargs)
}

// alignedArguments gives the keys in some arguments the spelling of a table.
//
// An argument of the wrong type stays as it is, and the method refuses it.
func alignedArguments(
	table keyed,
	args starlark.Tuple,
	how alignment,
) starlark.Tuple {
	if len(args) == 0 {
		return args
	}
	out := append(starlark.Tuple(nil), args...)
	if how == alignsKey {
		if key, err := align(table, args[0]); err == nil {
			out[0] = key
		}
		return out
	}
	keys := newAligner(table)
	for index, arg := range args {
		if how == alignsKeys {
			out[index] = keys.keys(arg)
		} else {
			out[index] = keys.pairs(arg)
		}
	}
	return out
}

// callIndex calls the method that finds an item of a list.
//
// It gets a list where every item that is equal to the value
// is spelled as the value is, so that it finds the first of them.
func callIndex(
	thread *starlark.Thread,
	fn *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
) (starlark.Value, error) {
	list := fn.Receiver().(*starlark.List)
	if len(args) > 0 {
		spelled := make([]starlark.Value, list.Len())
		for index := range spelled {
			spelled[index] = list.Index(index)
			same, err := Equal(spelled[index], args[0])
			if err == nil && same {
				spelled[index] = args[0]
			}
		}
		list = starlark.NewList(spelled)
	}
	method, err := list.Attr(fn.Name())
	if err != nil {
		return nil, err
	}
	return starlark.Call(thread, method, args, kwargs)
}

// callRemove removes the first item of a list that is equal to a value.
//
// It takes the item out by its place. The interpreter's own method looks for
// the value again, and an int finds a float that a decimal is not equal to.
// That method gives the errors, such as the one for a frozen list.
func callRemove(
	thread *starlark.Thread,
	fn *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
) (starlark.Value, error) {
	list := fn.Receiver().(*starlark.List)
	if len(args) == 1 && len(kwargs) == 0 {
		index, err := findItem(list, args[0])
		if err == nil && index >= 0 {
			pop, err := list.Attr("pop")
			if err != nil {
				return nil, err
			}
			place := starlark.Tuple{starlark.MakeInt(index)}
			if _, err = starlark.Call(thread, pop, place, nil); err == nil {
				return starlark.None, nil
			}
		}
	}
	method, err := list.Attr(fn.Name())
	if err != nil {
		return nil, err
	}
	return starlark.Call(thread, method, args, kwargs)
}

var (
	_ starlark.Indexable = textView{}
	_ starlark.Sliceable = textView{}
	_ starlark.HasAttrs  = textView{}

	_ starlark.Sliceable = listView{}
	_ starlark.HasAttrs  = listView{}

	_ starlark.Mapping  = dictView{}
	_ starlark.HasAttrs = dictView{}

	_ starlark.HasAttrs = setView{}
)

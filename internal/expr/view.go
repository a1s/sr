package expr

import (
	"unicode/utf8"

	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
)

// A view is a value of the interpreter with the answers of this dialect.
//
// The interpreter counts a string in bytes, and finds no int equal
// to a decimal. The engine does not change the interpreter: the compiler
// puts a view in the place of an operand, and the interpreter then asks
// the view. A view exists for that one operation. No expression gets one
// as a value. See rewrite, which says where the compiler puts them.

// view returns the view of a value, or the value where it needs none.
func view(value starlark.Value) starlark.Value {
	switch typed := value.(type) {
	case starlark.String:
		return textView{typed}
	case *starlark.List:
		return listView{typed}
	case starlark.Tuple:
		return tupleView{typed}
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

// listView is a list that finds a decimal by an equal int.
type listView struct{ *starlark.List }

// Has reports whether an item is equal to a value.
func (list listView) Has(value starlark.Value) (bool, error) {
	return hasItem(list.List, value)
}

// Attr returns a method, which compares items as the dialect does.
func (list listView) Attr(name string) (starlark.Value, error) {
	return alignedMethod(list.List, name)
}

// tupleView is a tuple that finds a decimal by an equal int.
type tupleView struct{ starlark.Tuple }

// Has reports whether an item is equal to a value.
func (tuple tupleView) Has(value starlark.Value) (bool, error) {
	return hasItem(tuple.Tuple, value)
}

// hasItem reports whether a sequence has an item equal to a value.
func hasItem(items starlark.Indexable, value starlark.Value) (bool, error) {
	for index := 0; index < items.Len(); index++ {
		same, err := Equal(items.Index(index), value)
		if err != nil || same {
			return same, err
		}
	}
	return false, nil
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

// Binary joins two dicts, which is their only operator.
func (dict dictView) Binary(
	op syntax.Token,
	operand starlark.Value,
	side starlark.Side,
) (starlark.Value, error) {
	if other, ok := operand.(*starlark.Dict); ok && side == starlark.Left {
		aligned, err := alignedDict(dict.Dict, other)
		if err != nil {
			return nil, err
		}
		operand = aligned
	}
	return binaryOf(op, dict.Dict, operand, side)
}

// setView is a set that finds a decimal by an equal int.
type setView struct{ *starlark.Set }

// Has reports whether a value is a member.
func (set setView) Has(value starlark.Value) (bool, error) {
	key, err := align(set.Set, value)
	if err != nil {
		return false, err
	}
	return set.Set.Has(key)
}

// Attr returns a method, which finds a member as the dialect does.
func (set setView) Attr(name string) (starlark.Value, error) {
	return alignedMethod(set.Set, name)
}

// Binary combines two sets.
func (set setView) Binary(
	op syntax.Token,
	operand starlark.Value,
	side starlark.Side,
) (starlark.Value, error) {
	if other, ok := operand.(*starlark.Set); ok && side == starlark.Left {
		aligned, err := alignedSet(set.Set, other)
		if err != nil {
			return nil, err
		}
		operand = aligned
	}
	return binaryOf(op, set.Set, operand, side)
}

// binaryOf applies an operator to the value of a view.
func binaryOf(
	op syntax.Token,
	value, operand starlark.Value,
	side starlark.Side,
) (starlark.Value, error) {
	if side == starlark.Right {
		return starlark.Binary(op, operand, value)
	}
	return starlark.Binary(op, value, operand)
}

// alignment says what the first argument of a method is.
type alignment int

const (
	alignsKey   alignment = iota + 1 // one key of the receiver
	alignsKeys                       // a sequence of keys
	alignsPairs                      // a dict, or a sequence of pairs
	alignsItem                       // an item of a list, to find
	alignsFirst                      // an item of a list, to remove
)

// alignedMethods are the methods that find a value in their receiver.
var alignedMethods = map[string]map[string]alignment{
	"list": {
		"index":  alignsItem,
		"remove": alignsFirst,
	},
	"dict": {
		"get":        alignsKey,
		"pop":        alignsKey,
		"setdefault": alignsKey,
		"update":     alignsPairs,
	},
	"set": {
		"add":                  alignsKey,
		"difference":           alignsKeys,
		"discard":              alignsKey,
		"intersection":         alignsKeys,
		"issubset":             alignsKeys,
		"issuperset":           alignsKeys,
		"remove":               alignsKey,
		"symmetric_difference": alignsKeys,
		"union":                alignsKeys,
		"update":               alignsKeys,
	},
}

// alignedMethod returns a method of a list, a dict, or a set.
//
// One that finds a value in its receiver first
// gets that value in the spelling of the receiver.
func alignedMethod(
	receiver starlark.HasAttrs,
	name string,
) (starlark.Value, error) {
	if _, aligned := alignedMethods[receiver.Type()][name]; !aligned {
		return receiver.Attr(name)
	}
	return starlark.NewBuiltin(name, callAligned).BindReceiver(receiver), nil
}

// callAligned calls the interpreter's own method
// with its first argument in the spelling of the receiver.
func callAligned(
	thread *starlark.Thread,
	fn *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
) (starlark.Value, error) {
	receiver := fn.Receiver().(starlark.HasAttrs)
	if len(args) > 0 {
		var err error
		args = append(starlark.Tuple(nil), args...)
		how := alignedMethods[receiver.Type()][fn.Name()]
		if list, ok := receiver.(*starlark.List); ok {
			receiver, args[0], err = alignItem(list, args[0], how)
		} else {
			args[0], err = alignArgument(receiver.(keyed), args[0], how)
		}
		if err != nil {
			return nil, err
		}
	}
	method, err := receiver.Attr(fn.Name())
	if err != nil {
		return nil, err
	}
	return starlark.Call(thread, method, args, kwargs)
}

// alignArgument gives an argument the spelling of a dict or a set.
//
// An argument of the wrong type stays as it is, and the method refuses it.
// So does a key that cannot be hashed.
func alignArgument(
	table keyed,
	arg starlark.Value,
	how alignment,
) (starlark.Value, error) {
	var aligned starlark.Value
	var err error
	switch how {
	case alignsKey:
		aligned, err = align(table, arg)
	case alignsKeys:
		if items, ok := arg.(starlark.Iterable); ok {
			aligned, err = alignedList(table, items)
		}
	case alignsPairs:
		aligned, err = alignPairs(table, arg)
	}
	if err != nil || aligned == nil {
		return arg, nil // the method gives its own error
	}
	return aligned, nil
}

// alignPairs gives the keys of a dict's worth of pairs one spelling each.
//
// The result is nil for what is not a dict or a sequence of pairs.
func alignPairs(
	table keyed,
	arg starlark.Value,
) (starlark.Value, error) {
	var pairs []starlark.Value
	if mapping, ok := arg.(starlark.IterableMapping); ok {
		for _, item := range mapping.Items() {
			pairs = append(pairs, item)
		}
	} else if items, ok := arg.(starlark.Iterable); ok {
		iter := items.Iterate()
		defer iter.Done()
		var item starlark.Value
		for iter.Next(&item) {
			pairs = append(pairs, item)
		}
	} else {
		return nil, nil
	}
	keys := newAligner(table)
	for index, pair := range pairs {
		items, ok := pair.(starlark.Indexable)
		if !ok || items.Len() != 2 {
			return nil, nil
		}
		if _, ok := pair.(starlark.Iterable); !ok {
			return nil, nil
		}
		key, _, err := keys.key(items.Index(0))
		if err != nil {
			return nil, err
		}
		pairs[index] = starlark.Tuple{key, items.Index(1)}
	}
	return starlark.NewList(pairs), nil
}

// alignItem makes a list and a value agree about which items are equal.
//
// To find an item by its index, every equal item takes the spelling of
// the value, in a copy of the list. To remove one, the list has to be
// itself, so the value takes the spelling of the first equal item.
func alignItem(
	list *starlark.List,
	value starlark.Value,
	how alignment,
) (*starlark.List, starlark.Value, error) {
	var spelled []starlark.Value
	for index := 0; index < list.Len(); index++ {
		item := list.Index(index)
		same, err := Equal(item, value)
		if err != nil {
			return nil, nil, err
		}
		if same && how == alignsFirst {
			return list, item, nil
		}
		if same {
			item = value
		}
		spelled = append(spelled, item)
	}
	if how == alignsFirst {
		return list, value, nil
	}
	return starlark.NewList(spelled), value, nil
}

var (
	_ starlark.Indexable = textView{}
	_ starlark.Sliceable = textView{}
	_ starlark.HasAttrs  = textView{}
	_ starlark.Container = textView{}

	_ starlark.Sliceable = listView{}
	_ starlark.HasAttrs  = listView{}
	_ starlark.Container = listView{}

	_ starlark.Sliceable = tupleView{}
	_ starlark.Container = tupleView{}

	_ starlark.Mapping   = dictView{}
	_ starlark.HasAttrs  = dictView{}
	_ starlark.HasBinary = dictView{}

	_ starlark.Container = setView{}
	_ starlark.HasAttrs  = setView{}
	_ starlark.HasBinary = setView{}
)

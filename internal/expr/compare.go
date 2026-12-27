package expr

import (
	"fmt"

	"github.com/shopspring/decimal"
	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
)

// Equal reports whether two values are equal in this dialect.
//
// It is starlark.Equal, but for a decimal and an int, which are equal
// when they are the same number. See doc/expressions.md#the-decimal-type.
func Equal(left, right starlark.Value) (bool, error) {
	return Compare(syntax.EQL, left, right)
}

// Compare compares two values as the dialect does.
//
// It is starlark.Compare, but for a decimal and an int, which compare
// as numbers. This holds inside lists, tuples, dicts, and sets too.
func Compare(op syntax.Token, left, right starlark.Value) (bool, error) {
	return compareDepth(op, left, right, starlark.CompareLimit)
}

// compareDepth compares two values that are at most depth deep.
//
// The interpreter gives values of two types to no method of theirs,
// so the engine looks for a decimal beside an int before it does.
func compareDepth(
	op syntax.Token,
	left, right starlark.Value,
	depth int,
) (bool, error) {
	if depth < 1 {
		return false, fmt.Errorf("comparison exceeded maximum recursion depth")
	}
	switch typed := left.(type) {
	case Decimal:
		switch right.(type) {
		case starlark.Int:
			return typed.CompareSameType(op, right, depth)
		case starlark.Float:
			return compareWithFloat(op, right)
		}
	case starlark.Float:
		if _, ok := right.(Decimal); ok {
			return compareWithFloat(op, left)
		}
	case starlark.Int:
		if other, ok := right.(Decimal); ok {
			whole := Decimal{Val: decimal.NewFromBigInt(typed.BigInt(), 0)}
			return whole.CompareSameType(op, other, depth)
		}
	case starlark.Tuple:
		if other, ok := right.(starlark.Tuple); ok {
			return compareItems(op, typed, other, depth)
		}
	case *starlark.List:
		if other, ok := right.(*starlark.List); ok {
			return compareItems(op, typed, other, depth)
		}
	case *starlark.Dict:
		if other, ok := right.(*starlark.Dict); ok {
			return compareDicts(op, typed, other, depth)
		}
	case *starlark.Set:
		if other, ok := right.(*starlark.Set); ok {
			aligned, err := alignedSet(typed, other)
			if err != nil {
				return false, err
			}
			return starlark.CompareDepth(op, typed, aligned, depth)
		}
	}
	return starlark.CompareDepth(op, left, right, depth)
}

// compareWithFloat compares a decimal with a float.
//
// They are never equal, and to order them is an error:
// the conversion that it needs loses digits.
func compareWithFloat(op syntax.Token, num starlark.Value) (bool, error) {
	switch op {
	case syntax.EQL:
		return false, nil
	case syntax.NEQ:
		return true, nil
	}
	_, _, err := decimalOperand(num)
	return false, err
}

// compareItems compares two lists or two tuples, item by item.
func compareItems(
	op syntax.Token,
	left, right starlark.Indexable,
	depth int,
) (bool, error) {
	if left.Len() != right.Len() && (op == syntax.EQL || op == syntax.NEQ) {
		return op == syntax.NEQ, nil
	}
	for index := 0; index < left.Len() && index < right.Len(); index++ {
		mine, theirs := left.Index(index), right.Index(index)
		same, err := compareDepth(syntax.EQL, mine, theirs, depth-1)
		if err != nil {
			return false, err
		}
		if same {
			continue
		}
		// The first two items that differ decide.
		switch op {
		case syntax.EQL:
			return false, nil
		case syntax.NEQ:
			return true, nil
		}
		return compareDepth(op, mine, theirs, depth-1)
	}
	// One is the start of the other, so the lengths decide.
	return starlark.Compare(op,
		starlark.MakeInt(left.Len()), starlark.MakeInt(right.Len()))
}

// compareDicts compares two dicts, which are equal or not and have no order.
func compareDicts(
	op syntax.Token,
	left, right *starlark.Dict,
	depth int,
) (bool, error) {
	if op != syntax.EQL && op != syntax.NEQ {
		return starlark.CompareDepth(op, left, right, depth)
	}
	if left.Len() != right.Len() {
		return op == syntax.NEQ, nil
	}
	for _, item := range left.Items() {
		theirs, found, err := lookup(right, item[0])
		if err != nil {
			return false, err
		}
		same := false
		if found {
			same, err = compareDepth(syntax.EQL, item[1], theirs, depth-1)
			if err != nil {
				return false, err
			}
		}
		if !same {
			return op == syntax.NEQ, nil
		}
	}
	return op == syntax.EQL, nil
}

// A decimal and an equal int have one hash, but the tables of the
// interpreter also compare the keys, and find the two types different.
// So before a key goes to a table, the engine gives it the spelling that
// the table holds. The interpreter's own method can then do the work.

// keyed is a dict or a set, as a table that holds keys.
type keyed interface {
	starlark.Iterable
	Len() int
}

// holds reports whether a table has a key, as the interpreter compares it.
func holds(table keyed, key starlark.Value) (bool, error) {
	if set, ok := table.(*starlark.Set); ok {
		return set.Has(key)
	}
	_, found, err := table.(*starlark.Dict).Get(key)
	return found, err
}

// align returns a key in the spelling that a table holds it in.
//
// It is the key itself where the table has it, or has no equal one.
func align(table keyed, key starlark.Value) (starlark.Value, error) {
	if table.Len() == 0 || !bearsNumber(key) {
		return key, nil
	}
	found, err := holds(table, key)
	if err != nil || found {
		return key, err
	}
	switch typed := key.(type) {
	case starlark.Int:
		other := Decimal{Val: decimal.NewFromBigInt(typed.BigInt(), 0)}
		if found, err := holds(table, other); err != nil || found {
			return other, err
		}
	case Decimal:
		if !typed.Val.IsInteger() {
			return key, nil
		}
		other := starlark.MakeBigInt(typed.BigInt())
		if found, err := holds(table, other); err != nil || found {
			return other, err
		}
	case starlark.Tuple:
		// A tuple can hold numbers in any of its places.
		iter := table.Iterate()
		defer iter.Done()
		var held starlark.Value
		for iter.Next(&held) {
			if same, err := Equal(held, key); err != nil || same {
				return held, err
			}
		}
	}
	return key, nil
}

// bearsNumber reports whether a key is, or has in it, an int or a decimal.
//
// No other key can be equal to one of another type.
func bearsNumber(key starlark.Value) bool {
	switch typed := key.(type) {
	case starlark.Int, Decimal:
		return true
	case starlark.Tuple:
		for _, item := range typed {
			if bearsNumber(item) {
				return true
			}
		}
	}
	return false
}

// lookup reads a dict by a key in any spelling.
func lookup(
	dict *starlark.Dict,
	key starlark.Value,
) (starlark.Value, bool, error) {
	key, err := align(dict, key)
	if err != nil {
		return nil, false, err
	}
	return dict.Get(key)
}

// aligner gives a sequence of keys one spelling for each.
//
// It is the spelling of the table that the keys go to, and for a key
// which that table does not have, the spelling that came first.
type aligner struct {
	table keyed
	seen  *starlark.Set
}

func newAligner(table keyed) *aligner {
	return &aligner{table: table, seen: new(starlark.Set)}
}

// key returns the one spelling of a key, and whether it came before.
func (keys *aligner) key(key starlark.Value) (starlark.Value, bool, error) {
	key, err := align(keys.table, key)
	if err != nil {
		return nil, false, err
	}
	key, err = align(keys.seen, key)
	if err != nil {
		return nil, false, err
	}
	before, err := keys.seen.Has(key)
	if err != nil || before {
		return key, before, err
	}
	return key, false, keys.seen.Insert(key)
}

// alignedList returns the items of a sequence, spelled as a table holds them.
func alignedList(
	table keyed,
	items starlark.Iterable,
) (*starlark.List, error) {
	keys := newAligner(table)
	var out []starlark.Value
	iter := items.Iterate()
	defer iter.Done()
	var item starlark.Value
	for iter.Next(&item) {
		key, _, err := keys.key(item)
		if err != nil {
			return nil, err
		}
		out = append(out, key)
	}
	return starlark.NewList(out), nil
}

// alignedSet returns a set with its members spelled as a table holds them.
func alignedSet(table keyed, items *starlark.Set) (*starlark.Set, error) {
	list, err := alignedList(table, items)
	if err != nil {
		return nil, err
	}
	out := starlark.NewSet(list.Len())
	for index := 0; index < list.Len(); index++ {
		if err := out.Insert(list.Index(index)); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// alignedDict returns a dict with its keys spelled as a table holds them.
func alignedDict(table keyed, items *starlark.Dict) (*starlark.Dict, error) {
	out := starlark.NewDict(items.Len())
	for _, item := range items.Items() {
		key, err := align(table, item[0])
		if err != nil {
			return nil, err
		}
		if err := out.SetKey(key, item[1]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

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
			return compareSets(op, typed, other)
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

// compareSets compares two sets, where an order says that one has the other.
func compareSets(
	op syntax.Token,
	left, right *starlark.Set,
) (bool, error) {
	switch op {
	case syntax.EQL, syntax.NEQ:
		if left.Len() != right.Len() {
			return op == syntax.NEQ, nil
		}
		same, err := containsAll(right, left.Elements())
		return same == (op == syntax.EQL), err
	case syntax.LT, syntax.LE:
		if left.Len() > right.Len() ||
			op == syntax.LT && left.Len() == right.Len() {
			return false, nil
		}
		return containsAll(right, left.Elements())
	}
	if left.Len() < right.Len() ||
		op == syntax.GT && left.Len() == right.Len() {
		return false, nil
	}
	return containsAll(left, right.Elements())
}

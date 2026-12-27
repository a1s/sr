package expr

import (
	"fmt"
	"iter"

	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
)

// A decimal and an equal int have one hash, but the tables of the
// interpreter also compare the keys, and find the two types different.
// So before a key goes to a table, the engine gives it the spelling that
// the table holds. The interpreter's own method can then do the work.
//
// Equality is not the same from every side: the int 1 is equal to the float
// 1.0 and to the decimal 1, and those two are not equal to each other.
// A table can hold both of them, and an int then has two equal keys.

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

// probe is a key that finds the equal keys of a table.
//
// A table asks the key that it looks for about each of its keys
// with the same hash. A probe compares as this dialect does and keeps
// the keys that are equal. It says no to each, so that the table goes on
// to the next one. So a search costs what one of the interpreter costs,
// however many keys the table has.
type probe struct {
	starlark.Value
	hash  uint32
	kind  string
	found []starlark.Value
}

// Type returns the type of the keys that the probe looks for.
//
// The interpreter compares two values by a method of theirs
// only where they have one type.
func (search *probe) Type() string { return search.kind }

// Hash returns the hash of the key, which an equal key has too.
func (search *probe) Hash() (uint32, error) { return search.hash, nil }

// CompareSameType keeps a key of the table that is equal, and says no.
func (search *probe) CompareSameType(
	op syntax.Token,
	held starlark.Value,
	depth int,
) (bool, error) {
	same, err := compareDepth(syntax.EQL, search.Value, held, depth)
	if same {
		search.found = append(search.found, held)
	}
	return false, err
}

var _ starlark.Comparable = (*probe)(nil)

// bearsNumber reports whether a key is, or has in it, an int or a decimal.
//
// The interpreter finds every key that is equal to any other one.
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

// The types that a key equal to a number, or to a tuple, can have.
var (
	kindsOfInt     = []string{"int", "float", "decimal"}
	kindsOfDecimal = []string{"int", "decimal"}
	kindsOfTuple   = []string{"tuple"}
)

// equalKeys returns the keys of a table that are equal to a key.
//
// There is one at most, but for a number that is equal to two others
// which are not equal to each other. Those are in no particular order.
func equalKeys(
	table keyed,
	key starlark.Value,
) ([]starlark.Value, error) {
	if table.Len() == 0 || !bearsNumber(key) {
		found, err := holds(table, key)
		if err != nil || !found {
			return nil, err
		}
		return []starlark.Value{key}, nil
	}
	hash, err := key.Hash()
	if err != nil {
		return nil, err
	}
	kinds := kindsOfTuple
	switch key.(type) {
	case starlark.Int:
		kinds = kindsOfInt
	case Decimal:
		kinds = kindsOfDecimal
	}
	search := &probe{Value: key, hash: hash}
	for _, search.kind = range kinds {
		if _, err := holds(table, search); err != nil {
			return nil, err
		}
	}
	return search.found, nil
}

// contains reports whether a table has a key.
func contains(table keyed, key starlark.Value) (bool, error) {
	if !bearsNumber(key) {
		return holds(table, key)
	}
	found, err := equalKeys(table, key)
	return len(found) > 0, err
}

// containsAll reports whether a table has every one of these keys.
func containsAll(table keyed, keys iter.Seq[starlark.Value]) (bool, error) {
	for key := range keys {
		found, err := contains(table, key)
		if err != nil || !found {
			return false, err
		}
	}
	return true, nil
}

// find returns the key of a table that is equal to a key, if it has one.
//
// It is the first one of the table where it has more than one. Only that
// case, which needs a decimal and an equal float in one table, goes through
// all the keys.
func find(
	table keyed,
	key starlark.Value,
) (starlark.Value, bool, error) {
	found, err := equalKeys(table, key)
	switch {
	case err != nil || len(found) == 0:
		return nil, false, err
	case len(found) == 1:
		return found[0], true, nil
	}
	for held := range starlark.Elements(table) {
		same, err := Equal(key, held)
		if err != nil || same {
			return held, same, err
		}
	}
	return nil, false, nil
}

// align returns a key in the spelling that a table holds it in.
//
// It is the key itself where the table has no equal one.
func align(table keyed, key starlark.Value) (starlark.Value, error) {
	if table.Len() == 0 || !bearsNumber(key) {
		return key, nil
	}
	held, found, err := find(table, key)
	if err != nil || !found {
		return key, err
	}
	return held, nil
}

// pairsOff reports whether each key of a table has an equal key of its own
// in another one, and whether the two agree. A nil agree takes any two.
//
// To be in the other table is not enough. The int 1 is equal
// to the float 1.0 and to the decimal 1, and it can stand
// for one of them only: a set of those two is not the set of 1 and 5.
func pairsOff(
	from, to keyed,
	agree func(mine, theirs starlark.Value) (bool, error),
) (bool, error) {
	// The interpreter finds the pair of most keys, and there is only one.
	loose := new(starlark.Set)
	for key := range starlark.Elements(from) {
		same, err := holds(to, key)
		if err == nil && same && agree != nil {
			same, err = agree(key, key)
		}
		if err != nil {
			return false, err
		}
		if same {
			continue
		}
		if !bearsNumber(key) {
			return false, nil
		}
		found, err := contains(to, key)
		if err != nil || !found {
			return false, err
		}
		if err := loose.Insert(key); err != nil {
			return false, err
		}
	}
	if loose.Len() == 0 {
		return true, nil
	}
	pairs := &pairing{
		to: to, agree: agree, loose: loose, owners: new(starlark.Dict),
	}
	for key := range starlark.Elements(from) {
		free, err := loose.Has(key)
		if err == nil && !free {
			err = pairs.owners.SetKey(key, key)
		}
		if err != nil {
			return false, err
		}
	}
	for key := range loose.Elements() {
		placed, err := pairs.place(key, new(starlark.Set))
		if err != nil || !placed {
			return false, err
		}
	}
	return true, nil
}

// pairing gives keys of one table a partner each in another one.
type pairing struct {
	to    keyed
	agree func(mine, theirs starlark.Value) (bool, error)
	// loose has the keys that do not pair as the interpreter pairs them.
	loose *starlark.Set
	// owners has the key that each taken key of the other table goes with.
	owners *starlark.Dict
}

// place finds a partner for a key, and reports whether there is one.
//
// Where another key has that partner, it moves to a different one if it can.
// So the answer does not depend on the order of the keys. The keys in tried
// are those that this search has asked for already.
func (pairs *pairing) place(
	mine starlark.Value,
	tried *starlark.Set,
) (bool, error) {
	partners, err := equalKeys(pairs.to, mine)
	if err != nil {
		return false, err
	}
	for _, theirs := range partners {
		if seen, err := tried.Has(theirs); err != nil {
			return false, err
		} else if seen {
			continue
		}
		if fits, err := pairs.fits(mine, theirs); err != nil {
			return false, err
		} else if !fits {
			continue
		}
		if err := tried.Insert(theirs); err != nil {
			return false, err
		}
		owner, taken, err := pairs.owners.Get(theirs)
		if err == nil && taken {
			var moved bool
			moved, err = pairs.place(owner, tried)
			taken = !moved
		}
		if err != nil {
			return false, err
		}
		if !taken {
			return true, pairs.owners.SetKey(theirs, mine)
		}
	}
	return false, nil
}

// fits reports whether two equal keys agree.
func (pairs *pairing) fits(mine, theirs starlark.Value) (bool, error) {
	if pairs.agree == nil {
		return true, nil
	}
	same, err := starlark.Equal(mine, theirs)
	if err != nil {
		return false, err
	}
	if same { // The two were asked before, and a loose key did not agree.
		loose, err := pairs.loose.Has(mine)
		return !loose, err
	}
	return pairs.agree(mine, theirs)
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

// add puts a member in a set that has no equal one.
func add(set *starlark.Set, member starlark.Value) error {
	found, err := contains(set, member)
	if err != nil || found {
		return err
	}
	return set.Insert(member)
}

// distinct goes through the members of a sequence as a set would hold them:
// one that is equal to one before it does not come again.
//
// What cannot be a member comes as it is,
// and what takes the members refuses it.
func distinct(items starlark.Iterable) iter.Seq[starlark.Value] {
	if set, ok := items.(*starlark.Set); ok {
		return set.Elements()
	}
	return func(yield func(starlark.Value) bool) {
		seen := new(starlark.Set)
		for item := range starlark.Elements(items) {
			found, err := contains(seen, item)
			if err == nil && found {
				continue
			}
			_ = seen.Insert(item)
			if !yield(item) {
				return
			}
		}
	}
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

// key returns the one spelling of a key.
//
// A key that no table can hold stays as it is,
// and the method that gets it refuses it.
func (keys *aligner) key(key starlark.Value) starlark.Value {
	held, err := align(keys.table, key)
	if err != nil {
		return key
	}
	if held, err = align(keys.seen, held); err != nil {
		return key
	}
	if err := keys.seen.Insert(held); err != nil {
		return key
	}
	return held
}

// keys returns the members that a sequence gives, with one spelling for each.
//
// What is not a sequence stays as it is.
func (keys *aligner) keys(arg starlark.Value) starlark.Value {
	items, ok := arg.(starlark.Iterable)
	if !ok {
		return arg
	}
	var out []starlark.Value
	for item := range distinct(items) {
		out = append(out, keys.key(item))
	}
	return starlark.NewList(out)
}

// pairs returns a dict's worth of pairs, with one spelling for each key.
//
// What is not a dict or a sequence of pairs stays as it is.
func (keys *aligner) pairs(arg starlark.Value) starlark.Value {
	var out []starlark.Value
	if mapping, ok := arg.(starlark.IterableMapping); ok {
		for _, item := range mapping.Items() {
			out = append(out, item)
		}
	} else if items, ok := arg.(starlark.Iterable); ok {
		for item := range starlark.Elements(items) {
			out = append(out, item)
		}
	} else {
		return arg
	}
	for index, item := range out {
		pair, ok := item.(starlark.Indexable)
		if !ok || pair.Len() != 2 {
			return arg
		}
		if _, ok := item.(starlark.Iterable); !ok {
			return arg
		}
		out[index] = starlark.Tuple{keys.key(pair.Index(0)), pair.Index(1)}
	}
	return starlark.NewList(out)
}

// The algebra of sets. Each function goes through the other operand
// as the interpreter's own does, so the members come in the same order.
// The other operand gives each member once: see distinct.

// copied returns a new set with the members of a set.
func copied(set *starlark.Set) *starlark.Set {
	out := new(starlark.Set)
	for member := range set.Elements() {
		_ = out.Insert(member) // it is in a set already
	}
	return out
}

// union returns the members of either.
func union(
	set *starlark.Set,
	other iter.Seq[starlark.Value],
) (starlark.Value, error) {
	out := copied(set)
	for member := range other {
		if err := add(out, member); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// difference returns the members of a set that the other does not have.
func difference(
	set *starlark.Set,
	other iter.Seq[starlark.Value],
) (starlark.Value, error) {
	out := copied(set)
	if out.Len() == 0 {
		return out, nil // whatever the other has, a list in it included
	}
	for member := range other {
		if _, err := remove(out, member); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// remove takes every member equal to a value out of a set.
//
// It reports whether there was one.
func remove(set *starlark.Set, value starlark.Value) (bool, error) {
	found, err := equalKeys(set, value)
	if err != nil {
		return false, err
	}
	for _, held := range found {
		if _, err := set.Delete(held); err != nil {
			return false, err
		}
	}
	return len(found) > 0, nil
}

// intersection returns the members that both have.
//
// Of an int and an equal float, it takes the one that the other operand has,
// as the interpreter does. A member that is equal to two of the set
// stands for both, and those two come as the set has them.
func intersection(
	set *starlark.Set,
	other iter.Seq[starlark.Value],
) (starlark.Value, error) {
	out := new(starlark.Set)
	for member := range other {
		found, err := equalKeys(set, member)
		if err != nil {
			return nil, err
		}
		if len(found) == 1 {
			same, err := starlark.Equal(member, found[0])
			if err != nil {
				return nil, err
			}
			if same {
				found[0] = member
			}
		}
		for _, held := range found {
			if err := out.Insert(held); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// symmetricDifference returns the members that only one of the two has.
//
// The interpreter's own function removes a member that comes again.
// Here the other operand gives each one once.
func symmetricDifference(
	set *starlark.Set,
	other iter.Seq[starlark.Value],
) (starlark.Value, error) {
	out := copied(set)
	for member := range other {
		shared, err := contains(set, member)
		if err != nil {
			return nil, err
		}
		if shared {
			_, err = remove(out, member)
		} else {
			err = add(out, member)
		}
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// issubset reports whether the other has every member of a set.
func issubset(
	set *starlark.Set,
	other iter.Seq[starlark.Value],
) (starlark.Value, error) {
	left := copied(set)
	if left.Len() == 0 {
		return starlark.True, nil
	}
	for member := range other {
		if _, err := remove(left, member); err != nil {
			return nil, err
		}
		if left.Len() == 0 {
			return starlark.True, nil
		}
	}
	return starlark.False, nil
}

// issuperset reports whether a set has every member of the other.
func issuperset(
	set *starlark.Set,
	other iter.Seq[starlark.Value],
) (starlark.Value, error) {
	found, err := containsAll(set, other)
	if err != nil {
		return nil, err
	}
	return starlark.Bool(found), nil
}

// combining are the methods that take a set and a sequence.
var combining = map[string]func(
	*starlark.Set, iter.Seq[starlark.Value],
) (starlark.Value, error){
	"difference":           difference,
	"intersection":         intersection,
	"issubset":             issubset,
	"issuperset":           issuperset,
	"symmetric_difference": symmetricDifference,
}

// callCombining calls one of the combining methods.
func callCombining(
	thread *starlark.Thread,
	fn *starlark.Builtin,
	args starlark.Tuple,
	kwargs []starlark.Tuple,
) (starlark.Value, error) {
	var other starlark.Iterable
	err := starlark.UnpackPositionalArgs(fn.Name(), args, kwargs, 1, &other)
	if err != nil {
		return nil, err
	}
	out, err := combining[fn.Name()](
		fn.Receiver().(*starlark.Set), distinct(other))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fn.Name(), err)
	}
	return out, nil
}

// binary applies the operators that dicts and sets have.
//
// Every other operand goes to the interpreter as it is, and with it
// the types of a program, which have operators of their own.
func binary(
	op syntax.Token,
	left, right starlark.Value,
) (starlark.Value, error) {
	switch typed := left.(type) {
	case *starlark.Dict:
		if other, ok := right.(*starlark.Dict); ok && op == syntax.PIPE {
			return joined(typed, other)
		}
	case *starlark.Set:
		if other, ok := right.(*starlark.Set); ok {
			switch op {
			case syntax.PIPE:
				return union(typed, other.Elements())
			case syntax.MINUS:
				return difference(typed, other.Elements())
			case syntax.AMP:
				return intersection(typed, other.Elements())
			case syntax.CIRCUMFLEX:
				return symmetricDifference(typed, other.Elements())
			}
		}
	}
	return starlark.Binary(op, left, right)
}

// joined returns a dict with the entries of two, those of the second last.
func joined(left, right *starlark.Dict) (starlark.Value, error) {
	out := starlark.NewDict(left.Len() + right.Len())
	for _, dict := range []*starlark.Dict{left, right} {
		for _, item := range dict.Items() {
			key, err := align(out, item[0])
			if err != nil {
				return nil, err
			}
			if err := out.SetKey(key, item[1]); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// member reports whether a value is in a container, for the operator in.
func member(value, container starlark.Value) (starlark.Value, error) {
	switch typed := container.(type) {
	case *starlark.List:
		found, err := hasItem(typed, value)
		return starlark.Bool(found), err
	case starlark.Tuple:
		found, err := hasItem(typed, value)
		return starlark.Bool(found), err
	case *starlark.Set:
		found, err := contains(typed, value)
		return starlark.Bool(found), err
	case *starlark.Dict:
		// The interpreter says no for what cannot be a key.
		found, _ := contains(typed, value)
		return starlark.Bool(found), nil
	}
	return starlark.Binary(syntax.IN, value, container)
}

// hasItem reports whether a sequence has an item equal to a value.
func hasItem(items starlark.Indexable, value starlark.Value) (bool, error) {
	index, err := findItem(items, value)
	return index >= 0, err
}

// findItem returns where the first item equal to a value is, or -1.
func findItem(items starlark.Indexable, value starlark.Value) (int, error) {
	for index := 0; index < items.Len(); index++ {
		same, err := Equal(items.Index(index), value)
		if err != nil {
			return -1, err
		}
		if same {
			return index, nil
		}
	}
	return -1, nil
}

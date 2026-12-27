package expr

import (
	"fmt"
	"math/rand"
	"slices"
	"strconv"
	"strings"
	"testing"

	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
)

// checkAll evaluates expressions and compares what each one writes.
func checkAll(test *testing.T, cases [][2]string) {
	test.Helper()
	for _, testCase := range cases {
		if got := evalStr(test, testCase[0], nil); got != testCase[1] {
			test.Errorf("%s = %s, want %s", testCase[0], got, testCase[1])
		}
	}
}

// A string is a sequence of codepoints: doc/expressions.md#strings.
func TestAStringCountsCodepoints(test *testing.T) {
	checkAll(test, [][2]string{
		{"len('Šķūnis')", "6"},
		{"len('')", "0"},
		{"len(b'Š')", "2"},
		{"'Šķūnis'[0]", "Š"},
		{"'Šķūnis'[-4]", "ū"},
		{"'Šķūnis'[:3]", "Šķū"},
		{"'Šķūnis'[2:]", "ūnis"},
		{"'Šķūnis'[-3:-1]", "ni"},
		{"'Šķūnis'[::2]", "Šūi"},
		{"'Šķūnis'[::-1]", "sinūķŠ"},
		{"'Šķūnis'[4:1:-2]", "iū"},
		{"'Šķūnis'[10:]", ""},
		{"'a😀b'[1]", "😀"},
		{"'Šķūnis'.find('n')", "3"},
		{"'Šķūnis'.find('Š')", "0"},
		{"'Šķūnis'.find('x')", "-1"},
		{"'ŠaŠa'.find('a', 2)", "3"},
		{"'ŠaŠa'.find('a', -4, -2)", "1"},
		{"'ŠaŠa'.rfind('Š')", "2"},
		{"'ŠaŠa'.index('a')", "1"},
		{"'ŠaŠa'.rindex('a')", "3"},
		{"'ŠaŠa'.count('Š', 1)", "1"},
		{"'ŠaŠa'.count('Š', None, 2)", "1"},
		{"'Šķūnis'.startswith('ū', 2)", "True"},
		{"'Šķūnis'.endswith('ū', 0, 3)", "True"},
		{"'ķū' in 'Šķūnis'", "True"},
		{"sorted(['ŠŠ', 'abc', 'x'], key=len)", `["x", "ŠŠ", "abc"]`},
		{"max('ŠŠ', 'abc', key=len)", "abc"},
		// A method keeps the name of its type.
		{"str('Š'.find)", "<built-in method find of string value>"},
		{"str(len)", "<built-in function len>"},
		// Bytes are bytes.
		{"list(b'Š'.elems())", "[197, 160]"},
		{"len(b'Šk'[1:])", "2"},
	})
	for src, want := range map[string]string{
		"'Šķ'[2]":         "string index 2 out of range [-2:1]",
		"'Šķ'['a']":       "string index: got string, want int",
		"'Šķ'[::0]":       "zero is not a valid slice step",
		"'Šķ'.index('x')": "index: substring not found",
	} {
		if got := evalError(test, src).Error(); !strings.Contains(got, want) {
			test.Errorf("%s: %q, want %q", src, got, want)
		}
	}
}

// A string that is not valid UTF-8 has one codepoint for each wrong byte,
// and a cut keeps the bytes that it holds.
func TestASliceKeepsBytesThatAreNotUTF8(test *testing.T) {
	env := map[string]starlark.Value{"text": starlark.String("Š\xff\xfeb")}
	if got := evalStr(test, "len(text)", env); got != "4" {
		test.Errorf("len = %s, want 4", got)
	}
	if got := evalStr(test, "text[1:3]", env); got != "\xff\xfe" {
		test.Errorf("text[1:3] = %q", got)
	}
}

func TestAStringHasNoByteMethods(test *testing.T) {
	for name, instead := range map[string]string{
		"elems":     "codepoints",
		"elem_ords": "codepoint_ords",
	} {
		got := evalError(test, "'Šķūnis'."+name+"()").Error()
		if !strings.Contains(got, "use ."+instead) {
			test.Errorf("%s: %q does not name %s", name, got, instead)
		}
		checkAll(test, [][2]string{
			{fmt.Sprintf("hasattr('a', '%s')", name), "False"},
			{fmt.Sprintf("getattr('a', '%s', 'none')", name), "none"},
			{fmt.Sprintf("'%s' in dir('a')", name), "False"},
			{fmt.Sprintf("'%s' in dir('a')", instead), "True"},
		})
	}
}

// Any slice of any string is what the same slice of its characters is.
func TestASliceIsASliceOfTheCharacters(test *testing.T) {
	// nolint:gosec // the seed is fixed, so that a failure repeats
	source := rand.New(rand.NewSource(1))
	alphabet := []rune("aŠ€😀")
	bound := func() string {
		if source.Intn(4) == 0 {
			return ""
		}
		return strconv.Itoa(source.Intn(15) - 7)
	}
	for range 500 {
		text := make([]rune, source.Intn(7))
		for index := range text {
			text[index] = alphabet[source.Intn(len(alphabet))]
		}
		step := []string{"", "1", "2", "-1", "-3"}[source.Intn(5)]
		cut := fmt.Sprintf("[%s:%s:%s]", bound(), bound(), step)
		quoted := strconv.Quote(string(text))
		got := evalStr(test, quoted+cut, nil)
		want := evalStr(test,
			"''.join(list("+quoted+".codepoints())"+cut+")", nil)
		if got != want {
			test.Errorf("%s%s = %q, want %q", quoted, cut, got, want)
		}
	}
}

// A decimal and an int compare as numbers, wherever the two meet:
// doc/expressions.md#the-decimal-type.
func TestADecimalComparesWithAnInt(test *testing.T) {
	checkAll(test, [][2]string{
		{"decimal('1') > 0", "True"},
		{"0 < decimal('1')", "True"},
		{"decimal('0.5') >= 1", "False"},
		{"1 <= decimal('0.5')", "False"},
		{"decimal('1') == 1", "True"},
		{"1 == decimal('1.00')", "True"},
		{"decimal('1') != 1", "False"},
		{"decimal('1.5') == 1", "False"},
		{"123456789012345678901234567890 < " +
			"decimal('123456789012345678901234567890.1')", "True"},
		// A float is never equal, and that is not an error.
		{"decimal('1') == 1.0", "False"},
		{"1.0 != decimal('1')", "True"},
		// Inside other values.
		{"[decimal('1'), 2] == [1, decimal('2.0')]", "True"},
		{"(decimal('1'), 'b') > (1, 'a')", "True"},
		{"[1] < [decimal('1'), 0]", "True"},
		{"{'a': decimal('1')} == {'a': 1}", "True"},
		{"{decimal('1'): 'a'} == {1: 'a'}", "True"},
		{"{decimal('1'): 'a'} != {2: 'a'}", "True"},
		// The functions that compare.
		{"sorted([decimal('2'), 1, decimal('1.5')])", "[1, 1.5, 2]"},
		{"sorted([1, decimal('1.5')], reverse=True)", "[1.5, 1]"},
		{"min(decimal('0.5'), 1)", "0.5"},
		{"max([1, decimal('0.5')])", "1"},
		{"max('ab', 'c', key=lambda text: decimal(len(text)))", "ab"},
		// Lists and tuples.
		{"1 in [decimal('1.0')]", "True"},
		{"decimal('2') not in (1, 2)", "False"},
		{"[decimal('1'), 1].index(1)", "0"},
		{"[decimal('1'), 1].index(1, 1)", "1"},
	})
	for _, src := range []string{
		"decimal('1') < 1.0", "1.0 >= decimal('1')",
		"sorted([decimal('1'), 2.0])",
	} {
		got := evalError(test, src).Error()
		if !strings.Contains(got, "cannot mix decimal and float") {
			test.Errorf("%s: %q", src, got)
		}
	}
	got := evalError(test, "decimal('1') < 'a'").Error()
	if !strings.Contains(got, "decimal < string not implemented") {
		test.Errorf("decimal < string: %q", got)
	}
}

// A dict or a set has one place for a decimal and an equal int.
func TestADecimalAndAnEqualIntAreOneKey(test *testing.T) {
	checkAll(test, [][2]string{
		{"{decimal('1'): 'd'}.get(1, 'miss')", "d"},
		{"{decimal('1.00'): 'd'}[1]", "d"},
		{"{1: 'd'}[decimal('1.0')]", "d"},
		{"{decimal('1.50'): 'd'}[decimal('1.5')]", "d"},
		{"{(decimal('1'), 'a'): 'd'}[(1, 'a')]", "d"},
		{"1 in {decimal('1'): 'd'}", "True"},
		{"2 in {decimal('1'): 'd'}", "False"},
		{"{1: 'd'}.pop(decimal('1'))", "d"},
		{"{1: 'd'}.setdefault(decimal('1'), 'e')", "d"},
		// The first spelling of a key stays, and the last value.
		{"dict([(1, 'a'), (decimal('1'), 'b')])", `{1: "b"}`},
		{"{key: 'a' for key in [decimal('1'), 1]}", `{1: "a"}`},
		{"{1: 'a'} | {decimal('1'): 'b'}", `{1: "b"}`},
		{"dict(a=1)", `{"a": 1}`},
		{"list(set([decimal('1.0'), 1, 2]))", "[1.0, 2]"},
		{"1 in set([decimal('1')])", "True"},
		{"len(set([1, 2]) | set([decimal('1')]))", "2"},
		{"list(set([1, 2]) & set([decimal('1')]))", "[1]"},
		{"list(set([1, 2]) - set([decimal('1')]))", "[2]"},
		{"list(set([1, 2]) ^ set([decimal('1'), 3]))", "[2, 3]"},
		{"len(set([1]).union([decimal('1'), decimal('1.0')]))", "1"},
		{"list(set([1, 2]).difference([decimal('1')]))", "[2]"},
		{"set([decimal('1')]).issubset([1, 2])", "True"},
		{"set([decimal('1')]) == set([1])", "True"},
		{"set([decimal('1')]) < set([1, 2])", "True"},
	})
	got := evalError(test, "{1: 'a', decimal('1'): 'b'}").Error()
	if !strings.Contains(got, "duplicate key") {
		test.Errorf("a key that comes twice: %q", got)
	}
}

// The int 1 is equal to the float 1.0 and to the decimal 1,
// and those two are not equal to each other, in a table as anywhere else.
func TestADecimalAndAnEqualFloatAreTwoKeys(test *testing.T) {
	checkAll(test, [][2]string{
		{"{1.0: 'f'}.get(decimal('1'), 'miss')", "miss"},
		{"decimal('1') in {1.0: 'f'}", "False"},
		{"{(1.0, 'a'): 'f'}.get((decimal('1'), 'a'), 'miss')", "miss"},
		{"set([1.0, decimal('1')])", "set([1.0, 1])"},
		{"set([1.0]) == set([decimal('1')])", "False"},
		{"{1.0: 'a', decimal('1'): 'b'}", `{1.0: "a", 1: "b"}`},
		// An int finds the first of the two, and stands for both.
		{"{1.0: 'f', decimal('1'): 'd'}[1]", "f"},
		{"{decimal('1'): 'd', 1.0: 'f'}[1]", "d"},
		{"{(1.0, 1): 'f', (decimal('1'), 1): 'd'}[(1, decimal('1'))]", "f"},
		{"{(decimal('1'), 1): 'd', (1.0, 1): 'f'}[(1, decimal('1'))]", "d"},
		{"dict([(decimal('1'), 'd'), (1.0, 'f'), (1, 'i')])",
			`{1: "i", 1.0: "f"}`},
		{"set([1.0, decimal('1')]) - set([1])", "set([])"},
		{"len(set([1.0, decimal('1')]) & set([1]))", "2"},
		{"[type(num) for num in set([1.0, decimal('1')]) & set([1])]",
			`["float", "decimal"]`},
		{"set([1.0, decimal('1')]) ^ set([1])", "set([])"},
		{"set([1.0, decimal('1')]).issubset([1])", "True"},
		{"set([1]).issuperset([1.0, decimal('1')])", "True"},
		{"set([1]) == set([1.0, decimal('1')])", "False"},
		{"set([1]) < set([1.0, decimal('1')])", "True"},
		{"set([1]) > set([1.0, decimal('1')])", "False"},
		// It stands for one of them only where members pair off.
		{"set([1.0, decimal('1')]) == set([1, 5])", "False"},
		{"set([1, 5]) == set([1.0, decimal('1')])", "False"},
		{"set([1.0, decimal('1')]) != set([1, 5])", "True"},
		{"set([1.0, decimal('1')]) <= set([1, 5])", "False"},
		{"set([1.0, decimal('1')]) < set([1, 5, 6])", "False"},
		{"set([1.0, decimal('1'), 2]) == set([1, 2.0, decimal('2')])",
			"False"},
		{"{1.0: 'a', decimal('1'): 'a'} == {1: 'a', 5: 'a'}", "False"},
		{"{1: 'a', 5: 'a'} == {1.0: 'a', decimal('1'): 'a'}", "False"},
		{"set([1, 2]) >= set([decimal('1'), 2.0])", "True"},
	})
}

// smallSets returns every set of up to three of these keys.
// They are spelled in all the ways that a number has, alone and in tuples.
func smallSets(test *testing.T) (sets []*starlark.Set) {
	test.Helper()
	one, _ := ParseDecimal("1")
	two, _ := ParseDecimal("2")
	whole, float := starlark.MakeInt(1), starlark.Float(1)
	keys := []starlark.Value{
		whole, float, one, starlark.MakeInt(2), starlark.Float(2), two,
		starlark.Tuple{whole, float}, starlark.Tuple{float, one},
		starlark.Tuple{one, float}, starlark.Tuple{float, whole},
		starlark.Tuple{whole, one}, starlark.Tuple{whole, whole},
	}
	var extend func(chosen []starlark.Value, from int)
	extend = func(chosen []starlark.Value, from int) {
		set, err := union(new(starlark.Set), slices.Values(chosen))
		if err != nil {
			test.Fatal(err)
		}
		if set.(*starlark.Set).Len() == len(chosen) {
			sets = append(sets, set.(*starlark.Set))
		}
		for index := from; index < len(keys) && len(chosen) < 3; index++ {
			extend(append(slices.Clip(chosen), keys[index]), index+1)
		}
	}
	extend(nil, 0)
	return sets
}

// What the operators of sets promise holds for every pair of small sets.
func TestTheOperatorsOfSetsKeepTheirPromises(test *testing.T) {
	compare := func(op syntax.Token, left, right starlark.Value) bool {
		answer, err := Compare(op, left, right)
		if err != nil {
			test.Fatal(err)
		}
		return answer
	}
	has := func(set *starlark.Set, member starlark.Value) bool {
		found, err := contains(set, member)
		if err != nil {
			test.Fatal(err)
		}
		return found
	}
	// dict gives each key of a set the same value.
	dict := func(set *starlark.Set) *starlark.Dict {
		out := new(starlark.Dict)
		for key := range set.Elements() {
			if err := out.SetKey(key, starlark.None); err != nil {
				test.Fatal(err)
			}
		}
		return out
	}
	promises := map[syntax.Token]func(mine, theirs bool) bool{
		syntax.PIPE:       func(mine, theirs bool) bool { return mine || theirs },
		syntax.AMP:        func(mine, theirs bool) bool { return mine && theirs },
		syntax.MINUS:      func(mine, theirs bool) bool { return mine && !theirs },
		syntax.CIRCUMFLEX: func(mine, theirs bool) bool { return mine != theirs },
	}
	sets := smallSets(test)
	for _, left := range sets {
		if !compare(syntax.EQL, left, left) {
			test.Errorf("%v is not equal to itself", left)
		}
		for _, right := range sets {
			same := compare(syntax.EQL, left, right)
			atMost := compare(syntax.LE, left, right)
			atLeast := compare(syntax.GE, left, right)
			if same != compare(syntax.EQL, right, left) ||
				same == compare(syntax.NEQ, left, right) ||
				same != compare(syntax.EQL, dict(left), dict(right)) ||
				same != (atMost && atLeast) ||
				atMost != compare(syntax.GE, right, left) ||
				atMost != (same || compare(syntax.LT, left, right)) ||
				atLeast != (same || compare(syntax.GT, left, right)) {
				test.Errorf("%v and %v do not compare as one thing",
					left, right)
			}
			for op, promise := range promises {
				value, err := binary(op, left, right)
				if err != nil {
					test.Fatal(err)
				}
				out := value.(*starlark.Set)
				seen := new(starlark.Set)
				for member := range out.Elements() {
					if !promise(has(left, member), has(right, member)) {
						test.Errorf("%v %s %v = %v, with %v in it",
							left, op, right, out, member)
					}
					if has(seen, member) {
						test.Errorf("%v %s %v = %v, with %v twice",
							left, op, right, out, member)
					}
					if err := seen.Insert(member); err != nil {
						test.Fatal(err)
					}
				}
				for member := range left.Elements() {
					if promise(true, has(right, member)) && !has(out, member) {
						test.Errorf("%v %s %v = %v, without %v",
							left, op, right, out, member)
					}
				}
				for member := range right.Elements() {
					if !has(left, member) && promise(false, true) &&
						!has(out, member) {
						test.Errorf("%v %s %v = %v, without %v",
							left, op, right, out, member)
					}
				}
			}
		}
	}
}

// pairUp reports whether some order of the second keys makes each of them
// equal to the first key in its place, with an equal value.
func pairUp(test *testing.T, left, right []starlark.Tuple) bool {
	test.Helper()
	if len(left) == 0 {
		return len(right) == 0
	}
	for index, theirs := range right {
		same, err := Equal(left[0], theirs)
		if err != nil {
			test.Fatal(err)
		}
		rest := slices.Delete(slices.Clone(right), index, index+1)
		if same && pairUp(test, left[1:], rest) {
			return true
		}
	}
	return false
}

// Two tables are equal where their members pair off in some way,
// and the order in which the members came does not matter.
func TestTablesAreEqualWhereTheirMembersPairOff(test *testing.T) {
	one, _ := ParseDecimal("1")
	spellings := []starlark.Value{
		starlark.MakeInt(1), starlark.Float(1), one,
	}
	var items []starlark.Tuple // a key and a value, as a dict has them
	for _, first := range spellings {
		for _, second := range spellings {
			key := starlark.Tuple{first, second}
			items = append(items, starlark.Tuple{key, starlark.None},
				starlark.Tuple{key, starlark.True})
		}
	}
	var dicts []*starlark.Dict
	var extend func(dict *starlark.Dict)
	extend = func(dict *starlark.Dict) {
		dicts = append(dicts, dict)
		for _, item := range items {
			found, err := contains(dict, item[0])
			if err != nil {
				test.Fatal(err)
			}
			if found || dict.Len() == 2 {
				continue
			}
			longer := new(starlark.Dict)
			for _, held := range append(dict.Items(), item) {
				if err := longer.SetKey(held[0], held[1]); err != nil {
					test.Fatal(err)
				}
			}
			extend(longer)
		}
	}
	extend(new(starlark.Dict))
	members := func(dict *starlark.Dict) *starlark.Set {
		set := new(starlark.Set)
		for _, key := range dict.Keys() {
			if err := set.Insert(key); err != nil {
				test.Fatal(err)
			}
		}
		return set
	}
	keysOnly := func(dict *starlark.Dict) (out []starlark.Tuple) {
		for _, key := range dict.Keys() {
			out = append(out, starlark.Tuple{key})
		}
		return out
	}
	for _, left := range dicts {
		for _, right := range dicts {
			for _, tables := range []struct {
				left, right starlark.Value
				want        bool
			}{
				{left, right, pairUp(test, left.Items(), right.Items())},
				{members(left), members(right),
					pairUp(test, keysOnly(left), keysOnly(right))},
			} {
				got, err := Equal(tables.left, tables.right)
				if err != nil {
					test.Fatal(err)
				}
				if got != tables.want {
					test.Errorf("%v == %v: %v",
						tables.left, tables.right, got)
				}
			}
		}
	}
}

// An empty set takes nothing away, and does not look at what it is given.
func TestAnEmptySetHasNoDifference(test *testing.T) {
	checkAll(test, [][2]string{
		{"set([]).difference([[1]])", "set([])"},
		{"set([]).issubset([[1]])", "True"},
	})
	for _, src := range []string{
		"set([1]).difference([1, [1]])",
		"set([]).symmetric_difference([[1]])",
		"set([]).union([[1]])",
	} {
		got := evalError(test, src).Error()
		if !strings.Contains(got, "unhashable type: list") {
			test.Errorf("%s: %q", src, got)
		}
	}
}

// A method that takes an item out takes the one that it found.
func TestRemoveTakesTheItemThatIsEqual(test *testing.T) {
	checkAll(test, [][2]string{
		{"(lambda box: [box.remove(decimal('1')), box])([1.0, 5, 1])",
			"[None, [1.0, 5]]"},
		{"(lambda box: [box.remove(1), box])([decimal('1'), 1.0])",
			"[None, [1.0]]"},
		{"[1.0, 5, 1].index(decimal('1'))", "2"},
	})
	for src, want := range map[string]string{
		"[1.0].remove(decimal('1'))": "remove: element not found",
		"[1].remove()":               "remove: got 0 arguments, want 1",
	} {
		if got := evalError(test, src).Error(); !strings.Contains(got, want) {
			test.Errorf("%s: %q, want %q", src, got, want)
		}
	}
	list := starlark.NewList([]starlark.Value{starlark.MakeInt(1)})
	list.Freeze()
	prog, err := Compile("test", "box.remove(decimal('1'))")
	if err != nil {
		test.Fatal(err)
	}
	_, err = prog.Call(&starlark.Thread{}, []starlark.Value{list})
	want := "remove: cannot remove from frozen list"
	if err == nil || !strings.Contains(err.Error(), want) {
		test.Errorf("a frozen list: %v, want %q", err, want)
	}
}

// A member that comes twice is one member, in each argument
// and between them.
func TestAMemberGivenTwiceIsOneMember(test *testing.T) {
	checkAll(test, [][2]string{
		{"set([1]).symmetric_difference([decimal('2'), 2])", "set([1, 2])"},
		{"set([1]).symmetric_difference([2, 2])", "set([1, 2])"},
		{"set([1]).symmetric_difference([1, decimal('1')])", "set([])"},
		{"set([1]).union([2], [decimal('2'), decimal('1')])", "set([1, 2])"},
		{"set([1]).union([1.0, decimal('1'), 1])", "set([1])"},
		{"set([decimal('1')]).union([1, 'a', 1.0])", `set([1, "a"])`},
		{"(lambda box: [box.update([2], [decimal('2'), 1]), box])(set([1]))",
			"[None, set([1, 2])]"},
	})
	got := evalError(test, "set([1]).union([2], 3)").Error()
	if want := "union: argument #2 is not iterable: int"; !strings.Contains(
		got, want) {
		test.Errorf("union with an int: %q, want %q", got, want)
	}
}

// tally is a value of a program that counts how often it is compared.
type tally struct{ compared *int }

func (tally) String() string        { return "tally" }
func (tally) Type() string          { return "tally" }
func (tally) Freeze()               {}
func (tally) Truth() starlark.Bool  { return true }
func (tally) Hash() (uint32, error) { return 1, nil }
func (count tally) CompareSameType(
	op syntax.Token, _ starlark.Value, _ int,
) (bool, error) {
	*count.compared++
	return op == syntax.EQL, nil
}

// A search of a table compares the keys with an equal hash and no others,
// so that a table of tuples does not take the square of its size to make.
func TestATupleKeyIsNotComparedWithEveryOther(test *testing.T) {
	const size = 2000
	for _, src := range []string{
		"len({(tag, num): num for num in range(%d)})",
		"len(set([(tag, num) for num in range(%d)]))",
		"len(dict([((tag, num), num) for num in range(%d)]))",
		"len([num for num in range(%d) if (tag, num) not in set([tag])])",
	} {
		src = fmt.Sprintf(src, size)
		compared := 0
		env := map[string]starlark.Value{"tag": tally{&compared}}
		if got := evalStr(test, src, env); got != strconv.Itoa(size) {
			test.Errorf("%s = %s, want %d", src, got, size)
		}
		if compared > 20*size {
			test.Errorf("%s compares %d times for %d keys",
				src, compared, size)
		}
	}
}

// label is a value of a program that has operators. It answers with
// the operator, its side, and the type in Go of the other operand.
type label struct{}

func (label) String() string        { return "label" }
func (label) Type() string          { return "label" }
func (label) Freeze()               {}
func (label) Truth() starlark.Bool  { return true }
func (label) Hash() (uint32, error) { return 1, nil }
func (label) Binary(
	op syntax.Token, other starlark.Value, side starlark.Side,
) (starlark.Value, error) {
	return starlark.String(fmt.Sprintf("%s %v %T", op, side, other)), nil
}

// The type of a program gets the values themselves in its operators,
// so that a switch on the types of starlark still finds them.
func TestATypeWithOperatorsGetsTheValuesThemselves(test *testing.T) {
	one := []starlark.Value{starlark.MakeInt(1)}
	for _, value := range []starlark.Value{
		starlark.String("Š"), starlark.Bytes("a"), starlark.MakeInt(1),
		starlark.NewList(one), starlark.Tuple(one),
		starlark.NewDict(1), starlark.NewSet(1),
	} {
		env := map[string]starlark.Value{"value": value, "label": label{}}
		for _, op := range []string{
			"+", "-", "*", "/", "//", "%", "|", "&", "^", "<<", ">>",
		} {
			for _, testCase := range [][2]string{
				{"label " + op + " value", "left"},
				{"value " + op + " label", "right"},
			} {
				if testCase[1] == "right" && (op == "%" && value.Type() ==
					"string" || op == "<<" || op == ">>") {
					continue // the interpreter answers these itself
				}
				side := map[string]starlark.Side{
					"left": starlark.Left, "right": starlark.Right,
				}[testCase[1]]
				want := fmt.Sprintf("%s %v %T", op, side, value)
				if got := evalStr(test, testCase[0], env); got != want {
					test.Errorf("%s with a %s = %q, want %q",
						testCase[0], value.Type(), got, want)
				}
			}
		}
	}
	env := map[string]starlark.Value{"label": label{}}
	want := fmt.Sprintf("in %v %T", starlark.Left, starlark.MakeInt(1))
	if got := evalStr(test, "label in 1", env); got != want {
		test.Errorf("label in 1 = %q, want %q", got, want)
	}
}

// An int has the operators of a set too, and keeps them.
func TestTheOperatorsOfASetStillTakeInts(test *testing.T) {
	env := map[string]starlark.Value{
		"left": starlark.MakeInt(6), "right": starlark.MakeInt(3),
	}
	for src, want := range map[string]string{
		"left - right": "3", "left | right": "7",
		"left & right": "2", "left ^ right": "5",
	} {
		if got := evalStr(test, src, env); got != want {
			test.Errorf("%s = %s, want %s", src, got, want)
		}
	}
}

func TestEqualDecimalsHashAlike(test *testing.T) {
	for _, texts := range [][2]string{
		{"1", "1.00"}, {"1.5", "1.500"}, {"0", "0.000"}, {"-2.50", "-2.5"},
		{"1e3", "1000"}, {"1e-2", "0.01"},
	} {
		left, _ := ParseDecimal(texts[0])
		right, _ := ParseDecimal(texts[1])
		first, err := left.Hash()
		if err != nil {
			test.Fatal(err)
		}
		if second, _ := right.Hash(); first != second {
			test.Errorf("%s and %s have two hashes", texts[0], texts[1])
		}
	}
	one, _ := ParseDecimal("1.0")
	left, _ := one.Hash()
	if right, _ := starlark.MakeInt(1).Hash(); left != right {
		test.Error("the decimal 1.0 and the int 1 have two hashes")
	}
}

func TestRoundGoesAwayFromZero(test *testing.T) {
	checkAll(test, [][2]string{
		{"round(1.5)", "2"},
		{"round(2.5)", "3"},
		{"round(-2.5)", "-3"},
		{"round(0.49999999999999994)", "0"},
		{"round(7)", "7"},
		{"round(1e20)", "100000000000000000000"},
		{"round(decimal('2.5'))", "3"},
		{"round(decimal('-2.5'))", "-3"},
		{"type(round(decimal('2.5')))", "int"},
		{"math.round(2.5)", "3.0"},
	})
	for _, src := range []string{
		"round('2')", "round(True)", "round(2.55, 1)", "round(float('inf'))",
	} {
		_ = evalError(test, src)
	}
}

func TestAbsTakesADecimal(test *testing.T) {
	checkAll(test, [][2]string{
		{"abs(decimal('-1.50'))", "1.50"},
		{"abs(-2)", "2"},
		{"abs(-2.5)", "2.5"},
	})
	_ = evalError(test, "abs('a')")
}

// The float conversions write the digits that a decimal has:
// doc/expressions.md#the-format-property.
func TestADecimalFormatsWithItsOwnDigits(test *testing.T) {
	const long = "123456789012345678901234567890.12"
	for _, testCase := range []struct{ spec, number, want string }{
		{"%e", long, "1.234568e+29"},
		{"%.30e", long, "1.234567890123456789012345678901e+29"},
		{"%.31e", long, "1.2345678901234567890123456789012e+29"},
		{"%.33e", long, "1.234567890123456789012345678901200e+29"},
		{"%g", long, "1.2345678901234567890123456789012e+29"},
		{"%.31g", long, "123456789012345678901234567890.1"},
		{"%.1e", "1.25", "1.3e+00"}, // half away from zero
		{"%.0e", "-25", "-3e+01"},
		{"%.2e", "9.999", "1.00e+01"},
		{"%.2g", "9.99", "10"},
		{"%.2g", "99.9", "1e+02"},
		{"%g", "123456.5", "123456.5"},
		{"%g", "1000000", "1e+06"},
		{"%g", "0.0001", "0.0001"},
		{"%g", "0.00001", "1e-05"},
		{"%g", "0", "0"},
		{"%.3g", "0.00", "0"},
		{"%e", "0", "0.000000e+00"},
		{"%.3G", "1234567", "1.23E+06"},
		{"%.1E", "1234567", "1.2E+06"},
		{"%#.3g", "1", "1.00"},
		{"%#g", "0.5", "0.500000"},
		{"%#g", "0", "0.00000"},
		{"%#.0e", "5", "5.e+00"},
		{"%+012.2e", "1.5", "+0001.50e+00"},
		{"%-12.3g|", "1.5", "1.5         |"},
		{"%.2e", "1e400", "1.00e+400"},
		{"%.1g", "0.00095", "0.001"},
	} {
		dec, err := ParseDecimal(testCase.number)
		if err != nil {
			test.Fatal(err)
		}
		got, err := Format(testCase.spec, []starlark.Value{dec})
		if err != nil {
			test.Errorf("%s of %s: %v", testCase.spec, testCase.number, err)
		} else if got != testCase.want {
			test.Errorf("%s of %s = %q, want %q",
				testCase.spec, testCase.number, got, testCase.want)
		}
	}
}

// A decimal has the shape of the float it equals, where the digits are
// few enough for the float to hold and no rounding is of an exact half.
func TestADecimalFormatsInTheShapeOfAFloat(test *testing.T) {
	// nolint:gosec // the seed is fixed, so that a failure repeats
	source := rand.New(rand.NewSource(2))
	for range 3000 {
		digits := strconv.Itoa(1 + source.Intn(999_999_999))
		text := fmt.Sprintf("%s1e%d", digits, source.Intn(24)-16)
		if source.Intn(2) == 0 {
			text = "-" + text
		}
		dec, err := ParseDecimal(text)
		if err != nil {
			test.Fatal(err)
		}
		num, err := strconv.ParseFloat(text, 64)
		if err != nil {
			test.Fatal(err)
		}
		flag := []string{"", "#", "+", "0", "-", " "}[source.Intn(6)]
		prec := []string{"", ".0", ".1", ".4", ".9", ".14"}[source.Intn(6)]
		verb := string("eEgG"[source.Intn(4)])
		spec := "%" + flag + "18" + prec + verb
		got, err := Format(spec, []starlark.Value{dec})
		if err != nil {
			test.Fatal(err)
		}
		want, err := Format(spec, []starlark.Value{starlark.Float(num)})
		if err != nil {
			test.Fatal(err)
		}
		if got != want {
			test.Errorf("%s of %s = %q, and of the float %q",
				spec, text, got, want)
		}
	}
}

// An expression cannot name what the compiler puts into it,
// and a name of its own does not get in the way.
func TestTheCompilersNamesAreOutOfReach(test *testing.T) {
	for name := range hidden {
		if _, err := Compile("test", name+"('a')"); err == nil {
			test.Errorf("%s compiles", name)
		}
		if IsReserved(name) || Predeclared.Has(name) {
			test.Errorf("%s is a name of the dialect", name)
		}
	}
	checkAll(test, [][2]string{
		{"(lambda view, dict: view[0] + dict)('Šķ', 'a')", "Ša"},
		{"(lambda text, size=len('Šķ'): text[:size])('ķūnis')", "ķū"},
		{"[(row, col) for row in range(2) for col in 'Šķ'.codepoints()" +
			" if row == decimal(1)]", `[(1, "Š"), (1, "ķ")]`},
		{"{name[0]: len(name) for name in ['Šķ', 'a']}", `{"Š": 2, "a": 1}`},
	})
}

func BenchmarkCompare(bench *testing.B) {
	amount, _ := ParseDecimal("19.99")
	for _, src := range []string{"amount > 0", "code[:3]", "qty - 1"} {
		bench.Run(src, func(bench *testing.B) {
			prog, err := Compile("bench", src)
			if err != nil {
				bench.Fatal(err)
			}
			values := map[string]starlark.Value{
				"amount": amount,
				"code":   starlark.String("Šķūnis"),
				"qty":    starlark.MakeInt(5),
			}
			args := []starlark.Value{values[prog.Params[0]]}
			thread := &starlark.Thread{}
			bench.ReportAllocs()
			for bench.Loop() {
				if _, err := prog.Call(thread, args); err != nil {
					bench.Fatal(err)
				}
			}
		})
	}
}

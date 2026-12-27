package host

import (
	"errors"
	"fmt"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/a1s/sr/internal/data"
	"github.com/a1s/sr/internal/expr"
	"github.com/shopspring/decimal"
	startime "go.starlark.net/lib/time"
	"go.starlark.net/starlark"
)

// evaluated compiles an expression against one load's modules,
// and evaluates it.
func evaluated(
	test *testing.T,
	source string,
	modules ...Module,
) (starlark.Value, error) {
	test.Helper()
	runtime, err := Runtime(modules)
	if err != nil {
		test.Fatalf("making the modules: %v", err)
	}
	program, err := runtime.Compile("test", source)
	if err != nil {
		test.Fatalf("compiling %q: %v", source, err)
	}
	if len(program.Params) > 0 {
		test.Fatalf("%q reads %v from outside", source, program.Params)
	}
	return program.Call(&starlark.Thread{}, nil)
}

// shown evaluates an expression and returns what a field prints of it.
func shown(test *testing.T, source string, modules ...Module) string {
	test.Helper()
	value, err := evaluated(test, source, modules...)
	if err != nil {
		test.Fatalf("%s: %v", source, err)
	}
	return expr.Str(value)
}

// refused evaluates an expression that fails, and returns the message
// without the place that the compiler put before it.
func refused(test *testing.T, source string, modules ...Module) string {
	test.Helper()
	value, err := evaluated(test, source, modules...)
	if err == nil {
		test.Fatalf("%s = %s, want an error", source, value)
	}
	return strings.TrimPrefix(err.Error(), "test: ")
}

// module makes a module `m`.
func module(members map[string]any) Module {
	return Module{Name: "m", Members: members}
}

// errUnit is the error of convert for a unit it does not know.
var errUnit = errors.New("no such unit")

// convert returns an exact weight in kilograms in another unit.
func convert(amount decimal.Decimal, unit string) (decimal.Decimal, error) {
	factors := map[string]decimal.Decimal{
		"lb": decimal.RequireFromString("2.20462262"),
		"g":  decimal.NewFromInt(1000),
	}
	factor, ok := factors[unit]
	if !ok {
		return decimal.Decimal{}, fmt.Errorf("%w: %q", errUnit, unit)
	}
	return amount.Mul(factor), nil
}

// units is a module with functions and constants.
var units = Module{Name: "units", Members: map[string]any{
	"convert": convert,
	"twice":   func(number int) int { return number * 2 },
	"now":     func() int { return 1 },
	"DEFAULT": "lb",
	"KINDS":   []string{"mass", "length"},
}}

func TestAModuleAndItsMembersAnswerAsABuiltinsDo(test *testing.T) {
	cases := []struct{ source, want string }{
		{`type(units)`, "module"},
		{`type(units.convert)`, "builtin_function_or_method"},
		{`str(units.convert)`, "<built-in function convert>"},
		{`repr(units.convert)`, "<built-in function convert>"},
		{`str(dir(units))`, `["DEFAULT", "KINDS", "convert", "now", "twice"]`},
		{`str(units.KINDS)`, `["mass", "length"]`},
		{`type(units.KINDS)`, "list"},
		{`hasattr(units, 'convert')`, "True"},
		{`hasattr(units, 'missing')`, "False"},
		{`getattr(units, 'missing', 0)`, "0"},
		{`units.convert(decimal('1.5'), units.DEFAULT)`, "3.306933930"},
		{`(lambda ww: units.convert(ww, 'g'))(2)`, "2000"},
		{`units.twice(units.twice(1))`, "4"},
		{`max([1, 3, 2], key=units.twice)`, "3"},
	}
	for _, tt := range cases {
		if got := shown(test, tt.source, units); got != tt.want {
			test.Errorf("%s = %s, want %s", tt.source, got, tt.want)
		}
	}
}

func TestWhatACallCannotDoIsSaid(test *testing.T) {
	cases := []struct{ source, want string }{
		{`units.missing`, "units has no member 'missing'"},
		{`units.convert(1, 'lb', 2)`,
			"function convert accepts 2 positional arguments (3 given)"},
		{`units.twice(1, 2)`,
			"function twice accepts 1 positional argument (2 given)"},
		{`units.now(1)`, "function now accepts no arguments (1 given)"},
		{`units.convert(1)`, "function convert missing 1 argument"},
		{`units.convert()`, "function convert missing 2 arguments"},
		{`units.convert(1, unit='lb')`,
			`function convert got an unexpected keyword argument "unit": ` +
				"it takes its arguments by position"},
		{`units.convert('1', 'lb')`,
			"units.convert: argument 1: want decimal.Decimal, got string"},
		{`units.convert(1.5, 'lb')`,
			"units.convert: argument 1: want decimal.Decimal, got float"},
		{`units.convert(1, None)`,
			"units.convert: argument 2: want string, got NoneType"},
		{`units.twice(1 << 70)`,
			"units.twice: argument 1: 1180591620717411303424 does not fit int"},
		{`units.convert(1, 'oz')`, `units.convert: no such unit: "oz"`},
	}
	for _, tt := range cases {
		if got := refused(test, tt.source, units); got != tt.want {
			test.Errorf("%s\n got %s\nwant %s", tt.source, got, tt.want)
		}
	}
}

// A program finds its own error in what a build returns.
func TestAFunctionsErrorIsWrapped(test *testing.T) {
	_, err := evaluated(test, `units.convert(1, 'oz')`, units)
	if !errors.Is(err, errUnit) {
		test.Errorf("errors.Is does not find the function's error in %v", err)
	}
}

func TestAPanicInAFunctionIsAnError(test *testing.T) {
	broken := module(map[string]any{
		"index": func(items []int) int { return items[5] },
		"builtin": starlark.NewBuiltin("x", func(
			*starlark.Thread, *starlark.Builtin,
			starlark.Tuple, []starlark.Tuple,
		) (starlark.Value, error) {
			panic("stopped")
		}),
	})
	got := refused(test, `m.index([1])`, broken)
	if !strings.HasPrefix(got, "m.index: panic: ") ||
		!strings.Contains(got, "index out of range") {
		test.Errorf("m.index: %s", got)
	}
	got = refused(test, `m.builtin()`, broken)
	if got != "m.builtin: panic: stopped" {
		test.Errorf("m.builtin: %s", got)
	}
}

// size is a struct that a function takes and returns.
type size struct {
	Width  float64 `sr:"width"`
	Height *int    `sr:"height"`
	Unit   string
	hidden int
}

// kind is a string type of the program's own.
type kind string

func TestAnArgumentIsConvertedToTheDeclaredType(test *testing.T) {
	describe := func(value any) string {
		return fmt.Sprintf("%T %v", value, value)
	}
	takes := module(map[string]any{
		"any":     describe,
		"decimal": func(value decimal.Decimal) string { return describe(value) },
		"float":   func(value float32) string { return describe(value) },
		"uint8":   func(value uint8) string { return describe(value) },
		"big":     func(value *big.Int) string { return describe(value) },
		"kind":    func(value kind) string { return describe(value) },
		"bool":    func(value bool) string { return describe(value) },
		"bytes":   func(value []byte) string { return describe(value) },
		"ints":    func(value []int) string { return describe(value) },
		"kinds":   func(value map[kind]int) string { return describe(value) },
		"span":    func(value time.Duration) string { return describe(value) },
		"day": func(value time.Time) string {
			return value.Format(time.DateOnly)
		},
		"optional": func(value *string) bool { return value == nil },
		"value":    func(value starlark.Value) string { return value.Type() },
		"list":     func(value *starlark.List) int { return value.Len() },
		"size": func(value size) string {
			tall := "none"
			if value.Height != nil {
				tall = fmt.Sprint(*value.Height)
			}
			return fmt.Sprint(value.Width, " ", tall, " ", value.Unit, value.hidden)
		},
		"sum": func(first int, rest ...int) int {
			for _, num := range rest {
				first += num
			}
			return first
		},
	})
	cases := []struct{ source, want string }{
		{`m.any(None)`, "<nil> <nil>"},
		{`m.any(True)`, "bool true"},
		{`m.any('text')`, "string text"},
		{`m.any(7)`, "int64 7"},
		{`m.any(1 << 70)`, "*big.Int 1180591620717411303424"},
		{`m.any(2.5)`, "float64 2.5"},
		{`m.any(b'ab')`, "[]uint8 [97 98]"},
		{`m.any(decimal('1.5'))`, "decimal.Decimal 1.5"},
		{`m.any(time.parse_duration('90s'))`, "time.Duration 1m30s"},
		{`m.any([1, (2, 'x')])`, "[]interface {} [1 [2 x]]"},
		{`m.any({'b': 1, 'a': [2]})`, "map[string]interface {} map[a:[2] b:1]"},
		{`m.any({1: 2})`, "*starlark.Dict {1: 2}"},
		{`m.any(math).split(' ')[0]`, "*starlarkstruct.Module"},
		{`m.decimal(3)`, "decimal.Decimal 3"},
		{`m.float(3)`, "float32 3"},
		{`m.float(0.5)`, "float32 0.5"},
		{`m.uint8(255)`, "uint8 255"},
		{`m.big(5)`, "*big.Int 5"},
		{`m.big(None)`, "*big.Int <nil>"},
		{`m.kind('mass')`, "host.kind mass"},
		{`m.bool(1 > 2)`, "bool false"},
		{`m.bytes(b'ab')`, "[]uint8 [97 98]"},
		{`m.bytes([1, 2])`, "[]uint8 [1 2]"},
		{`m.ints([1, 2])`, "[]int [1 2]"},
		{`m.ints((1, 2))`, "[]int [1 2]"},
		{`m.ints(set([1, 2]))`, "[]int [1 2]"},
		{`m.kinds({'mass': 1})`, "map[host.kind]int map[mass:1]"},
		{`m.span(time.parse_duration('2h'))`, "time.Duration 2h0m0s"},
		{`m.day(time.time(year=2026, month=1, day=2))`, "2026-01-02"},
		{`m.optional(None)`, "True"},
		{`m.optional('')`, "False"},
		{`m.value(set([1]))`, "set"},
		{`m.value(None)`, "NoneType"},
		{`m.value(lambda: 1)`, "function"},
		{`m.list([1, 2])`, "2"},
		{`m.size({'width': 2, 'height': 3, 'Unit': 'mm', 'more': 1})`, "2 3 mm0"},
		{`m.size({'width': 2.5, 'height': None})`, "2.5 none 0"},
		{`m.sum(1)`, "1"},
		{`m.sum(1, 2, 3)`, "6"},
	}
	for _, tt := range cases {
		if got := shown(test, tt.source, takes); got != tt.want {
			test.Errorf("%s = %s, want %s", tt.source, got, tt.want)
		}
	}

	bad := []struct{ source, want string }{
		{`m.uint8(256)`, "m.uint8: argument 1: 256 does not fit uint8"},
		{`m.uint8(-1)`, "m.uint8: argument 1: -1 does not fit uint8"},
		{`m.float(1 << 500)`, "does not fit float32"},
		{`m.float(1e300)`, "m.float: argument 1: 1e+300 does not fit float32"},
		{`m.float((1 << 500) * (1 << 500) * (1 << 500))`, "does not fit float32"},
		{`m.bool(1)`, "m.bool: argument 1: want bool, got int"},
		{`m.ints([1, 'x'])`, "m.ints: argument 1: element 1: want int, got string"},
		{`m.ints('12')`, "m.ints: argument 1: want []int, got string"},
		{`m.kinds({'mass': 'x'})`, "m.kinds: argument 1: mass: want int, got string"},
		{`m.kinds({1: 1})`, "m.kinds: argument 1: want map[host.kind]int, got dict"},
		{`m.size({'width': 'x'})`,
			"m.size: argument 1: width: want float64, got string"},
		{`m.size(1)`, "m.size: argument 1: want host.size, got int"},
		{`m.day('2026-01-02')`, "m.day: argument 1: want time.Time, got string"},
		{`m.span(5)`, "m.span: argument 1: want time.Duration, got int"},
		{`m.list((1, 2))`, "m.list: argument 1: want *starlark.List, got tuple"},
		{`m.sum(1, 'x')`, "m.sum: argument 2: want int, got string"},
		{`m.sum()`, "function sum missing 1 argument"},
	}
	for _, tt := range bad {
		if got := refused(test, tt.source, takes); !strings.HasSuffix(got, tt.want) {
			test.Errorf("%s\n got %s\nwant %s", tt.source, got, tt.want)
		}
	}
}

// A list that holds itself must not end the program.
func TestAnArgumentThatHoldsItselfIsRefused(test *testing.T) {
	items := starlark.NewList(nil)
	if err := items.Append(items); err != nil {
		test.Fatal(err)
	}
	if _, err := data.ToGo(items); err == nil {
		test.Error("ToGo took a list that holds itself")
	}
	pairs := starlark.NewDict(1)
	if err := pairs.SetKey(starlark.String("self"), pairs); err != nil {
		test.Fatal(err)
	}
	if _, err := data.ToGo(pairs); err == nil {
		test.Error("ToGo took a dict that holds itself")
	}
}

// point is a program's value with fields.
type point struct{ Left, Top int }

func TestAResultBecomesAValueOfTheLanguage(test *testing.T) {
	stamp := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	cases := []struct {
		returned   any
		kind, text string
	}{
		{decimal.RequireFromString("1.50"), "decimal", "1.50"},
		{stamp, "time.time", "2026-01-02 03:04:05 +0000 UTC"},
		{point{1, 2}, "record", ""},
		{&point{1, 2}, "record", ""},
		{[]int{1, 2}, "list", "[1, 2]"},
		{[2]string{"a", "b"}, "list", `["a", "b"]`},
		{map[string]int{"a": 1}, "record", ""},
		{"text", "string", "text"},
		{kind("mass"), "string", "mass"},
		{nil, "NoneType", "None"},
		{(*point)(nil), "NoneType", "None"},
		{(*starlark.List)(nil), "NoneType", "None"},
		{2.5, "float", "2.5"},
		{uint16(7), "int", "7"},
		{[]byte("raw"), "bytes", ""},
		{90 * time.Second, "time.duration", "1m30s"},
		{startime.Time(stamp), "time.time", "2026-01-02 03:04:05 +0000 UTC"},
		{starlark.NewSet(0), "set", "set([])"},
	}
	for _, tt := range cases {
		gives := module(map[string]any{"give": func() any { return tt.returned }})
		if got := shown(test, `type(m.give())`, gives); got != tt.kind {
			test.Errorf("%T became %s, want %s", tt.returned, got, tt.kind)
		}
		if tt.text == "" {
			continue
		}
		if got := shown(test, `str(m.give())`, gives); got != tt.text {
			test.Errorf("%T prints %s, want %s", tt.returned, got, tt.text)
		}
	}
	gives := module(map[string]any{
		"exact": func() decimal.Decimal { return decimal.RequireFromString("0.10") },
		"point": func() point { return point{1, 2} },
	})
	if got := shown(test, `str(m.exact() + m.exact())`, gives); got != "0.20" {
		test.Errorf("the sum = %s, want 0.20", got)
	}
	if got := shown(test, `m.point().Left + m.point().Top`, gives); got != "3" {
		test.Errorf("the fields' sum = %s, want 3", got)
	}
}

func TestAResultWithNoCounterpartNamesTheFunction(test *testing.T) {
	cases := []struct {
		returned any
		want     string
	}{
		{func() {}, "result of m.give: want a value a record can hold, got func()"},
		{make(chan int),
			"result of m.give: want a value a record can hold, got chan int"},
		{[]any{1, func() {}},
			"result of m.give: want a value a record can hold, got func()"},
		{map[int]string{1: "a"}, "result of m.give: a name in map[int]string " +
			"is not a string, and a record's names are strings"},
	}
	for _, tt := range cases {
		gives := module(map[string]any{"give": func() any { return tt.returned }})
		if got := refused(test, `m.give()`, gives); got != tt.want {
			test.Errorf("%T\n got %s\nwant %s", tt.returned, got, tt.want)
		}
	}
}

func TestAValueTheTemplatePassedComesBackAsItWas(test *testing.T) {
	same := module(map[string]any{
		"same":  func(value starlark.Value) starlark.Value { return value },
		"plain": func(value any) any { return value },
		"KINDS": []string{"mass", "length"},
	})
	cases := []struct{ source, want string }{
		{`m.same(math) == math`, "True"},
		{`m.plain(math) == math`, "True"},
		{`m.same([len])[0]('abc')`, "3"},
		{`m.plain([len])[0]('abc')`, "3"},
		{`m.same('ab'.upper)()`, "AB"},
		{`m.same(lambda: 4)()`, "4"},
		{`m.plain(lambda: 4)()`, "4"},
		{`type(m.same(set([1])))`, "set"},
		{`type(list(m.same(set([(1, 2)])))[0])`, "tuple"},
		{`m.same(m) == m`, "True"},
		{`m.same(m.KINDS) == m.KINDS`, "True"},
		{`m.plain(b'raw') == b'raw'`, "True"},
	}
	for _, tt := range cases {
		if got := shown(test, tt.source, same); got != tt.want {
			test.Errorf("%s = %s, want %s", tt.source, got, tt.want)
		}
	}
}

// A builtin of go.starlark.net reads its own arguments, by name as well,
// and has the thread that calling a lambda takes.
func TestAStarlarkBuiltinIsAFunctionToo(test *testing.T) {
	apply := func(
		thread *starlark.Thread,
		builtin *starlark.Builtin,
		args starlark.Tuple,
		kwargs []starlark.Tuple,
	) (starlark.Value, error) {
		var function starlark.Callable
		var value starlark.Value
		if err := starlark.UnpackArgs(builtin.Name(), args, kwargs,
			"function", &function, "to", &value); err != nil {
			return nil, err
		}
		return starlark.Call(thread, function, starlark.Tuple{value}, nil)
	}
	stamp := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	given := module(map[string]any{
		"apply": starlark.NewBuiltin("another name", apply),
		"when": starlark.NewBuiltin("when", func(
			*starlark.Thread, *starlark.Builtin,
			starlark.Tuple, []starlark.Tuple,
		) (starlark.Value, error) {
			return starlark.NewList([]starlark.Value{startime.Time(stamp)}), nil
		}),
	})
	cases := []struct{ source, want string }{
		{`m.apply(lambda num: num + 1, to=2)`, "3"},
		{`m.apply(to=2, function=lambda num: m.apply(str, num))`, "2"},
		{`str(m.apply)`, "<built-in function apply>"},
		// The engine's time has %d. The library's does not.
		{`m.when()[0].format('%d.%m')`, "02.01"},
	}
	for _, tt := range cases {
		if got := shown(test, tt.source, given); got != tt.want {
			test.Errorf("%s = %s, want %s", tt.source, got, tt.want)
		}
	}
	got := refused(test, `m.apply(lambda num: fail('stopped'), 1)`, given)
	if !strings.HasSuffix(got, "stopped") {
		test.Errorf("the lambda's error = %s", got)
	}
}

func TestWhatALoadRefusesOfAModule(test *testing.T) {
	const badName = "a module's name is an identifier and not a keyword"
	const badMember = "a member's name is an identifier and not a keyword"
	const known = "every expression has that name already"
	var none func() int
	member := func(name string, value any) []Module {
		return []Module{{Name: "units", Members: map[string]any{name: value}}}
	}
	cases := []struct {
		modules []Module
		want    string
	}{
		{[]Module{{Name: "1x"}}, `module "1x": ` + badName},
		{[]Module{{Name: ""}}, `module "": ` + badName},
		{[]Module{{Name: "class"}}, `module "class": ` + badName},
		{[]Module{{Name: "assert"}}, `module "assert": ` + badName},
		{[]Module{{Name: "a.b"}}, `module "a.b": ` + badName},
		{[]Module{{Name: " units"}}, `module " units": ` + badName},
		{[]Module{{Name: "_units"}},
			`module "_units": a module's name may not begin with '_'`},
		{[]Module{{Name: "math"}}, `module "math": ` + known},
		{[]Module{{Name: "len"}}, `module "len": ` + known},
		{[]Module{{Name: "None"}}, `module "None": ` + known},
		{[]Module{{Name: "PAGE_NUMBER"}}, `module "PAGE_NUMBER": ` + known},
		{[]Module{{Name: "FINAL"}}, `module "FINAL": ` + known},
		{[]Module{{Name: "units"}, {Name: "units"}},
			`module "units" is given twice`},
		{member("1x", 1), `module "units": member "1x": ` + badMember},
		{member("if", 1), `module "units": member "if": ` + badMember},
		{member("BAD", make(chan int)), `module "units": member "BAD": ` +
			"want a value a record can hold, got chan int"},
		{member("fn", none), `module "units": member "fn": the function is nil`},
		{member("fn", func() {}), `module "units": member "fn": func(): ` +
			"a function returns a value, or a value and an error"},
		{member("fn", func() error { return nil }),
			`module "units": member "fn": func() error: ` +
				"a function returns a value, or a value and an error"},
		{member("fn", func() (int, int) { return 1, 2 }),
			`module "units": member "fn": func() (int, int): ` +
				"a function returns a value, or a value and an error"},
		{member("fn", func(chan int) int { return 1 }),
			`module "units": member "fn": func(chan int) int: ` +
				"an expression has no value of type chan int"},
		{member("fn", func(...error) int { return 1 }),
			`module "units": member "fn": func(...error) int: ` +
				"an expression has no value of type error"},
	}
	for _, tt := range cases {
		_, err := Runtime(tt.modules)
		if err == nil {
			test.Errorf("no error, want %s", tt.want)
			continue
		}
		if err.Error() != tt.want {
			test.Errorf("\n got %s\nwant %s", err, tt.want)
		}
	}
}

func TestALoadWithNoModulesAddsNothing(test *testing.T) {
	runtime, err := Runtime(nil)
	if runtime != nil || err != nil {
		test.Errorf("Runtime(nil) = %v, %v", runtime, err)
	}
}

// What ToGo makes of a value, FromGo makes the value of again.
func TestToGoAndFromGoAreInverse(test *testing.T) {
	for _, source := range []string{
		`None`, `True`, `'text'`, `7`, `1 << 70`, `2.5`, `b'raw'`,
		`decimal('1.50')`, `[1, [2, 'x']]`, `time.parse_duration('90s')`,
		`time.time(year=2026, month=1, day=2)`,
	} {
		value, err := evaluated(test, source)
		if err != nil {
			test.Fatal(err)
		}
		plain, err := data.ToGo(value)
		if err != nil {
			test.Fatalf("%s: %v", source, err)
		}
		back, err := data.FromGo(plain)
		if err != nil {
			test.Fatalf("%s: %v", source, err)
		}
		if back.String() != value.String() || back.Type() != value.Type() {
			test.Errorf("%s came back as %s", source, back)
		}
	}
}

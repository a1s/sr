package expr

import (
	"fmt"
	"strings"
	"testing"
	gotime "time"

	startime "go.starlark.net/lib/time"
	"go.starlark.net/starlark"
)

func eval(test *testing.T, src string, vals map[string]starlark.Value) starlark.Value {
	test.Helper()
	prog, err := Compile("test", src)
	if err != nil {
		test.Fatalf("Compile(%q): %v", src, err)
	}
	args := make([]starlark.Value, len(prog.Params))
	for index, param := range prog.Params {
		value, ok := vals[param]
		if !ok {
			test.Fatalf("expression %q needs %q, which the test did not supply",
				src, param)
		}
		args[index] = value
	}
	got, err := prog.Call(&starlark.Thread{}, args)
	if err != nil {
		test.Fatalf("eval(%q): %v", src, err)
	}
	return got
}

func evalStr(test *testing.T, src string, vals map[string]starlark.Value) string {
	test.Helper()
	return Str(eval(test, src, vals))
}

func TestCompileFindsFreeNames(test *testing.T) {
	prog, err := Compile("test", "amount * qty + math.floor(rate)")
	if err != nil {
		test.Fatal(err)
	}
	want := []string{"amount", "qty", "rate"}
	if strings.Join(prog.Params, ",") != strings.Join(want, ",") {
		test.Errorf("Params = %v, want %v", prog.Params, want)
	}
}

// A comprehension's loop variable is bound by the comprehension, not free,
// so it must not become a parameter. invoices.kdl writes exactly this.
func TestCompileIgnoresComprehensionVariables(test *testing.T) {
	prog, err := Compile("test", "', '.join([format('#%05d', n) for n in invoice_nos])")
	if err != nil {
		test.Fatal(err)
	}
	if len(prog.Params) != 1 || prog.Params[0] != "invoice_nos" {
		test.Fatalf("Params = %v, want [invoice_nos]", prog.Params)
	}
	got := evalStr(test, prog.Source, map[string]starlark.Value{
		"invoice_nos": starlark.NewList(
			[]starlark.Value{starlark.MakeInt(7), starlark.MakeInt(42)}),
	})
	if got != "#00007, #00042" {
		test.Errorf("got %q", got)
	}
}

func TestCompileRejectsPrint(test *testing.T) {
	if _, err := Compile("test", "print('x')"); err == nil {
		test.Error("want an error for print")
	}
}

// A compile error says what is wrong and where, as a character offset
// into the expression: the caller names the file, the node, and the
// property, and the offset is the one thing it does not know.
func TestCompileErrors(test *testing.T) {
	cases := []struct {
		name, source, want string
	}{
		{"form feed", "1 +\f 2", `unexpected input character '\f' at offset 3`},
		{"second line", "(1 +\n  \f 2)", `unexpected input character '\f' at offset 7`},
		{"after CR LF", "(1 +\r\n  \f 2)", `unexpected input character '\f' at offset 8`},
		{"after a wide character", "'Š' +\f 2", `unexpected input character '\f' at offset 5`},
		{"blocked name", "1 + print('x')", "print is not available: " +
			"a template has nowhere to print to at offset 4"},
		{"f-string", "f'{1}'", noFStrings + " at offset 0"},
		{"raw f-string", "x + Rf'{x}'", noFStrings + " at offset 4"},
		{"adjacent literals", "'A' 'B'", adjacentLiterals + " at offset 4"},
		{"adjacent across a line join", "('A' \\\n b'B')", adjacentLiterals + " at offset 8"},
		{"adjacent across a comment", "('A' # note\n 'B')", adjacentLiterals + " at offset 13"},
		// A literal's text and a comment are skipped, not read.
		{"quoted f-string", "'f\\'x\\'' 1", "got int literal after expression, want EOF"},
		{"commented f-string", "1 2 # f'x'", "got int literal after expression, want EOF"},
		// The parser's own error stands where it comes first.
		{"form feed first", "1 +\f 'A' 'B'", `unexpected input character '\f' at offset 3`},
		// A lambda takes plain parameters and their defaults, and nothing else.
		{"star args", "lambda *rest: rest", starredParameter + " at offset 0"},
		{"star star kwargs", "(lambda one, **named: named)", starredParameter + " at offset 1"},
		{"in a call", "sorted([1], key=lambda *k: k)", starredParameter + " at offset 16"},
		{"bare star", "(lambda one, *, two: one + two)", bareStar + " at offset 1"},
		// A starred parameter is named first, wherever it stands.
		{"bare star, then starred", "lambda *, two, **named: two", starredParameter + " at offset 0"},
		{"debug", "(lambda one, __debug__: one)",
			"a parameter may not be named __debug__ at offset 13"},
		{"repeated", "(lambda total, total: total)", "duplicate parameter: total at offset 15"},
		// A lambda's own parameters are judged before what is inside it.
		{"repeated before inner", "lambda one, one: lambda *rest: rest",
			"duplicate parameter: one at offset 12"},
		{"repeated debug", "lambda __debug__, __debug__: 1",
			"duplicate parameter: __debug__ at offset 18"},
		{"print in a default", "lambda value=print: value", "print is not available: " +
			"a template has nowhere to print to at offset 13"},
	}
	for _, testCase := range cases {
		test.Run(testCase.name, func(test *testing.T) {
			_, err := Compile("test", testCase.source)
			if err == nil {
				test.Fatalf("%q compiled", testCase.source)
			}
			if !strings.Contains(err.Error(), testCase.want) {
				test.Errorf("%q: %v; want %q", testCase.source, err, testCase.want)
			}
		})
	}
}

// A lambda takes plain parameters and their defaults.
// See doc/expressions.md#functions.
func TestLambdaCompiles(test *testing.T) {
	cases := map[string]string{
		"', '.join(sorted(['b', 'a'], key=lambda word: word))": "a, b",
		"str((lambda net, rate=0.21: net * (1 + rate))(100))":  "121.0",
		"str((lambda: 1)())": "1",
		// A local name may be one the dialect holds back from outside.
		"str((lambda print: print + 1)(1))": "2",
		"str([print for print in [3]])":     "[3]",
	}
	for source, want := range cases {
		if got := evalStr(test, source, nil); got != want {
			test.Errorf("%s = %q, want %q", source, got, want)
		}
	}
}

func TestNoClock(test *testing.T) {
	if _, ok := timeModule.Members["now"]; ok {
		test.Fatal("the time module must not offer now")
	}
	prog, err := Compile("test", "time.now()")
	if err != nil {
		test.Fatal(err)
	}
	if _, err := prog.Call(&starlark.Thread{}, nil); err == nil {
		test.Error("time.now must not be callable")
	}
	// The rest of the module is present.
	got := evalStr(test, `time.time(year=2005, month=5, day=24).format("%d.%m.%Y")`, nil)
	if got != "24.05.2005" {
		test.Errorf("time.format = %q", got)
	}
}

func TestSetsAreEnabled(test *testing.T) {
	got := eval(test, "len(set([1, 2, 2, 3]))", nil)
	if got.String() != "3" {
		test.Errorf("got %v, want 3", got)
	}
}

func TestFinalNames(test *testing.T) {
	prog, err := Compile("test", "'Page %d of %d' % (PAGE_NUMBER, FINAL.PAGE_NUMBER)")
	if err != nil {
		test.Fatal(err)
	}
	if !prog.UsesFinal {
		test.Error("UsesFinal = false")
	}
	if len(prog.FinalNames) != 1 || prog.FinalNames[0] != "PAGE_NUMBER" {
		test.Errorf("FinalNames = %v", prog.FinalNames)
	}
	// PAGE_NUMBER is read where the element sits and FINAL is a separate name,
	// so both are parameters.
	if strings.Join(prog.Params, ",") != "FINAL,PAGE_NUMBER" {
		test.Errorf("Params = %v", prog.Params)
	}
}

// A local name called FINAL is not the predefined one, so what is read
// off it is not read through FINAL.
func TestFinalNamesSkipLocalNames(test *testing.T) {
	cases := []struct {
		source string
		uses   bool
		names  string
	}{
		{"(lambda FINAL: FINAL.amount)(THIS)", false, ""},
		{"[FINAL.amount for FINAL in rows]", false, ""},
		{"FINAL.total + (lambda FINAL: FINAL.amount)(THIS)", true, "total"},
		// A default is read where the lambda is written.
		{"(lambda value=FINAL.total: value)()", true, "total"},
	}
	for _, testCase := range cases {
		prog, err := Compile("test", testCase.source)
		if err != nil {
			test.Fatal(err)
		}
		names := strings.Join(prog.FinalNames, ",")
		if prog.UsesFinal != testCase.uses || names != testCase.names {
			test.Errorf("%s: UsesFinal = %v, FinalNames = %q; want %v, %q",
				testCase.source, prog.UsesFinal, names, testCase.uses, testCase.names)
		}
	}
}

func TestUsesPosition(test *testing.T) {
	prog, err := Compile("test", "VERTICAL_SPACE > 100")
	if err != nil {
		test.Fatal(err)
	}
	if !prog.UsesPosition {
		test.Error("UsesPosition = false")
	}
	prog, err = Compile("test", "amount")
	if err != nil {
		test.Fatal(err)
	}
	if prog.UsesPosition {
		test.Error("UsesPosition = true for an expression that does not read position")
	}
}

func TestDecimalArithmeticIsExact(test *testing.T) {
	want := func(text string) starlark.Value {
		dec, err := ParseDecimal(text)
		if err != nil {
			test.Fatal(err)
		}
		return dec
	}
	env := map[string]starlark.Value{
		"a": want("1.50"), "b": want("2.25"), "n": starlark.MakeInt(3),
	}
	cases := []struct{ src, want string }{
		{"a + b", "3.75"},   // two 2-place values give 2 places
		{"a * b", "3.3750"}, // multiplying them gives 4
		{"a - b", "-0.75"},
		{"a * n", "4.50"},     // decimal times int stays exact
		{"a / b", "0.666667"}, // quantized to 6, half away from zero
		{"str(a + b)", "3.75"},
		{"float(a) + 0.5", "2.0"},
		{"int(b)", "2"},
		{"quantize(a / b, 2)", "0.67"},
		{"decimal('19.99') + decimal('0.01')", "20.00"},
	}
	for _, testCase := range cases {
		if got := evalStr(test, testCase.src, env); got != testCase.want {
			test.Errorf("%s = %q, want %q", testCase.src, got, testCase.want)
		}
	}
}

func TestDecimalRejectsFloatMixing(test *testing.T) {
	dec, _ := ParseDecimal("1.50")
	prog, err := Compile("test", "a + f")
	if err != nil {
		test.Fatal(err)
	}
	_, err = prog.Call(&starlark.Thread{}, []starlark.Value{dec, starlark.Float(0.5)})
	if err == nil || !strings.Contains(err.Error(), "cannot mix decimal and float") {
		test.Errorf("want a mixing error, got %v", err)
	}
}

func TestDecimalComparison(test *testing.T) {
	left, _ := ParseDecimal("1.50")
	other, _ := ParseDecimal("1.500")
	env := map[string]starlark.Value{"a": left, "b": other}
	if evalStr(test, "a == b", env) != "True" {
		test.Error("1.50 == 1.500 must be true: scale is not identity")
	}
	if evalStr(test, "a < b", env) != "False" {
		test.Error("1.50 < 1.500 must be false")
	}
}

func TestFormatSpecTable(test *testing.T) {
	dec, _ := ParseDecimal("19.995")
	neg, _ := ParseDecimal("-4.5")
	cases := []struct {
		spec string
		args []starlark.Value
		want string
	}{
		{"%s", []starlark.Value{starlark.String("hi")}, "hi"},
		{"%q", []starlark.Value{starlark.String("hi")}, `"hi"`},
		{"%3d.", []starlark.Value{starlark.MakeInt(7)}, "  7."},
		{"%-5d|", []starlark.Value{starlark.MakeInt(7)}, "7    |"},
		{"%05d", []starlark.Value{starlark.MakeInt(42)}, "00042"},
		{"#%05d", []starlark.Value{starlark.MakeInt(42)}, "#00042"},
		{"%+d", []starlark.Value{starlark.MakeInt(42)}, "+42"},
		{"%x", []starlark.Value{starlark.MakeInt(255)}, "ff"},
		{"%X", []starlark.Value{starlark.MakeInt(255)}, "FF"},
		{"%o", []starlark.Value{starlark.MakeInt(8)}, "10"},
		{"%b", []starlark.Value{starlark.MakeInt(5)}, "101"},
		{"%c", []starlark.Value{starlark.MakeInt(65)}, "A"},
		{"%i", []starlark.Value{starlark.MakeInt(42)}, "42"},
		{"%%", nil, "%"},
		{"%.2f", []starlark.Value{starlark.Float(3.14159)}, "3.14"},
		{"%e", []starlark.Value{starlark.Float(1234.5)}, "1.234500e+03"},
		{"%.3g", []starlark.Value{starlark.Float(1234.5)}, "1.23e+03"},
		// A decimal formats exactly, rounding half away from zero.
		{"%.2f", []starlark.Value{dec}, "20.00"},
		{"%.2f", []starlark.Value{neg}, "-4.50"},
		{"%8.2f|", []starlark.Value{dec}, "   20.00|"},
		{"%-8.2f|", []starlark.Value{dec}, "20.00   |"},
		{"%08.2f", []starlark.Value{dec}, "00020.00"},
		{"%08.2f", []starlark.Value{neg}, "-0004.50"},
		{"%+.2f", []starlark.Value{dec}, "+20.00"},
		{"%d", []starlark.Value{dec}, "20"},
		// Several conversions, spread from a tuple.
		{"Total for %s, %s: %.2f", []starlark.Value{
			starlark.String("SMITH"), starlark.String("MARY"), dec,
		}, "Total for SMITH, MARY: 20.00"},
	}
	for _, testCase := range cases {
		got, err := Format(testCase.spec, testCase.args)
		if err != nil {
			test.Errorf("Format(%q): %v", testCase.spec, err)
			continue
		}
		if got != testCase.want {
			test.Errorf("Format(%q) = %q, want %q", testCase.spec, got, testCase.want)
		}
	}
}

func TestFormatArgumentCountMustMatch(test *testing.T) {
	_, err := Format("%s %s", []starlark.Value{starlark.String("a")})
	if err == nil {
		test.Error("want an error for too few arguments")
	}
	_, err = Format("%s", []starlark.Value{starlark.String("a"), starlark.String("b")})
	if err == nil {
		test.Error("want an error for too many arguments")
	}
}

func TestFormatRejectsAPrecisionPastInt32(test *testing.T) {
	dec, _ := ParseDecimal("1.5")
	// Narrowed to an int32, the first would be %.2f and the second %.-1f.
	for _, spec := range []string{"%.4294967298f", "%.10000000000000000000f"} {
		if got, err := Format(spec, []starlark.Value{dec}); err == nil {
			test.Errorf("Format(%q) = %q, want an error", spec, got)
		}
	}
}

func TestFormatArgsSpreadsATuple(test *testing.T) {
	tup := starlark.Tuple{starlark.String("a"), starlark.MakeInt(1)}
	if got := FormatArgs(tup); len(got) != 2 {
		test.Errorf("a tuple must spread, got %d args", len(got))
	}
	if got := FormatArgs(starlark.String("a")); len(got) != 1 {
		test.Errorf("a scalar is one argument, got %d", len(got))
	}
}

func TestStrftime(test *testing.T) {
	when := NewTime(gotime.Date(2005, 5, 24, 22, 53, 30, 0, gotime.UTC))
	env := map[string]starlark.Value{"when": when}
	cases := []struct{ spec, want string }{
		{"%d.%m.%Y", "24.05.2005"},
		{"%Y-%m-%d %H:%M", "2005-05-24 22:53"},
		{"%y", "05"},
		{"%B %b", "May May"},
		{"%A %a", "Tuesday Tue"},
		{"%j", "144"},
		{"%I %p", "10 PM"},
		{"%S", "30"},
		{"%d: 100%%", "24: 100%"},
	}
	for _, testCase := range cases {
		source := fmt.Sprintf("strftime(when, %q)", testCase.spec)
		if got := evalStr(test, source, env); got != testCase.want {
			test.Errorf("%s = %q, want %q", source, got, testCase.want)
		}
		source = fmt.Sprintf("when.format(%q)", testCase.spec)
		if got := evalStr(test, source, env); got != testCase.want {
			test.Errorf("%s = %q, want %q", source, got, testCase.want)
		}
	}
}

func TestADateFormatNamesItsFields(test *testing.T) {
	when := NewTime(gotime.Date(2005, 5, 24, 0, 0, 0, 0, gotime.UTC))
	env := map[string]starlark.Value{"when": when}
	for _, source := range []string{
		`when.format("02.01.2006")`,
		`strftime(when, "02.01.2006")`,
		`time.parse_time("24.05.2005", "02.01.2006")`,
	} {
		prog, err := Compile("test", source)
		if err != nil {
			test.Fatal(err)
		}
		args := make([]starlark.Value, len(prog.Params))
		for index, param := range prog.Params {
			args[index] = env[param]
		}
		_, err = prog.Call(&starlark.Thread{}, args)
		want := "no directive in '02.01.2006'"
		if err == nil || !strings.Contains(err.Error(), want) {
			test.Errorf("%s: want a refusal, got %v", source, err)
		}
	}
}

func TestParseTime(test *testing.T) {
	cases := []struct{ source, want string }{
		{`time.parse_time("2005-05-24T22:53:30+03:00")`,
			"2005-05-24 22:53:30 +0300 +0300"},
		{`time.parse_time("24.05.2005", "%d.%m.%Y")`,
			"2005-05-24 00:00:00 +0000 UTC"},
		{`time.parse_time("24.05.2005", format="%d.%m.%Y")`,
			"2005-05-24 00:00:00 +0000 UTC"},
		{`time.parse_time("2005-05-24T22:53:30Z", None)`,
			"2005-05-24 22:53:30 +0000 UTC"},
		{`type(time.parse_time("24.05.2005", "%d.%m.%Y"))`, "time.time"},
		{`time.parse_time("24.05.2005", "%d.%m.%Y").format("%A")`, "Tuesday"},
		{`type(time.from_timestamp(0))`, "time.time"},
		// UTC, not the machine's own zone.
		{`time.from_timestamp(0).format("%Y-%m-%d %H:%M %Z")`,
			"1970-01-01 00:00 UTC"},
		{`str(time.from_timestamp(1, 500).unix_nano)`, "1000000500"},
		{`time.time(year=2005, month=5, day=24).format("%Y")`, "2005"},
	}
	for _, testCase := range cases {
		if got := evalStr(test, testCase.source, nil); got != testCase.want {
			test.Errorf("%s = %q, want %q",
				testCase.source, got, testCase.want)
		}
	}
}

func TestAnRFC3339OffsetIsFixedWhateverTheLocation(test *testing.T) {
	if _, err := gotime.LoadLocation("Europe/Riga"); err != nil {
		test.Skip("no time zone data:", err)
	}
	// Riga is +03:00 in May. The offset still has no zone name,
	// as s-reports reads it.
	source := `time.parse_time("2005-05-24T22:53:30+03:00",` +
		` location="Europe/Riga").format("%H:%M %Z")`
	if got := evalStr(test, source, nil); got != "22:53 +0300" {
		test.Errorf("%s = %q, want %q", source, got, "22:53 +0300")
	}
}

func TestALibraryTimeInAContainerIsTheEngines(test *testing.T) {
	when := gotime.Date(2005, 5, 24, 22, 0, 0, 0, gotime.UTC)
	library := startime.Time(when)
	dict := starlark.NewDict(1)
	if err := dict.SetKey(library, starlark.Tuple{library}); err != nil {
		test.Fatal(err)
	}
	set := starlark.NewSet(1)
	if err := set.Insert(library); err != nil {
		test.Fatal(err)
	}
	cyclic := starlark.NewList([]starlark.Value{library})
	if err := cyclic.Append(cyclic); err != nil {
		test.Fatal(err)
	}
	given := starlark.NewList([]starlark.Value{
		library, starlark.Tuple{library}, dict, set, cyclic,
	})
	env := map[string]starlark.Value{
		"dates": OwnTimes(given),
		"when":  NewTime(when),
	}
	// The library's Cmp panics on the engine's time, so each of these
	// would crash if a library time were left in the value.
	cases := []string{
		`dates[0] == when`,
		`dates[0] < when + time.hour`,
		`dates[1][0] == when`,
		`dates[2][when][0] == when`,
		`when in dates[3]`,
		`dates[4][0] == when`,
		`dates[4][1][1][0] == when`,
	}
	for _, source := range cases {
		if got := evalStr(test, "str("+source+")", env); got != "True" {
			test.Errorf("%s = %s, want True", source, got)
		}
	}
	if got := evalStr(test, `dates[0].format("%d.%m.%Y")`, env); got !=
		"24.05.2005" {
		test.Errorf("the time takes no date format: got %q", got)
	}
	plain := starlark.NewList([]starlark.Value{NewTime(when)})
	if OwnTimes(plain) != plain {
		test.Error("a list with no library time is copied")
	}
}

func TestATimeAndADurationAddUp(test *testing.T) {
	env := map[string]starlark.Value{
		"when":     NewTime(gotime.Date(2005, 5, 24, 22, 0, 0, 0, gotime.UTC)),
		"midnight": NewTime(gotime.Date(2005, 5, 24, 0, 0, 0, 0, gotime.UTC)),
	}
	// The same instant as `when`, made by time.time rather than given,
	// so that equal times are equal and hash alike.
	same := `time.time(year=2005, month=5, day=24, hour=22, location="UTC")`
	cases := []struct{ source, want string }{
		{`(when + time.hour).format("%H")`, "23"},
		{`(time.hour + when).format("%H")`, "23"},
		{`(when - time.hour).format("%H")`, "21"},
		{`str(when - midnight)`, "22h0m0s"},
		{`str(midnight - when)`, "-22h0m0s"},
		{`str(when > midnight)`, "True"},
		{`str(when == ` + same + `)`, "True"},
		{`str(len(dict([(when, 1), (` + same + `, 2)])))`, "1"},
		{`when.in_location("UTC").format("%H")`, "22"},
	}
	for _, testCase := range cases {
		if got := evalStr(test, testCase.source, env); got != testCase.want {
			test.Errorf("%s = %q, want %q",
				testCase.source, got, testCase.want)
		}
	}
}

func TestTruthValues(test *testing.T) {
	zeroTime := NewTime(gotime.Time{})
	epoch := NewTime(gotime.Unix(0, 0).UTC())
	zeroDec, _ := ParseDecimal("0.00")
	oneDec, _ := ParseDecimal("0.01")
	rec := NewRecord(nil, map[string]starlark.Value{})

	cases := []struct {
		name string
		v    starlark.Value
		want bool
	}{
		{"None", starlark.None, false},
		{"True", starlark.True, true},
		{"False", starlark.False, false},
		{"0", starlark.MakeInt(0), false},
		{"1", starlark.MakeInt(1), true},
		{"0.0", starlark.Float(0), false},
		{"decimal 0.00", zeroDec, false},
		{"decimal 0.01", oneDec, true},
		{"empty string", starlark.String(""), false},
		{"string", starlark.String("x"), true},
		{"empty list", starlark.NewList(nil), false},
		{"zero time", zeroTime, false},
		{"unix epoch", epoch, true},
		{"empty record", rec, true},
	}
	for _, testCase := range cases {
		if got := Truth(testCase.v); got != testCase.want {
			test.Errorf("Truth(%s) = %v, want %v",
				testCase.name, got, testCase.want)
		}
	}
}

func TestRecordAccess(test *testing.T) {
	inner := NewRecord([]string{"last_name"}, map[string]starlark.Value{
		"last_name": starlark.String("SMITH"),
	})
	rec := NewRecord([]string{"amount", "customer", "odd name"}, map[string]starlark.Value{
		"amount":   starlark.MakeInt(5),
		"customer": inner,
		"odd name": starlark.String("here"),
	})
	env := map[string]starlark.Value{"THIS": rec}
	if got := evalStr(test, "THIS.amount", env); got != "5" {
		test.Errorf("THIS.amount = %q", got)
	}
	if got := evalStr(test, "THIS.customer.last_name", env); got != "SMITH" {
		test.Errorf("nested attribute = %q", got)
	}
	if got := evalStr(test, `THIS["odd name"]`, env); got != "here" {
		test.Errorf("subscript = %q", got)
	}
}

func TestIsReserved(test *testing.T) {
	for _, name := range []string{
		"PAGE_NUMBER",
		"THIS",
		"FINAL",
		"math",
		"time",
		"format",
		"len",
		"round",
		"print",
	} {
		if !IsReserved(name) {
			test.Errorf("%q must be reserved", name)
		}
	}
	for _, name := range []string{"amount", "customer_amount", "region"} {
		if IsReserved(name) {
			test.Errorf("%q must not be reserved", name)
		}
	}
}

func TestArbitraryPrecisionIntegers(test *testing.T) {
	got := evalStr(test, "123456789012345678901234567890 + 1", nil)
	if got != "123456789012345678901234567891" {
		test.Errorf("got %q", got)
	}
}

func BenchmarkEvaluate(bench *testing.B) {
	prog, err := Compile("bench", "amount * qty + math.floor(rate)")
	if err != nil {
		bench.Fatal(err)
	}
	thread := &starlark.Thread{}
	args := []starlark.Value{starlark.MakeInt(3), starlark.MakeInt(4), starlark.Float(1.5)}
	bench.ReportAllocs()
	for bench.Loop() {
		if _, err := prog.Call(thread, args); err != nil {
			bench.Fatal(err)
		}
	}
}

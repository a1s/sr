package vars

import (
	"math"
	"testing"

	"github.com/a1s/sr/internal/expr"
	"github.com/a1s/sr/internal/tmpl"
	"go.starlark.net/starlark"
)

func dec(test *testing.T, text string) starlark.Value {
	test.Helper()
	parsed, err := expr.ParseDecimal(text)
	if err != nil {
		test.Fatal(err)
	}
	return parsed
}

func fold(test *testing.T, acc *Accumulator, values ...starlark.Value) {
	test.Helper()
	for _, value := range values {
		if err := acc.Fold(value); err != nil {
			test.Fatal(err)
		}
	}
}

func TestEmptyAccumulators(test *testing.T) {
	cases := []struct {
		calc tmpl.CalcMode
		want string
	}{
		{tmpl.CalcCount, "0"},
		{tmpl.CalcFirst, "None"},
		{tmpl.CalcLast, "None"},
		{tmpl.CalcSum, "None"},
		{tmpl.CalcAvg, "None"},
		{tmpl.CalcMin, "None"},
		{tmpl.CalcMax, "None"},
		{tmpl.CalcStd, "None"},
		{tmpl.CalcVar, "None"},
		{tmpl.CalcList, "[]"},
		{tmpl.CalcSet, "set([])"},
		{tmpl.CalcChain, "[]"},
	}
	for _, testCase := range cases {
		test.Run(testCase.calc.String(), func(test *testing.T) {
			if got := New(testCase.calc).Value().String(); got != testCase.want {
				test.Errorf("got %q, want %q", got, testCase.want)
			}
		})
	}
}

func TestAllTwelveCalcModes(test *testing.T) {
	ints := []starlark.Value{
		starlark.MakeInt(3),
		starlark.MakeInt(1),
		starlark.MakeInt(4),
		starlark.MakeInt(1),
	}

	cases := []struct {
		calc   tmpl.CalcMode
		values []starlark.Value
		want   string
	}{
		{tmpl.CalcFirst, ints, "3"},
		{tmpl.CalcLast, ints, "1"},
		{tmpl.CalcCount, ints, "4"},
		{tmpl.CalcSum, ints, "9"},
		{tmpl.CalcMin, ints, "1"},
		{tmpl.CalcMax, ints, "4"},
		{tmpl.CalcList, ints, "[3, 1, 4, 1]"},
		// A set keeps distinct values in first-seen order.
		{tmpl.CalcSet, ints, "set([3, 1, 4])"},
		{tmpl.CalcChain, []starlark.Value{
			starlark.NewList([]starlark.Value{starlark.String("a"), starlark.String("b")}),
			starlark.NewList([]starlark.Value{starlark.String("c")}),
		}, `["a", "b", "c"]`},
	}
	for _, testCase := range cases {
		test.Run(testCase.calc.String(), func(test *testing.T) {
			acc := New(testCase.calc)
			fold(test, acc, testCase.values...)
			if got := acc.Value().String(); got != testCase.want {
				test.Errorf("got %q, want %q", got, testCase.want)
			}
		})
	}

	// avg of ints is a float, since / is float division.
	acc := New(tmpl.CalcAvg)
	fold(test, acc, ints...)
	if got := acc.Value().String(); got != "2.25" {
		test.Errorf("avg = %q, want 2.25", got)
	}

	// std and var are sample statistics over 3, 1, 4, 1: mean 2.25,
	// sum of squares 6.75, variance 6.75/3 = 2.25, std 1.5.
	for _, testCase := range []struct {
		calc tmpl.CalcMode
		want float64
	}{{tmpl.CalcVar, 2.25}, {tmpl.CalcStd, 1.5}} {
		acc := New(testCase.calc)
		fold(test, acc, ints...)
		num, ok := starlark.AsFloat(acc.Value())
		if !ok || math.Abs(num-testCase.want) > 1e-12 {
			test.Errorf("%s = %v, want %v", testCase.calc, acc.Value(), testCase.want)
		}
	}
}

func TestSampleStatisticsNeedTwoValues(test *testing.T) {
	for _, calc := range []tmpl.CalcMode{tmpl.CalcStd, tmpl.CalcVar} {
		acc := New(calc)
		fold(test, acc, starlark.MakeInt(5))
		if got := acc.Value(); got != starlark.None {
			test.Errorf("%s of one value = %v, want None", calc, got)
		}
	}
}

func TestDecimalAggregatesStayExact(test *testing.T) {
	values := []starlark.Value{dec(test, "1.50"), dec(test, "2.25"), dec(test, "0.25")}

	sum := New(tmpl.CalcSum)
	fold(test, sum, values...)
	if got := sum.Value().String(); got != "4.00" {
		test.Errorf("sum = %q, want 4.00", got)
	}
	if _, ok := sum.Value().(expr.Decimal); !ok {
		test.Errorf("sum over decimals must stay a decimal, got %s", sum.Value().Type())
	}

	// avg quantizes like /, to six fractional digits.
	avg := New(tmpl.CalcAvg)
	fold(test, avg, values...)
	if got := avg.Value().String(); got != "1.333333" {
		test.Errorf("avg = %q, want 1.333333", got)
	}

	for _, testCase := range []struct {
		calc tmpl.CalcMode
		want string
	}{{tmpl.CalcMin, "0.25"}, {tmpl.CalcMax, "2.25"}} {
		acc := New(testCase.calc)
		fold(test, acc, values...)
		if got := acc.Value().String(); got != testCase.want {
			test.Errorf("%s = %q, want %q", testCase.calc, got, testCase.want)
		}
	}

	// std and var produce floats even over decimals.
	sd := New(tmpl.CalcStd)
	fold(test, sd, values...)
	if _, ok := sd.Value().(starlark.Float); !ok {
		test.Errorf("std over decimals is a float, got %s", sd.Value().Type())
	}
}

func TestSumOfNothingIsNoneNotZero(test *testing.T) {
	acc := New(tmpl.CalcSum)
	if got := acc.Value(); got != starlark.None {
		test.Errorf("sum of nothing = %v, want None", got)
	}
	fold(test, acc, starlark.MakeInt(0))
	if got := acc.Value().String(); got != "0" {
		test.Errorf("sum of one zero = %q, want 0", got)
	}
}

// A detail band that is measured, folded in, and then found not to fit
// has its fold rolled back before the eject and reapplied after,
// so no value is counted twice.
func TestRollback(test *testing.T) {
	for _, calc := range []tmpl.CalcMode{
		tmpl.CalcSum, tmpl.CalcCount, tmpl.CalcMin, tmpl.CalcMax,
		tmpl.CalcFirst, tmpl.CalcLast, tmpl.CalcAvg, tmpl.CalcStd, tmpl.CalcVar,
		tmpl.CalcList, tmpl.CalcSet, tmpl.CalcChain,
	} {
		test.Run(calc.String(), func(test *testing.T) {
			seed := starlark.NewList([]starlark.Value{starlark.MakeInt(1)})
			second := starlark.NewList([]starlark.Value{starlark.MakeInt(2)})
			acc := New(calc)
			if calc == tmpl.CalcChain {
				fold(test, acc, seed)
			} else {
				fold(test, acc, starlark.MakeInt(1), starlark.MakeInt(2))
			}
			before := acc.Value().String()

			state := acc.Snapshot()
			if calc == tmpl.CalcChain {
				fold(test, acc, second)
			} else {
				fold(test, acc, starlark.MakeInt(99))
			}
			acc.Restore(state)

			if got := acc.Value().String(); got != before {
				test.Errorf("after rollback = %q, want %q", got, before)
			}

			// Reapplying after the eject counts the value once.
			if calc == tmpl.CalcChain {
				fold(test, acc, second)
			} else {
				fold(test, acc, starlark.MakeInt(99))
			}
			state2 := acc.Snapshot()
			after := acc.Value().String()
			acc.Restore(state2)
			if got := acc.Value().String(); got != after {
				test.Errorf("a snapshot with nothing after it must be a no-op: %q vs %q", got, after)
			}
		})
	}
}

func TestReset(test *testing.T) {
	acc := New(tmpl.CalcSum)
	fold(test, acc, starlark.MakeInt(5))
	acc.Reset()
	if got := acc.Value(); got != starlark.None {
		test.Errorf("after reset = %v, want None", got)
	}
	fold(test, acc, starlark.MakeInt(3))
	if got := acc.Value().String(); got != "3" {
		test.Errorf("after reset and one fold = %q, want 3", got)
	}
}

// A footer built at a group break reads the variables the break reset
// as the ended run left them, so a snapshot from before a reset is
// put back after it, and the live state after that.
func TestRestoreAcrossAReset(test *testing.T) {
	calcs := []tmpl.CalcMode{tmpl.CalcSum, tmpl.CalcList, tmpl.CalcSet}
	for _, calc := range calcs {
		test.Run(calc.String(), func(test *testing.T) {
			acc := New(calc)
			fold(test, acc,
				starlark.MakeInt(1), starlark.MakeInt(2), starlark.MakeInt(3))
			ended := acc.Snapshot()
			endedValue := acc.Value().String()

			acc.Reset()
			fold(test, acc, starlark.MakeInt(7))
			live := acc.Snapshot()
			liveValue := acc.Value().String()

			acc.Restore(ended)
			if got := acc.Value().String(); got != endedValue {
				test.Errorf("the ended run = %q, want %q", got, endedValue)
			}
			acc.Restore(live)
			if got := acc.Value().String(); got != liveValue {
				test.Errorf("the live run = %q, want %q", got, liveValue)
			}
			// A fold after a restore leaves both snapshots as they were.
			fold(test, acc, starlark.MakeInt(8))
			acc.Restore(ended)
			if got := acc.Value().String(); got != endedValue {
				test.Errorf("the ended run after a fold = %q, want %q", got, endedValue)
			}
			acc.Restore(live)
			if got := acc.Value().String(); got != liveValue {
				test.Errorf("the live run after a fold = %q, want %q", got, liveValue)
			}
		})
	}
}

// A fold after Restore appends in place, as any other fold does.
//
// A band that printwhen suppresses, an eject, and the lookahead at a group
// title each put back every variable.  A fold that copied the retained values
// after that made a list cost time in the square of the record count.
// A state taken before the one put back still reads as it did.
func TestAFoldAfterRestoreCopiesNothing(test *testing.T) {
	for _, calc := range []tmpl.CalcMode{tmpl.CalcList, tmpl.CalcChain} {
		test.Run(calc.String(), func(test *testing.T) {
			value := starlark.Value(starlark.MakeInt(1))
			if calc == tmpl.CalcChain {
				value = starlark.NewList([]starlark.Value{value})
			}
			acc := New(calc)
			for range 1000 {
				fold(test, acc, value)
			}
			first := acc.Snapshot()
			fold(test, acc, value)

			copies := testing.AllocsPerRun(100, func() {
				state := acc.Snapshot()
				_ = acc.Fold(value)
				acc.Restore(state)
				_ = acc.Fold(value)
				acc.Restore(state)
			})
			if copies > 0 {
				test.Errorf("a rollback and a fold allocate %v times", copies)
			}
			acc.Restore(first)
			if got := acc.Value().(*starlark.List).Len(); got != 1000 {
				test.Errorf("the first state reads %d values, want 1000", got)
			}
		})
	}
}

func TestChainRejectsANonSequence(test *testing.T) {
	acc := New(tmpl.CalcChain)
	if err := acc.Check(starlark.MakeInt(1)); err == nil {
		test.Error("want an error for a non-sequence in a chain")
	}
	if err := acc.Check(starlark.NewList(nil)); err != nil {
		test.Errorf("a list is a sequence: %v", err)
	}
}

func TestMixedNumericSum(test *testing.T) {
	acc := New(tmpl.CalcSum)
	fold(test, acc, starlark.MakeInt(1), starlark.Float(0.5))
	if got := acc.Value().String(); got != "1.5" {
		test.Errorf("int then float = %q, want 1.5", got)
	}
	// A decimal meeting a float is refused rather than silently converted.
	other := New(tmpl.CalcSum)
	fold(test, other, dec(test, "1.50"))
	if err := other.Fold(starlark.Float(0.5)); err == nil {
		test.Error("want an error for a decimal summed with a float")
	}
}

// Only list, set and chain retain individual values;
// everything else is an incremental accumulator with constant memory.
func TestOnlyThreeModesRetainValues(test *testing.T) {
	retaining := map[tmpl.CalcMode]bool{
		tmpl.CalcList: true, tmpl.CalcSet: true, tmpl.CalcChain: true,
	}
	for _, calc := range []tmpl.CalcMode{
		tmpl.CalcFirst, tmpl.CalcLast, tmpl.CalcCount, tmpl.CalcList, tmpl.CalcSet,
		tmpl.CalcChain, tmpl.CalcSum, tmpl.CalcAvg, tmpl.CalcMin, tmpl.CalcMax,
		tmpl.CalcStd, tmpl.CalcVar,
	} {
		acc := New(calc)
		if acc.Retains() != retaining[calc] {
			test.Errorf("%s retains = %v, want %v", calc, acc.Retains(), retaining[calc])
		}
		for index := 0; index < 100; index++ {
			if calc == tmpl.CalcChain {
				fold(test, acc, starlark.NewList(
					[]starlark.Value{starlark.MakeInt(index)},
				))
				continue
			}
			fold(test, acc, starlark.MakeInt(index))
		}
		if got := len(acc.values()); (got > 0) != retaining[calc] {
			test.Errorf("%s kept %d values after 100 folds", calc, got)
		}
	}
}

// calc="sum" over decimals refuses a value it cannot add, same as int and float.
//
// Decimal.Binary answers an operand it does not handle with (nil, nil),
// the Starlark hook protocol for "not mine". Storing that as the new total
// threw the running sum away: rows 1.00, "x", 2.00 totalled 2.00
// and averaged 0.666667, with no error anywhere.
func TestDecimalSumRefusesAnUnaddableValue(test *testing.T) {
	acc := New(tmpl.CalcSum)
	fold(test, acc, dec(test, "1.00"))
	if err := acc.Fold(starlark.String("x")); err == nil {
		test.Fatal("want an error summing a string into a decimal total")
	}
	if got := acc.Value().String(); got != "1.00" {
		test.Errorf("total = %s, want the running sum 1.00 to survive the refusal", got)
	}

	// The same input against an int total, for the comparison the fix restores.
	ints := New(tmpl.CalcSum)
	fold(test, ints, starlark.MakeInt(1))
	if err := ints.Fold(starlark.String("x")); err == nil {
		test.Fatal("an int total must refuse a string too")
	}
}

// The modes that combine values skip a None, and it counts toward nothing.
// The modes that collect them keep it: doc/expressions.md#calc.
func TestANoneFoldsIntoNothing(test *testing.T) {
	list := func(items ...starlark.Value) starlark.Value {
		return starlark.NewList(items)
	}
	one, two := starlark.MakeInt(1), starlark.MakeInt(2)
	rows := []starlark.Value{
		starlark.None, one, starlark.None, starlark.None, two,
	}
	for _, testCase := range []struct {
		calc  tmpl.CalcMode
		rows  []starlark.Value
		want  string
		empty string
	}{
		{tmpl.CalcSum, rows, "3", "None"},
		{tmpl.CalcAvg, rows, "1.5", "None"},
		{tmpl.CalcMin, rows, "1", "None"},
		{tmpl.CalcMax, rows, "2", "None"},
		{tmpl.CalcVar, rows, "0.5", "None"},
		{tmpl.CalcStd, rows, "0.7071067811865476", "None"},
		{
			tmpl.CalcChain,
			[]starlark.Value{list(one), starlark.None, list(two)},
			"[1, 2]", "[]",
		},
		{tmpl.CalcCount, rows, "5", "3"},
		{tmpl.CalcFirst, rows, "None", "None"},
		{tmpl.CalcLast, append(rows, starlark.None), "None", "None"},
		{
			tmpl.CalcList, rows,
			"[None, 1, None, None, 2]", "[None, None, None]",
		},
		{tmpl.CalcSet, rows, "set([None, 1, 2])", "set([None])"},
	} {
		acc := New(testCase.calc)
		for _, value := range testCase.rows {
			if err := acc.Check(value); err != nil {
				test.Errorf("%s: Check: %v", testCase.calc, err)
			}
		}
		fold(test, acc, testCase.rows...)
		if got := acc.Value().String(); got != testCase.want {
			test.Errorf("%s = %s, want %s", testCase.calc, got, testCase.want)
		}
		// A column of nothing but nulls, of one and of more than one.
		acc = New(testCase.calc)
		fold(test, acc, starlark.None, starlark.None, starlark.None)
		if got := acc.Value().String(); got != testCase.empty {
			test.Errorf("%s of nulls = %s, want %s",
				testCase.calc, got, testCase.empty)
		}
	}
}

// A decimal and an equal int are one member, and one least value.
func TestADecimalFoldsWithInts(test *testing.T) {
	values := []starlark.Value{
		dec(test, "2.0"), starlark.MakeInt(2), starlark.MakeInt(1),
		dec(test, "1.5"),
	}
	for calc, want := range map[tmpl.CalcMode]string{
		tmpl.CalcSet: "set([2.0, 1, 1.5])",
		tmpl.CalcMin: "1",
		tmpl.CalcMax: "2.0",
	} {
		acc := New(calc)
		fold(test, acc, values...)
		if got := acc.Value().String(); got != want {
			test.Errorf("%s = %s, want %s", calc, got, want)
		}
	}
}

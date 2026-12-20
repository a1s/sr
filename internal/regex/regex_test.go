package regex

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// The cases follow s-reports' tests/unit/test_regex.py,
// so that the two engines are held to the same reading
// of doc/expressions.md#patterns. Offsets count code points, as there.

const (
	kelvin        = "\u212A"
	longS         = "\u017F"
	dotlessI      = "\u0131"
	dottedI       = "\u0130"
	sharpS        = "\u00DF"
	capitalSharpS = "\u1E9E"
	sigma         = "\u03C3"
	finalSigma    = "\u03C2"
	capitalSigma  = "\u03A3"
	micro         = "\u00B5"
	mu            = "\u03BC"
	sCaron        = "\u0161"
	capitalSCaron = "\u0160"
)

func compiled(test *testing.T, pattern string) *Pattern {
	test.Helper()
	found, err := Compile(pattern)
	if err != nil {
		test.Fatalf("Compile(%q): %v", pattern, err)
	}
	return found
}

func refusal(test *testing.T, pattern string) *Refusal {
	test.Helper()
	_, err := Compile(pattern)
	var refused *Refusal
	if !errors.As(err, &refused) {
		test.Fatalf("Compile(%q): want a refusal, got %v", pattern, err)
	}
	return refused
}

func TestARefusedConstructSaysWhatAndWhere(test *testing.T) {
	cases := []struct {
		pattern, message string
		offset           int
	}{
		{`(a)\1`, "backreferences and octal escapes", 3},
		{`(?P<n>a)(?P=n)`, "backreferences are not available", 8},
		{`(?=a)`, "lookahead is not available", 0},
		{`(?!a)`, "lookahead is not available", 0},
		{`(?<=a)`, "lookbehind is not available", 0},
		{`(?<!a)`, "lookbehind is not available", 0},
		{`(?>a)`, "atomic groups are not available", 0},
		{`a*+`, "nested repetition operator", 2},
		{`a{2}+`, "nested repetition operator", 4},
		{`x{2}{3}`, "nested repetition operator", 4},
		// A { after a repetition that begins no count is a bare brace.
		{`a*{`, `must be written \{`, 2},
		{`x{2}{x`, `must be written \{`, 4},
		{`a{2}{,3}`, `must be written \{`, 4},
		{`(?(1)a|b)`, "conditionals are not available", 0},
		{`(?#note)`, "comments are not available", 0},
		{`(?x)a`, "flag x is not available", 2},
		{`(?a)a`, "flag a is not available", 2},
		{`(?L)a`, "flag L is not available", 2},
		{`(?u)a`, "flag u is not available", 2},
		{`(?U)a`, "flag U is not available", 2},
		{`(?ii)a`, "flag i is given twice", 3},
		{`(?i-i)a`, "flag i is given twice", 4},
		{`(?iq)a`, "unknown flag group", 0},
		{`(?i`, "missing )", 0},
		{`(?q)a`, "unknown group construct", 0},
		{`(?-)a`, "needs a flag after it", 0},
		{`(?)a`, "a flag group needs a flag", 0},
		{`a(?i)+`, "a flag group cannot be repeated", 5},
		{`a(?i){2}`, "a flag group cannot be repeated", 5},
		{`\Qa\E`, "use regex.escape", 0},
		{`[[:alpha:]]`, "a [ inside a class", 1},
		{`[a[]`, "a [ inside a class", 2},
		{`[!-[]`, "a [ inside a class", 3},
		{`\pL`, "written in braces", 0},
		{`\p{Greek}`, "no general category 'Greek'", 0},
		{`\p{Letter}`, "takes a short name", 0},
		{`\p{lu}`, "takes a short name", 0},
		{`\p{ASCII}`, "takes a short name", 0},
		{`\p{Assigned}`, "takes a short name", 0},
		{`\p{^}`, "no general category ''", 0},
		{`\p{^^L}`, "no general category '^L'", 0},
		{`\p{Cn`, "missing } after a category", 0},
		{`\u0041`, `write \x{...}`, 0},
		{`\U00000041`, `write \x{...}`, 0},
		{`\N{DIGIT ONE}`, `write \x{...}`, 0},
		{`\101`, "octal escapes", 0},
		{`\0`, "octal escapes", 0},
		{`\Z`, `write \z`, 0},
		{`\G`, `\G is not available`, 0},
		{`\C`, `\C is not available`, 0},
		{`\e`, `\e is not available`, 0},
		{`\k<n>`, `\k is not available`, 0},
		{"\\\u00E9", "not ASCII", 0},
		{`a\`, "at the end of the pattern", 1},
		{`a{,3}`, `must be written \{`, 1},
		{`{`, `must be written \{`, 0},
		{`a{1,2`, `must be written \{`, 1},
		{`[\d-z]`, "a - inside a class", 3},
		{`[a-c-e]`, "a - inside a class", 4},
		{`[!--a]`, "a - inside a class", 3},
		{`[a-\d]`, "a range cannot end in a class", 1},
		{`[z-a]`, "ends are reversed", 1},
		// \t is 09, below !, whatever the letter t is.
		{`[!-\t]`, "ends are reversed", 1},
		{`[\x{10}-\a]`, "ends are reversed", 1},
		{`[a\b]`, `\b inside a class`, 2},
		{`[\B]`, `\B inside a class`, 1},
		{`[\A]`, `\A inside a class`, 1},
		{`[\z]`, `\z inside a class`, 1},
		{`[\Z]`, `\Z inside a class`, 1},
		{`a{3,2}`, "range is reversed", 1},
		{`(?P<n>a)(?P<n>b)`, "group name n is used twice", 8},
		{`(?P<n>a)(?<n>b)`, "group name n is used twice", 8},
		{`(?P<1a>x)`, "a group name is ASCII letters", 0},
		{`(?P<ä>x)`, "a group name is ASCII letters", 0},
		{`(?'n'x)`, "(?P<name>...) or (?<name>...)", 0},
		{`*a`, "missing argument", 0},
		{`a|*`, "missing argument", 2},
		{`(*)`, "missing argument", 1},
		{`(a`, "missing )", 0},
		{`a)`, "unexpected )", 1},
		{`[a`, "missing ]", 0},
		{`[a-`, "missing ]", 0},
		{`[!--`, "missing ]", 0},
		{`[]`, "missing ]", 0},
		{`[^]`, "missing ]", 0},
		{`\x{110000}`, "above 10FFFF", 0},
		{`\x{FFFFFFFFFFFFFFFFFFFF}`, "above 10FFFF", 0},
		{`\x{D800}`, "surrogate", 0},
		{`\xG1`, "two hex digits", 0},
		{`\x4`, "two hex digits", 0},
		{`\x{}`, "needs hex digits", 0},
		{`\x{41`, "needs hex digits", 0},
		{`(?:\d*|[a-z])+`, "a part that can match empty text", 13},
		{`(?:x?|y)*`, "a part that can match empty text", 8},
		{`(\d*)+`, "a part that can match empty text", 5},
		{`(a*)+b`, "a part that can match empty text", 4},
		{`(a*){0,2}b`, "a part that can match empty text", 4},
		{`(a*){2}`, "a part that can match empty text", 4},
		{`(?:a?b?)+?`, "a part that can match empty text", 8},
		{`(?:)*`, "a part that can match empty text", 4},
		{`(|a)+`, "a part that can match empty text", 4},
		{`(?:a{0}){3}`, "a part that can match empty text", 8},
		{`\b+`, "a part that can match empty text", 2},
		{`^{2}`, "a part that can match empty text", 1},
		// A byte that is not UTF-8, after one character that is.
		{"\u00E9\xff", "valid UTF-8", 1},
	}
	for _, testCase := range cases {
		found := refusal(test, testCase.pattern)
		if !strings.Contains(found.Message, testCase.message) ||
			found.Offset != testCase.offset {
			test.Errorf("Compile(%q) = %q at %d, want %q at %d",
				testCase.pattern, found.Message, found.Offset,
				testCase.message, testCase.offset)
		}
	}
}

func TestCountsAndNestingUpToTheLimitsAreTaken(test *testing.T) {
	for _, pattern := range []string{
		"a{1000}",
		"(a{10}){100}",
		"((a{10}){10}){10}",
		"a{1000}b{1000}",
		"(a{1000}|b{1000})",
		"(a*b){1000}",
		"(a+){1000}",
		"(a{400,}){2}",
		"(a{0,}b){1000}",
		"((a{1000}){0}b){2}",
		strings.Repeat("(", 100) + strings.Repeat(")", 100),
	} {
		compiled(test, pattern)
	}
}

func TestCountsAndNestingPastTheLimitsAreRefused(test *testing.T) {
	cases := []struct{ pattern, message string }{
		{"a{1001}", "above 1000"},
		{"a{99999999999999999999}", "above 1000"},
		{"(a{10}){101}", "multiply past 1000"},
		{"((a{10}){10}){11}", "multiply past 1000"},
		{"(a{2,1000}){2}", "multiply past 1000"},
		{"(a{600,}){2}", "multiply past 1000"},
		// {0,} does not count, as * does not: it does not hide
		// the counts inside it.
		{"((a{1000}){0,}b){2}", "multiply past 1000"},
		{"(?:(?:a{600}){0,}b){2}", "multiply past 1000"},
		{strings.Repeat("(", 101) + strings.Repeat(")", 101),
			"more than 100 deep"},
	}
	for _, testCase := range cases {
		found := refusal(test, testCase.pattern)
		if !strings.Contains(found.Message, testCase.message) {
			test.Errorf("Compile(%q) = %q, want %q",
				testCase.pattern, found.Message, testCase.message)
		}
	}
}

func TestARefusalIsKeptLikeAPattern(test *testing.T) {
	_, first := Compile("(?=a)")
	_, second := Compile("(?=a)")
	if first == nil || first != second {
		test.Errorf("Compile twice = %p and %p, want one refusal",
			first, second)
	}
}

// A count with a leading zero is a count.
//
// Go's regexp reads such a count as literal text, so the check spells
// it without leading zeros.
func TestACountWithALeadingZeroIsACount(test *testing.T) {
	cases := []struct {
		pattern, text string
		want          bool
	}{
		{"^a{02}$", "aa", true},
		{"^a{02}$", "a{02}", false},
		{"^a{0,03}$", "aaa", true},
		{"^a{00}b$", "b", true},
		{"^a{001,}$", "aaaa", true},
	}
	for _, testCase := range cases {
		got := compiled(test, testCase.pattern).Test(testCase.text)
		if got != testCase.want {
			test.Errorf("Test(%q, %q) = %v, want %v",
				testCase.pattern, testCase.text, got, testCase.want)
		}
	}
}

func TestATakenConstructMatches(test *testing.T) {
	cases := []struct{ pattern, text string }{
		{`\x41`, "A"},
		{`\x{E9}`, "\u00E9"},
		{`\x{0000E9}`, "\u00E9"},
		{`\x{1F600}`, "\U0001F600"},
		{`\a\f\t\n\r\v`, "\a\f\t\n\r\v"},
		{`\ \_\-\#\~\&\.\{\}`, " _-#~&.{}"},
		{"}]", "}]"},
		{"[]a]", "]"},
		{"[a-]", "-"},
		{"[-a]", "-"},
		{`[\w-]`, "-"},
		{"[]-a]", "^"},
		{"[!--]", ","},
		{"[a&&b]", "&"},
		{"[a~~b]", "~"},
		{"[a||b]", "|"},
		{`[\]\[\-]`, "]"},
		{`[\t-\r]`, "\n"},
		{`[\a-\x{0A}]`, "\t"},
		{`[\x41-\x5A]`, "Q"},
		{`\p{L}\p{Lu}\p{LC}`, strings.Repeat(capitalSCaron, 3)},
		{`\p{Cn}`, "\u0378"},
		{`\p{C}`, "\u0378"},
		{`\p{Co}`, "\uE000"},
		{`\p{Nd}\p{N}`, "7\u0663"},
		{`\p{Zs}`, "\u00A0"},
		{`\p{Sc}`, "\u20AC"},
		{`\P{L}`, "1"},
		{`(?P<year>\d{4})-(?<month>\d\d)`, "2005-05"},
		{"(?:)?()?(|)", ""},
		{`^?\b?a\B{0,1}$?`, "a"},
		{`(?:\d+,)*\d+`, "1,2,3"},
		{`(\w+\s*)*`, "ab cd"},
		{`(?:a*b)+`, "aabb"},
		{`(?:a?){1}`, "a"},
		{`\p{^L}\P{^L}`, "1a"},
		{`[\p{^L}]`, "1"},
		{`\p{Any}`, "\n"},
		{`(?i:a)(?-i)b(?s:.)`, "Ab\n"},
	}
	for _, testCase := range cases {
		if !compiled(test, testCase.pattern).Test(testCase.text) {
			test.Errorf("Test(%q, %q) = false, want true",
				testCase.pattern, testCase.text)
		}
	}
}

type matchCase struct {
	pattern, text string
	want          bool
}

func checkTests(test *testing.T, cases []matchCase) {
	test.Helper()
	for _, testCase := range cases {
		got := compiled(test, testCase.pattern).Test(testCase.text)
		if got != testCase.want {
			test.Errorf("Test(%q, %q) = %v, want %v",
				testCase.pattern, testCase.text, got, testCase.want)
		}
	}
}

func TestTheMeaningsThatDoNotVary(test *testing.T) {
	checkTests(test, []matchCase{
		// $ is the end of the text, never before a final newline.
		{"a$", "a\n", false},
		{`a\z`, "a\n", false},
		{"(?m)a$", "a\n", true},
		// . leaves out only the newline, unless s is set.
		{".", "\n", false},
		{".", "\r", true},
		{"(?s).", "\n", true},
		// \d, \s, \w, and \b are ASCII.
		{`\d`, "\u0663", false},
		{`\s`, "\v", false},
		{`\s`, "\u00A0", false},
		{`\s`, "\f", true},
		{`\w`, capitalSCaron, false},
		{`a\b`, "a" + sCaron, true},
		{`\b` + sCaron, sCaron, false},
		// A multiline ^ and $ see only the newline as a line end.
		{`(?m)^b`, "a\rb", false},
		{"(?im)^a$", "x\nA", true},
	})
}

func TestAFlagGroupReachesToTheEndOfItsGroup(test *testing.T) {
	checkTests(test, []matchCase{
		{"^(?:a(?i)b|c)$", "C", true},
		{"^(?:a(?i)b|c)$", "aB", true},
		{"^(a(?i)b|c)d$", "cD", false},
		{"^(a(?i)b|c)d$", "aBd", true},
		{"a(?i)b", "Ab", false},
		{"(?i:A)a", "aA", false},
		{"(?i)a(?-i)A", "Aa", false},
		{"(?i)a(?-i)A", "AA", true},
		{"(?i)(?-i:a)", "A", false},
	})
}

func TestCaseFoldingIsUnicodeSimpleFolding(test *testing.T) {
	checkTests(test, []matchCase{
		{"(?i)k", kelvin, true},
		{"(?i)" + kelvin, "k", true},
		{"(?i)s", longS, true},
		{"(?i)" + sharpS, capitalSharpS, true},
		{"(?i)" + sigma, finalSigma, true},
		{"(?i)" + sigma, capitalSigma, true},
		{"(?i)" + micro, mu, true},
		{"(?i)" + sCaron, capitalSCaron, true},
		// Simple folding: the dotless i and the dotted I fold with
		// nothing, whatever full folding says.
		{"(?i)i", dotlessI, false},
		{"(?i)I", dotlessI, false},
		{"(?i)i", dottedI, false},
		{"(?i)ss", sharpS, false},
	})
}

// Three pairs fold together by the Unicode version Go has.
//
// Their full foldings are the same, and Unicode 15.1 gave them simple
// foldings too. Go's tables are older, so the pairs fold together
// only when Go moves to 15.1 or later.
func TestFoldingFollowsGosUnicodeVersion(test *testing.T) {
	for _, pair := range [][2]rune{
		{0x0390, 0x1FD3},
		{0x03B0, 0x1FE3},
		{0xFB05, 0xFB06},
	} {
		checkTests(test, []matchCase{{
			"(?i)" + string(pair[0]),
			string(pair[1]),
			foldTogether(pair[0], pair[1]),
		}})
	}
}

// foldTogether reports whether two code points fold together.
func foldTogether(first, second rune) bool {
	point := unicode.SimpleFold(first)
	for ; point != first; point = unicode.SimpleFold(point) {
		if point == second {
			return true
		}
	}
	return false
}

func TestAClassFoldsItemByItem(test *testing.T) {
	checkTests(test, []matchCase{
		// Each item is folded on its own, a negated item
		// is the complement of its folded positive,
		// and the class is negated last.
		{"(?i)[a-z]", kelvin, true},
		{"(?i)[k-k]", kelvin, true},
		{"(?i)[^k]", kelvin, false},
		{"(?i)[^k]", "K", false},
		{"(?i)[^a-z]", kelvin, false},
		{`(?i)\w`, kelvin, true},
		{`(?i)\W`, "k", false},
		{`(?i)\W`, kelvin, false},
		{`(?i)[\W]`, "k", false},
		{`(?i)[\W]`, "!", true},
		{`(?i)[^\W]`, kelvin, true},
		{`(?i)[^\w]`, "k", false},
		{`(?i)\D`, "1", false},
		{`(?i)\p{Lu}`, "a", true},
		{`(?i)\P{Lu}`, "A", false},
		{`(?i)\P{Lu}`, "a", false},
		{`(?i)\P{Lu}`, "1", true},
		{`(?i)[\P{Lu}]`, "a", false},
		{`(?i)[^\x{212A}]`, "k", false},
	})
}

// span is a match as its text, and where it starts and ends.
//
// The offsets count code points.
type span struct {
	text       string
	start, end int
}

func TestMatchesFollowGosRuleForEmptyOnes(test *testing.T) {
	cases := []struct {
		pattern, text string
		want          []span
	}{
		{"x*", "abxd",
			[]span{{"", 0, 0}, {"", 1, 1}, {"x", 2, 3}, {"", 4, 4}}},
		{"|a", "aa", []span{{"", 0, 0}, {"", 1, 1}, {"", 2, 2}}},
		{"a|", "aa", []span{{"a", 0, 1}, {"a", 1, 2}}},
		{"a*?", "aa", []span{{"", 0, 0}, {"", 1, 1}, {"", 2, 2}}},
		{"a*", "aab", []span{{"aa", 0, 2}, {"", 3, 3}}},
		{"", capitalSCaron + "a", []span{{"", 0, 0}, {"", 1, 1}, {"", 2, 2}}},
		{"(?m)^", "a\nb\n", []span{{"", 0, 0}, {"", 2, 2}, {"", 4, 4}}},
		{"(?m)$", "a\nb\n", []span{{"", 1, 1}, {"", 3, 3}, {"", 4, 4}}},
		{`\b`, "ab cd",
			[]span{{"", 0, 0}, {"", 2, 2}, {"", 3, 3}, {"", 5, 5}}},
		{`\B`, "ab cd", []span{{"", 1, 1}, {"", 4, 4}}},
		{"a{2,3}", "aaaaaaa", []span{{"aaa", 0, 3}, {"aaa", 3, 6}}},
		{"a{2,3}?", "aaaaaaa",
			[]span{{"aa", 0, 2}, {"aa", 2, 4}, {"aa", 4, 6}}},
	}
	for _, testCase := range cases {
		var got []span
		text := testCase.text
		for _, spans := range compiled(test, testCase.pattern).All(text) {
			got = append(got, span{
				text:  text[spans[0]:spans[1]],
				start: utf8.RuneCountInString(text[:spans[0]]),
				end:   utf8.RuneCountInString(text[:spans[1]]),
			})
		}
		if !slices.Equal(got, testCase.want) {
			test.Errorf("All(%q, %q) = %v, want %v",
				testCase.pattern, text, got, testCase.want)
		}
	}
}

func replaced(test *testing.T, pattern, text, replacement string) string {
	test.Helper()
	found := compiled(test, pattern)
	read, err := found.Replacement(replacement)
	if err != nil {
		test.Fatalf("Replacement(%q, %q): %v", pattern, replacement, err)
	}
	return found.Replace(text, read)
}

func TestReplaceExpandsTheReplacementGrammar(test *testing.T) {
	cases := []struct{ pattern, text, replacement, want string }{
		{"x*", "abxd", "-", "-a-b-d-"},
		{"", "abc", "-", "-a-b-c-"},
		{"b*", "abc", "-", "-a-c-"},
		{"a", "aaa", "b", "bbb"},
		{"a", "aaa", "$0$0", "aaaaaa"},
		{"(a)(b)?", "ac", "[$1|$2]", "[a|]c"},
		{"(a)", "a", "$$", "$"},
		{"(a)", "a", "$1x", "ax"},
		{"(a)", "a", "$01", "a"},
		{"(a)", "a", "${1}0", "a0"},
		{"(?P<n>a)", "a", "${n}", "a"},
		{`(\d{2})\.(\d{2})\.(\d{4})`, "24.05.2005", "$3-$2-$1", "2005-05-24"},
		{`\s+`, "a  b\tc", " ", "a b c"},
		{"z", "abc", "$$", "abc"},
		{"(a)", "a", `\1`, `\1`},
		{"a", "a", sCaron + "$0" + sCaron, sCaron + "a" + sCaron},
		{"(a)", "a", "${01}", "a"},
	}
	for _, testCase := range cases {
		got := replaced(test, testCase.pattern, testCase.text,
			testCase.replacement)
		if got != testCase.want {
			test.Errorf("Replace(%q, %q, %q) = %q, want %q",
				testCase.pattern, testCase.text, testCase.replacement,
				got, testCase.want)
		}
	}
}

func TestReplaceCountsTwelveGroupsAsTwelve(test *testing.T) {
	pattern := strings.Repeat("(a)", 12)
	got := replaced(test, pattern, strings.Repeat("a", 12), "$12$1")
	if got != "aa" {
		test.Errorf("got %q, want %q", got, "aa")
	}
}

func TestABadReplacementIsRefused(test *testing.T) {
	cases := []struct{ replacement, message string }{
		{"$x", "a $ must be followed by a group number"},
		{"a$", "a $ must be followed by a group number"},
		{"${1", "a ${ without its }"},
		{"${1x}", "${1x} is not a group number or name"},
		{"${}", "${} is not a group number or name"},
		{"$2", "no group 2"},
		{"$002", "no group 2"},
		{"${2}", "no group 2"},
		{"$99999999999999999999", "no group 99999999999999999999"},
		{"${nope}", "no group named nope"},
	}
	found := compiled(test, "(?P<n>a)")
	for _, testCase := range cases {
		_, err := found.Replacement(testCase.replacement)
		var failure *ReplacementError
		if !errors.As(err, &failure) ||
			failure.Message != testCase.message &&
				!strings.HasPrefix(failure.Message, testCase.message) {
			test.Errorf("Replacement(%q) = %v, want %q",
				testCase.replacement, err, testCase.message)
		}
	}
}

func TestSplitCutsAtEachMatch(test *testing.T) {
	cases := []struct {
		pattern, text string
		want          []string
	}{
		{",", "a,b,", []string{"a", "b", ""}},
		{",", ",a", []string{"", "a"}},
		{",", "", []string{""}},
		{"(,)", "a,b", []string{"a", "b"}},
		{"", "abc", []string{"a", "b", "c"}},
		{"", "", []string{""}},
		{"x*", "axb", []string{"a", "b"}},
		{"x*", "ax", []string{"a", ""}},
		{"x*", "a", []string{"a"}},
		{"x*", "", []string{""}},
		{`[,;]\s*`, "a, b;c", []string{"a", "b", "c"}},
	}
	for _, testCase := range cases {
		got := compiled(test, testCase.pattern).Split(testCase.text)
		if !slices.Equal(got, testCase.want) {
			test.Errorf("Split(%q, %q) = %q, want %q",
				testCase.pattern, testCase.text, got, testCase.want)
		}
	}
}

func TestEscapePutsABackslashBeforeEachSpecialCharacter(test *testing.T) {
	if got := Escape(`\.+*?()|[]{}^$`); got != `\\\.\+\*\?\(\)\|\[\]\{\}\^\$` {
		test.Errorf("got %q", got)
	}
	plain := "aZ09 _-#&~,:;<>=!@%'\"/" + sCaron + "\U0001F600"
	if got := Escape(plain); got != plain {
		test.Errorf("Escape(%q) = %q", plain, got)
	}
}

func TestAnEscapedTextMatchesItselfAndNothingLonger(test *testing.T) {
	for _, text := range []string{
		`\.+*?()|[]{}^$`, "1+1=2", "a{2}", "[x]", "$5.00", "",
	} {
		found := compiled(test, Escape(text))
		around := "<" + text + ">"
		spans := found.First(around)
		if spans == nil || around[spans[0]:spans[1]] != text {
			test.Errorf("First(Escape(%q)) = %v", text, spans)
		}
		if !compiled(test, "^"+Escape(text)+"$").Test(text) {
			test.Errorf("Escape(%q) does not match the whole text", text)
		}
	}
}

func TestQuotedWritesAsPythonsRepr(test *testing.T) {
	cases := []struct{ name, want string }{
		{"Greek", "'Greek'"},
		{"", "''"},
		{"it's", `"it's"`},
		{`a'"b`, `'a\'"b'`},
		{"a\\b", `'a\\b'`},
		{"\n\u00A0" + sCaron, `'\n\xa0` + sCaron + `'`},
	}
	for _, testCase := range cases {
		if got := quoted(testCase.name); got != testCase.want {
			test.Errorf("quoted(%q) = %s, want %s",
				testCase.name, got, testCase.want)
		}
	}
}

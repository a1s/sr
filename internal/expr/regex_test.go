package expr

import (
	"bufio"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"go.starlark.net/starlark"
)

// The cases follow s-reports' tests/unit/test_regex.py
// and test_regex_against_go.py, so that the two engines
// are held to the same reading of doc/expressions.md#regex.

// callRegex calls a function of the regex module with string arguments.
func callRegex(function string, args ...string) (starlark.Value, error) {
	values := make(starlark.Tuple, len(args))
	for index, arg := range args {
		values[index] = starlark.String(arg)
	}
	return starlark.Call(&starlark.Thread{}, regexModule.Members[function],
		values, nil)
}

// evalError returns the error an expression fails with, or fails itself.
func evalError(test *testing.T, source string) error {
	test.Helper()
	prog, err := Compile("test", source)
	if err != nil {
		test.Fatalf("Compile(%q): %v", source, err)
	}
	if _, err = prog.Call(&starlark.Thread{}, nil); err == nil {
		test.Fatalf("eval(%q): want an error, got none", source)
	}
	return err
}

func TestRegexExtractShapesTheFirstMatchByItsGroups(test *testing.T) {
	cases := []struct{ pattern, text, want string }{
		{`\d+`, "a12b345", `"12"`},
		{`\d+`, "ab", "None"},
		{`x*`, "ab", `""`},
		{`(\d+)kg`, "5kg", `"5"`},
		{"(a)|b", "b", "None"},
		{"(a*)?", "b", `""`},
		{"(a|b)*", "ab", `"b"`},
		{"(a+)(b+)?", "aac", `("aa", None)`},
		{"(a|ab)(c|bcd)(d*)", "abcd", `("a", "bcd", "")`},
		{"((a)|b)+", "ab", `("b", "a")`},
		{"(?:(a)|(b))+", "ab", `("a", "b")`},
		{"(a+?)(a*)", "aaa", `("a", "aa")`},
		{"(?m)(^.*$)", "ab\r\ncd", `"ab\r"`},
		{"(a(?i)b)c", "aBC", "None"},
		{"(?P<x>a)(?<y>b)", "ab", `("a", "b")`},
	}
	for _, testCase := range cases {
		got, err := callRegex("extract", testCase.pattern, testCase.text)
		if err != nil {
			test.Fatalf("extract(%q, %q): %v",
				testCase.pattern, testCase.text, err)
		}
		if got.String() != testCase.want {
			test.Errorf("extract(%q, %q) = %s, want %s",
				testCase.pattern, testCase.text, got, testCase.want)
		}
	}
}

func TestRegexExtractAllShapesEveryMatch(test *testing.T) {
	cases := []struct{ pattern, text, want string }{
		{`\d+`, "a1b22c333", `["1", "22", "333"]`},
		{`\d+`, "abc", `[]`},
		{`(\w)=(\d)`, "a=1 b=2", `[("a", "1"), ("b", "2")]`},
		{`(\w)\d?`, "a1b", `["a", "b"]`},
		// The empty match right after the x starts where it ended.
		{"x*", "axb", `["", "x", ""]`},
	}
	for _, testCase := range cases {
		got, err := callRegex("extract_all", testCase.pattern, testCase.text)
		if err != nil {
			test.Fatalf("extract_all(%q, %q): %v",
				testCase.pattern, testCase.text, err)
		}
		if got.String() != testCase.want {
			test.Errorf("extract_all(%q, %q) = %s, want %s",
				testCase.pattern, testCase.text, got, testCase.want)
		}
	}
}

func TestABadRegexArgumentNamesTheFunction(test *testing.T) {
	cases := []struct{ source, want string }{
		{"regex.test(1, 'a')", "regex.test() wants a string pattern, got int"},
		{"regex.extract('a', None)",
			"regex.extract() wants a string text, got NoneType"},
		{"regex.replace('a', 'a', 1)",
			"regex.replace() wants a string replacement, got int"},
		{"regex.escape(['a'])",
			"regex.escape() wants a string text, got list"},
		{"regex.split('(?=,)', 'a,b')",
			"regex.split(): lookahead is not available," +
				` at offset 0 of the pattern "(?=,)"`},
		// A pattern is checked before the text and the replacement.
		{"regex.test('(', None)",
			`regex.test(): missing ), at offset 0 of the pattern "("`},
		{"regex.replace('(', 'a', 1)",
			`regex.replace(): missing ), at offset 0 of the pattern "("`},
		{"regex.replace('(a)', 'zzz', '$2')",
			`regex.replace(): no group 2 in the replacement "$2"`},
		{"regex.test('a')", "regex.test: missing argument for text"},
		{"regex.test('a', 'b', 'c')",
			"regex.test: got 3 arguments, want at most 2"},
		{"regex.escape(text='a', pattern='b')",
			"regex.escape: unexpected keyword argument \"pattern\""},
	}
	for _, testCase := range cases {
		err := evalError(test, testCase.source)
		if !strings.HasSuffix(err.Error(), testCase.want) {
			test.Errorf("%s: got %q, want %q",
				testCase.source, err, testCase.want)
		}
	}
}

// A pattern and a replacement are checked on every call.
//
// A template with a wrong one fails on its first record, whatever
// the text.
func TestARegexIsCheckedEvenWithoutAMatch(test *testing.T) {
	cases := []struct{ source, want string }{
		{"regex.test('(?=a)', '')", "regex.test(): lookahead"},
		{"regex.extract_all('[[:alpha:]]', '')",
			"regex.extract_all(): a [ inside a class"},
		{"regex.replace('(?P<n>a)', 'zzz', '$n')",
			"regex.replace(): a $ must be followed by a group number"},
		{"regex.replace('a', 'zzz', 'a$')",
			"regex.replace(): a $ must be followed by a group number"},
	}
	for _, testCase := range cases {
		err := evalError(test, testCase.source)
		if !strings.Contains(err.Error(), testCase.want) {
			test.Errorf("%s: got %q, want %q",
				testCase.source, err, testCase.want)
		}
	}
}

func TestTheRegexModuleIsInScope(test *testing.T) {
	cases := []struct{ source, want string }{
		{`regex.test(r'^\d{4}$', '2005')`, "True"},
		{`regex.test(r'^\d{4}$', '2005\n')`, "False"},
		{"regex.test(text = 'ab', pattern = 'b')", "True"},
		{`regex.extract(r'(\d{4})-(\d\d)', '2005-05')`, `("2005", "05")`},
		{`regex.extract_all(r'\d', 'a1b2')`, `["1", "2"]`},
		{`regex.replace(r'\s+', ' a  b ', ' ').strip()`, `"a b"`},
		{`regex.replace(r'(\d{2})\.(\d{2})\.(\d{4})', '24.05.2005',` +
			` '$3-$2-$1')`, `"2005-05-24"`},
		{"regex.replace(replacement = '-', text = 'a', pattern = '')",
			`"-a-"`},
		{`regex.split(r'\s*,\s*', 'a , b')`, `["a", "b"]`},
		{"regex.escape('1+1')", `"1\\+1"`},
		{"regex.escape(text = '1+1')", `"1\\+1"`},
		{"str(regex.test)", `"<built-in function test>"`},
		{"type(regex)", `"module"`},
		{"sorted(dir(regex))",
			`["escape", "extract", "extract_all",` +
				` "replace", "split", "test"]`},
	}
	for _, testCase := range cases {
		got := eval(test, testCase.source, nil)
		if got.String() != testCase.want {
			test.Errorf("%s = %s, want %s",
				testCase.source, got, testCase.want)
		}
	}
}

func TestRegexIsReserved(test *testing.T) {
	if !IsReserved("regex") {
		test.Error("regex must be reserved")
	}
}

// regexCase is one case of testdata/regex-answers.jsonl.
//
// It holds the answer Go's regexp gave the case. s-reports
// recorded the file, as tests/unit/regex_go/answers.jsonl,
// by running its cases through Go's regexp. This engine wraps that
// regexp, so the matches agree by construction. What the cases still
// test here is the check, which must take every pattern Go was asked
// to match and refuse every one recorded as refused, and what the module
// makes of the matches: the shapes, the pieces, and the replacements.
type regexCase struct {
	Kind        string      `json:"kind"`
	Pattern     string      `json:"pattern"`
	Text        string      `json:"text"`
	Replacement *string     `json:"replacement"`
	Matches     [][]*string `json:"matches"`
	Pieces      []string    `json:"pieces"`
	Result      string      `json:"result"`
	Error       string      `json:"error"`
	Taken       bool        `json:"taken"`
	Go          string      `json:"go"`
}

// key names a case as knownRegexDifferences does.
func (item regexCase) key() string {
	replacement := "-"
	if item.Replacement != nil {
		replacement = *item.Replacement
	}
	return strings.Join(
		[]string{item.Kind, item.Pattern, item.Text, replacement}, "\x00")
}

// knownRegexDifferences are the module's answers that are not Go's.
//
// Each is under its case's key. They differ in what the module does
// with the matches, not in what a pattern matches.
var knownRegexDifferences = map[string]string{
	// An empty text is one piece. Go's Split gives none
	// when the pattern is empty, and one when it is not.
	"split\x00\x00\x00-": `[""]`,
	// The digits after a bare $ are the number. Go's Expand reads $1x
	// as a group named 1x, and a missing group as empty.
	"replace\x00(a)\x00a\x00$1x": `"ax"`,
}

func readRegexCases(test *testing.T) []regexCase {
	test.Helper()
	file, err := os.Open("testdata/regex-answers.jsonl")
	if err != nil {
		test.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	var cases []regexCase
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 1<<20), 1<<24)
	for scanner.Scan() {
		var item regexCase
		if err := json.Unmarshal(scanner.Bytes(), &item); err != nil {
			test.Fatal(err)
		}
		cases = append(cases, item)
	}
	if err := scanner.Err(); err != nil {
		test.Fatal(err)
	}
	if len(cases) == 0 || cases[0].Kind != "version" ||
		!strings.HasPrefix(cases[0].Go, "go1.") {
		test.Fatal("the answers do not name the Go that recorded them")
	}
	return cases[1:]
}

// goMatch returns one of Go's matches in the shape regex.extract gives.
func goMatch(groups []*string) starlark.Value {
	value := func(text *string) starlark.Value {
		if text == nil {
			return starlark.None
		}
		return starlark.String(*text)
	}
	switch len(groups) {
	case 1:
		return value(groups[0])
	case 2:
		return value(groups[1])
	}
	items := make(starlark.Tuple, len(groups)-1)
	for index, text := range groups[1:] {
		items[index] = value(text)
	}
	return items
}

// goAnswer returns Go's recorded answer to a case.
func goAnswer(item regexCase) starlark.Value {
	switch item.Kind {
	case "match":
		items := make([]starlark.Value, len(item.Matches))
		for index, groups := range item.Matches {
			items[index] = goMatch(groups)
		}
		return starlark.NewList(items)
	case "split":
		items := make([]starlark.Value, len(item.Pieces))
		for index, piece := range item.Pieces {
			items[index] = starlark.String(piece)
		}
		return starlark.NewList(items)
	}
	return starlark.String(item.Result)
}

// moduleAnswer returns the module's answer to a case.
func moduleAnswer(item regexCase) (starlark.Value, error) {
	switch item.Kind {
	case "match":
		return callRegex("extract_all", item.Pattern, item.Text)
	case "split":
		return callRegex("split", item.Pattern, item.Text)
	case "replace":
		return callRegex("replace", item.Pattern, item.Text,
			*item.Replacement)
	}
	return callRegex("escape", item.Text)
}

func TestEveryRegexAnswerIsGos(test *testing.T) {
	kinds := map[string]int{}
	found := map[string]bool{}
	for _, item := range readRegexCases(test) {
		kinds[item.Kind]++
		switch item.Kind {
		case "compile":
			if !item.Taken {
				test.Errorf("Go refused %q, which is at a limit", item.Pattern)
			}
			if _, err := callRegex("test", item.Pattern, ""); err != nil {
				test.Errorf("%q is at a limit, and refused: %v",
					item.Pattern, err)
			}
			continue
		case "refuse":
			if _, err := callRegex("test", item.Pattern, ""); err == nil {
				test.Errorf("%q is taken, want a refusal", item.Pattern)
			}
			continue
		}
		if item.Error != "" {
			test.Errorf("Go refused %q, which the dialect takes: %s",
				item.Pattern, item.Error)
			continue
		}
		answer, err := moduleAnswer(item)
		if err != nil {
			test.Errorf("%s %q %q: %v",
				item.Kind, item.Pattern, item.Text, err)
			continue
		}
		if known, ok := knownRegexDifferences[item.key()]; ok {
			found[item.key()] = true
			if answer.String() != known || goAnswer(item).String() == known {
				test.Errorf("%s %q %q = %s, Go %s: want the known %s",
					item.Kind, item.Pattern, item.Text, answer,
					goAnswer(item), known)
			}
			continue
		}
		if equal, err := starlark.Equal(answer, goAnswer(item)); err != nil ||
			!equal {
			test.Errorf("%s %q %q = %s, Go gave %s",
				item.Kind, item.Pattern, item.Text, answer, goAnswer(item))
		}
	}
	for key := range knownRegexDifferences {
		if !found[key] {
			test.Errorf("no case for the known difference %q", key)
		}
	}
	for _, kind := range []string{
		"match", "split", "replace", "escape", "compile", "refuse",
	} {
		if kinds[kind] == 0 {
			test.Errorf("no case of the kind %s", kind)
		}
	}
}

func TestRegexExtractAndTestAgreeWithGosFirstMatch(test *testing.T) {
	for _, item := range readRegexCases(test) {
		if item.Kind != "match" {
			continue
		}
		var first starlark.Value = starlark.None
		if len(item.Matches) > 0 {
			first = goMatch(item.Matches[0])
		}
		extracted, err := callRegex("extract", item.Pattern, item.Text)
		if err != nil {
			test.Errorf("extract(%q, %q): %v", item.Pattern, item.Text, err)
			continue
		}
		if equal, _ := starlark.Equal(extracted, first); !equal {
			test.Errorf("extract(%q, %q) = %s, Go gave %s",
				item.Pattern, item.Text, extracted, first)
		}
		tested, err := callRegex("test", item.Pattern, item.Text)
		if err != nil {
			test.Errorf("test(%q, %q): %v", item.Pattern, item.Text, err)
			continue
		}
		if tested != starlark.Bool(len(item.Matches) > 0) {
			test.Errorf("test(%q, %q) = %s, Go found %d matches",
				item.Pattern, item.Text, tested, len(item.Matches))
		}
	}
}

// Package regex checks and runs the patterns of the regex module.
//
// doc/expressions.md#patterns gives the syntax: RE2's, as Go's regexp
// reads it, with a list of refusals. Go's regexp takes several of the
// refused constructs, and its parse tree does not keep how a pattern
// spelled them, so a check reads the pattern text first. A pattern
// the check takes goes to regexp, which already matches by the rules
// the dialect fixes: ASCII \d, \s, \w, and \b, $ at the end of the text,
// simple case folding, and no empty match right after a match.
//
// The replacement grammar is the module's own. Go's Expand reads $1x
// as the group named 1x, and lets a $ it cannot read pass. The dialect
// reads group 1 and then x, and refuses the $.
package regex

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// The largest code point, and the surrogates that no text holds.
const (
	lastPoint      = 0x10FFFF
	surrogateFirst = 0xD800
	surrogateLast  = 0xDFFF
)

// The limits of a pattern.
//
// mostCount is the largest repetition count, and the largest
// product of counts along a nesting path, which is Go's limit.
// mostDepth is how deep groups may nest, which is well
// under the limits of Go and Python.
const (
	mostCount = 1000
	mostDepth = 100
)

// pastEnd is what the checker reads past the end of the pattern.
const pastEnd rune = -1

// Refusal is a pattern the dialect refuses, and where the trouble begins.
type Refusal struct {
	// Message says what is wrong, without the pattern.
	Message string
	// Offset is where the refused construct begins, in code points.
	Offset int
}

// Error returns the message.
func (refusal *Refusal) Error() string { return refusal.Message }

// ReplacementError is a replacement the grammar refuses.
type ReplacementError struct {
	// Message says what is wrong, without the replacement.
	Message string
}

// Error returns the message.
func (failure *ReplacementError) Error() string { return failure.Message }

// Pattern is a pattern the dialect takes, ready to match.
type Pattern struct {
	matcher *regexp.Regexp
}

// keptPattern is a pattern from the table, or why it was refused.
type keptPattern struct {
	pattern *Pattern
	failure error
}

// patternsKept is how many patterns the table keeps.
//
// A report uses a handful, and matches with one of them per value,
// so the table is emptied rather than ordered when it fills.
// A refusal is kept too, so a refused pattern in a band that prints
// on every record is checked once.
const patternsKept = 256

var (
	keptMutex sync.Mutex
	kept      = map[string]keptPattern{}
)

// Compile returns a pattern ready to match, or why the dialect refuses it.
//
// The error is a *Refusal when the check refuses the pattern.
func Compile(pattern string) (*Pattern, error) {
	keptMutex.Lock()
	found, ok := kept[pattern]
	keptMutex.Unlock()
	if ok {
		return found.pattern, found.failure
	}
	found.pattern, found.failure = compile(pattern)
	keptMutex.Lock()
	if len(kept) >= patternsKept {
		kept = map[string]keptPattern{}
	}
	kept[pattern] = found
	keptMutex.Unlock()
	return found.pattern, found.failure
}

// compile checks a pattern and gives it to Go's regexp.
func compile(pattern string) (*Pattern, error) {
	spelled, err := check(pattern)
	if err != nil {
		return nil, err
	}
	matcher, err := regexp.Compile(spelled)
	if err != nil {
		return nil, err
	}
	return &Pattern{matcher: matcher}, nil
}

// Escape returns a pattern that matches a text and nothing else.
//
// It puts a backslash before each of \ . + * ? ( ) | [ ] { } ^ $,
// which are the characters Go's QuoteMeta escapes.
func Escape(text string) string { return regexp.QuoteMeta(text) }

// Groups returns how many capturing groups the pattern has.
func (pattern *Pattern) Groups() int { return pattern.matcher.NumSubexp() }

// Test reports whether the pattern matches somewhere in a text.
func (pattern *Pattern) Test(text string) bool {
	return pattern.matcher.MatchString(text)
}

// First returns the first match in a text, or nil if there is none.
//
// The match is a pair of byte offsets for the whole match, then one
// for each group, with -1 for a group that took no part in it.
func (pattern *Pattern) First(text string) []int {
	return pattern.matcher.FindStringSubmatchIndex(text)
}

// All returns every match in a text, left to right, as First gives one.
//
// After a match, the next search starts where it ended, or one character
// later if it was empty, and an empty match that starts where the previous
// match ended is left out. That rule is Go's own.
func (pattern *Pattern) All(text string) [][]int {
	return pattern.matcher.FindAllStringSubmatchIndex(text, -1)
}

// Split returns the pieces of a text between the matches.
//
// An empty match at the start or the end of the text cuts nothing, and
// groups add nothing to the result. An empty text is one empty piece.
// Go's Split gives no piece for an empty text and an empty pattern.
func (pattern *Pattern) Split(text string) []string {
	var pieces []string
	start := 0
	for _, span := range pattern.matcher.FindAllStringIndex(text, -1) {
		begin, end := span[0], span[1]
		if begin == end && (begin == 0 || begin == len(text)) {
			continue
		}
		pieces = append(pieces, text[start:begin])
		start = end
	}
	return append(pieces, text[start:])
}

// Replacement is a replacement read against a pattern.
type Replacement []replacementPiece

// replacementPiece is literal text, or the text of a group.
type replacementPiece struct {
	text string
	// group is the group's number, or -1 for literal text.
	group int
}

// Replace returns a text with every match replaced.
//
// A group that took no part in a match is empty text.
func (pattern *Pattern) Replace(text string, replacement Replacement) string {
	var out strings.Builder
	start := 0
	for _, spans := range pattern.All(text) {
		out.WriteString(text[start:spans[0]])
		for _, piece := range replacement {
			if piece.group < 0 {
				out.WriteString(piece.text)
				continue
			}
			if from := spans[2*piece.group]; from >= 0 {
				out.WriteString(text[from:spans[2*piece.group+1]])
			}
		}
		start = spans[1]
	}
	out.WriteString(text[start:])
	return out.String()
}

// Replacement reads a replacement against the pattern.
//
// A $ and digits, as many as follow, is the group with that number.
// ${number} and ${name} are a group too, and $$ is one $.
// Any other $ is refused, and so is a group the pattern does not have.
// Everything else is literal, a backslash included.
// The error is a *ReplacementError.
func (pattern *Pattern) Replacement(replacement string) (Replacement, error) {
	var pieces Replacement
	var literal strings.Builder
	flush := func() {
		if literal.Len() > 0 {
			pieces = append(pieces,
				replacementPiece{text: literal.String(), group: -1})
			literal.Reset()
		}
	}
	// The grammar is all ASCII, and no byte of a longer UTF-8 sequence
	// is ASCII, so the replacement is read byte by byte.
	index := 0
	for index < len(replacement) {
		char := replacement[index]
		if char != '$' {
			literal.WriteByte(char)
			index++
			continue
		}
		if strings.HasPrefix(replacement[index+1:], "$") {
			literal.WriteByte('$')
			index += 2
			continue
		}
		group, end, err := pattern.replacementGroup(replacement, index)
		if err != nil {
			return nil, err
		}
		flush()
		pieces = append(pieces, replacementPiece{group: group})
		index = end
	}
	flush()
	return pieces, nil
}

// replacementGroup reads the group that a $ in a replacement names.
//
// It returns the group's number and the offset past what names it.
func (pattern *Pattern) replacementGroup(
	replacement string,
	index int,
) (int, int, error) {
	rest := replacement[index+1:]
	switch {
	case rest != "" && isDigit(rune(rest[0])):
		end := index + 1
		for end < len(replacement) && isDigit(rune(replacement[end])) {
			end++
		}
		return pattern.groupNumber(replacement[index+1:end], end)
	case strings.HasPrefix(rest, "{"):
		closing := strings.IndexByte(rest, '}')
		if closing < 0 {
			return 0, 0, &ReplacementError{"a ${ without its }"}
		}
		inside := rest[1:closing]
		end := index + 1 + closing + 1
		if inside != "" && strings.Trim(inside, "0123456789") == "" {
			return pattern.groupNumber(inside, end)
		}
		if validName(inside) {
			group := pattern.matcher.SubexpIndex(inside)
			if group < 0 {
				return 0, 0, &ReplacementError{"no group named " + inside}
			}
			return group, end, nil
		}
		return 0, 0, &ReplacementError{
			"${" + inside + "} is not a group number or name"}
	}
	return 0, 0, &ReplacementError{
		"a $ must be followed by a group number, a {, or another $"}
}

// groupNumber returns the group that digits name, if the pattern has it.
func (pattern *Pattern) groupNumber(digits string, end int) (int, int, error) {
	digits = strings.TrimLeft(digits, "0")
	if digits == "" {
		return 0, end, nil
	}
	group, err := strconv.Atoi(digits)
	if err != nil || group > pattern.Groups() {
		return 0, 0, &ReplacementError{"no group " + digits}
	}
	return group, end, nil
}

// categories are the general categories \p{..} takes, by short name.
//
// Cn is the unassigned code points and is part of C, and LC is
// the cased letters, Lu, Ll, and Lt, as Go's regexp has them.
var categories = func() map[string]bool {
	names := map[string]bool{}
	for _, name := range strings.Fields(
		"C Cc Cf Cn Co Cs  L LC Ll Lm Lo Lt Lu  M Mc Me Mn  N Nd Nl No" +
			"  P Pc Pd Pe Pf Pi Po Ps  S Sc Sk Sm So  Z Zl Zp Zs") {
		names[name] = true
	}
	return names
}()

// controlEscapes are the escapes for control characters, by letter.
var controlEscapes = map[rune]rune{
	'a': '\a',
	'f': '\f',
	't': '\t',
	'n': '\n',
	'r': '\r',
	'v': '\v',
}

// refusedEscapes say why an escape is refused, by its letter.
//
// Each is an escape that the dialect has another spelling for.
var refusedEscapes = map[rune]string{
	'Q': `\Q...\E is not available; use regex.escape`,
	'E': `\Q...\E is not available; use regex.escape`,
	'Z': `\Z is not available; write \z`,
	'u': `\u is not available; write \x{...}`,
	'U': `\U is not available; write \x{...}`,
	'N': `\N is not available; write \x{...}`,
}

// refusedGroups say why a group construct is refused.
//
// Each is found by what follows its (?. A longer opening comes before
// a shorter one that it starts with.
var refusedGroups = []struct{ opening, reason string }{
	{"<=", "lookbehind is not available"},
	{"<!", "lookbehind is not available"},
	{"=", "lookahead is not available"},
	{"!", "lookahead is not available"},
	{">", "atomic groups are not available"},
	{"#", "comments are not available"},
	{"(", "conditionals are not available"},
	{"P=", "backreferences are not available"},
	{"'", "a named group is written (?P<name>...) or (?<name>...)"},
}

// The flags a flag group may turn on or off, and the ones it refuses.
const (
	flagLetters  = "ims"
	refusedFlags = "xaLuU"
)

// The messages of two refusals.
//
// notACount is for a brace that does not begin a count. emptyLoop is
// for a loop whose body can match empty text.
const (
	notACount = `a { that does not begin a count must be written \{`
	emptyLoop = "a part that can match empty text cannot be repeated" +
		" more than once; write it to need a character," +
		" as (?:a+|b)* rather than (?:a*|b)*"
)

// part is what the check needs to know of a part of a pattern.
type part struct {
	// nullable is whether the part can match empty text.
	nullable bool
	// weight is the largest product of counts along a nesting path.
	weight int
}

var (
	// character is a part that matches one character.
	character = part{nullable: false, weight: 1}
	// position is a part that matches a place between characters.
	position = part{nullable: true, weight: 1}
)

// respelling is a span of the pattern that Go reads under another spelling.
type respelling struct {
	start, end int
	text       string
}

// checker reads a pattern by recursive descent.
//
// It refuses what the dialect refuses. A refusal stops the read
// with a panic of a *Refusal, which check recovers.
// Nothing else in the checker panics.
type checker struct {
	pattern []rune
	// at is the code point being read.
	at int
	// names are the group names read so far.
	names map[string]bool
	// depth is how many groups are open at the code point being read.
	depth int
	// respellings are the counts written with leading zeros.
	//
	// Go's regexp reads such a count as literal text, so it gets
	// the count without them.
	respellings []respelling
}

// check returns a pattern as Go's regexp is to read it, or the refusal.
func check(pattern string) (spelled string, err error) {
	// A byte that is not UTF-8 would read as U+FFFD, and the pattern
	// spelled for Go would then match that character.
	for index, count := 0, 0; index < len(pattern); count++ {
		char, size := utf8.DecodeRuneInString(pattern[index:])
		if char == utf8.RuneError && size == 1 {
			return "", refuse(count, "a pattern must be valid UTF-8")
		}
		index += size
	}
	reader := &checker{pattern: []rune(pattern), names: map[string]bool{}}
	defer func() {
		if recovered := recover(); recovered != nil {
			refusal, ok := recovered.(*Refusal)
			if !ok {
				panic(recovered)
			}
			spelled, err = "", refusal
		}
	}()
	reader.choice()
	if reader.at < len(reader.pattern) {
		panic(refuse(reader.at, "unexpected )"))
	}
	return reader.spelled(), nil
}

// refuse returns a refusal for the checker to panic with.
func refuse(offset int, message string) *Refusal {
	return &Refusal{Message: message, Offset: offset}
}

// spelled returns the pattern with each respelling in place.
func (reader *checker) spelled() string {
	if len(reader.respellings) == 0 {
		return string(reader.pattern)
	}
	var out strings.Builder
	last := 0
	for _, respelled := range reader.respellings {
		out.WriteString(string(reader.pattern[last:respelled.start]))
		out.WriteString(respelled.text)
		last = respelled.end
	}
	out.WriteString(string(reader.pattern[last:]))
	return out.String()
}

// peek returns the code point some way ahead, or pastEnd.
func (reader *checker) peek(ahead int) rune {
	return reader.charAt(reader.at + ahead)
}

// charAt returns the code point at an offset, or pastEnd.
func (reader *checker) charAt(index int) rune {
	if index < len(reader.pattern) {
		return reader.pattern[index]
	}
	return pastEnd
}

// startsWith reports whether the pattern holds a text at an offset.
func (reader *checker) startsWith(index int, text string) bool {
	for _, char := range text {
		if reader.charAt(index) != char {
			return false
		}
		index++
	}
	return true
}

// find returns the offset of a code point at or past an offset, or -1.
func (reader *checker) find(char rune, from int) int {
	for index := from; index < len(reader.pattern); index++ {
		if reader.pattern[index] == char {
			return index
		}
	}
	return -1
}

// digitsEnd returns the offset past a run of ASCII digits.
func (reader *checker) digitsEnd(index int) int {
	for isDigit(reader.charAt(index)) {
		index++
	}
	return index
}

// choice reads alternatives up to a ) or the end.
func (reader *checker) choice() part {
	var result part
	for {
		option := reader.sequence()
		result.nullable = result.nullable || option.nullable
		result.weight = max(result.weight, option.weight)
		if reader.peek(0) != '|' {
			return result
		}
		reader.at++
	}
}

// sequence reads parts up to a |, a ), or the end.
//
// A flag group without a colon is no part: it changes the flags
// to the end of the group it is in, across a |, and Go's regexp
// reads it so.
func (reader *checker) sequence() part {
	result := part{nullable: true}
	items := 0
	for {
		char := reader.peek(0)
		if char == pastEnd || char == '|' || char == ')' {
			break
		}
		if char == '(' && reader.peek(1) == '?' && reader.flagGroup() {
			if reader.repeatsHere() {
				panic(refuse(reader.at, "a flag group cannot be repeated"))
			}
			continue
		}
		item := reader.repetition(reader.atom())
		result.nullable = result.nullable && item.nullable
		if items == 0 || item.weight > result.weight {
			result.weight = item.weight
		}
		items++
	}
	if items == 0 {
		result.weight = 1
	}
	return result
}

// flagGroup reads a (?flags) group, and reports whether one was there.
func (reader *checker) flagGroup() bool {
	end, closer, found := reader.flagsAhead(reader.at + 2)
	if !found || closer != ')' {
		return false
	}
	reader.at = end + 1
	return true
}

// flagsAhead reads the flag letters of a group, if some begin at an offset.
//
// It returns the offset of the ) or : that ends them, and which of the two
// it is. It reports no letters when neither a letter nor a - begins there.
func (reader *checker) flagsAhead(start int) (int, rune, bool) {
	index := start
	seen := map[rune]bool{}
	turningOn := true
	afterDash := 0
	for index < len(reader.pattern) {
		char := reader.pattern[index]
		if char == ')' || char == ':' {
			break
		}
		switch {
		case char == '-' && turningOn:
			turningOn = false
		case strings.ContainsRune(flagLetters, char):
			if seen[char] {
				panic(refuse(index,
					fmt.Sprintf("flag %c is given twice", char)))
			}
			seen[char] = true
			if !turningOn {
				afterDash++
			}
		case strings.ContainsRune(refusedFlags, char):
			panic(refuse(index, fmt.Sprintf("flag %c is not available", char)))
		case index == start:
			return 0, 0, false
		default:
			panic(refuse(start-2, "unknown flag group"))
		}
		index++
	}
	if index == start {
		if reader.charAt(index) == ')' {
			panic(refuse(start-2, "a flag group needs a flag"))
		}
		return 0, 0, false
	}
	if index >= len(reader.pattern) {
		panic(refuse(start-2, "missing )"))
	}
	if !turningOn && afterDash == 0 {
		panic(refuse(start-2, "a - in a flag group needs a flag after it"))
	}
	return index, reader.pattern[index], true
}

// repetition reads the repetition after an atom, if there is one.
//
// An atom that can match empty text may repeat at most once, as with
// ? or {0,1}. Past that, Python's re stops a loop at the first turn
// that matches empty and Go's regexp does not, so the two would match
// different text. A { that begins no count is for atom to refuse.
func (reader *checker) repetition(atom part) part {
	if !reader.repeatsHere() {
		return atom
	}
	char := reader.peek(0)
	start := reader.at
	low, high := 0, -1
	switch char {
	case '{':
		low, high = reader.count()
	case '+':
		low = 1
		reader.at++
	case '?':
		high = 1
		reader.at++
	default:
		reader.at++
	}
	if reader.peek(0) == '?' {
		reader.at++
	}
	repeated := part{nullable: low == 0 || atom.nullable, weight: atom.weight}
	if char == '{' {
		// Go's regexp counts {0,} as it counts *: not at all.
		bound := high
		if bound < 0 {
			bound = max(low, 1)
		}
		repeated.weight = bound * atom.weight
		if repeated.weight > mostCount {
			panic(refuse(start,
				"nested repetition counts multiply past 1000"))
		}
	}
	if (high < 0 || high > 1) && atom.nullable {
		panic(refuse(start, emptyLoop))
	}
	if reader.repeatsHere() {
		panic(refuse(reader.at, "nested repetition operator"))
	}
	return repeated
}

// count reads a {n}, {n,}, or {n,m}, and returns n and m.
//
// m is -1 for {n,}, and n for {n}.
func (reader *checker) count() (int, int) {
	start := reader.at
	index := start + 1
	lowEnd := reader.digitsEnd(index)
	if lowEnd == index {
		panic(refuse(start, notACount))
	}
	low := countValue(reader.pattern[index:lowEnd])
	high := low
	spelled := strconv.Itoa(low)
	index = lowEnd
	if reader.charAt(index) == ',' {
		index++
		highEnd := reader.digitsEnd(index)
		high = -1
		spelled += ","
		if highEnd > index {
			high = countValue(reader.pattern[index:highEnd])
			spelled += strconv.Itoa(high)
		}
		index = highEnd
	}
	if reader.charAt(index) != '}' {
		panic(refuse(start, notACount))
	}
	if low > mostCount || high > mostCount {
		panic(refuse(start, "a repetition count above 1000"))
	}
	if high >= 0 && high < low {
		panic(refuse(start, "a repetition count whose range is reversed"))
	}
	reader.at = index + 1
	spelled = "{" + spelled + "}"
	if spelled != string(reader.pattern[start:reader.at]) {
		reader.respellings = append(reader.respellings,
			respelling{start: start, end: reader.at, text: spelled})
	}
	return low, high
}

// countValue returns the number that ASCII digits spell.
//
// A number above the largest count is one past it,
// so that it cannot overflow.
func countValue(digits []rune) int {
	value := 0
	for _, digit := range digits {
		value = min(value*10+int(digit-'0'), mostCount+1)
	}
	return value
}

// repeatsHere reports whether a repetition begins where the read is.
//
// A { counts when a digit follows it.
// Whether it is a whole count is for count to say.
func (reader *checker) repeatsHere() bool {
	char := reader.peek(0)
	if char == '{' {
		return isDigit(reader.peek(1))
	}
	return char == '*' || char == '+' || char == '?'
}

// atom reads one atom: a character, a class, a place, or a group.
func (reader *checker) atom() part {
	char := reader.peek(0)
	start := reader.at
	switch char {
	case '(':
		return reader.group()
	case '[':
		reader.class()
		return character
	}
	if reader.repeatsHere() {
		panic(refuse(start, "missing argument to repetition operator"))
	}
	if char == '{' {
		panic(refuse(start, notACount))
	}
	reader.at++
	switch char {
	case '^', '$':
		return position
	case '\\':
		return reader.escape(start)
	}
	return character
}

// escape reads what follows a backslash outside a class.
func (reader *checker) escape(start int) part {
	switch reader.peek(0) {
	case 'A', 'z', 'b', 'B':
		reader.at++
		return position
	}
	reader.escaped(start)
	return character
}

// escaped reads an escape that stands for a character or a set of them.
//
// It returns the character, and whether the escape is a set instead:
// \d, \s, \w, \p{..}, and their capitals.
func (reader *checker) escaped(start int) (rune, bool) {
	char := reader.peek(0)
	if char == pastEnd {
		panic(refuse(start, `a \ at the end of the pattern`))
	}
	reader.at++
	if control, ok := controlEscapes[char]; ok {
		return control, false
	}
	switch {
	case strings.ContainsRune("dDsSwW", char):
		return 0, true
	case char == 'p' || char == 'P':
		reader.category(start)
		return 0, true
	case char == 'x':
		return reader.hexEscape(start), false
	case char < utf8.RuneSelf && !isDigit(char) && !isLetter(char):
		return char, false
	case isDigit(char):
		panic(refuse(start,
			"backreferences and octal escapes are not available"))
	}
	if reason, ok := refusedEscapes[char]; ok {
		panic(refuse(start, reason))
	}
	if char >= utf8.RuneSelf {
		panic(refuse(start, `a \ before a character that is not ASCII`))
	}
	panic(refuse(start, fmt.Sprintf(`\%c is not available`, char)))
}

// category reads the {Name} of a \p or a \P.
//
// The name is a general category's short name or Any,
// and a ^ before it complements it, as Go's regexp has it.
func (reader *checker) category(start int) {
	if reader.peek(0) != '{' {
		panic(refuse(start, `a category is written in braces, as \p{L}`))
	}
	closing := reader.find('}', reader.at)
	if closing < 0 {
		panic(refuse(start, "missing } after a category"))
	}
	name := string(reader.pattern[reader.at+1 : closing])
	name = strings.TrimPrefix(name, "^")
	if name != "Any" && !categories[name] {
		panic(refuse(start, fmt.Sprintf(
			`no general category %s: \p{..} takes a short name,`+
				" such as L or Lu, or Any", quoted(name))))
	}
	reader.at = closing + 1
}

// hexEscape reads the digits of a \x escape, past the x.
func (reader *checker) hexEscape(start int) rune {
	var digits []rune
	if reader.peek(0) == '{' {
		closing := reader.find('}', reader.at)
		if closing >= 0 {
			digits = reader.pattern[reader.at+1 : closing]
		}
		if len(digits) == 0 || !allHex(digits) {
			panic(refuse(start, `a \x{...} needs hex digits and a }`))
		}
		reader.at = closing + 1
	} else {
		end := min(reader.at+2, len(reader.pattern))
		digits = reader.pattern[reader.at:end]
		if len(digits) != 2 || !allHex(digits) {
			panic(refuse(start, `a \x needs two hex digits`))
		}
		reader.at += 2
	}
	point := 0
	for _, digit := range digits {
		point = min(point*16+hexValue(digit), lastPoint+1)
	}
	if point > lastPoint {
		panic(refuse(start, `a \x escape above 10FFFF`))
	}
	if surrogateFirst <= point && point <= surrogateLast {
		panic(refuse(start, `a \x escape naming a surrogate`))
	}
	return rune(point)
}

// group reads a group, from its ( to its ).
func (reader *checker) group() part {
	start := reader.at
	reader.depth++
	if reader.depth > mostDepth {
		panic(refuse(start, "groups nest more than 100 deep"))
	}
	reader.at++
	if reader.peek(0) == '?' {
		after := reader.at + 1
		for _, refused := range refusedGroups {
			if reader.startsWith(after, refused.opening) {
				panic(refuse(start, refused.reason))
			}
		}
		switch {
		case reader.startsWith(after, ":"):
			reader.at += 2
		case reader.startsWith(after, "P<"):
			reader.at += 3
			reader.groupName(start)
		case reader.startsWith(after, "<"):
			reader.at += 2
			reader.groupName(start)
		default:
			end, _, found := reader.flagsAhead(after)
			if !found {
				panic(refuse(start, "unknown group construct"))
			}
			reader.at = end + 1
		}
	}
	body := reader.choice()
	if reader.peek(0) != ')' {
		panic(refuse(start, "missing )"))
	}
	reader.at++
	reader.depth--
	return body
}

// groupName reads a group's name and the > after it.
func (reader *checker) groupName(start int) {
	closing := reader.find('>', reader.at)
	name := ""
	if closing >= 0 {
		name = string(reader.pattern[reader.at:closing])
	}
	if !validName(name) {
		panic(refuse(start, "a group name is ASCII letters, digits,"+
			" and underscores, not starting with a digit"))
	}
	if reader.names[name] {
		panic(refuse(start, fmt.Sprintf("group name %s is used twice", name)))
	}
	reader.names[name] = true
	reader.at = closing + 1
}

// class reads a class, from its [ to its ].
func (reader *checker) class() {
	start := reader.at
	reader.at++
	if reader.peek(0) == '^' {
		reader.at++
	}
	first := true
	for {
		char := reader.peek(0)
		if char == pastEnd {
			panic(refuse(start, "missing ]"))
		}
		if char == ']' && !first {
			reader.at++
			return
		}
		reader.classPlace(first)
		itemStart := reader.at
		low, isSet := reader.classAtom()
		first = false
		if isSet {
			continue
		}
		after := reader.peek(1)
		if reader.peek(0) == '-' && after != ']' && after != pastEnd {
			reader.at++
			reader.classPlace(false)
			high, highIsSet := reader.classAtom()
			if highIsSet {
				panic(refuse(itemStart, "a range cannot end in a class"))
			}
			if high < low {
				panic(refuse(itemStart, "a range whose ends are reversed"))
			}
		}
	}
}

// classPlace refuses a [ or a - that a class does not take where it is.
//
// A [ must be escaped. A - must be first, last, or escaped, and
// the end of the pattern does not make it last: that is a missing ].
func (reader *checker) classPlace(first bool) {
	switch reader.peek(0) {
	case '[':
		panic(refuse(reader.at, `a [ inside a class must be written \[`))
	case '-':
		after := reader.peek(1)
		if !first && after != ']' && after != pastEnd {
			panic(refuse(reader.at,
				`a - inside a class must be first, last, or written \-`))
		}
	}
}

// classAtom reads one character, or one escape, inside a class.
//
// It returns the character, and whether the escape is a set instead.
// An escape for a place, such as \b or \z, is refused: a class holds
// characters.
func (reader *checker) classAtom() (rune, bool) {
	char := reader.peek(0)
	start := reader.at
	reader.at++
	if char != '\\' {
		return char, false
	}
	if place := reader.peek(0); strings.ContainsRune("bBAzZ", place) {
		panic(refuse(start,
			fmt.Sprintf(`\%c inside a class is not available`, place)))
	}
	return reader.escaped(start)
}

// isDigit reports whether a code point is an ASCII digit.
func isDigit(char rune) bool { return '0' <= char && char <= '9' }

// isLetter reports whether a code point is an ASCII letter.
func isLetter(char rune) bool {
	return 'a' <= char && char <= 'z' || 'A' <= char && char <= 'Z'
}

// allHex reports whether every code point is an ASCII hex digit.
func allHex(digits []rune) bool {
	for _, digit := range digits {
		if hexValue(digit) < 0 {
			return false
		}
	}
	return true
}

// hexValue returns the value of an ASCII hex digit, or -1.
func hexValue(digit rune) int {
	switch {
	case isDigit(digit):
		return int(digit - '0')
	case 'a' <= digit && digit <= 'f':
		return int(digit-'a') + 10
	case 'A' <= digit && digit <= 'F':
		return int(digit-'A') + 10
	}
	return -1
}

// validName reports whether a text is a valid group name.
//
// A name is ASCII letters, digits, and underscores, and does not start
// with a digit.
func validName(name string) bool {
	if name == "" || isDigit(rune(name[0])) {
		return false
	}
	for _, char := range name {
		if !isDigit(char) && !isLetter(char) && char != '_' {
			return false
		}
	}
	return true
}

// quoted returns a name in quotes, as Python's repr writes a string.
//
// A refusal then reads as the one s-reports gives.
func quoted(name string) string {
	quote := '\''
	if strings.ContainsRune(name, '\'') && !strings.ContainsRune(name, '"') {
		quote = '"'
	}
	var out strings.Builder
	out.WriteRune(quote)
	for _, char := range name {
		switch {
		case char == '\\' || char == quote:
			out.WriteRune('\\')
			out.WriteRune(char)
		case char == '\n':
			out.WriteString(`\n`)
		case char == '\r':
			out.WriteString(`\r`)
		case char == '\t':
			out.WriteString(`\t`)
		case unicode.IsPrint(char):
			out.WriteRune(char)
		case char <= 0xFF:
			fmt.Fprintf(&out, `\x%02x`, char)
		case char <= 0xFFFF:
			fmt.Fprintf(&out, `\u%04x`, char)
		default:
			fmt.Fprintf(&out, `\U%08x`, char)
		}
	}
	out.WriteRune(quote)
	return out.String()
}

// Package datefmt writes a time by strftime directives, and reads one back.
//
// doc/expressions.md#date-formats gives every date format
// a template spells the same eighteen directives: strftime,
// a time's .format, time.parse_time, and the format of a date
// or datetime parameter or member. Writing is C's strftime
// and reading is Python's strptime, with the two differences
// that keep a report the same on every machine that builds it:
// the names are English whatever the locale, and a digit is
// an ASCII digit.
//
// Text outside a directive is literal, %% included, and a format needs
// at least one directive. One with none would write the same text for
// every time, and a Go reference-time layout, which a template may still
// carry from before, is such a format: 02.01.2006 is refused, not written.
package datefmt

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	gotime "time"
)

// Write returns a time as a format spells it.
//
// The time is written in its own location.
func Write(spec string, when gotime.Time) (string, error) {
	compiled, err := lookup(spec)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	for _, piece := range compiled.chunks {
		if piece.directive == 0 {
			out.WriteString(piece.text)
			continue
		}
		out.WriteString(writers[piece.directive](when))
	}
	return out.String(), nil
}

// Check refuses a format that cannot read a time.
//
// It reads no time. It refuses a directive that is not one
// of the eighteen, a % at the end of the format, a format
// with no directive, and a format that names a directive twice.
func Check(spec string) error {
	compiled, err := lookup(spec)
	if err != nil {
		return err
	}
	_, err = compiled.reader()
	return err
}

// Read returns the time a format reads out of some text.
//
// A field the format does not read is Python's default for it:
// the year 1900, January, the first, and midnight. A format with
// no zone directive leaves the text a wall clock, which is read
// in location; one with %z takes the offset from the text, and one
// with %Z takes UTC from a name that spells it and location from
// any other name.
func Read(spec, text string, location *gotime.Location) (gotime.Time, error) {
	compiled, err := lookup(spec)
	if err != nil {
		return gotime.Time{}, err
	}
	pattern, err := compiled.reader()
	if err != nil {
		return gotime.Time{}, err
	}
	refused := func(reason string) error {
		return fmt.Errorf("cannot parse %s as a time: %s", quote(text), reason)
	}
	found := pattern.FindStringSubmatchIndex(text)
	if found == nil {
		return gotime.Time{}, refused("it does not match " + quote(spec))
	}
	if end := found[1]; end != len(text) {
		return gotime.Time{}, refused(quote(text[end:]) + " is left over")
	}
	fields := map[rune]string{}
	for index, name := range pattern.SubexpNames() {
		if len(name) != 1 || found[2*index] < 0 {
			continue
		}
		fields[rune(name[0])] = text[found[2*index]:found[2*index+1]]
	}
	when, err := assemble(fields, location)
	if err != nil {
		return gotime.Time{}, refused(err.Error())
	}
	if year := when.UTC().Year(); year < 1 || year > 9999 {
		return gotime.Time{}, refused(
			"it is outside the years 1 to 9999 in UTC")
	}
	return when, nil
}

// chunk is a directive, or literal text where directive is zero.
type chunk struct {
	directive rune
	text      string
}

// format is a format split into chunks.
//
// It compiles the pattern that reads it on the first read.
type format struct {
	spec    string
	chunks  []chunk
	once    sync.Once
	pattern *regexp.Regexp
	failure error
}

// formatsKept is how many formats are kept split and compiled.
//
// A report uses a handful, and writes or reads a time with one of them
// per value, so the table is emptied rather than ordered when it fills.
const formatsKept = 256

var (
	keptMutex sync.Mutex
	kept      = map[string]*format{}
)

// lookup returns a format split into chunks, from the table where it can.
func lookup(spec string) (*format, error) {
	keptMutex.Lock()
	compiled, ok := kept[spec]
	keptMutex.Unlock()
	if ok {
		return compiled, nil
	}
	chunks, err := split(spec)
	if err != nil {
		return nil, err
	}
	compiled = &format{spec: spec, chunks: chunks}
	keptMutex.Lock()
	if len(kept) >= formatsKept {
		kept = map[string]*format{}
	}
	kept[spec] = compiled
	keptMutex.Unlock()
	return compiled, nil
}

// split returns a format as a run of chunks.
//
// Each chunk is a directive or literal text. %% is a literal %.
func split(spec string) ([]chunk, error) {
	var chunks []chunk
	var literal strings.Builder
	runes := []rune(spec)
	for index := 0; index < len(runes); index++ {
		char := runes[index]
		if char != '%' {
			literal.WriteRune(char)
			continue
		}
		if index+1 >= len(runes) {
			return nil, fmt.Errorf("a trailing %% in %s", quote(spec))
		}
		index++
		directive := runes[index]
		if directive == '%' {
			literal.WriteByte('%')
			continue
		}
		if writers[directive] == nil {
			return nil, fmt.Errorf("unknown directive %%%c in %s",
				directive, quote(spec))
		}
		if literal.Len() > 0 {
			chunks = append(chunks, chunk{text: literal.String()})
			literal.Reset()
		}
		chunks = append(chunks, chunk{
			directive: directive,
			text:      "%" + string(directive),
		})
	}
	if literal.Len() > 0 {
		chunks = append(chunks, chunk{text: literal.String()})
	}
	if !slices.ContainsFunc(chunks, func(piece chunk) bool {
		return piece.directive != 0
	}) {
		return nil, fmt.Errorf("no directive in %s: a date format names "+
			"its fields, as %%d.%%m.%%Y does", quote(spec))
	}
	return chunks, nil
}

// reader returns the pattern a format reads a time with.
//
// A format that names a directive twice cannot read a time,
// since a value cannot answer one field twice.
func (compiled *format) reader() (*regexp.Regexp, error) {
	compiled.once.Do(func() {
		compiled.pattern, compiled.failure = compiled.compile()
	})
	return compiled.pattern, compiled.failure
}

func (compiled *format) compile() (*regexp.Regexp, error) {
	var source strings.Builder
	source.WriteString(`^(?:`)
	seen := map[rune]bool{}
	chunks := compiled.chunks
	for position, piece := range chunks {
		if piece.directive == 0 {
			source.WriteString(literalPattern(piece.text))
			continue
		}
		if seen[piece.directive] {
			return nil, fmt.Errorf(
				"%%%c appears twice in %s, and a time is read once",
				piece.directive, quote(compiled.spec))
		}
		seen[piece.directive] = true
		// A number another number touches, before or after,
		// is read at its full width.
		before := position > 0 && isNumeric(chunks[position-1].directive)
		after := position+1 < len(chunks) &&
			isNumeric(chunks[position+1].directive)
		touching := before || after
		if wide, ok := fullWidth[piece.directive]; ok && touching {
			source.WriteString(wide)
		} else {
			source.WriteString(readers[piece.directive])
		}
	}
	source.WriteString(`)`)
	return regexp.Compile(source.String())
}

// isNumeric tells if a directive reads a number.
//
// A number beside a numeric directive is read at its full width.
func isNumeric(directive rune) bool {
	_, ok := fullWidth[directive]
	return ok
}

// whitespace is what Python calls whitespace in an ASCII pattern.
//
// It includes the vertical tab, which Go's \s leaves out.
const whitespace = `[\t\n\v\f\r ]`

var whitespaceRun = regexp.MustCompile(whitespace + `+`)

// literalPattern returns the pattern that reads a format's literal text.
//
// A run of whitespace reads any run of whitespace, as it does in Python's
// strptime, so `%d %B` reads a date that a column of fixed width padded.
// Everything else reads itself, an ASCII letter in either case.
func literalPattern(text string) string {
	var out strings.Builder
	last := 0
	for _, run := range whitespaceRun.FindAllStringIndex(text, -1) {
		out.WriteString(foldCase(regexp.QuoteMeta(text[last:run[0]])))
		out.WriteString(whitespace + `+`)
		last = run[1]
	}
	out.WriteString(foldCase(regexp.QuoteMeta(text[last:])))
	return out.String()
}

// foldCase returns a pattern that reads each ASCII letter in either case.
//
// Python reads a format's names and literals with IGNORECASE and ASCII,
// which folds the ASCII letters and nothing else. Go's (?i) would fold
// by Unicode, and match the Kelvin sign for a k, so the classes are
// spelled out. The pattern holds no escaped letter, since QuoteMeta
// escapes none and a name is made of letters alone.
func foldCase(pattern string) string {
	var out strings.Builder
	for _, char := range pattern {
		lower, upper := char|0x20, char&^0x20
		if char < 0x80 && lower >= 'a' && lower <= 'z' {
			out.WriteString("[" + string(lower) + string(upper) + "]")
			continue
		}
		out.WriteRune(char)
	}
	return out.String()
}

// namesPattern returns the pattern that reads one of a set of names.
//
// The longest name is tried first, as Python's strptime tries it,
// so that no name stops short at a shorter one it begins with.
func namesPattern(directive string, names []string) string {
	ordered := slices.Clone(names)
	slices.SortStableFunc(ordered, func(one, other string) int {
		return len(other) - len(one)
	})
	folded := make([]string, len(ordered))
	for index, name := range ordered {
		folded[index] = foldCase(name)
	}
	return `(?P<` + directive + `>` + strings.Join(folded, "|") + `)`
}

// readers are the patterns each directive reads.
//
// The numeric patterns are Python's own, alternatives and all, which
// take a number with its leading zero or without. Go's regexp prefers
// the earlier alternative as Python's does, so the two read the same
// text the same way.
var readers = map[rune]string{
	'Y': `(?P<Y>\d\d\d\d)`,
	'y': `(?P<y>\d\d)`,
	'm': `(?P<m>1[0-2]|0[1-9]|[1-9])`,
	'd': `(?P<d>3[01]|[12]\d|0[1-9]|[1-9]| [1-9])`,
	'H': `(?P<H>2[0-3]|[01]\d|\d| \d)`,
	'I': `(?P<I>1[0-2]|0[1-9]|[1-9]| [1-9])`,
	'M': `(?P<M>[0-5]\d|\d)`,
	'S': `(?P<S>6[01]|[0-5]\d|\d)`,
	'f': `(?P<f>\d{1,6})`,
	'j': `(?P<j>36[0-6]|3[0-5]\d|[12]\d\d|0[1-9]\d|00[1-9]` +
		`|[1-9]\d|0[1-9]|[1-9])`,
	'B': namesPattern("B", longMonths),
	'b': namesPattern("b", shortNames(longMonths)),
	'A': namesPattern("A", longWeekdays),
	'a': namesPattern("a", shortNames(longWeekdays)),
	'p': `(?P<p>` + foldCase("AM") + `|` + foldCase("PM") + `)`,
	'Z': `(?P<Z>[A-Za-z]+)`,
	// A capital Z alone is UTC. Otherwise a sign, hours and minutes,
	// and optionally seconds, with a colon between all of them or none.
	'z': `(?P<z>Z` +
		`|[+-]\d\d:[0-5]\d(?::[0-5]\d)?` +
		`|[+-]\d\d[0-5]\d(?:[0-5]\d)?)`,
}

// fullWidth is what a number reads when another number touches it.
//
// A number touches another when nothing is between them, before or
// after. It is then read at its full width, leading zero and all.
// Python's patterns would end it wherever the rest still matches,
// and so read `1012005` by `%d%m%Y` as 10 January, where the text is
// as likely the number 01012005 with its zero lost. At full width
// it is refused. The last number of the run is held to it too:
// were it let off, `%H%M` would read `105`, which is 01:05 with
// its zero lost, as 10:05. A space still pads a day or an hour,
// which keeps it two wide.
var fullWidth = map[rune]string{
	'Y': readers['Y'],
	'y': readers['y'],
	'm': `(?P<m>1[0-2]|0[1-9])`,
	'd': `(?P<d>3[01]|[12]\d|0[1-9]| [1-9])`,
	'H': `(?P<H>2[0-3]|[01]\d| \d)`,
	'I': `(?P<I>1[0-2]|0[1-9]| [1-9])`,
	'M': `(?P<M>[0-5]\d)`,
	'S': `(?P<S>6[01]|[0-5]\d)`,
	'f': `(?P<f>\d{6})`,
	'j': `(?P<j>36[0-6]|3[0-5]\d|[12]\d\d|0[1-9]\d|00[1-9])`,
}

// writers are what each directive writes.
var writers = map[rune]func(gotime.Time) string{
	'Y': func(when gotime.Time) string {
		return fmt.Sprintf("%04d", when.Year())
	},
	'y': func(when gotime.Time) string {
		return fmt.Sprintf("%02d", (when.Year()%100+100)%100)
	},
	'm': func(when gotime.Time) string { return twoDigits(int(when.Month())) },
	'd': func(when gotime.Time) string { return twoDigits(when.Day()) },
	'H': func(when gotime.Time) string { return twoDigits(when.Hour()) },
	'I': func(when gotime.Time) string {
		hour := when.Hour() % 12
		if hour == 0 {
			hour = 12
		}
		return twoDigits(hour)
	},
	'M': func(when gotime.Time) string { return twoDigits(when.Minute()) },
	'S': func(when gotime.Time) string { return twoDigits(when.Second()) },
	// Microseconds, cut rather than rounded: Python's datetime holds no more.
	'f': func(when gotime.Time) string {
		return fmt.Sprintf("%06d", when.Nanosecond()/1000)
	},
	'j': func(when gotime.Time) string {
		return fmt.Sprintf("%03d", when.YearDay())
	},
	'B': func(when gotime.Time) string { return longMonths[when.Month()-1] },
	'b': func(when gotime.Time) string {
		return longMonths[when.Month()-1][:3]
	},
	'A': func(when gotime.Time) string { return weekdayName(when) },
	'a': func(when gotime.Time) string { return weekdayName(when)[:3] },
	'p': func(when gotime.Time) string {
		if when.Hour() >= 12 {
			return "PM"
		}
		return "AM"
	},
	'Z': zoneName,
	'z': func(when gotime.Time) string {
		_, offset := when.Zone()
		return offsetText(offset)
	},
}

func twoDigits(value int) string { return fmt.Sprintf("%02d", value) }

var longMonths = []string{
	"January", "February", "March", "April", "May", "June", "July",
	"August", "September", "October", "November", "December",
}

// longWeekdays start on Monday, as Python's weekday() counts.
var longWeekdays = []string{
	"Monday", "Tuesday", "Wednesday", "Thursday",
	"Friday", "Saturday", "Sunday",
}

func shortNames(names []string) []string {
	short := make([]string, len(names))
	for index, name := range names {
		short[index] = name[:3]
	}
	return short
}

func weekdayName(when gotime.Time) string {
	return longWeekdays[(int(when.Weekday())+6)%7]
}

// zoneName returns the abbreviation of a time's zone, or its offset.
//
// The offset is written where the zone has no abbreviation made of
// letters: a fixed offset, which is what a parsed -0700 leaves behind,
// or a zone whose abbreviation is a number.
func zoneName(when gotime.Time) string {
	name, offset := when.Zone()
	if name != "" && strings.Trim(name,
		"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz") == "" {
		return name
	}
	return offsetText(offset)
}

// offsetText returns an offset in hours and minutes, as `+0300` does.
//
// Seconds, which some zones' early offsets had, are left off.
func offsetText(seconds int) string {
	sign := "+"
	if seconds < 0 {
		sign, seconds = "-", -seconds
	}
	return fmt.Sprintf("%s%02d%02d", sign, seconds/3600, seconds/60%60)
}

// utcNames are the zone names %Z reads as UTC.
var utcNames = []string{"UTC", "GMT", "UT", "Z"}

// assemble returns the time a format's fields spell.
func assemble(
	fields map[rune]string,
	location *gotime.Location,
) (gotime.Time, error) {
	number := func(directive rune, fallback int) int {
		text, ok := fields[directive]
		if !ok {
			return fallback
		}
		value, _ := strconv.Atoi(strings.TrimSpace(text))
		return value
	}
	year := number('Y', 1900)
	if _, ok := fields['Y']; !ok {
		if two, ok := fields['y']; ok {
			value, _ := strconv.Atoi(two)
			year = 2000 + value
			if value >= 69 {
				year = 1900 + value
			}
		}
	}
	month := number('m', 1)
	if _, ok := fields['m']; !ok {
		if name, ok := fields['B']; ok {
			month = nameIndex(longMonths, name) + 1
		} else if name, ok := fields['b']; ok {
			month = nameIndex(shortNames(longMonths), name) + 1
		}
	}
	day := number('d', 1)
	hour := number('H', 0)
	if _, ok := fields['I']; ok {
		hour = number('I', 0) % 12
		if strings.EqualFold(fields['p'], "PM") {
			hour += 12
		}
	}
	if _, ok := fields['j']; ok {
		// Checked before it is counted: day 366 of 9999 is past
		// the last date there is, and counting to it would overflow.
		ordinal := number('j', 1)
		length := 365
		if isLeap(year) {
			length = 366
		}
		if ordinal > length {
			return gotime.Time{}, fmt.Errorf("%d has no day %d", year, ordinal)
		}
		if year < 1 || year > 9999 {
			return gotime.Time{}, fmt.Errorf(
				"year %d is outside 1 to 9999", year)
		}
		reading := gotime.Date(year, 1, ordinal, 0, 0, 0, 0, gotime.UTC)
		month, day = int(reading.Month()), reading.Day()
	}
	zone := location
	if text, ok := fields['z']; ok {
		offset := zoneOffset(text)
		if offset >= 86400 || offset <= -86400 {
			return gotime.Time{}, fmt.Errorf(
				"the offset %s is a day or more", text)
		}
		// A zero offset is UTC, as Python's timezone gives it.
		zone = gotime.UTC
		if offset != 0 {
			zone = gotime.FixedZone("", offset)
		}
	} else if name, ok := fields['Z']; ok &&
		slices.Contains(utcNames, strings.ToUpper(name)) {
		zone = gotime.UTC
	}
	minute, second := number('M', 0), number('S', 0)
	microsecond := 0
	if text, ok := fields['f']; ok {
		microsecond, _ = strconv.Atoi(text + strings.Repeat("0", 6-len(text)))
	}
	if err := checkFields(year, month, day, hour, minute, second); err != nil {
		return gotime.Time{}, err
	}
	return gotime.Date(year, gotime.Month(month), day,
		hour, minute, second, microsecond*1000, zone), nil
}

// checkFields says why calendar fields name no time.
//
// The words are this engine's, the ones s-reports uses
// whatever its Python says.
func checkFields(year, month, day, hour, minute, second int) error {
	if year < 1 || year > 9999 {
		return fmt.Errorf("year %d is outside 1 to 9999", year)
	}
	if month < 1 || month > 12 {
		return fmt.Errorf("month %d is outside 1 to 12", month)
	}
	length := gotime.Date(year, gotime.Month(month)+1, 0,
		0, 0, 0, 0, gotime.UTC).Day()
	if day < 1 || day > length {
		return fmt.Errorf("%s %d has no day %d",
			longMonths[month-1], year, day)
	}
	for _, field := range []struct {
		name        string
		value, most int
	}{{"hour", hour, 23}, {"minute", minute, 59}, {"second", second, 59}} {
		if field.value < 0 || field.value > field.most {
			return fmt.Errorf("%s %d is outside 0 to %d",
				field.name, field.value, field.most)
		}
	}
	return nil
}

func isLeap(year int) bool {
	return year%4 == 0 && (year%100 != 0 || year%400 == 0)
}

func nameIndex(names []string, found string) int {
	return slices.IndexFunc(names, func(name string) bool {
		return strings.EqualFold(name, found)
	})
}

// zoneOffset returns the offset %z read, in seconds east of UTC.
func zoneOffset(found string) int {
	if found == "Z" {
		return 0
	}
	digits := strings.ReplaceAll(found[1:], ":", "")
	hours, _ := strconv.Atoi(digits[0:2])
	minutes, _ := strconv.Atoi(digits[2:4])
	seconds := 0
	if len(digits) >= 6 {
		seconds, _ = strconv.Atoi(digits[4:6])
	}
	total := hours*3600 + minutes*60 + seconds
	if found[0] == '-' {
		return -total
	}
	return total
}

// quote writes text as Python's repr writes a string.
//
// A message then reads as s-reports' does: in single quotes, or in
// double quotes where the text holds a single quote and no double one.
func quote(text string) string {
	mark := byte('\'')
	if strings.Contains(text, "'") && !strings.Contains(text, `"`) {
		mark = '"'
	}
	var out strings.Builder
	out.WriteByte(mark)
	for _, char := range text {
		switch {
		case char == '\\':
			out.WriteString(`\\`)
		case char == rune(mark):
			out.WriteString(`\` + string(char))
		case char == '\n':
			out.WriteString(`\n`)
		case char == '\r':
			out.WriteString(`\r`)
		case char == '\t':
			out.WriteString(`\t`)
		case char < 0x20 || char == 0x7f:
			fmt.Fprintf(&out, `\x%02x`, char)
		default:
			out.WriteRune(char)
		}
	}
	out.WriteByte(mark)
	return out.String()
}

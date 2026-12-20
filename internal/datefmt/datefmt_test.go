package datefmt

import (
	"strings"
	"testing"
	gotime "time"
)

// The cases follow s-reports' tests/unit/test_strftime.py,
// so that the two engines are held to the same reading
// of doc/expressions.md#date-formats.

// moment is Tuesday 24 May 2005, 22:53:30 and a little, in UTC.
var moment = gotime.Date(2005, 5, 24, 22, 53, 30, 123_456_789, gotime.UTC)

func written(test *testing.T, spec string, when gotime.Time) string {
	test.Helper()
	text, err := Write(spec, when)
	if err != nil {
		test.Fatalf("Write(%q): %v", spec, err)
	}
	return text
}

func read(test *testing.T, spec, text string) gotime.Time {
	test.Helper()
	when, err := Read(spec, text, gotime.UTC)
	if err != nil {
		test.Fatalf("Read(%q, %q): %v", spec, text, err)
	}
	return when
}

func refused(test *testing.T, err error, want string) {
	test.Helper()
	if err == nil {
		test.Fatalf("want an error containing %q, got none", want)
	}
	if !strings.Contains(err.Error(), want) {
		test.Fatalf("want an error containing %q, got %q", want, err)
	}
}

func riga(test *testing.T) *gotime.Location {
	test.Helper()
	location, err := gotime.LoadLocation("Europe/Riga")
	if err != nil {
		test.Skipf("no zone database: %v", err)
	}
	return location
}

func utc(year, month, day, hour, minute, second, nanosecond int) gotime.Time {
	return gotime.Date(year, gotime.Month(month), day,
		hour, minute, second, nanosecond, gotime.UTC)
}

func midnight(year, month, day int) gotime.Time {
	return utc(year, month, day, 0, 0, 0, 0)
}

// readsAs checks the time a format reads out of some text.
func readsAs(test *testing.T, spec, text string, want gotime.Time) {
	test.Helper()
	if got := read(test, spec, text); !got.Equal(want) {
		test.Errorf("Read(%q, %q) = %v, want %v", spec, text, got, want)
	}
}

// writes checks the text a format writes for a time.
func writes(test *testing.T, spec string, when gotime.Time, want string) {
	test.Helper()
	if got := written(test, spec, when); got != want {
		test.Errorf("Write(%q) = %q, want %q", spec, got, want)
	}
}

func TestEveryDirectiveIsWritten(test *testing.T) {
	cases := []struct{ spec, want string }{
		{"%d.%m.%Y", "24.05.2005"},
		{"%Y-%m-%dT%H:%M:%S", "2005-05-24T22:53:30"},
		{"%A %a %B %b", "Tuesday Tue May May"},
		{"%I%p %j %y", "10PM 144 05"},
		{"%Z %z", "UTC +0000"},
		{"%d: 100%%", "24: 100%"},
	}
	for _, testCase := range cases {
		writes(test, testCase.spec, moment, testCase.want)
	}
}

func TestAYearIsFourDigits(test *testing.T) {
	if got := written(test, "%Y", utc(812, 1, 1, 0, 0, 0, 0)); got != "0812" {
		test.Errorf("Write(%%Y) = %q, want 0812", got)
	}
}

func TestAFractionIsSixDigitsAndCut(test *testing.T) {
	writes(test, "%S.%f", moment, "30.123456")
	writes(test, "%f", utc(2005, 5, 24, 0, 0, 0, 999_999_999), "999999")
	writes(test, "%f", midnight(2005, 5, 24), "000000")
}

func TestAZoneIsWrittenWhereTheTimeIs(test *testing.T) {
	got := written(test, "%H:%M %z %Z", moment.In(riga(test)))
	if got != "01:53 +0300 EEST" {
		test.Errorf("got %q", got)
	}
}

func TestAFixedOffsetWritesItsOffsetForAName(test *testing.T) {
	east := moment.In(gotime.FixedZone("", 2*3600))
	if got := written(test, "%Z", east); got != "+0200" {
		test.Errorf("got %q", got)
	}
}

func TestAFormatWithNoDirectiveIsRefused(test *testing.T) {
	for _, spec := range []string{"02.01.2006", "", "100%%", "Mon Jan 2"} {
		_, err := Write(spec, moment)
		refused(test, err, "no directive in")
		_, err = Read(spec, spec, gotime.UTC)
		refused(test, err, "no directive in")
	}
	_, err := Write("02.01.2006", moment)
	refused(test, err, "no directive in '02.01.2006': "+
		"a date format names its fields, as %d.%m.%Y does")
}

func TestAFormatThatIsNotOneIsRefused(test *testing.T) {
	cases := []struct{ spec, want string }{
		{"%Q", "unknown directive %Q in '%Q'"},
		{"%-d", "unknown directive %- in '%-d'"},
		{"50%", "a trailing % in '50%'"},
	}
	for _, testCase := range cases {
		_, err := Write(testCase.spec, moment)
		refused(test, err, testCase.want)
		refused(test, Check(testCase.spec), testCase.want)
	}
}

func TestEveryNumericDirectiveIsRead(test *testing.T) {
	got := read(test, "%Y-%m-%d %H:%M:%S.%f", "2005-05-24 22:53:30.5")
	if want := utc(2005, 5, 24, 22, 53, 30, 500_000_000); !got.Equal(want) {
		test.Errorf("got %v, want %v", got, want)
	}
}

func TestWhatIsWrittenIsReadBack(test *testing.T) {
	spec := "%Y-%m-%dT%H:%M:%S.%f%z"
	text := written(test, spec, moment.In(riga(test)))
	got := read(test, spec, text)
	if want := moment.Truncate(gotime.Microsecond); !got.Equal(want) {
		test.Errorf("got %v, want %v", got, want)
	}
}

func TestAFieldNotReadIsPythonsDefault(test *testing.T) {
	got := read(test, "%H:%M", "22:53")
	if want := utc(1900, 1, 1, 22, 53, 0, 0); !got.Equal(want) {
		test.Errorf("got %v, want %v", got, want)
	}
}

func TestANumberMayLeaveOutItsLeadingZero(test *testing.T) {
	want := utc(2005, 6, 5, 0, 0, 0, 0)
	for _, text := range []string{"5.6.2005", " 5.6.2005"} {
		if got := read(test, "%d.%m.%Y", text); !got.Equal(want) {
			test.Errorf("Read(%q) = %v, want %v", text, got, want)
		}
	}
}

func TestANumberAnotherFollowsIsReadAtItsFullWidth(test *testing.T) {
	cases := []struct {
		spec, text string
		want       gotime.Time
	}{
		{"%Y%m%d", "20260102", utc(2026, 1, 2, 0, 0, 0, 0)},
		{"%d%m%Y", "01012005", utc(2005, 1, 1, 0, 0, 0, 0)},
		{"%H%M%S", "092305", utc(1900, 1, 1, 9, 23, 5, 0)},
		{"%S%f", "05123456", utc(1900, 1, 1, 0, 0, 5, 123_456_000)},
		{"%d%m%Y", " 1012005", utc(2005, 1, 1, 0, 0, 0, 0)},
	}
	for _, testCase := range cases {
		readsAs(test, testCase.spec, testCase.text, testCase.want)
	}
}

func TestANumberAnotherFollowsIsNotShort(test *testing.T) {
	cases := []struct{ spec, text string }{
		// Python's strptime reads this as 10 January. It is as likely
		// 01012005 written as a number, which lost its leading zero.
		{"%d%m%Y", "1012005"},
		// And this as 31 January, since no month is 13.
		{"%m%d", "131"},
		{"%H%M", "930"},
		{"%j%Y", "322005"},
		// The last of a run is held to its width too.
		{"%H%M", "105"},
		{"%m%d", "101"},
		{"%d%m", "101"},
		{"%Y%m%d", "2026011"},
		{"%S%f", "055"},
	}
	for _, testCase := range cases {
		_, err := Read(testCase.spec, testCase.text, gotime.UTC)
		refused(test, err, "does not match")
	}
}

func TestANumberOnItsOwnMayStillBeShort(test *testing.T) {
	readsAs(test, "%m%d %H", "0101 9", utc(1900, 1, 1, 9, 0, 0, 0))
	if got := read(test, "%S.%f", "05.5"); got.Nanosecond() != 500_000_000 {
		test.Errorf("got %v", got)
	}
}

func TestANameIsReadInAnyCase(test *testing.T) {
	if got := read(test, "%d %B %Y", "24 MAY 2005"); got.Month() != 5 {
		test.Errorf("got %v", got)
	}
	if got := read(test, "%d %b %Y", "24 sep 2005"); got.Month() != 9 {
		test.Errorf("got %v", got)
	}
	if got := read(test, "%a %d %b %Y", "tue 24 May 2005"); got.Day() != 24 {
		test.Errorf("got %v", got)
	}
}

func TestOnlyAnASCIILetterFolds(test *testing.T) {
	// U+212A KELVIN SIGN folds to k by Unicode, and not in ASCII.
	_, err := Read("%Y k", "2005 \u212a", gotime.UTC)
	refused(test, err, "does not match")
}

func TestAWeekdayIsReadAndNotChecked(test *testing.T) {
	if got := read(test, "%A %Y-%m-%d", "Friday 2005-05-24"); got.Day() != 24 {
		test.Errorf("got %v", got)
	}
}

func TestATwelveHourClockIsReadWithItsHalf(test *testing.T) {
	cases := []struct {
		text string
		hour int
	}{{"12AM", 0}, {"1AM", 1}, {"12PM", 12}, {"1pm", 13}, {"11 PM", 23}}
	for _, testCase := range cases {
		spec := "%I%p"
		if strings.Contains(testCase.text, " ") {
			spec = "%I %p"
		}
		got := read(test, spec, testCase.text)
		if got.Hour() != testCase.hour {
			test.Errorf("Read(%q) hour = %d, want %d",
				testCase.text, got.Hour(), testCase.hour)
		}
	}
	if got := read(test, "%I:%M", "12:30"); got.Hour() != 0 {
		test.Errorf("a twelve-hour clock with no half is the morning, "+
			"got %d", got.Hour())
	}
	if got := read(test, "%H %p", "10 PM"); got.Hour() != 10 {
		test.Errorf("a half moves an %%I hour only, got %d", got.Hour())
	}
}

func TestATwoDigitYearPivotsWherePythonsDoes(test *testing.T) {
	if got := read(test, "%y", "68"); got.Year() != 2068 {
		test.Errorf("68 is %d", got.Year())
	}
	if got := read(test, "%y", "69"); got.Year() != 1969 {
		test.Errorf("69 is %d", got.Year())
	}
}

func TestADayOfTheYearIsTheDate(test *testing.T) {
	readsAs(test, "%Y %j", "2005 144", midnight(2005, 5, 24))
	readsAs(test, "%Y %j", "2004 366", midnight(2004, 12, 31))
	readsAs(test, "%Y %j", "9999 365", midnight(9999, 12, 31))
	_, err := Read("%Y %j", "2005 366", gotime.UTC)
	refused(test, err, "2005 has no day 366")
	_, err = Read("%Y %j", "9999 366", gotime.UTC)
	refused(test, err, "9999 has no day 366")
}

func TestAnOffsetIsReadInEachOfItsSpellings(test *testing.T) {
	cases := []struct {
		text   string
		offset int
	}{
		{"Z", 0},
		{"+0300", 3 * 3600},
		{"+03:00", 3 * 3600},
		{"-0530", -(5*3600 + 30*60)},
		{"+03:00:30", 3*3600 + 30},
		{"+030030", 3*3600 + 30},
	}
	for _, testCase := range cases {
		got := read(test, "%H:%M%z", "22:53"+testCase.text)
		if _, offset := got.Zone(); offset != testCase.offset {
			test.Errorf("%q: offset %d, want %d",
				testCase.text, offset, testCase.offset)
		}
	}
}

func TestAZeroOffsetIsUTC(test *testing.T) {
	for _, text := range []string{"Z", "+0000", "-00:00"} {
		got := read(test, "%H:%M%z", "22:53"+text)
		if written := written(test, "%Z", got); written != "UTC" {
			test.Errorf("%q: %%Z writes %q, want UTC", text, written)
		}
	}
}

func TestAnOffsetThatIsNotOneIsRefused(test *testing.T) {
	for _, text := range []string{"z", "+03:0030", "+3", "+2400"} {
		_, err := Read("%H:%M%z", "22:53"+text, gotime.UTC)
		refused(test, err, "cannot parse")
	}
}

func TestAWallClockIsReadInTheLocation(test *testing.T) {
	location := riga(test)
	got, err := Read("%Y-%m-%d %H:%M", "2005-05-24 22:53", location)
	if err != nil {
		test.Fatal(err)
	}
	if _, offset := got.Zone(); offset != 3*3600 {
		test.Errorf("offset %d", offset)
	}
	got, err = Read("%Y-%m-%d %H:%M %z", "2005-05-24 22:53 +0000", location)
	if err != nil {
		test.Fatal(err)
	}
	if _, offset := got.Zone(); offset != 0 {
		test.Errorf("an offset in the text wins over the location, "+
			"got %d", offset)
	}
}

func TestAZoneNameThatSpellsUTCIsUTC(test *testing.T) {
	location := riga(test)
	for _, name := range []string{"UTC", "GMT", "UT", "utc"} {
		got, err := Read("%H:%M %Z", "22:53 "+name, location)
		if err != nil {
			test.Fatal(err)
		}
		if _, offset := got.Zone(); offset != 0 {
			test.Errorf("%s: offset %d", name, offset)
		}
	}
	got, err := Read("%Y-%m-%d %H:%M %Z", "2005-01-24 22:53 EET", location)
	if err != nil {
		test.Fatal(err)
	}
	if _, offset := got.Zone(); offset != 2*3600 {
		test.Errorf("any other name leaves the location, "+
			"got offset %d", offset)
	}
}

func TestARunOfWhitespaceReadsAnyRun(test *testing.T) {
	for _, text := range []string{"24  May", "24\tMay", "24\vMay"} {
		if got := read(test, "%d %B", text); got.Month() != 5 {
			test.Errorf("Read(%q) = %v", text, got)
		}
	}
}

func TestLiteralTextIsReadInAnyCase(test *testing.T) {
	if got := read(test, "%Y-%m-%dT%H", "2005-05-24t22"); got.Hour() != 22 {
		test.Errorf("got %v", got)
	}
}

func TestTextLeftOverIsRefused(test *testing.T) {
	_, err := Read("%Y-%m-%d", "2005-05-24 and more", gotime.UTC)
	refused(test, err, "' and more' is left over")
	_, err = Read("%S.%f", "30.1234567", gotime.UTC)
	refused(test, err, "'7' is left over")
}

func TestADateThatDoesNotExistIsRefused(test *testing.T) {
	_, err := Read("%Y-%m-%d", "2005-02-30", gotime.UTC)
	refused(test, err, "February 2005 has no day 30")
	_, err = Read("%Y %j", "0000 001", gotime.UTC)
	refused(test, err, "year 0 is outside 1 to 9999")
	_, err = Read("%H:%M:%S", "23:59:60", gotime.UTC)
	refused(test, err, "second 60 is outside 0 to 59")
}

func TestATimeOutsideTheYearsInUTCIsRefused(test *testing.T) {
	_, err := Read("%Y-%m-%d %z", "0001-01-01 +0100", gotime.UTC)
	refused(test, err, "it is outside the years 1 to 9999 in UTC")
}

func TestADigitIsAnASCIIDigit(test *testing.T) {
	_, err := Read("%Y", strings.Repeat("\u0662", 4), gotime.UTC)
	refused(test, err, "does not match")
}

func TestADirectiveNamedTwiceCannotBeRead(test *testing.T) {
	refused(test, Check("%d %d"),
		"%d appears twice in '%d %d', and a time is read once")
	if got := written(test, "%d %d", moment); got != "24 24" {
		test.Errorf("writing one twice is fine, got %q", got)
	}
}

func TestAMessageQuotesAsPythonDoes(test *testing.T) {
	cases := []struct{ text, want string }{
		{"plain", "'plain'"},
		{"it's", `"it's"`},
		{`it's "x"`, `'it\'s "x"'`},
		{"a\tb", `'a\tb'`},
	}
	for _, testCase := range cases {
		if got := quote(testCase.text); got != testCase.want {
			test.Errorf("quote(%q) = %s, want %s",
				testCase.text, got, testCase.want)
		}
	}
}

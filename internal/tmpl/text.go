package tmpl

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	gotime "time"

	"github.com/a1s/sr/internal/datefmt"
	"github.com/a1s/sr/internal/expr"
	"github.com/shopspring/decimal"
	"go.starlark.net/starlark"
)

// DateLayout is the accepted text form for a date parameter or member
// when the node gives no format.
const DateLayout = "2006-01-02"

// ParseScalar reads text as a value of this type.
//
// It reads every type but object and list, which are JSON: see DecodeObject
// and DecodeList. A `default` is held to it when the template loads,
// and a parameter or a record member given as text when the report
// is built, so the two agree about what a type accepts.
func (kind ValueType) ParseScalar(text, format string) (starlark.Value, error) {
	switch kind {
	case TypeString:
		return starlark.String(text), nil

	case TypeInt:
		text = strings.TrimSpace(text)
		num, ok := new(big.Int).SetString(text, 10)
		if !ok {
			return nil, fmt.Errorf("%q is not an integer", text)
		}
		return starlark.MakeBigInt(num), nil

	case TypeDecimal:
		text = strings.TrimSpace(text)
		dec, err := decimal.NewFromString(text)
		if err != nil {
			return nil, fmt.Errorf("%q is not a decimal", text)
		}
		return expr.NewDecimal(dec), nil

	case TypeFloat:
		text = strings.TrimSpace(text)
		num, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return nil, fmt.Errorf("%q is not a number", text)
		}
		return starlark.Float(num), nil

	case TypeBool:
		switch strings.ToLower(strings.TrimSpace(text)) {
		case "true", "1":
			return starlark.True, nil
		case "false", "0":
			return starlark.False, nil
		}
		return nil, fmt.Errorf("%q is not a boolean", text)

	case TypeDate, TypeDatetime:
		when, err := kind.parseTime(text, format)
		if err != nil {
			return nil, err
		}
		return expr.NewTime(when), nil
	}
	return nil, fmt.Errorf("a %s is JSON, not a scalar", kind)
}

// noOffsetLayout reads an RFC 3339 timestamp with no offset.
//
// doc/template.md#parameter-values-as-text reads it in UTC.
// time.Parse takes a fraction after the seconds
// without the layout saying so, and a one-digit hour.
const noOffsetLayout = "2006-01-02T15:04:05"

// noOffset is the shape of the text noOffsetLayout reads.
//
// It picks the one layout a value is parsed with,
// so a refusal is about that layout: month 13 with no offset
// is refused for its month, not its offset.
var noOffset = regexp.MustCompile(
	`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{1,2}:[0-9]{2}:[0-9]{2}(?:[.,][0-9]+)?$`)

// parseTime reads a timestamp.
//
// A format the node gives is read by its strftime directives, and
// one that names no zone reads a time in UTC. Without one, a datetime
// is RFC 3339, read in UTC where it leaves the offset off, and a date
// is an RFC 3339 date or timestamp. A date yields a time value with
// zero time of day, in the time's own location.
func (kind ValueType) parseTime(text, format string) (gotime.Time, error) {
	var when gotime.Time
	var err error
	switch {
	case format != "":
		when, err = datefmt.Read(format, text, gotime.UTC)
	case kind == TypeDatetime && noOffset.MatchString(text):
		when, err = gotime.Parse(noOffsetLayout, text)
	case kind == TypeDatetime:
		when, err = ParseRFC3339(text)
	default:
		when, err = gotime.Parse(DateLayout, text)
		if err != nil {
			when, err = ParseRFC3339(text)
		}
	}
	if err != nil {
		return gotime.Time{}, fmt.Errorf("%q is not a %s: %v", text, kind, err)
	}
	if kind == TypeDate {
		when = gotime.Date(when.Year(), when.Month(),
			when.Day(), 0, 0, 0, 0, when.Location())
	}
	return when, nil
}

// ParseRFC3339 reads an RFC 3339 timestamp into a fixed offset.
//
// A zero offset gives UTC. time.Parse names an offset after the
// machine's own zone where the two agree, which would make %Z write EEST
// on one machine and +0300 on the next. Read in UTC, an offset that is
// not zero is never matched.
func ParseRFC3339(text string) (gotime.Time, error) {
	return gotime.ParseInLocation(gotime.RFC3339, text, gotime.UTC)
}

// CheckDateFormat refuses a `format` that cannot read a date.
//
// The template is refused where it gives the format, rather than
// on the first value the format meets. A format with no directive
// is one: a Go layout a template carries from before reads
// only its own spelling, so every value would be refused.
func CheckDateFormat(format string) error {
	if err := datefmt.Check(format); err != nil {
		return fmt.Errorf("not a date format: %w", err)
	}
	return nil
}

// DecodeObject reads text as the JSON an object parameter is given as.
//
// A number stays a json.Number, as it does in a record,
// so one too large for a float is still a number.
// The data package turns the result into values.
func DecodeObject(text string) (map[string]any, error) {
	var obj map[string]any
	if decodeJSON(text, &obj) != nil {
		return nil, fmt.Errorf("%q is not a JSON object", text)
	}
	return obj, nil
}

// DecodeList reads text as the JSON a list parameter is given as.
//
// It reads numbers as DecodeObject does.
func DecodeList(text string) ([]any, error) {
	var list []any
	if decodeJSON(text, &list) != nil {
		return nil, fmt.Errorf("%q is not a JSON array", text)
	}
	return list, nil
}

func decodeJSON(text string, into any) error {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	return dec.Decode(into)
}

// checkDefault reports a `default` that does not read as its declared type.
//
// It reads the text with the functions data.ParamText reads it with
// when the report is built.
func checkDefault(text string, kind ValueType, format string) error {
	var err error
	switch kind {
	case TypeObject:
		_, err = DecodeObject(text)
	case TypeList:
		_, err = DecodeList(text)
	default:
		_, err = kind.ParseScalar(text, format)
	}
	return err
}

// DecodeBase64 reads the bytes a `content` child spells in base64.
//
// A long blob is a multi-line string, so it arrives with the line breaks
// and the indentation the template laid it out with. Those are not part
// of it and are dropped; anything else that is not base64 is an error.
func DecodeBase64(content string) ([]byte, error) {
	clean := strings.Map(func(char rune) rune {
		if char == '\n' || char == '\r' || char == '\t' || char == ' ' {
			return -1
		}
		return char
	}, content)
	return base64.StdEncoding.DecodeString(clean)
}

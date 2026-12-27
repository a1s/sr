package expr

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/shopspring/decimal"
	"go.starlark.net/starlark"
)

// Format applies a %-style specification to the arguments.
//
// This is the engine's formatter, reached from a field's or barcode's
// `format=` property and from the `format` builtin. Unlike Starlark's own `%`
// operator it supports the full set of flags, width, and precision, which is
// why numeric presentation belongs here rather than inside an expression.
func Format(spec string, args []starlark.Value) (string, error) {
	var out strings.Builder
	next := 0
	take := func() (starlark.Value, error) {
		if next >= len(args) {
			return nil, fmt.Errorf("not enough arguments for format %q: got %d", spec, len(args))
		}
		value := args[next]
		next++
		return value, nil
	}

	runes := []rune(spec)
	for index := 0; index < len(runes); index++ {
		if runes[index] != '%' {
			out.WriteRune(runes[index])
			continue
		}
		start := index
		index++
		if index < len(runes) && runes[index] == '%' {
			out.WriteByte('%')
			continue
		}
		var flags string
		for index < len(runes) && strings.ContainsRune("-+# 0", runes[index]) {
			flags += string(runes[index])
			index++
		}
		width := ""
		for index < len(runes) && runes[index] >= '0' && runes[index] <= '9' {
			width += string(runes[index])
			index++
		}
		prec := ""
		hasPrec := false
		if index < len(runes) && runes[index] == '.' {
			hasPrec = true
			index++
			for index < len(runes) && runes[index] >= '0' && runes[index] <= '9' {
				prec += string(runes[index])
				index++
			}
			if prec == "" {
				prec = "0"
			}
		}
		if index >= len(runes) {
			return "", fmt.Errorf("truncated conversion at %q", string(runes[start:]))
		}
		verb := runes[index]
		arg, err := take()
		if err != nil {
			return "", err
		}
		text, err := convert(verb, flags, width, prec, hasPrec, arg)
		if err != nil {
			return "", fmt.Errorf("format %q: %w", spec, err)
		}
		out.WriteString(text)
	}
	if next != len(args) {
		return "", fmt.Errorf("too many arguments for format %q: want %d, got %d", spec, next, len(args))
	}
	return out.String(), nil
}

func convert(verb rune, flags, width, prec string, hasPrec bool, arg starlark.Value) (string, error) {
	goSpec := func(char rune) string {
		spec := "%" + flags + width
		if hasPrec {
			spec += "." + prec
		}
		return spec + string(char)
	}

	switch verb {
	case 's':
		return fmt.Sprintf(goSpec('s'), Str(arg)), nil
	case 'q':
		return fmt.Sprintf(goSpec('q'), Str(arg)), nil
	case 'c':
		num, err := asBigInt(arg)
		if err != nil {
			return "", err
		}
		code := num.Int64()
		if !num.IsInt64() || code < 0 || code > 0x10FFFF {
			return "", fmt.Errorf("%%c: %s is not a code point", num)
		}
		return fmt.Sprintf("%"+flags+width+"c", rune(code)), nil
	case 'd', 'i', 'o', 'x', 'X', 'b':
		num, err := asBigInt(arg)
		if err != nil {
			return "", err
		}
		char := verb
		if char == 'i' {
			char = 'd'
		}
		return fmt.Sprintf(goSpec(char), num), nil
	case 'f', 'F', 'e', 'E', 'g', 'G':
		if dec, ok := arg.(Decimal); ok {
			return formatExactDecimal(dec, verb, flags, width, prec, hasPrec)
		}
		num, err := asFloat(arg)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf(goSpec(verb), num), nil
	}
	return "", fmt.Errorf("unknown conversion %%%c", verb)
}

// formatExactDecimal renders a decimal under %f, %e, or %g without going
// through a float, rounding half away from zero at the requested precision.
func formatExactDecimal(
	dec Decimal,
	verb rune,
	flags, width, prec string,
	hasPrec bool,
) (string, error) {
	places := int32(6)
	if hasPrec {
		// Round and StringFixed take an int32, so a larger precision
		// is refused rather than wrapped to a different one.
		// A precision up to that limit is honored however long the string;
		// bounding it is a change to both engines.
		parsed, err := strconv.ParseInt(prec, 10, 32)
		if err != nil {
			return "", fmt.Errorf("precision %s is out of range", prec)
		}
		places = int32(parsed)
	}
	var body string
	var negative bool
	sharp := strings.Contains(flags, "#")
	switch verb {
	case 'f', 'F':
		body = dec.Val.Round(places).StringFixed(places)
		body, negative = strings.CutPrefix(body, "-")
	case 'e', 'E':
		negative = dec.Val.IsNegative()
		body = exponentForm(dec.Val, int(places), sharp)
	default:
		negative = dec.Val.IsNegative()
		body = generalForm(dec.Val, int(places), hasPrec, sharp)
	}
	if verb == 'E' || verb == 'G' {
		body = strings.ToUpper(body)
	}
	sign := ""
	switch {
	case negative:
		sign = "-"
	case strings.Contains(flags, "+"):
		sign = "+"
	case strings.Contains(flags, " "):
		sign = " "
	}
	total := 0
	if width != "" {
		total, _ = strconv.Atoi(width)
	}
	pad := total - len(sign) - len(body)
	if pad <= 0 {
		return sign + body, nil
	}
	switch {
	case strings.Contains(flags, "-"):
		return sign + body + strings.Repeat(" ", pad), nil
	case strings.Contains(flags, "0"):
		return sign + strings.Repeat("0", pad) + body, nil
	default:
		return strings.Repeat(" ", pad) + sign + body, nil
	}
}

// significantDigits returns the digits of a decimal and where its point is.
//
// The magnitude is 0.<digits> times ten to the power of point.
// The digits have no zeros at either end, and zero has no digits.
func significantDigits(dec decimal.Decimal) (string, int) {
	digits := new(big.Int).Abs(dec.Coefficient()).String()
	if digits == "0" {
		return "", 0
	}
	return strings.TrimRight(digits, "0"), len(digits) + int(dec.Exponent())
}

// roundedDigits returns the digits of a decimal, no more than count of them,
// and where its point is. The count is one or more.
//
// It rounds half away from zero, on the digits themselves.
func roundedDigits(dec decimal.Decimal, count int) (string, int) {
	digits, point := significantDigits(dec)
	if len(digits) <= count {
		return digits, point
	}
	kept, _ := new(big.Int).SetString(digits[:count], 10)
	if digits[count] >= '5' {
		kept.Add(kept, big.NewInt(1))
	}
	// Nines that round up make one more digit, before the point.
	rounded := kept.String()
	return strings.TrimRight(rounded, "0"), point + len(rounded) - count
}

// exponentForm writes the magnitude of a decimal as %e does.
//
// With sharp, which is the flag #, the mantissa always has its point.
func exponentForm(dec decimal.Decimal, places int, sharp bool) string {
	digits, point := roundedDigits(dec, places+1)
	if digits == "" {
		digits, point = "0", 1
	}
	mantissa := digits[:1]
	if places > 0 || sharp {
		mantissa += "."
	}
	mantissa += digits[1:] + strings.Repeat("0", places+1-len(digits))
	return mantissa + exponentPart(point-1)
}

// exponentPart writes a power of ten, with two digits at least.
func exponentPart(power int) string {
	return fmt.Sprintf("e%+03d", power)
}

// shortestLimit is the power of ten at which %g with no precision
// turns to an exponent. It is the one that a float has.
const shortestLimit = 6

// generalForm writes the magnitude of a decimal as %g does.
//
// With no precision it writes every digit, as a float is written
// in the digits that read back as it. With sharp, which is the flag #,
// zeros fill the precision, or six digits where there is none.
func generalForm(
	dec decimal.Decimal,
	places int,
	hasPrec, sharp bool,
) string {
	digits, point := significantDigits(dec)
	limit := shortestLimit
	wanted := shortestLimit
	if hasPrec {
		wanted = max(places, 1)
		digits, point = roundedDigits(dec, wanted)
		limit = wanted
		if limit > len(digits) && len(digits) >= point {
			limit = len(digits)
		}
	}
	if digits == "" {
		digits, point, limit = "0", 1, wanted
	}
	if sharp {
		digits += strings.Repeat("0", max(0, wanted-len(digits)))
	}
	power := point - 1
	switch {
	case power < -4 || power >= limit:
		mantissa := digits[:1]
		if len(digits) > 1 || sharp {
			mantissa += "."
		}
		return mantissa + digits[1:] + exponentPart(power)
	case point <= 0:
		return "0." + strings.Repeat("0", -point) + digits
	case point < len(digits):
		return digits[:point] + "." + digits[point:]
	}
	whole := digits + strings.Repeat("0", point-len(digits))
	if sharp {
		whole += "."
	}
	return whole
}

func asBigInt(value starlark.Value) (*big.Int, error) {
	switch typed := value.(type) {
	case starlark.Int:
		return typed.BigInt(), nil
	case Decimal:
		return typed.Val.Round(0).BigInt(), nil
	case starlark.Float:
		num := float64(typed)
		if math.IsInf(num, 0) || math.IsNaN(num) {
			return nil, fmt.Errorf("cannot convert %v to an integer", num)
		}
		bf := new(big.Float).SetFloat64(math.Trunc(num))
		whole, _ := bf.Int(nil)
		return whole, nil
	case starlark.Bool:
		if typed {
			return big.NewInt(1), nil
		}
		return big.NewInt(0), nil
	}
	return nil, fmt.Errorf("cannot format %s as an integer", value.Type())
}

func asFloat(value starlark.Value) (float64, error) {
	switch typed := value.(type) {
	case starlark.Float:
		return float64(typed), nil
	case starlark.Int:
		num, _ := starlark.AsFloat(typed)
		return num, nil
	case Decimal:
		return typed.Float(), nil
	}
	return 0, fmt.Errorf("cannot format %s as a number", value.Type())
}

// Str renders a value the way %s does: a string is itself, everything else is
// its Starlark string form.
func Str(value starlark.Value) string {
	switch typed := value.(type) {
	case starlark.String:
		return string(typed)
	case starlark.NoneType:
		return "None"
	case Time:
		return typed.String()
	}
	return value.String()
}

// FormatArgs turns an expression result into the argument list a format
// specification consumes. A tuple spreads positionally; anything else is a
// single argument.
func FormatArgs(value starlark.Value) []starlark.Value {
	if tuple, ok := value.(starlark.Tuple); ok {
		return []starlark.Value(tuple)
	}
	return []starlark.Value{value}
}

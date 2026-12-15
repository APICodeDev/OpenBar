package pine

import (
	"math"
	"strconv"
	"strings"
)

// The number patterns str.format's {0,number,…} and str.tostring's format
// take, as Java's DecimalFormat: 0 a digit always shown, # one shown when
// there is one, . the decimal point, , the grouping, % times 100 and ‰
// times 1000 with their sign, other characters as they are. Unlike Java, a
// number under 1 keeps its 0 before the point, as TradingView shows it.

// messageStyles are the named styles of str.format's number placeholders.
var messageStyles = map[string]string{"": "#,##0.###", "integer": "#,##0", "percent": "#,##0%", "currency": "$#,##0.00"}

// patternText is v written by pattern.
func patternText(v float64, pattern string) string {
	if math.IsNaN(v) {
		return "NaN"
	}
	pattern, _, _ = strings.Cut(pattern, ";") // a pattern of its own for negatives is not kept
	start := strings.IndexAny(pattern, "#0,.")
	if start < 0 {
		return pattern
	}
	end := start
	for end < len(pattern) && strings.IndexByte("#0,.", pattern[end]) >= 0 {
		end++
	}
	prefix, body, suffix := pattern[:start], pattern[start:end], pattern[end:]
	switch {
	case strings.ContainsRune(prefix+suffix, '%'):
		v *= 100
	case strings.ContainsRune(prefix+suffix, '‰'):
		v *= 1000
	}
	whole, frac, _ := strings.Cut(body, ".")
	minFrac := strings.Count(frac, "0")
	maxFrac := minFrac + strings.Count(frac, "#")
	minInt := strings.Count(whole, "0")
	group := 0
	if i := strings.LastIndexByte(whole, ','); i >= 0 {
		group = len(whole) - i - 1
	}

	digits := strconv.FormatFloat(math.Abs(v), 'f', maxFrac, 64)
	intPart, fracPart, _ := strings.Cut(digits, ".")
	for len(fracPart) > minFrac && strings.HasSuffix(fracPart, "0") {
		fracPart = fracPart[:len(fracPart)-1]
	}
	if len(intPart) < minInt {
		intPart = strings.Repeat("0", minInt-len(intPart)) + intPart
	}
	if group > 0 {
		var b strings.Builder
		for i, d := range intPart {
			if i > 0 && (len(intPart)-i)%group == 0 {
				b.WriteByte(',')
			}
			b.WriteRune(d)
		}
		intPart = b.String()
	}
	text := intPart
	if fracPart != "" {
		text += "." + fracPart
	}
	if v < 0 && strings.Trim(intPart+fracPart, "0,") != "" { // rounded to nothing: no minus
		text = "-" + text
	}
	return strings.ReplaceAll(prefix, "'", "") + text + strings.ReplaceAll(suffix, "'", "")
}

// formatNumber is str.tostring's v in format: a pattern, or one of the
// format.* kinds. tick is the market's, for format.mintick.
func formatNumber(v float64, format string, tick float64) string {
	switch format {
	case "", "inherit", "price":
		return numText(v)
	case "mintick":
		if math.IsNaN(v) {
			return "NaN"
		}
		d := max(0, int(math.Ceil(-math.Log10(tick)-1e-9)))
		return strconv.FormatFloat(math.Round(v/tick)*tick, 'f', d, 64)
	case "percent": // not times 100: 85.68 is 85.68%
		return patternText(v, "0.00") + "%"
	case "volume":
		for _, u := range []struct {
			size float64
			unit string
		}{{1e9, "B"}, {1e6, "M"}, {1e3, "K"}} {
			if math.Abs(v) >= u.size {
				return patternText(v/u.size, "0.###") + u.unit
			}
		}
		return patternText(v, "0")
	}
	return patternText(v, format)
}

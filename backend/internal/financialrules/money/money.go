// Package money converts decimal amounts without using floating point.
package money

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const MaxPostingMinor = 100_000_000_000_000

var ErrAmount = errors.New("invalid monetary amount")

func Parse(amount string, exponent int) (int64, error) {
	whole, fraction, decimal := strings.Cut(amount, ".")
	if exponent < 0 || exponent > 4 || whole == "" || len(fraction) > exponent || (decimal && fraction == "") {
		return 0, ErrAmount
	}
	var minor int64
	for _, digit := range whole + fraction + strings.Repeat("0", exponent-len(fraction)) {
		if digit < '0' || digit > '9' || minor > (MaxPostingMinor-int64(digit-'0'))/10 {
			return 0, ErrAmount
		}
		minor = minor*10 + int64(digit-'0')
	}
	return minor, nil
}

// Format returns a fixed-scale decimal representation, including for MinInt64.
func Format(minor int64, exponent int) string {
	value := strconv.FormatInt(minor, 10)
	if exponent == 0 {
		return value
	}
	sign := ""
	if minor < 0 {
		sign, value = "-", value[1:]
	}
	if len(value) <= exponent {
		value = fmt.Sprintf("%0*s", exponent+1, value)
	}
	point := len(value) - exponent
	return sign + value[:point] + "." + value[point:]
}

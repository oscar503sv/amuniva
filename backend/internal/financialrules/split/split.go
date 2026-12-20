// Package split calculates immutable allocations for a shared expense.
package split

import (
	"errors"

	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
)

type Method string

const (
	Equal   Method = "EQUAL"
	Percent Method = "PERCENT"
	Amounts Method = "AMOUNTS"

	BasisPoints int64 = 10_000
)

var ErrInvalid = errors.New("invalid shared expense allocation")

// Allocate returns allocations in member order (joined_at, then user ID).
// payerIndex is -1 if the payer is not a participant. Parameters are zero
// for Equal, nonnegative basis points for Percent, and positive minor units for
// Amounts. Zero-weight participants in Percent receive no remainder.
func Allocate(total int64, method Method, parameters []int64, payerIndex int) ([]int64, error) {
	if total <= 0 || total > money.MaxPostingMinor || len(parameters) == 0 ||
		payerIndex < -1 || payerIndex >= len(parameters) {
		return nil, ErrInvalid
	}

	shares := make([]int64, len(parameters))
	var remaining int64
	switch method {
	case Equal:
		for index, parameter := range parameters {
			if parameter != 0 {
				return nil, ErrInvalid
			}
			shares[index] = total / int64(len(parameters))
		}
		remaining = total % int64(len(parameters))
	case Percent:
		if !sumMatches(parameters, BasisPoints, 0) {
			return nil, ErrInvalid
		}
		remaining = total
		for index, weight := range parameters {
			// Compute floor(total*weight/BasisPoints) without multiplying total.
			shares[index] = (total/BasisPoints)*weight + (total%BasisPoints)*weight/BasisPoints
			remaining -= shares[index]
		}
	case Amounts:
		if !sumMatches(parameters, total, 1) {
			return nil, ErrInvalid
		}
		copy(shares, parameters)
	default:
		return nil, ErrInvalid
	}

	if remaining > 0 && payerIndex >= 0 && (method != Percent || parameters[payerIndex] > 0) {
		shares[payerIndex]++
		remaining--
	}
	for index := range shares {
		if remaining == 0 {
			break
		}
		if index != payerIndex && (method != Percent || parameters[index] > 0) {
			shares[index]++
			remaining--
		}
	}
	return shares, nil
}

// Subtract from the bounded target so invalid inputs cannot overflow a sum.
func sumMatches(parameters []int64, target, minimum int64) bool {
	for _, parameter := range parameters {
		if parameter < minimum || parameter > target {
			return false
		}
		target -= parameter
	}
	return target == 0
}

// Package loan contains deterministic loan calculations without I/O.
// Rates are stored as annual percentage times 10^4 (for example 12.75% =
// 127500) and every operation uses big.Rat/big.Int, never float64.
package loan

import (
	"errors"
	"math/big"
	"strconv"
	"strings"
	"time"
)

const (
	// MaxRateE4 is 999.9999% expressed as percent * 10^4.
	MaxRateE4 int32 = 9_999_999
	// monthlyRateDenominator converts percent * 10^4 to a monthly fraction:
	// rate / 100 / 12 = rate / 12_000_000.
	monthlyRateDenominator int64 = 12_000_000

	MaxScheduleRows = 600
)

var ErrRate = errors.New("invalid annual rate")

// ParseRate parses a non-negative ASCII decimal with up to four fractional
// digits and returns the annual percentage times 10^4.
func ParseRate(raw string) (int32, error) {
	if raw == "" {
		return 0, ErrRate
	}
	whole, fraction, decimal := strings.Cut(raw, ".")
	if whole == "" || (decimal && (fraction == "" || len(fraction) > 4)) {
		return 0, ErrRate
	}
	for _, part := range []string{whole, fraction} {
		for _, r := range part {
			if r < '0' || r > '9' {
				return 0, ErrRate
			}
		}
	}
	if len(whole) > 6 {
		return 0, ErrRate
	}
	wholeValue, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		return 0, ErrRate
	}
	fractionValue, err := strconv.ParseInt(fraction+strings.Repeat("0", 4-len(fraction)), 10, 64)
	if err != nil {
		return 0, ErrRate
	}
	scaled := wholeValue*10_000 + fractionValue
	if scaled < 0 || scaled > int64(MaxRateE4) {
		return 0, ErrRate
	}
	return int32(scaled), nil
}

// FormatRate renders a rate with the smallest number of decimals (1 to 4) or
// no decimal point when it is integral.
func FormatRate(rateE4 int32) string {
	whole := rateE4 / 10_000
	fraction := rateE4 % 10_000
	if fraction == 0 {
		return strconv.FormatInt(int64(whole), 10)
	}
	digits := strconv.FormatInt(int64(fraction), 10)
	for len(digits) < 4 {
		digits = "0" + digits
	}
	digits = strings.TrimRight(digits, "0")
	return strconv.FormatInt(int64(whole), 10) + "." + digits
}

// Suggestion is the breakdown of the next installment.
type Suggestion struct {
	Principal             int64
	Interest              int64
	Fees                  int64
	Total                 int64
	RemainingInstallments int
}

// ScheduleRow is one informational amortization row.
type ScheduleRow struct {
	Number    int
	Date      time.Time
	Payment   int64
	Principal int64
	Interest  int64
	Fees      int64
	Balance   int64
}

// MonthlyInterest returns round_half_up(balance * rate / 12) in minor units.
// A missing rate or a non-positive balance produces zero interest.
func MonthlyInterest(balanceMinor int64, rateE4 *int32) int64 {
	if rateE4 == nil || *rateE4 <= 0 || balanceMinor <= 0 {
		return 0
	}
	numerator := new(big.Int).Mul(big.NewInt(balanceMinor), big.NewInt(int64(*rateE4)))
	denominator := big.NewInt(monthlyRateDenominator)
	return roundHalfUp(new(big.Rat).SetFrac(numerator, denominator))
}

// FrenchInstallment returns the fixed monthly payment for principal P,
// monthly rate r = rate/12 and n installments:
// P*r / (1 - (1+r)^-n). With r = 0 it returns round_half_up(P/n).
func FrenchInstallment(balanceMinor int64, rateE4 *int32, n int) int64 {
	if balanceMinor <= 0 {
		return 0
	}
	if n < 1 {
		n = 1
	}
	if rateE4 == nil || *rateE4 == 0 {
		return roundHalfUp(new(big.Rat).SetFrac(big.NewInt(balanceMinor), big.NewInt(int64(n))))
	}
	r := new(big.Rat).SetFrac(big.NewInt(int64(*rateE4)), big.NewInt(monthlyRateDenominator))
	onePlus := new(big.Rat).Add(big.NewRat(1, 1), r)
	power := ratPow(onePlus, n)
	numerator := new(big.Rat).Mul(new(big.Rat).SetInt64(balanceMinor), r)
	numerator.Mul(numerator, power)
	denominator := new(big.Rat).Sub(power, new(big.Rat).SetInt64(1))
	if denominator.Sign() <= 0 {
		return 0
	}
	return roundHalfUp(new(big.Rat).Quo(numerator, denominator))
}

// RemainingInstallments estimates the installments still pending on onDate
// from the payment schedule anchored at startDate and paymentDay. It is at
// least one so the French formula is always defined.
func RemainingInstallments(termMonths *int16, startDate *time.Time, paymentDay *int16, onDate time.Time) int {
	if termMonths == nil || *termMonths < 1 {
		return 1
	}
	total := int(*termMonths)
	if startDate == nil {
		return total
	}
	day := effectivePaymentDay(startDate, paymentDay, onDate)
	first := firstDueDate(*startDate, day)
	if onDate.Before(first) {
		return total
	}
	months := (onDate.Year()-first.Year())*12 + int(onDate.Month()-first.Month())
	dueThisMonth := adjustedDate(onDate.Year(), onDate.Month(), day)
	elapsed := months
	if !dueThisMonth.After(onDate) {
		elapsed++
	}
	if elapsed < 0 {
		elapsed = 0
	}
	remaining := total - elapsed
	if remaining < 1 {
		return 1
	}
	if remaining > total {
		return total
	}
	return remaining
}

// NextPaymentDate computes the next monthly payment date on or after onDate.
func NextPaymentDate(startDate *time.Time, paymentDay *int16, onDate time.Time) *time.Time {
	if paymentDay == nil && startDate == nil {
		return nil
	}
	day := effectivePaymentDay(startDate, paymentDay, onDate)
	var candidate time.Time
	if startDate != nil {
		first := firstDueDate(*startDate, day)
		if first.After(onDate) {
			candidate = first
		} else {
			candidate = onOrAfterInMonth(onDate, day)
		}
	} else {
		candidate = onOrAfterInMonth(onDate, day)
	}
	return &candidate
}

// BuildSuggestion computes the suggested next installment and its breakdown.
func BuildSuggestion(balanceMinor int64, rateE4 *int32, installmentMinor *int64, termMonths *int16, startDate *time.Time, paymentDay *int16, onDate time.Time) Suggestion {
	pending := balanceMinor
	if pending < 0 {
		pending = 0
	}
	remaining := RemainingInstallments(termMonths, startDate, paymentDay, onDate)
	interest := MonthlyInterest(pending, rateE4)
	var payment int64
	if installmentMinor != nil {
		payment = *installmentMinor
	} else {
		payment = FrenchInstallment(pending, rateE4, remaining)
	}
	var principal int64
	if payment > interest {
		principal = payment - interest
	}
	if principal > pending {
		principal = pending
	}
	if principal < 0 {
		principal = 0
	}
	return Suggestion{
		Principal: principal, Interest: interest, Fees: 0, Total: principal + interest,
		RemainingInstallments: remaining,
	}
}

// BuildSchedule produces an informational amortization table from the pending
// balance, capped at maxRows (and never more than MaxScheduleRows).
func BuildSchedule(balanceMinor int64, rateE4 *int32, installmentMinor *int64, termMonths *int16, startDate *time.Time, paymentDay *int16, onDate time.Time, maxRows int) []ScheduleRow {
	if maxRows <= 0 || maxRows > MaxScheduleRows {
		maxRows = MaxScheduleRows
	}
	balance := balanceMinor
	if balance <= 0 {
		return nil
	}
	remaining := RemainingInstallments(termMonths, startDate, paymentDay, onDate)
	limit := remaining
	if limit > maxRows {
		limit = maxRows
	}
	var payment int64
	if installmentMinor != nil {
		payment = *installmentMinor
	} else {
		payment = FrenchInstallment(balance, rateE4, remaining)
	}
	firstNext := NextPaymentDate(startDate, paymentDay, onDate)
	day := effectivePaymentDay(startDate, paymentDay, onDate)
	rows := make([]ScheduleRow, 0, limit)
	for number := 1; number <= limit && balance > 0; number++ {
		interest := MonthlyInterest(balance, rateE4)
		var principal int64
		if payment > interest {
			principal = payment - interest
			if principal > balance {
				principal = balance
			}
		}
		actualPayment := principal + interest
		row := ScheduleRow{
			Number: number, Payment: actualPayment, Principal: principal,
			Interest: interest, Fees: 0,
		}
		if firstNext != nil {
			row.Date = advancePaymentDate(*firstNext, day, number-1)
		}
		balance -= principal
		row.Balance = balance
		rows = append(rows, row)
		if principal == 0 {
			break
		}
	}
	return rows
}

// PaidPercentage returns (original - pending) / original as a percentage with
// two fixed decimals, clamped to 0.00..100.00.
func PaidPercentage(originalMinor, pendingMinor int64) string {
	if originalMinor <= 0 {
		return "0.00"
	}
	paid := originalMinor - pendingMinor
	if paid <= 0 {
		return "0.00"
	}
	if paid >= originalMinor {
		return "100.00"
	}
	// hundredths of percent = paid * 10^4 / original.
	value := roundHalfUp(new(big.Rat).SetFrac(new(big.Int).Mul(big.NewInt(paid), big.NewInt(10_000)), big.NewInt(originalMinor)))
	if value > 10_000 {
		value = 10_000
	}
	return formatHundredths(value)
}

func effectivePaymentDay(startDate *time.Time, paymentDay *int16, onDate time.Time) int {
	if paymentDay != nil {
		return int(*paymentDay)
	}
	if startDate != nil {
		return startDate.Day()
	}
	return onDate.Day()
}

func adjustedDate(year int, month time.Month, day int) time.Time {
	last := time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
	if day > last {
		day = last
	}
	if day < 1 {
		day = 1
	}
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

func firstDueDate(startDate time.Time, paymentDay int) time.Time {
	sameMonth := adjustedDate(startDate.Year(), startDate.Month(), paymentDay)
	if !sameMonth.Before(startDate) {
		return sameMonth
	}
	return adjustedDate(startDate.Year(), startDate.Month()+1, paymentDay)
}

func onOrAfterInMonth(onDate time.Time, paymentDay int) time.Time {
	current := adjustedDate(onDate.Year(), onDate.Month(), paymentDay)
	if current.Before(onDate) {
		return adjustedDate(onDate.Year(), onDate.Month()+1, paymentDay)
	}
	return current
}

func advancePaymentDate(first time.Time, paymentDay, months int) time.Time {
	return adjustedDate(first.Year(), first.Month()+time.Month(months), paymentDay)
}

func ratPow(base *big.Rat, exponent int) *big.Rat {
	result := new(big.Rat).SetInt64(1)
	factor := new(big.Rat).Set(base)
	for exponent > 0 {
		if exponent&1 == 1 {
			result.Mul(result, factor)
		}
		exponent >>= 1
		if exponent > 0 {
			factor.Mul(factor, factor)
		}
	}
	return result
}

func roundHalfUp(r *big.Rat) int64 {
	if r.Sign() == 0 {
		return 0
	}
	negative := r.Sign() < 0
	abs := new(big.Rat).Abs(r)
	num := new(big.Int).Set(abs.Num())
	den := new(big.Int).Set(abs.Denom())
	quotient, remainder := new(big.Int).QuoRem(num, den, new(big.Int))
	twice := new(big.Int).Lsh(remainder, 1)
	if twice.Cmp(den) >= 0 {
		quotient.Add(quotient, big.NewInt(1))
	}
	if negative {
		quotient.Neg(quotient)
	}
	return quotient.Int64()
}

func formatHundredths(value int64) string {
	whole := value / 100
	fraction := value % 100
	if fraction < 10 {
		return strconv.FormatInt(whole, 10) + ".0" + strconv.FormatInt(fraction, 10)
	}
	return strconv.FormatInt(whole, 10) + "." + strconv.FormatInt(fraction, 10)
}

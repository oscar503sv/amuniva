package loan

import (
	"errors"
	"math"
	"time"
)

var ErrInstallment = errors.New("invalid installment plan")

// SuggestedInstallment returns the default fixed installment in minor units.
// With a zero or absent rate it uses floor(total/count) so that the remainder
// falls on the last installment; with a positive rate it uses the French
// formula as an informational value because the card issuer charges interest
// separately.
func SuggestedInstallment(totalMinor int64, rateE4 *int32, count int) (int64, error) {
	if totalMinor <= 0 || count < 2 || count > 60 {
		return 0, ErrInstallment
	}
	if rateE4 != nil && (*rateE4 < 0 || *rateE4 > MaxRateE4) {
		return 0, ErrRate
	}
	if rateE4 == nil || *rateE4 == 0 {
		value := totalMinor / int64(count)
		if value <= 0 {
			return 0, ErrInstallment
		}
		return value, nil
	}
	value := FrenchInstallment(totalMinor, rateE4, count)
	if value <= 0 {
		return 0, ErrInstallment
	}
	return value, nil
}

// NextCardInstallmentDate resolves the first installment date when the user
// omits it: the next monthly due day of the card on or after today, or the
// same day of the following month when the card has no due day configured.
func NextCardInstallmentDate(dueDay *int16, today time.Time) time.Time {
	if dueDay != nil {
		if next := NextPaymentDate(nil, dueDay, today); next != nil {
			return civilDate(*next)
		}
	}
	return AddMonthsClamped(today, 1)
}

// AddMonthsClamped advances a civil date by calendar months preserving its
// day, clamped to the last day of the target month (January 31 + 1 month =
// February 28/29). It never shifts through a shorter month.
func AddMonthsClamped(anchor time.Time, months int) time.Time {
	year, month, day := anchor.Date()
	target := time.Date(year, month+time.Month(months), 1, 0, 0, 0, 0, time.UTC)
	last := time.Date(target.Year(), target.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
	if day > last {
		day = last
	}
	if day < 1 {
		day = 1
	}
	return time.Date(target.Year(), target.Month(), day, 0, 0, 0, 0, time.UTC)
}

func civilDate(value time.Time) time.Time {
	return time.Date(value.Year(), value.Month(), value.Day(), 0, 0, 0, 0, time.UTC)
}

// InstallmentPlan is the immutable purchase plan used for derived progress.
type InstallmentPlan struct {
	Total       int64
	Installment int64
	Count       int
	RateE4      *int32
	FirstDate   time.Time
}

// InstallmentState is the derived progress of a plan on a civil day.
type InstallmentState struct {
	Paid               int
	Pending            int
	PendingMinor       int64
	NextDate           *time.Time
	NextInstallmentDue int64
}

func (p InstallmentPlan) zeroRate() bool {
	return p.RateE4 == nil || *p.RateE4 == 0
}

// InstallmentDate returns the due date of the one-based index (0 is the first
// installment), preserving the first date's day with month-end clamping.
func (p InstallmentPlan) InstallmentDate(index int) time.Time {
	return AddMonthsClamped(civilDate(p.FirstDate), index)
}

// AmountAt returns the scheduled amount for a zero-based installment index.
// With no interest the last installment absorbs the division remainder. With
// interest the stored installment is informational and repeated as-is.
func (p InstallmentPlan) AmountAt(index int) int64 {
	if index < 0 || index >= p.Count {
		return 0
	}
	if p.zeroRate() && index == p.Count-1 {
		last := p.Total - p.Installment*int64(p.Count-1)
		if last > 0 {
			return last
		}
	}
	return p.Installment
}

// Evaluate derives paid and pending installments and the remaining purchase
// principal as of the profile's civil day. A plan whose purchase was reversed
// is excluded by the caller and is not represented here.
func (p InstallmentPlan) Evaluate(today time.Time) InstallmentState {
	today = civilDate(today)
	paid := 0
	for paid < p.Count && !p.InstallmentDate(paid).After(today) {
		paid++
	}
	state := InstallmentState{Paid: paid, Pending: p.Count - paid}
	if state.Pending == 0 {
		return state
	}
	if p.zeroRate() {
		remaining := p.Total - int64(paid)*p.Installment
		if remaining < 0 {
			remaining = 0
		}
		state.PendingMinor = remaining
	} else {
		balance := p.Total
		for step := 0; step < paid && balance > 0; step++ {
			interest := MonthlyInterest(balance, p.RateE4)
			principal := p.Installment - interest
			if principal <= 0 {
				break
			}
			if principal > balance {
				principal = balance
			}
			balance -= principal
		}
		state.PendingMinor = balance
	}
	next := p.InstallmentDate(paid)
	state.NextDate = &next
	state.NextInstallmentDue = p.AmountAt(paid)
	return state
}

// DueInMonth returns the scheduled installment amount whose due date falls in
// the given calendar month. Each active plan has at most one installment per
// month; reversed plans are filtered out by the caller.
func (p InstallmentPlan) DueInMonth(year int, month time.Month) (int64, bool) {
	for index := 0; index < p.Count; index++ {
		due := p.InstallmentDate(index)
		if due.Year() == year && due.Month() == month {
			return p.AmountAt(index), true
		}
	}
	return 0, false
}

// SumDueInMonth adds the scheduled installment of every plan whose due date
// falls in the given civil month. It returns false when no plan has a due
// installment that month.
func SumDueInMonth(plans []InstallmentPlan, year int, month time.Month) (int64, bool, error) {
	var total int64
	found := false
	for _, plan := range plans {
		due, ok := plan.DueInMonth(year, month)
		if !ok || due <= 0 {
			continue
		}
		if total > math.MaxInt64-due {
			return 0, false, ErrInstallment
		}
		total += due
		found = true
	}
	return total, found, nil
}

package split

import (
	"math"
	"math/bits"

	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
)

// Savings allocates only the covered part. A 128-bit intermediate keeps the
// quotient exact even when the sum of savings approaches MaxInt64.
func Savings(total int64, savings []int64, payer int) ([]int64, int64, error) {
	if total <= 0 || total > money.MaxPostingMinor || payer < 0 || payer >= len(savings) {
		return nil, 0, ErrInvalid
	}
	var sum int64
	for _, value := range savings {
		if value < 0 || value > math.MaxInt64-sum {
			return nil, 0, ErrInvalid
		}
		sum += value
	}
	if sum == 0 {
		return nil, 0, ErrInvalid
	}
	covered := min(total, sum)
	parts := make([]int64, len(savings))
	remaining := covered
	for i, value := range savings {
		if value <= 0 {
			continue
		}
		hi, lo := bits.Mul64(uint64(covered), uint64(value))
		quotient, _ := bits.Div64(hi, lo, uint64(sum))
		// The quotient cannot exceed covered (at most MaxPostingMinor).
		if quotient > math.MaxInt64 {
			return nil, 0, ErrInvalid
		}
		parts[i] = int64(quotient)
		remaining -= parts[i]
	}
	if remaining > 0 && savings[payer] > 0 {
		parts[payer]++
		remaining--
	}
	for i, value := range savings {
		if remaining == 0 {
			break
		}
		if i != payer && value > 0 {
			parts[i]++
			remaining--
		}
	}
	return parts, total - covered, nil
}

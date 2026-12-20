package sharedexpenses

import (
	"context"
	"math/big"

	"github.com/oscar503sv/amuniva/backend/internal/financialrules/split"
	"github.com/oscar503sv/amuniva/backend/internal/sharedexpenses/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

func (c *Command) loadAdjustmentSplit(ctx context.Context, q *repository.Queries, scope spaces.AuthorizedSpace) error {
	rows, err := q.ReadOriginalAdjustmentSplit(ctx, repository.ReadOriginalAdjustmentSplitParams{
		HouseholdID: scope.SpaceID(), ActorID: scope.ActorUserID(), ExpenseID: c.ExpenseID,
	})
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return ErrUnavailable
	}
	if c.Negative {
		return c.loadAdjustmentRefundSplit(ctx, q, scope)
	}
	c.Method = split.Method(rows[0].SplitMethod)
	c.Members = make([]MemberParameter, len(rows))
	var weightTotal int64
	for _, row := range rows {
		if c.Method == split.Percent {
			weightTotal += row.SplitParameter
		} else {
			weightTotal += row.AmountMinor
		}
	}
	if c.Method == split.Equal || (c.Method == split.Percent && weightTotal == split.BasisPoints) {
		for i, row := range rows {
			c.Members[i] = MemberParameter{UserID: row.UserID, Value: row.SplitParameter}
		}
		return nil
	}

	// Fixed original amounts become proportional weights for the smaller or
	// larger delta. Floor each share exactly, then use the same remainder
	// order as the other rules, starting with the payer.
	if weightTotal == 0 {
		return ErrCommand
	}
	method := c.Method
	c.Method = split.Amounts
	remaining := c.TotalMinor
	payerIndex := -1
	for i, row := range rows {
		weight := row.AmountMinor
		if method == split.Percent {
			weight = row.SplitParameter
		}
		scaled := new(big.Int).Mul(big.NewInt(c.TotalMinor), big.NewInt(weight))
		scaled.Quo(scaled, big.NewInt(weightTotal))
		value := scaled.Int64()
		c.Members[i] = MemberParameter{UserID: row.UserID, Value: value}
		remaining -= value
		if row.UserID == c.PayerID && weight > 0 {
			payerIndex = i
		}
	}
	if payerIndex >= 0 && remaining > 0 {
		c.Members[payerIndex].Value++
		remaining--
	}
	for i := range c.Members {
		if remaining == 0 {
			break
		}
		if i != payerIndex && (method != split.Percent || rows[i].SplitParameter > 0) {
			c.Members[i].Value++
			remaining--
		}
	}
	members := c.Members[:0]
	for _, member := range c.Members {
		if member.Value > 0 {
			members = append(members, member)
		}
	}
	c.Members = members
	return nil
}

func (c *Command) loadAdjustmentRefundSplit(ctx context.Context, q *repository.Queries, scope spaces.AuthorizedSpace) error {
	rows, err := q.ReadAdjustmentRefundSplit(ctx, repository.ReadAdjustmentRefundSplitParams{
		HouseholdID: scope.SpaceID(), ActorID: scope.ActorUserID(), ExpenseID: c.ExpenseID,
	})
	if err != nil {
		return err
	}
	// Lifetime capacity can exceed int64 even though each adjustment is bounded.
	total := big.NewInt(c.TotalMinor)
	var capacity big.Int
	weights := make([]big.Int, len(rows))
	for i, row := range rows {
		if _, ok := weights[i].SetString(row.Available, 10); !ok || weights[i].Sign() <= 0 {
			return ErrState
		}
		capacity.Add(&capacity, &weights[i])
	}
	if capacity.Cmp(total) < 0 {
		return ErrState
	}

	c.Method = split.Amounts
	c.Members = make([]MemberParameter, len(rows))
	remaining := c.TotalMinor
	payerIndex := -1
	for i, row := range rows {
		var scaled big.Int
		scaled.Mul(total, &weights[i]).Quo(&scaled, &capacity)
		share := scaled.Int64()
		c.Members[i] = MemberParameter{UserID: row.UserID, Value: share}
		remaining -= share
		if row.UserID == c.PayerID {
			payerIndex = i
		}
	}

	// The payer gets the first remaining cent, followed by membership order.
	// When a remainder exists, total is less than capacity and each floor
	// leaves at least one cent of capacity in that participant's share.
	if payerIndex >= 0 && remaining > 0 {
		c.Members[payerIndex].Value++
		remaining--
	}
	for i := range c.Members {
		if remaining == 0 {
			break
		}
		if i != payerIndex {
			c.Members[i].Value++
			remaining--
		}
	}
	members := c.Members[:0]
	for _, member := range c.Members {
		if member.Value > 0 {
			members = append(members, member)
		}
	}
	c.Members = members
	return nil
}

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
	c.Method = split.Method(rows[0].SplitMethod)
	c.Members = make([]MemberParameter, len(rows))
	if c.Method != split.Amounts {
		for i, row := range rows {
			c.Members[i] = MemberParameter{UserID: row.UserID, Value: row.SplitParameter}
		}
		return nil
	}

	// Fixed original amounts become proportional weights for the smaller or
	// larger delta. Floor each share exactly, then use the same remainder
	// order as the other rules, starting with the payer.
	remaining := c.TotalMinor
	payerIndex := -1
	for i, row := range rows {
		scaled := new(big.Int).Mul(big.NewInt(c.TotalMinor), big.NewInt(row.AmountMinor))
		scaled.Quo(scaled, big.NewInt(row.TotalMinor))
		value := scaled.Int64()
		c.Members[i] = MemberParameter{UserID: row.UserID, Value: value}
		remaining -= value
		if row.UserID == c.PayerID {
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

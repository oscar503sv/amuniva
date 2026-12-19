package planning

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/loan"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
	"github.com/oscar503sv/amuniva/backend/internal/planning/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

type cardInstallmentPlans map[string][]loan.InstallmentPlan

// loadCardInstallmentPlans loads active, non-reversed plans for every card
// referenced by a page in a single query bounded to the authorized space.
func loadCardInstallmentPlans(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, cards []pgtype.UUID) (cardInstallmentPlans, error) {
	result := cardInstallmentPlans{}
	unique := make(map[string]pgtype.UUID, len(cards))
	for _, card := range cards {
		if card.Valid {
			unique[card.String()] = card
		}
	}
	if len(unique) == 0 {
		return result, nil
	}
	ids := make([]pgtype.UUID, 0, len(unique))
	for _, card := range unique {
		ids = append(ids, card)
	}
	rows, err := repository.New(tx).ListCardInstallmentPlansByCards(ctx, repository.ListCardInstallmentPlansByCardsParams{
		SpaceID: space.SpaceID(), CardIds: ids,
	})
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		var rate *int32
		if row.AnnualRateE4.Valid {
			value := row.AnnualRateE4.Int32
			rate = &value
		}
		key := row.CardAccountID.String()
		result[key] = append(result[key], loan.InstallmentPlan{
			Total: row.AmountMinor, Installment: row.InstallmentMinor,
			Count: int(row.InstallmentCount), RateE4: rate,
			FirstDate: row.FirstInstallmentDate.Time,
		})
	}
	return result, nil
}

func cardInstallmentsDue(plans cardInstallmentPlans, cardID pgtype.UUID, due time.Time, exponent int16) (*string, error) {
	if !cardID.Valid {
		return nil, nil
	}
	total, found, err := loan.SumDueInMonth(plans[cardID.String()], due.Year(), due.Month())
	if err != nil {
		return nil, err
	}
	if !found || total <= 0 {
		return nil, nil
	}
	formatted := money.Format(total, int(exponent))
	return &formatted, nil
}

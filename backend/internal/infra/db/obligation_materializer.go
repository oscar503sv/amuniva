package db

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/recurrence"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

const (
	obligationDiscoveryTimeout   = 5 * time.Second
	obligationMaterializeTimeout = 2 * time.Second
)

type ObligationMaterializerStore struct {
	pool *pgxpool.Pool
}

type ObligationMaterializeCounts struct {
	Obligations int
	Inserted    int64
}

func NewObligationMaterializerStore(pool *pgxpool.Pool) *ObligationMaterializerStore {
	return &ObligationMaterializerStore{pool: pool}
}

func (s *ObligationMaterializerStore) PendingSpaces(ctx context.Context, limit int32) ([]pgtype.UUID, error) {
	ctx, cancel := context.WithTimeout(ctx, obligationDiscoveryTimeout)
	defer cancel()
	return dbgen.New(s.pool).ListPendingObligationSpaces(ctx, dbgen.ListPendingObligationSpacesParams{
		SpaceLimit: limit, HorizonDays: recurrence.HorizonDays,
	})
}

func (s *ObligationMaterializerStore) MaterializeSpace(ctx context.Context, spaceID pgtype.UUID) (ObligationMaterializeCounts, error) {
	ctx, cancel := context.WithTimeout(ctx, obligationMaterializeTimeout)
	defer cancel()

	var counts ObligationMaterializeCounts
	// A stable snapshot keeps the owner's profile zone consistent between claim
	// and insert, even when the profile is updated in another transaction.
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout = '250ms'; SET LOCAL statement_timeout = '1500ms'"); err != nil {
			return err
		}
		queries := dbgen.New(tx)
		rows, err := queries.ClaimObligationSchedules(ctx, dbgen.ClaimObligationSchedulesParams{
			SpaceID: spaceID, HorizonDays: recurrence.HorizonDays,
		})
		if err != nil {
			return err
		}
		for _, row := range rows {
			inserted, err := materializeSchedule(ctx, queries, spaceID, row)
			if err != nil {
				return err
			}
			counts.Obligations++
			counts.Inserted += inserted
		}
		return nil
	})
	if err != nil {
		return ObligationMaterializeCounts{}, err
	}
	return counts, nil
}

func materializeSchedule(ctx context.Context, queries *dbgen.Queries, spaceID pgtype.UUID, row dbgen.ClaimObligationSchedulesRow) (int64, error) {
	// Weekly, monthly and yearly values have disjoint required fields. The
	// database constraints enforce their presence and ranges before a claim.
	schedule := recurrence.Schedule{
		Recurrence: recurrence.Recurrence{
			Frequency: row.Frequency, Interval: row.FrequencyInterval,
			DayOfMonth: &row.DayOfMonth, DayOfWeek: &row.DayOfWeek, MonthOfYear: &row.MonthOfYear,
		},
		Start: row.StartDate.Time, End: row.EndDate.Time,
	}
	today := row.Today.Time
	from, through := schedule.Extension(today.AddDate(0, 0, -recurrence.BackfillDays),
		today.AddDate(0, 0, recurrence.HorizonDays), row.MaterializedThrough.Time)
	if from.After(through) {
		return 0, nil
	}
	days := schedule.Dates(from, through)
	dates := make([]pgtype.Date, len(days))
	for i, day := range days {
		dates[i] = pgtype.Date{Time: day, Valid: true}
	}
	return queries.MaterializeObligationOccurrences(ctx, dbgen.MaterializeObligationOccurrencesParams{
		ObligationID: row.ID, SpaceID: spaceID, Dates: dates, ThroughDate: pgtype.Date{Time: through, Valid: true},
	})
}

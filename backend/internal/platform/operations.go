package platform

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/platform/internal/repository"
)

type Week struct {
	Week     string `json:"week"`
	Signups  int64  `json:"signups"`
	Closures int64  `json:"closures"`
}
type Operations struct {
	ActiveUsers      int64     `json:"activeUsers"`
	ActiveHouseholds int64     `json:"activeHouseholds"`
	Exports          int64     `json:"exports"`
	Open             int64     `json:"open"`
	Pending          int64     `json:"pending"`
	Resolved         int64     `json:"resolved"`
	MailPending      int64     `json:"mailPending"`
	OldestSeconds    int64     `json:"oldestSeconds"`
	MailFailed       int64     `json:"mailFailed"`
	LastFailure      time.Time `json:"lastFailure,omitzero"`
	PurgesPending    int64     `json:"purgesPending"`
	PurgesFailed     int64     `json:"purgesFailed"`
	Weeks            []Week    `json:"weeks"`
}

func (s *Service) Operations(ctx context.Context, a Actor) (Operations, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var result Operations
	err := s.consoleTx(ctx, a, Panel, pgtype.UUID{}, func(tx repository.Tx) error {
		r, err := tx.ConsoleOperations(ctx)
		if err != nil {
			return err
		}
		rows, err := tx.ConsoleWeeks(ctx)
		if err != nil {
			return err
		}
		result = Operations{ActiveUsers: r.ActiveUsers, ActiveHouseholds: r.ActiveHomes, Exports: r.Exports,
			Open: r.Opened, Pending: r.Waiting, Resolved: r.Resolved, MailPending: r.Pending, OldestSeconds: r.AgeSeconds,
			MailFailed: r.Failed, LastFailure: r.LastFailure.Time.UTC(), PurgesPending: r.Scheduled, PurgesFailed: r.Retrying}
		for _, w := range rows {
			result.Weeks = append(result.Weeks, Week{w.Week, w.Signups, w.Closures})
		}
		return nil
	})
	if err != nil {
		return Operations{}, err
	}
	return result, nil
}

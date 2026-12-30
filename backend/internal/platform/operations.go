package platform

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/platform/internal/repository"
)

type Week struct {
	Week     string `json:"week"`
	Signups  int64  `json:"signups"`
	Closures int64  `json:"closures"`
}
type BetaProgress struct {
	Sent       int64 `json:"sent"`
	Registered int64 `json:"registered"`
	Verified   int64 `json:"verified"`
	Active     int64 `json:"active"`
}
type Operations struct {
	Beta       BetaProgress `json:"beta"`
	Expiring   int64        `json:"expiring"`
	Expired    int64        `json:"expired"`
	Unassigned int64        `json:"unassigned"`

	PaymentReviews   int64     `json:"paymentReviews"`
	ManualPlus       *int64    `json:"manualPlus,omitempty"`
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

// One entry per API process. Only the actor-independent projection belongs here.
type operationsCache struct {
	mu      sync.Mutex
	expires time.Time
	value   Operations
}

func (c *operationsCache) get(ctx context.Context, load func() (Operations, error)) (Operations, error) {
	// Collapse simultaneous refreshes. The loader runs within the panel deadline.
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Operations{}, err
	}
	if !time.Now().Before(c.expires) {
		value, err := load()
		if err != nil {
			return Operations{}, err
		}
		c.value = value
		c.expires = time.Now().Add(30 * time.Second)
	}
	result := c.value
	result.Weeks = slices.Clone(result.Weeks)
	return result, nil
}

func (s *Service) Operations(ctx context.Context, a Actor) (Operations, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var result Operations
	err := s.consoleTx(ctx, a, Panel, pgtype.UUID{}, func(tx repository.Tx) error {
		var err error
		result, err = s.panel.get(ctx, func() (Operations, error) { return readOperations(ctx, tx) })
		return err
	})
	if err != nil {
		return Operations{}, err
	}
	if !a.allows(Directory) {
		result.ManualPlus = nil
	}
	return result, nil
}

func readOperations(ctx context.Context, tx repository.Tx) (Operations, error) {
	r, err := tx.ConsoleOperations(ctx)
	if err != nil {
		return Operations{}, err
	}
	rows, err := tx.ConsoleWeeks(ctx)
	if err != nil {
		return Operations{}, err
	}
	result := Operations{
		PaymentReviews: r.PaymentReviews,
		Beta:           BetaProgress{r.Sent, r.Registered, r.Verified, r.Active},
		Expiring:       r.Expiring, Expired: r.Expired, Unassigned: r.Unassigned,
		ManualPlus: &r.ManualPlus, ActiveUsers: r.ActiveUsers, ActiveHouseholds: r.ActiveHomes, Exports: r.Exports,
		Open: r.Opened, Pending: r.Waiting, Resolved: r.Resolved, MailPending: r.Pending, OldestSeconds: r.AgeSeconds,
		MailFailed: r.Failed, LastFailure: r.LastFailure.Time.UTC(), PurgesPending: r.Scheduled, PurgesFailed: r.Retrying}
	for _, w := range rows {
		result.Weeks = append(result.Weeks, Week{w.Week, w.Signups, w.Closures})
	}
	return result, nil
}

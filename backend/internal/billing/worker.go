package billing

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/oscar503sv/amuniva/backend/internal/infra/email"
	"github.com/oscar503sv/amuniva/backend/internal/infra/outbox"
)

type Worker struct {
	Service
	Sender email.Sender
	Footer email.Footer
	Origin string
	Local  bool
	Paused bool
}

func (w Worker) Handle(ctx context.Context, e outbox.Event) error {
	if w.Paused {
		return errors.New("billing paused")
	}
	if e.Type == "plus.verify" {
		if e.AggregateType != "plus_verification" || !ValidID(e.AggregateID) {
			return errors.New("invalid payment event")
		}
		var external string
		if err := w.DB.QueryRow(ctx, "SELECT amuniva.plus_external($1)", e.AggregateID).Scan(&external); err != nil {
			return err
		}
		_, err := w.Confirm(ctx, external, "", "")
		return err
	}
	var recipient, locale string
	var deadline time.Time
	err := w.DB.QueryRow(ctx, `SELECT recipient,locale,deadline FROM amuniva.plus_notice($1,$2,$3)`, e.EventID, e.AggregateID, e.Type).Scan(&recipient, &locale, &deadline)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	message, err := email.Render(email.KindPlus, email.Locale(locale), email.PlusData{
		Action: email.Action{To: recipient, Footer: w.Footer, ActionURL: w.Origin + "/app/plus", AllowLocalHTTP: w.Local},
		Event:  e.Type, Deadline: localDeadline(deadline, locale),
	})
	if err != nil {
		return err
	}
	return w.Sender.Send(ctx, message, e.EventID)
}

// plus_notice converts the UTC instant to the profile's wall clock in PostgreSQL.
func localDeadline(d time.Time, locale string) string {
	if locale == "en" {
		return d.Format("January 2, 2006, 15:04")
	}
	months := [...]string{"", "enero", "febrero", "marzo", "abril", "mayo", "junio", "julio", "agosto", "septiembre", "octubre", "noviembre", "diciembre"}
	return fmt.Sprintf("%d de %s de %d, %02d:%02d", d.Day(), months[d.Month()], d.Year(), d.Hour(), d.Minute())
}

func (w Worker) Run(ctx context.Context, logger *slog.Logger) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := w.Reconcile(ctx); err != nil && ctx.Err() == nil {
			logger.Warn("payment reconciliation incomplete")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

type candidate struct {
	Ref    string
	Link   *string
	Active bool
}

func (w Worker) Reconcile(ctx context.Context) error {
	rows, err := w.DB.Query(ctx, "SELECT ref::text,link,active FROM amuniva.plus_due($1)", w.Live)
	if err != nil {
		return err
	}
	batch, err := pgx.CollectRows(rows, pgx.RowToStructByPos[candidate])
	if err != nil {
		return err
	}
	var failure error
	for _, item := range batch {
		if err = w.inspect(ctx, item); err != nil {
			failure = err
		}
	}
	return failure
}

func (w Worker) inspect(ctx context.Context, c candidate) error {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	if c.Link == nil {
		link, err := w.Provider.Recover(ctx, c.Ref)
		if err != nil {
			return err
		}
		c.Active, err = w.attach(ctx, c.Ref, link)
		if err != nil {
			return err
		}
		c.Link = &link.ID
	}
	link, err := w.Provider.Inspect(ctx, *c.Link, c.Ref)
	if err != nil {
		return err
	}
	if !c.Active {
		_ = w.Provider.Disable(ctx, *c.Link)
	}
	var failure error
	seen := map[string]bool{}
	for _, tx := range link.Transactions {
		if seen[tx] {
			continue
		}
		seen[tx] = true
		if _, err = w.Confirm(ctx, tx, c.Ref, ""); err != nil {
			failure = err
		}
	}
	return failure
}

package platform

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/platform/internal/repository"
)

var ErrPaymentConflict = errors.New("payment or coverage changed")

type PaymentSearch struct{ Status, Mode, From, To, Transaction, UserID, Cursor string }

type Payment struct {
	ID          string         `json:"id"`
	Recorded    time.Time      `json:"recorded"`
	Term        string         `json:"term"`
	Live        bool           `json:"live"`
	Status      string         `json:"status"`
	Start       *time.Time     `json:"start,omitempty"`
	End         *time.Time     `json:"end,omitempty"`
	Refunded    *time.Time     `json:"refunded,omitempty"`
	UserID      *string        `json:"userId,omitempty"`
	Review      *string        `json:"review,omitempty"`
	Transaction *string        `json:"transaction,omitempty"`
	Amount      string         `json:"amount,omitempty"`
	Reason      *string        `json:"reason,omitempty"`
	Note        *string        `json:"note,omitempty"`
	Preview     *RefundPreview `json:"preview,omitempty"`
}

type RefundPreview struct {
	Version    string     `json:"version"`
	Late       bool       `json:"late"`
	PaidUntil  *time.Time `json:"paidUntil,omitempty"`
	GraceUntil *time.Time `json:"graceUntil,omitempty"`
	Gift       bool       `json:"gift"`
	GiftUntil  *time.Time `json:"giftUntil,omitempty"`
	Account    *string    `json:"account,omitempty"`
	Moved      int32      `json:"moved"`
	NextStart  *time.Time `json:"nextStart,omitempty"`
}

type PaymentPage struct {
	Items []Payment `json:"items"`
	Next  string    `json:"next,omitempty"`
}

func (in PaymentSearch) filter() (repository.PaymentFilter, error) {
	f := repository.PaymentFilter{Buyer: parseID(in.UserID), Cursor: parseID(in.Cursor), External: in.Transaction, State: in.Status}
	if in.UserID != "" && !f.Buyer.Valid || in.Cursor != "" && !f.Cursor.Valid ||
		in.Status != "" && in.Status != "PAID" && in.Status != "REVIEW" && in.Status != "REFUNDED" ||
		in.Mode != "" && in.Mode != "LIVE" && in.Mode != "TEST" {
		return f, invalid("filter")
	}
	if in.Transaction != "" {
		id := parseID(in.Transaction)
		if !id.Valid || id.Bytes == [16]byte{} {
			return f, invalid("transaction")
		}
		f.External = id.String()
	}
	if in.Mode != "" {
		live := in.Mode == "LIVE"
		f.Live = &live
	}
	if in.From != "" {
		d, err := time.Parse(time.DateOnly, in.From)
		if err != nil {
			return f, invalid("from")
		}
		f.From = &d
	}
	if in.To != "" {
		d, err := time.Parse(time.DateOnly, in.To)
		if err != nil || f.From != nil && d.Before(*f.From) {
			return f, invalid("to")
		}
		d = d.AddDate(0, 0, 1)
		f.Before = &d
	}
	return f, nil
}

func (s *Service) readPayments(ctx context.Context, a Actor, in PaymentSearch, target string) (PaymentPage, error) {
	page := PaymentPage{Items: []Payment{}}
	op := operation{permission: Payments, action: "PAYMENT_LIST"}
	if target != "" {
		op.action = "PAYMENT_VIEW"
	}
	err := s.run(ctx, a, op, func(tx repository.Tx, op *operation) error {
		if in.Transaction != "" && !a.allows(Refunds) {
			return identity.ErrConsoleDenied
		}
		f, err := in.filter()
		if err != nil {
			return err
		}
		op.target = a.user
		if target != "" {
			f.Target = parseID(target)
			if !f.Target.Valid {
				return ErrMissing
			}
			op.target = f.Target
		}
		rows, err := tx.Payments(ctx, a.digest[:], f)
		if err != nil {
			return err
		}
		if target != "" && len(rows) == 0 {
			return ErrMissing
		}
		for i, r := range rows {
			if i == 50 {
				page.Next = rows[i-1].ID
				break
			}
			p := Payment{ID: r.ID, Recorded: r.Recorded.UTC(), Term: r.Term, Live: r.Live, Status: r.Status, Start: r.Start, End: r.End,
				Refunded: r.Refunded, UserID: r.Buyer, Review: r.Review, Transaction: r.External, Reason: r.Reason, Note: r.Note}
			if r.Cents != nil {
				p.Amount = money.Format(*r.Cents, 2)
			}
			if r.Version != nil {
				p.Preview = &RefundPreview{*r.Version, r.Late, r.PaidUntil, r.GraceUntil, *r.Gift, r.GiftUntil, r.Account, *r.Moved, r.NextStart}
			}
			page.Items = append(page.Items, p)
		}
		return nil
	})
	if err != nil {
		return PaymentPage{}, err
	}
	return page, nil
}

func (s *Service) ListPayments(ctx context.Context, a Actor, in PaymentSearch) (PaymentPage, error) {
	return s.readPayments(ctx, a, in, "")
}

func (s *Service) Payment(ctx context.Context, a Actor, target string) (Payment, error) {
	if target == "" {
		return Payment{}, ErrMissing
	}
	page, err := s.readPayments(ctx, a, PaymentSearch{}, target)
	if err != nil {
		return Payment{}, err
	}
	return page.Items[0], nil
}

type RefundInput struct{ Reason, Note, Confirmation, Version string }

func (s *Service) CheckRefund(ctx context.Context, a Actor, target string) error {
	return s.checkWrite(ctx, a, target, "PAYMENT_REFUND", Refunds)
}

// The facade locks both accounts in UUID order and revalidates the session.
// A payment is its own idempotency key, including after an uncertain response.
func (s *Service) Refund(ctx context.Context, a Actor, target string, in RefundInput) error {
	if err := s.CheckRefund(ctx, a, target); err != nil {
		return err
	}
	note := strings.TrimSpace(in.Note)
	if note != "" && !ticketText(note, 1000) {
		return invalid("note")
	}
	result, err := s.store.ConsoleRefund(ctx, repository.Refund{Token: a.digest[:], PaymentID: parseID(target), Motive: in.Reason,
		Note: note, Confirmation: in.Confirmation, Version: in.Version})
	if err != nil {
		return err
	}
	switch result {
	case "ok":
		return nil
	case "missing":
		return ErrMissing
	case "conflict", "late":
		return ErrPaymentConflict
	case "invalid":
		return invalid("refund")
	default:
		return identity.ErrConsoleDenied
	}
}

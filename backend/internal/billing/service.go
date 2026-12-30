// Package billing manages prepaid personal Plus and its hosted checkout.
package billing

import (
	"context"
	"crypto/sha256"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/idempotency"
)

type DB interface {
	BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error)
	QueryRow(context.Context, string, ...any) pgx.Row
	Query(context.Context, string, ...any) (pgx.Rows, error)
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

type Link struct {
	ID, URL      string
	Transactions []string
}
type Payment struct {
	ID, Order, Currency       string
	Amount                    int64
	Approved, Live, Supported bool
}

var ErrNotSent = errors.New("payment request not sent")

type Provider interface {
	Create(context.Context, string, string, int64, time.Time) (Link, error)
	Recover(context.Context, string) (Link, error)
	Inspect(context.Context, string, string) (Link, error)
	Disable(context.Context, string) error
	ValidURL(string) bool
	ValidReturn(Return) bool
	Webhook([]byte, string) (string, bool)
	Lookup(context.Context, string) (Payment, error)
}

type Service struct {
	DB       DB
	Provider Provider
	Live     bool
}

var ErrDaily = errors.New("daily checkout limit")

func CheckMode(ctx context.Context, db DB, live bool) error {
	var ok bool
	if err := db.QueryRow(ctx, "SELECT amuniva.plus_mode_ok($1)", live).Scan(&ok); err != nil || !ok {
		return errors.New("WOMPI_MODE incompatible with confirmed payments or missing billing schema")
	}
	return nil
}

var ErrClosed = errors.New("order unavailable")

func ValidID(value string) bool {
	var id pgtype.UUID
	return len(value) == 36 && id.Scan(value) == nil && id.Valid && id.Bytes != [16]byte{} && strings.EqualFold(value, id.String())
}

const (
	monthly int64 = 699
	annual  int64 = 5999
)

type order struct {
	ref     pgtype.UUID
	expires time.Time
	amount  int64
	url     string
	create  bool
	oldLink string
}

// Only the transaction inserting a new order owns the POST. Even a crash
// between COMMIT and sending it cannot lead to a second POST for that order.
func (s Service) reserve(ctx context.Context, user, term, key string) (order, error) {
	var o order
	var actor, space pgtype.UUID
	if actor.Scan(user) != nil || !idempotency.ValidKey(key) || (term != "MONTH" && term != "YEAR") {
		return o, ErrClosed
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return o, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	err = tx.QueryRow(ctx, `SELECT s.id FROM amuniva.users u JOIN amuniva.spaces s ON s.personal_owner_user_id=u.id
 WHERE u.id=$1 AND u.status='ACTIVE' AND s.kind='PERSONAL' FOR UPDATE OF u`, actor).Scan(&space)
	if err != nil {
		return o, err
	}
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('personal-plan:'||$1::uuid::text,0))`, space); err != nil {
		return o, err
	}
	var allowed bool
	err = tx.QueryRow(ctx, `SELECT manual_grant_id IS NULL OR manual_expires_at IS NOT NULL FROM amuniva.space_plans WHERE space_id=$1`, space).Scan(&allowed)
	if err != nil {
		return o, err
	}
	if !allowed {
		return o, ErrClosed
	}
	hash := sha256.Sum256([]byte(term))
	rid, replay, err := idempotency.Reserve(ctx, tx, actor, "plus.checkout", "plus_order", key, hash[:], 200)
	if err != nil {
		return o, err
	}
	if !replay.Valid {
		err = tx.QueryRow(ctx, `UPDATE amuniva.plus_orders SET status='REPLACED'
 WHERE buyer=$1 AND status='PENDING' AND (expires_at<=statement_timestamp() OR term<>$2 OR live<>$3)
 RETURNING coalesce(link_id,'')`, actor, term, s.Live).Scan(&o.oldLink)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return o, err
		}
	}
	err = tx.QueryRow(ctx, `SELECT id,expires_at,amount_minor,coalesce(link_url,''),retry_create FROM amuniva.plus_orders
 WHERE buyer=$1 AND status='PENDING' AND expires_at>statement_timestamp() AND term=$2 AND live=$3 AND ($4::uuid IS NULL OR id=$4)`, actor, term, s.Live, replay).Scan(&o.ref, &o.expires, &o.amount, &o.url, &o.create)
	if err == nil && o.create {
		_, err = tx.Exec(ctx, `UPDATE amuniva.plus_orders SET retry_create=false WHERE id=$1`, o.ref)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		if replay.Valid {
			return o, ErrClosed
		}
		var capped bool
		err = tx.QueryRow(ctx, `SELECT count(*)>=12 FROM amuniva.plus_orders WHERE buyer=$1 AND created_at>statement_timestamp()-interval '24 hours'`, actor).Scan(&capped)
		if err != nil {
			return o, err
		}
		if capped {
			return o, ErrDaily
		}
		o.create = true
		o.amount = monthly
		if term == "YEAR" {
			o.amount = annual
		}
		err = tx.QueryRow(ctx, `INSERT INTO amuniva.plus_orders(buyer,term,amount_minor,live)
 VALUES($1,$2,$3,$4) RETURNING id,expires_at`, actor, term, o.amount, s.Live).Scan(&o.ref, &o.expires)
	}
	if err != nil {
		return o, err
	}
	if !replay.Valid {
		if err = idempotency.Complete(ctx, tx, actor, "plus_order", rid, o.ref, 200); err != nil {
			return o, err
		}
	}
	return o, tx.Commit(ctx)
}

func (s Service) attach(ctx context.Context, ref string, link Link) (bool, error) {
	var active bool
	err := s.DB.QueryRow(ctx, "SELECT coalesce(amuniva.plus_link($1,$2,$3,$4),false)", ref, link.ID, link.URL, s.Live).Scan(&active)
	return active, err
}

type Checkout struct {
	Order string `json:"order"`
	URL   string `json:"url"`
}

func (s Service) Checkout(ctx context.Context, user, term, key string) (Checkout, error) {
	o, err := s.reserve(ctx, user, term, key)
	if err != nil {
		return Checkout{}, err
	}
	if o.oldLink != "" {
		disable, stop := context.WithTimeout(ctx, 2*time.Second)
		_ = s.Provider.Disable(disable, o.oldLink)
		stop()
	}
	ref := o.ref.String()
	if o.url != "" && s.Provider.ValidURL(o.url) {
		return Checkout{ref, o.url}, nil
	}
	var l Link
	if o.create {
		l, err = s.Provider.Create(ctx, ref, term, o.amount, o.expires)
		if errors.Is(err, ErrNotSent) {
			retry, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
			defer cancel()
			if _, resetErr := s.DB.Exec(retry, `UPDATE amuniva.plus_orders SET retry_create=true WHERE id=$1 AND status='PENDING' AND link_id IS NULL`, o.ref); resetErr != nil {
				slog.Warn("payment reservation recovery failed")
			}
		}
	} else {
		l, err = s.Provider.Recover(ctx, ref)
	}
	if err != nil {
		return Checkout{}, err
	}
	active, err := s.attach(ctx, ref, l)
	if err != nil {
		return Checkout{}, err
	}
	if !active {
		_ = s.Provider.Disable(ctx, l.ID)
		return Checkout{}, ErrClosed
	}
	return Checkout{ref, l.URL}, nil
}

type Return struct {
	Order       string `json:"order"`
	Transaction string `json:"transaction"`
	Link        string `json:"link"`
	Amount      string `json:"amount"`
	Hash        string `json:"hash"`
}

func (s Service) Return(ctx context.Context, user string, r Return) (string, error) {
	if !ValidID(r.Order) || !s.Provider.ValidReturn(r) {
		return "INCOMPLETE", nil
	}
	var owns bool
	err := s.DB.QueryRow(ctx, `SELECT EXISTS(SELECT FROM amuniva.plus_orders WHERE id=$1 AND buyer=$2 AND link_id=$3 AND live=$4)`, r.Order, user, r.Link, s.Live).Scan(&owns)
	if err != nil || !owns {
		return "INCOMPLETE", err
	}
	status, err := s.Confirm(ctx, r.Transaction, r.Order, user)
	if err != nil {
		// Retain a retry even if the user closes this tab before another lookup.
		retry, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		if enqueueErr := s.Enqueue(retry, r.Transaction); enqueueErr != nil {
			return "PENDING", enqueueErr
		}
	}
	return status, err
}

// Confirm treats every notification as a hint. Only the GET result can
// establish the payment reference and evidence used by PostgreSQL.
func (s Service) Confirm(ctx context.Context, id, expected, user string) (string, error) {
	payment, err := s.Provider.Lookup(ctx, id)
	if err != nil {
		return "PENDING", err
	}
	if !payment.Approved || payment.Currency != "USD" {
		return "INCOMPLETE", nil
	}
	if !ValidID(payment.Order) {
		slog.Warn("payment verification failed", "class", "unknown_order")
		return "INCOMPLETE", nil
	}
	if expected != "" && payment.Order != expected {
		slog.Warn("payment verification failed", "class", "order_mismatch")
		return "INCOMPLETE", nil
	}
	var status string
	err = s.DB.QueryRow(ctx, "SELECT amuniva.plus_confirm($1,$2,$3,$4,$5,$6,nullif($7,'')::uuid)", payment.Order, payment.ID, payment.Amount, payment.Live, s.Live, payment.Supported, user).Scan(&status)
	if status == "UNKNOWN_ORDER" {
		slog.Warn("payment verification failed", "class", "unknown_order")
		return "INCOMPLETE", nil
	}
	if reason, review := strings.CutPrefix(status, "REVIEW_"); review {
		slog.Warn("payment requires review", "reason", reason)
		return "INCOMPLETE", nil
	}
	return status, err
}

func (s Service) Enqueue(ctx context.Context, id string) error {
	_, err := s.DB.Exec(ctx, "SELECT amuniva.plus_enqueue($1)", id)
	if err != nil {
		slog.Warn("payment enqueue failed")
	}
	return err
}

type Purchase struct {
	Term     string     `json:"term"`
	Amount   string     `json:"amount"`
	State    string     `json:"state"`
	Recorded time.Time  `json:"recorded"`
	Start    *time.Time `json:"start"`
	End      *time.Time `json:"end"`
}
type Summary struct {
	Monthly    string     `json:"monthly"`
	Annual     string     `json:"annual"`
	Plan       string     `json:"plan"`
	Indefinite bool       `json:"indefinite"`
	Gift       *time.Time `json:"gift"`
	Paid       *time.Time `json:"paid"`
	Grace      *time.Time `json:"grace"`
	Notice     string     `json:"notice"`
	History    []Purchase `json:"history"`
}

func (s Service) Summary(ctx context.Context, user string) (Summary, error) {
	// The plan, reminders and history must describe one snapshot even if a
	// concurrent refund moves the expiration between the two reads.
	var result Summary
	err := pgx.BeginTxFunc(ctx, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		result, err = readSummary(ctx, tx, user)
		return err
	})
	return result, err
}

func readSummary(ctx context.Context, tx pgx.Tx, user string) (Summary, error) {
	result := Summary{History: []Purchase{}, Monthly: money.Format(monthly, 2), Annual: money.Format(annual, 2)}
	err := tx.QueryRow(ctx, `SELECT p.plan,p.manual_grant_id IS NOT NULL AND p.manual_expires_at IS NULL,p.manual_expires_at,
 paid,paid+interval '72 hours',CASE WHEN paid<=statement_timestamp() THEN 'GRACE'
 WHEN paid<=statement_timestamp()+interval '24 hours' THEN 'DAY'
 WHEN paid<=statement_timestamp()+interval '168 hours' THEN 'WEEK' ELSE '' END
 FROM amuniva.spaces s JOIN amuniva.space_plans p ON p.space_id=s.id
 JOIN amuniva.users u ON u.id=s.personal_owner_user_id AND u.status='ACTIVE'
 CROSS JOIN LATERAL (SELECT max(ends_at) paid FROM amuniva.plus_periods WHERE buyer=u.id
 AND ends_at>statement_timestamp()-interval '72 hours') periods
 WHERE u.id=$1 AND s.kind='PERSONAL'`, user).Scan(&result.Plan, &result.Indefinite, &result.Gift, &result.Paid, &result.Grace, &result.Notice)
	if err != nil {
		return result, err
	}
	rows, err := tx.Query(ctx, `SELECT o.term,p.amount_minor,
 CASE WHEN r.refunded_at IS NOT NULL THEN 'REFUNDED' WHEN p.review IS NULL THEN 'PAID' ELSE 'REVIEW' END,
 p.recorded_at,CASE WHEN r.payment_id IS NULL THEN p.starts_at END,CASE WHEN r.payment_id IS NULL THEN p.ends_at END
 FROM amuniva.plus_orders o JOIN amuniva.plus_effective p ON p.order_id=o.id
 LEFT JOIN amuniva.plus_refunds r ON r.payment_id=p.id
 WHERE o.buyer=$1 ORDER BY p.recorded_at DESC,p.id DESC`, user)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var purchase Purchase
		var cents int64
		if err = rows.Scan(&purchase.Term, &cents, &purchase.State, &purchase.Recorded, &purchase.Start, &purchase.End); err != nil {
			return result, err
		}
		purchase.Amount = money.Format(cents, 2)
		result.History = append(result.History, purchase)
	}
	return result, rows.Err()
}

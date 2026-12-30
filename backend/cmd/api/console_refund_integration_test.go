//go:build integration

package main

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/oscar503sv/amuniva/backend/internal/billing"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/outbox"
)

func TestConsolePaymentDeadline(t *testing.T) {
	f := newSupport(t)
	deletionAssert(t, f.budgetFixture, `SELECT NOT amuniva.plus_request_late('REQUEST',now()-interval '168 hours',now())
 AND amuniva.plus_request_late('REQUEST',now()-interval '168 hours 1 microsecond',now())
 AND NOT amuniva.plus_request_late('ERROR',now()-interval '169 hours',now())
 AND NOT amuniva.plus_request_late('DUPLICATE',now()-interval '169 hours',now())`)
	_, _, token := f.staff("Billing")
	u := f.register()
	ref := makePlusOrder(t, f.budgetFixture, u, "MONTH")
	f.exec("UPDATE amuniva.plus_orders SET status='PAID' WHERE id=$1", ref)
	var id string
	if err := f.owner.QueryRow(t.Context(), `INSERT INTO amuniva.plus_payments(transaction_id,order_id,amount_minor,live,starts_at,ends_at,recorded_at)
 VALUES(uuidv7()::text,$1,699,false,now()-interval '35 days',now()-interval '4 days',now()-interval '35 days') RETURNING id::text`, ref).Scan(&id); err != nil {
		t.Fatal(err)
	}
	next := f.purchase(u, "MONTH")
	deletionAssert(t, f.budgetFixture, `SELECT inside.grace_until=prev.ends_at+interval '72 hours' AND boundary.grace_until IS NULL
 FROM amuniva.plus_payments prev
 CROSS JOIN LATERAL amuniva.plus_refund_plan($1,prev.ends_at+interval '72 hours'-interval '1 microsecond') inside
 CROSS JOIN LATERAL amuniva.plus_refund_plan($1,prev.ends_at+interval '72 hours') boundary
 WHERE prev.id=$2`, next, id)
	if f.payment(token, next).Preview.GraceUntil != nil {
		t.Fatal("expired grace included")
	}
	p := f.payment(token, id)
	// A changed term on the source order must invalidate the preview even
	// when no remaining period has changed.
	f.exec("UPDATE amuniva.plus_orders SET term='YEAR',amount_minor=5999 WHERE id=$1", ref)
	if f.payment(token, id).Preview.Version == p.Preview.Version {
		t.Fatal("purchase missing from version")
	}
	f.post(token, "payments/"+id+"/refund", `{"reason":"ERROR","confirmation":"WOMPI_REFUNDED","version":"`+f.payment(token, id).Preview.Version+`"}`, 204)
}

func TestConsolePaymentQuota(t *testing.T) {
	f := newSupport(t)
	_, _, one := f.staff("Billing")
	_, _, two := f.staff("Admin")
	id := f.purchase(f.register(), "MONTH")
	for range 99 {
		f.post(one, "payments/search", "{}", 200)
	}
	f.get(one, "payments/"+id, 200)
	if w := f.request(one, "payments/search", "{}", f.origin); w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Fatal("missing actor limit", w.Code)
	}
	f.get(one, "payments/"+id, 429)
	f.post(two, "payments/search", "{}", 200)
	for range 20 {
		f.post(two, "payments/"+id+"/refund", "{}", 400)
	}
	f.post(two, "payments/"+id+"/refund", "{}", 429)
	// The read-only POST has a separate IP budget, including requests
	// that fail before reaching the per-actor check.
	for range 198 {
		f.post("", "payments/search", "{}", 401)
	}
	f.post(two, "payments/search", "{}", 200)
	f.post(two, "payments/search", "{}", 429)
}

func TestConsolePaymentSessionSQL(t *testing.T) {
	f := newSupport(t)
	actor, _, token := f.staff("Admin")
	id := f.purchase(f.register(), "MONTH")
	version := f.payment(token, id).Preview.Version
	denied := func(raw string) {
		t.Helper()
		digest, _ := identity.SessionDigest(raw)
		var visible bool
		var outcome string
		if err := f.runtime.QueryRow(t.Context(), `SELECT EXISTS(SELECT FROM amuniva.console_payments($1,$2,NULL,NULL,NULL,NULL,NULL,NULL,NULL)),
    amuniva.console_refund($1,$2,'ERROR',NULL,'WOMPI_REFUNDED',$3)`, digest[:], id, version).Scan(&visible, &outcome); err != nil || visible || outcome != "denied" {
			t.Fatal("invalid session accepted by a facade", err, visible, outcome)
		}
	}
	f.exec("UPDATE amuniva.user_sessions SET mfa_verified_at=now() WHERE user_id=$1 AND kind='USER'", actor.user)
	denied(actor.token)
	f.exec("UPDATE amuniva.user_sessions SET mfa_verified_at=NULL WHERE user_id=$1 AND kind='CONSOLE'", actor.user)
	denied(token)
	f.exec("UPDATE amuniva.user_sessions SET mfa_verified_at=now(),idle_expires_at=now()-interval '1 second' WHERE user_id=$1 AND kind='CONSOLE'", actor.user)
	denied(token)
	f.exec("UPDATE amuniva.user_sessions SET idle_expires_at=absolute_expires_at,revoked_at=now() WHERE user_id=$1 AND kind='CONSOLE'", actor.user)
	denied(token)
}

func TestConsolePaymentErasure(t *testing.T) {
	f := newSupport(t)
	actor, _, token := f.staff("Billing")
	u := f.register()
	id := f.purchase(u, "MONTH")
	f.refund(token, id)
	db := spaceTestPool(t, "DB_TEST_WORKER_URL")
	f.exec("DELETE FROM amuniva.console_roles WHERE user_id=$1", actor.user)
	for _, user := range []string{u.user, actor.user} {
		f.exec(`UPDATE amuniva.users SET status='CLOSED',deletion_scheduled_at=now()-interval '10 years',reminders_enabled=false,household_emails=false,marketing_emails=false WHERE id=$1`, user)
		for range 20 {
			if _, err := db.Exec(t.Context(), "SELECT amuniva.purge_due_account()"); err != nil {
				t.Fatal(err)
			}
			var done bool
			if err := f.owner.QueryRow(t.Context(), "SELECT purged_at IS NOT NULL FROM amuniva.users WHERE id=$1", user).Scan(&done); err != nil {
				t.Fatal(err)
			}
			if done {
				break
			}
		}
		deletionAssert(t, f.budgetFixture, `SELECT purged_at IS NOT NULL FROM amuniva.users WHERE id=$1`, user)
	}
	deletionAssert(t, f.budgetFixture, `SELECT r.note IS NULL AND r.actor_id=$2 AND e.actor_id=r.actor_id FROM amuniva.plus_refunds r JOIN amuniva.console_events e ON e.target_id=r.payment_id AND e.action='PAYMENT_REFUND' AND e.success WHERE r.payment_id=$1`, id, actor.user)
}

// Verify the locks directly, including those also taken by a concurrent
// confirmation. A uniqueness violation alone would not protect the preview.
func TestConsolePaymentLocks(t *testing.T) {
	f := newSupport(t)
	actor, _, token := f.staff("Billing")
	u := f.register()
	id := f.purchase(u, "MONTH")
	shifted := f.purchase(u, "YEAR")
	version := f.payment(token, id).Preview.Version
	digest, _ := identity.SessionDigest(token)
	for _, tc := range []struct{ name, stmt, arg string }{
		{"buyer", "SELECT FROM amuniva.users WHERE id=$1 FOR NO KEY UPDATE NOWAIT", u.user},
		{"actor", "SELECT FROM amuniva.users WHERE id=$1 FOR NO KEY UPDATE NOWAIT", actor.user},
		{"session", "SELECT FROM amuniva.user_sessions WHERE user_id=$1 AND kind='CONSOLE' FOR NO KEY UPDATE NOWAIT", actor.user},
		{"payment", "SELECT FROM amuniva.plus_payments WHERE id=$1 FOR NO KEY UPDATE NOWAIT", id},
		{"order", "SELECT FROM amuniva.plus_orders WHERE id=(SELECT order_id FROM amuniva.plus_payments WHERE id=$1) FOR NO KEY UPDATE NOWAIT", id},
		{"delivery", "SELECT FROM amuniva.outbox_events WHERE aggregate_public_id=(SELECT order_id FROM amuniva.plus_payments WHERE id=$1) AND event_type='plus.receipt' FOR UPDATE NOWAIT", shifted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			tx, err := f.runtime.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(context.Background()) }()
			var outcome string
			if err = tx.QueryRow(ctx, `SELECT amuniva.console_refund($1,$2,'ERROR',NULL,'WOMPI_REFUNDED',$3)`, digest[:], id, version).Scan(&outcome); err != nil || outcome != "ok" {
				t.Fatal(err, outcome)
			}
			waiter, err := f.owner.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = waiter.Rollback(context.Background()) }()
			var acquired bool
			if err = waiter.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock(hashtextextended('personal-plan:'||$1::text,0))", u.space).Scan(&acquired); err != nil || acquired {
				t.Fatal("missing personal plan lock", err)
			}
			_, err = waiter.Exec(ctx, tc.stmt, tc.arg)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "55P03" {
				t.Fatal("refund did not hold row lock", err)
			}
		})
	}
}

func TestConsolePaymentRearm(t *testing.T) {
	f := newSupport(t)
	_, _, token := f.staff("Billing")
	db := spaceTestPool(t, "DB_TEST_WORKER_URL")
	for _, tc := range []struct {
		name, kind    string
		hours         int
		sent, unknown bool
	}{
		{"week", "plus.week", 167, false, false}, {"day", "plus.day", 23, false, false}, {"expiry", "plus.expiry", -1, false, false},
		{"delivered", "plus.day", 23, true, false}, {"legacy", "plus.week", 167, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := f.register()
			ref := makePlusOrder(t, f.budgetFixture, u, "MONTH")
			f.exec("UPDATE amuniva.plus_orders SET status='PAID' WHERE id=$1", ref)
			f.exec(`INSERT INTO amuniva.plus_payments(transaction_id,order_id,amount_minor,live,starts_at,ends_at)
 VALUES(uuidv7()::text,$1,699,false,now()-interval '1 month',now()+interval '1 hour' * $2)`, ref, tc.hours)
			f.exec(`INSERT INTO amuniva.outbox_events(event_type,aggregate_type,aggregate_public_id,payload,available_at,plus_scheduled_at)
 VALUES($1,'plus_order',$2,'{}',now()-interval '1 hour',now()-interval '1 hour')`, tc.kind, ref)
			mailbox := plusMailbox{}
			w := billing.Worker{Service: billing.Service{DB: db}, Origin: "https://app.example.test", Sender: mailbox}
			deliver := func() {
				t.Helper()
				e := outbox.Event{Type: tc.kind, AggregateType: "plus_order", AggregateID: ref}
				if err := f.owner.QueryRow(t.Context(), `UPDATE amuniva.outbox_events SET claimed_until=now()+interval '5 minutes',claim_token=uuidv7()
    WHERE aggregate_public_id=$1 AND event_type=$2 AND processed_at IS NULL AND available_at<=now() RETURNING event_id::text`, ref, tc.kind).Scan(&e.EventID); err != nil {
					t.Fatal(err)
				}
				if !tc.unknown {
					if err := w.Handle(t.Context(), e); err != nil {
						t.Fatal(err)
					}
				}
				deletionAssert(t, f.budgetFixture, `SELECT amuniva.ack_outbox_event(id,claim_token) FROM amuniva.outbox_events WHERE event_id=$1`, e.EventID)
			}
			if tc.sent {
				deliver()
			}
			b := f.purchase(u, "YEAR")
			if !tc.sent {
				deliver()
			}
			if (len(mailbox) != 0) != tc.sent {
				t.Fatal("wrong initial delivery")
			}
			f.refund(token, b)
			if tc.sent || tc.unknown {
				deletionAssert(t, f.budgetFixture, `SELECT processed_at IS NOT NULL FROM amuniva.outbox_events WHERE aggregate_public_id=$1 AND event_type=$2`, ref, tc.kind)
			} else {
				deliver()
				if len(mailbox) != 1 {
					t.Fatal("missed restored reminder")
				}
			}
		})
	}
}

func TestConsolePaymentShiftedFinal(t *testing.T) {
	f := newSupport(t)
	_, _, token := f.staff("Billing")
	u := f.register()
	a := f.purchase(u, "MONTH")
	b := f.purchase(u, "MONTH")
	// An offered reminder and a legacy acknowledgement must not be replaced.
	// An explicitly skipped reminder moves to the new window.
	f.exec(`UPDATE amuniva.outbox_events SET processed_at=now(),plus_skipped=CASE event_type WHEN 'plus.day' THEN true WHEN 'plus.week' THEN false END
 WHERE aggregate_public_id=(SELECT order_id FROM amuniva.plus_payments WHERE id=$1) AND event_type<>'plus.receipt'`, b)
	f.refund(token, a)
	deletionAssert(t, f.budgetFixture, `SELECT count(*)=3 AND bool_and(CASE WHEN e.event_type='plus.day' THEN
   e.processed_at IS NULL AND e.plus_scheduled_at=p.ends_at-interval '24 hours' AND e.available_at=e.plus_scheduled_at
   ELSE e.processed_at IS NOT NULL END) FROM amuniva.outbox_events e JOIN amuniva.plus_effective p ON e.aggregate_public_id=p.order_id
   WHERE p.id=$1 AND e.event_type<>'plus.receipt'`, b)
}

func TestConsolePaymentRetention(t *testing.T) {
	f := newSupport(t)
	actor, _, _ := f.staff("Billing")
	id := f.purchase(f.register(), "MONTH")
	f.exec(`INSERT INTO amuniva.plus_refunds(payment_id,reason,refunded_at,actor_id) VALUES($1,'ERROR',now()-interval '366 days',$2)`, id, actor.user)
	f.exec(`INSERT INTO amuniva.console_events(target_id,actor_id,action,success,occurred_at) VALUES($1,$2,'PAYMENT_REFUND',true,now()-interval '366 days')`, id, actor.user)
	if _, err := spaceTestPool(t, "DB_TEST_WORKER_URL").Exec(t.Context(), "SELECT amuniva.purge_console_data()"); err != nil {
		t.Fatal(err)
	}
	deletionAssert(t, f.budgetFixture, `SELECT actor_id IS NULL FROM amuniva.plus_refunds WHERE payment_id=$1`, id)
}

// Acknowledgement may be lost after the mailer receives a message. A later
// claim that sees a renewal must never turn such an offer into a safe skip.
func TestConsolePaymentAmbiguousNotice(t *testing.T) {
	f := newSupport(t)
	_, _, token := f.staff("Billing")
	u := f.register()
	ref := makePlusOrder(t, f.budgetFixture, u, "MONTH")
	f.exec("UPDATE amuniva.plus_orders SET status='PAID' WHERE id=$1", ref)
	f.exec(`INSERT INTO amuniva.plus_payments(transaction_id,order_id,amount_minor,live,starts_at,ends_at)
 VALUES(uuidv7()::text,$1,699,false,now()-interval '1 month',now()+interval '23 hours')`, ref)
	f.exec(`INSERT INTO amuniva.outbox_events(event_type,aggregate_type,aggregate_public_id,payload,available_at,plus_scheduled_at,claim_token,claimed_until)
 VALUES('plus.day','plus_order',$1,'{}',now()-interval '1 hour',now()-interval '1 hour',uuidv7(),now()+interval '5 minutes')`, ref)
	const offered = `SELECT EXISTS(SELECT FROM amuniva.outbox_events e CROSS JOIN LATERAL amuniva.plus_notice(e.event_id,e.aggregate_public_id,e.event_type) WHERE e.aggregate_public_id=$1)=$2`
	deletionAssert(t, f.budgetFixture, offered, ref, true)
	b := f.purchase(u, "MONTH")
	f.exec(`UPDATE amuniva.outbox_events SET claim_token=uuidv7() WHERE aggregate_public_id=$1`, ref)
	deletionAssert(t, f.budgetFixture, offered, ref, false)
	f.post(token, "payments/"+b+"/refund", refundBody(f.payment(token, b)), 409)
	deletionAssert(t, f.budgetFixture, `SELECT amuniva.ack_outbox_event(id,claim_token) FROM amuniva.outbox_events WHERE aggregate_public_id=$1`, ref)
	f.refund(token, b)
	deletionAssert(t, f.budgetFixture, `SELECT processed_at IS NOT NULL AND plus_skipped IS FALSE FROM amuniva.outbox_events WHERE aggregate_public_id=$1`, ref)
}

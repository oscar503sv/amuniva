//go:build integration

package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/billing"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/outbox"
	"github.com/oscar503sv/amuniva/backend/internal/platform"
)

func (f supportFixture) purchase(u budgetUser, term string) string {
	f.t.Helper()
	order := makePlusOrder(f.t, f.budgetFixture, u, term)
	approvePlus(f.t, f.budgetFixture, order)
	var id string
	if err := f.owner.QueryRow(f.t.Context(), "SELECT id::text FROM amuniva.plus_payments WHERE order_id=$1", order).Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	return id
}

func (f supportFixture) payment(token, id string) platform.Payment {
	f.t.Helper()
	return decodeBudgetFixture[platform.Payment](f.t, f.get(token, "payments/"+id, 200))
}
func refundBody(p platform.Payment) string {
	return fmt.Sprintf(`{"reason":"REQUEST","note":"Case A","confirmation":"WOMPI_REFUNDED","version":%q}`, p.Preview.Version)
}
func (f supportFixture) refund(token, id string) {
	f.t.Helper()
	f.post(token, "payments/"+id+"/refund", refundBody(f.payment(token, id)), 204)
}

func TestConsolePaymentPermissions(t *testing.T) {
	for _, role := range []string{"Owner", "Admin", "Billing", "Support", "Viewer"} {
		t.Run(role, func(t *testing.T) {
			f := newSupport(t)
			actor, _, token := f.staff(role)
			buyer := f.register()
			id := f.purchase(buyer, "MONTH")
			path := "payments/" + id
			list := "payments/search"
			for _, bad := range []string{actor.token, buyer.token, ""} {
				f.post(bad, list, "{}", 401)
				f.get(bad, path, 401)
				f.post(bad, path+"/refund", "{}", 401)
			}
			missing := "payments/" + buyer.user
			if role == "Support" || role == "Viewer" {
				digest, _ := identity.SessionDigest(token)
				var outcome string
				if err := f.runtime.QueryRow(t.Context(), `SELECT amuniva.console_refund($1,$2,'REQUEST',NULL,'WOMPI_REFUNDED','untrusted')`, digest[:], id).Scan(&outcome); err != nil || outcome != "denied" {
					t.Fatal("database role check", err)
				}
			}
			if role == "Viewer" {
				digest, _ := identity.SessionDigest(token)
				var hidden bool
				if err := f.runtime.QueryRow(t.Context(), `SELECT NOT EXISTS (SELECT FROM amuniva.console_payments($1,$2,NULL,NULL,NULL,NULL,NULL,NULL,NULL))`, digest[:], id).Scan(&hidden); err != nil || !hidden {
					t.Fatal("viewer could read payment", err)
				}
				f.get(token, path, 403)
				f.get(token, missing, 403)
				f.post(token, list, "{}", 403)
				f.post(token, path+"/refund", "{}", 403)
				f.get(token, "operations", 200)
				return
			}
			f.get(token, missing, 404)
			f.get(token, "payments/invalid", 404)
			p := f.payment(token, id)
			if p.Status != "PAID" || p.UserID == nil || *p.UserID != buyer.user || p.Start == nil || p.End == nil {
				t.Fatal("payment projection")
			}
			if role != "Support" {
				f.post(token, list, `{"transaction":"partial"}`, 400)
			}
			page := decodeBudgetFixture[platform.PaymentPage](t, f.post(token, list, fmt.Sprintf(`{"userId":%q}`, buyer.user), 200))
			if len(page.Items) != 1 || page.Items[0].ID != id || page.Items[0].UserID != nil || page.Items[0].Preview != nil {
				t.Fatal("user search")
			}
			if role == "Support" {
				for _, item := range []platform.Payment{p, page.Items[0]} {
					if item.Preview != nil || item.Transaction != nil || item.Amount != "" || item.Note != nil {
						t.Fatal("restricted payment fields")
					}
				}
				f.post(token, path+"/refund", "{}", 403)
				_, _, admin := f.staff("Admin")
				ref := *f.payment(admin, id).Transaction
				digest, _ := identity.SessionDigest(token)
				for _, external := range []string{ref, buyer.user, "partial"} {
					f.post(token, list, fmt.Sprintf(`{"transaction":%q}`, external), 403)
					var blocked bool
					if err := f.runtime.QueryRow(t.Context(), `SELECT NOT EXISTS (SELECT FROM amuniva.console_payments($1,NULL,NULL,$2,NULL,NULL,NULL,NULL,NULL))`, digest[:], external).Scan(&blocked); err != nil || !blocked {
						t.Fatal("direct transaction search", err)
					}
				}
				f.refund(admin, id)
				item := f.payment(token, id)
				if item.Refunded == nil || item.Reason != nil || item.Note != nil {
					t.Fatal("refund metadata exposed")
				}
				return
			}
			if p.Amount != "6.99" || p.Transaction == nil || p.Preview == nil {
				t.Fatal("billing projection")
			}
			f.post(token, missing+"/refund", refundBody(p), 404)
			f.post(token, path+"/refund", strings.Replace(refundBody(p), "WOMPI_REFUNDED", "", 1), 400)
			f.post(token, path+"/refund", strings.Replace(refundBody(p), "Case A", "has@address", 1), 400)
			f.post(token, path+"/refund", strings.Replace(refundBody(p), "{", `{"amount":"1.00",`, 1), 400)
			if f.request(token, path+"/refund", refundBody(p), budgetOrigin).Code != 403 {
				t.Fatal("cross origin")
			}
			self := f.purchase(actor, "YEAR")
			own := f.payment(token, self)
			if role == "Owner" {
				f.refund(token, self)
			} else {
				if own.Preview != nil {
					t.Fatal("own preview")
				}
				f.post(token, "payments/"+self+"/refund", refundBody(p), 403)
			}
			f.post(token, path+"/refund", refundBody(p), 204)
			recorded := f.payment(token, id).Refunded
			f.post(token, path+"/refund", refundBody(p), 204)
			if recorded == nil || !recorded.Equal(*f.payment(token, id).Refunded) {
				t.Fatal("repeated refund changed the persisted fact")
			}
			f.post(token, path+"/refund", strings.Replace(refundBody(p), "REQUEST", "ERROR", 1), 409)
			f.post(token, path+"/refund", strings.Replace(refundBody(p), "Case A", "Case B", 1), 409)
			refunded := f.payment(token, id)
			if refunded.Status != "REFUNDED" || refunded.Preview != nil || refunded.Note == nil || *refunded.Note != "Case A" {
				t.Fatal("refund detail")
			}
			deletionAssert(t, f.budgetFixture, `SELECT count(*)=1 AND bool_and(reason IS NULL) FROM amuniva.console_events WHERE target_id=$1 AND action='PAYMENT_REFUND' AND success`, id)
			f.exec("DELETE FROM amuniva.console_roles WHERE user_id=$1", actor.user)
			f.get(token, path, 401)
		})
	}
}

func TestConsolePaymentChain(t *testing.T) {
	f := newSupport(t)
	_, _, token := f.staff("Billing")
	u := f.register()
	a := f.purchase(u, "MONTH")
	b := f.purchase(u, "YEAR")
	c := f.purchase(u, "MONTH")
	var obsolete string
	if err := f.owner.QueryRow(t.Context(), `SELECT event_id::text FROM amuniva.outbox_events e JOIN amuniva.plus_payments p ON e.aggregate_public_id=p.order_id
 WHERE p.id=$1 AND e.event_type='plus.week'`, c).Scan(&obsolete); err != nil {
		t.Fatal(err)
	}
	stale := f.payment(token, a)
	preview := f.payment(token, b).Preview
	if preview.Moved != 1 || !preview.NextStart.Equal(*stale.End) {
		t.Fatal("preview of intermediate period")
	}
	f.exec(`UPDATE amuniva.outbox_events SET claimed_until=now()+interval '1 minute',claim_token=uuidv7() WHERE event_id=$1`, obsolete)
	f.post(token, "payments/"+b+"/refund", refundBody(f.payment(token, b)), 409)
	f.exec(`UPDATE amuniva.outbox_events SET claimed_until=NULL,claim_token=NULL WHERE event_id=$1`, obsolete)
	f.refund(token, b)
	deletionAssert(t, f.budgetFixture, `SELECT NOT EXISTS(SELECT FROM amuniva.outbox_events WHERE aggregate_public_id=(SELECT order_id FROM amuniva.plus_payments WHERE id=$1))`, b)
	deletionAssert(t, f.budgetFixture, `SELECT count(*)=1 FROM amuniva.outbox_events WHERE event_type='plus.receipt' AND aggregate_public_id=(SELECT order_id FROM amuniva.plus_payments WHERE id=$1)`, c)
	f.post(token, "payments/"+a+"/refund", refundBody(stale), 409)
	deletionAssert(t, f.budgetFixture, `SELECT b.starts_at=a.ends_at AND b.ends_at=((a.ends_at AT TIME ZONE 'UTC')+interval '1 month') AT TIME ZONE 'UTC'
 FROM amuniva.plus_effective a,amuniva.plus_effective b WHERE a.id=$1 AND b.id=$2`, a, c)
	deletionAssert(t, f.budgetFixture, `SELECT NOT EXISTS(SELECT FROM amuniva.outbox_events WHERE event_id=$1)`, obsolete)
	d := f.purchase(u, "YEAR")
	// A lease on a shifted *intermediate* order is not protected by
	// the separate check on the final period's reminders.
	f.exec(`UPDATE amuniva.outbox_events SET claimed_until=now()+interval '1 minute',claim_token=uuidv7()
        WHERE aggregate_public_id=(SELECT order_id FROM amuniva.plus_payments WHERE id=$1) AND event_type='plus.day'`, c)
	f.post(token, "payments/"+a+"/refund", refundBody(f.payment(token, a)), 409)
	f.exec(`UPDATE amuniva.outbox_events SET claimed_until=NULL,claim_token=NULL
        WHERE aggregate_public_id=(SELECT order_id FROM amuniva.plus_payments WHERE id=$1) AND event_type='plus.day'`, c)
	f.refund(token, a)
	deletionAssert(t, f.budgetFixture, `SELECT c.starts_at=r.refunded_at AND c.ends_at=((c.starts_at AT TIME ZONE 'UTC')+interval '1 month') AT TIME ZONE 'UTC'
 AND d.starts_at=c.ends_at AND d.ends_at=((d.starts_at AT TIME ZONE 'UTC')+interval '12 months') AT TIME ZONE 'UTC'
 AND c.starts_at<>p.starts_at FROM amuniva.plus_refunds r,amuniva.plus_effective c,amuniva.plus_effective d,amuniva.plus_payments p
 WHERE r.payment_id=$1 AND c.id=$2 AND d.id=$3 AND p.id=c.id`, a, c, d)
	deletionAssert(t, f.budgetFixture, `SELECT count(*)=3 AND bool_and(e.available_at=e.plus_scheduled_at AND e.available_at=p.ends_at-
 CASE e.event_type WHEN 'plus.week' THEN interval '168 hours' WHEN 'plus.day' THEN interval '24 hours' ELSE interval '0 hours' END)
 FROM amuniva.outbox_events e JOIN amuniva.plus_effective p ON p.order_id=e.aggregate_public_id WHERE p.id=$1 AND e.event_type<>'plus.receipt'`, d)
	// Even an early claim cannot deliver a stale reminder.
	f.exec(`UPDATE amuniva.outbox_events SET available_at=now(),claimed_until=now()+interval '1 minute',claim_token=uuidv7()
 WHERE aggregate_public_id=(SELECT order_id FROM amuniva.plus_payments WHERE id=$1) AND event_type='plus.week'`, d)
	deletionAssert(t, f.budgetFixture, `SELECT NOT EXISTS(SELECT FROM amuniva.outbox_events e CROSS JOIN LATERAL amuniva.plus_notice(e.event_id,e.aggregate_public_id,e.event_type)
 WHERE aggregate_public_id=(SELECT order_id FROM amuniva.plus_payments WHERE id=$1) AND event_type='plus.week')`, d)
	deletionAssert(t, f.budgetFixture, `SELECT plan='PLUS' FROM amuniva.space_plans WHERE space_id=$1`, u.space)
}

func TestConsolePaymentReview(t *testing.T) {
	f := newSupport(t)
	_, _, token := f.staff("Admin")
	buyer := f.register()
	a := f.purchase(buyer, "MONTH")
	f.exec(`INSERT INTO amuniva.plus_payments(order_id,transaction_id,amount_minor,live,review,recorded_at)
 SELECT order_id,uuidv7()::text,699,false,'DUPLICATE',now()-interval '8 days' FROM amuniva.plus_payments WHERE id=$1`, a)
	list := func(body string) platform.PaymentPage {
		return decodeBudgetFixture[platform.PaymentPage](t, f.post(token, "payments/search", body, 200))
	}
	filter := fmt.Sprintf(`{"userId":%q,"mode":"TEST","status":"REVIEW"}`, buyer.user)
	rows := list(filter)
	if len(rows.Items) != 1 || *rows.Items[0].Review != "DUPLICATE" {
		t.Fatal("review filter")
	}
	p := f.payment(token, rows.Items[0].ID)
	if !p.Preview.Late || p.Preview.Moved != 0 || p.Start != nil {
		t.Fatal("review effect")
	}
	if len(list(fmt.Sprintf(`{"transaction":%q}`, *p.Transaction)).Items) != 1 {
		t.Fatal("exact transaction")
	}
	if len(list(fmt.Sprintf(`{"transaction":%q,"from":%q}`, *p.Transaction, time.Now().UTC().Format(time.DateOnly))).Items) != 0 {
		t.Fatal("dates")
	}
	path := "payments/" + p.ID + "/refund"
	f.post(token, path, refundBody(p), 409)
	f.post(token, path, strings.Replace(refundBody(p), "WOMPI_REFUNDED", "WOMPI_REFUNDED_LATE", 1), 204)
	if len(list(fmt.Sprintf(`{"transaction":%q,"to":%q}`, *p.Transaction, p.Recorded.UTC().Format(time.DateOnly))).Items) != 1 ||
		len(list(fmt.Sprintf(`{"transaction":%q,"to":%q}`, *p.Transaction, p.Recorded.UTC().AddDate(0, 0, -1).Format(time.DateOnly))).Items) != 0 {
		t.Fatal("inclusive end date")
	}
	if len(list(filter).Items) != 0 {
		t.Fatal("review not closed")
	}
	deletionAssert(t, f.budgetFixture, `SELECT count(*)=4 FROM amuniva.outbox_events WHERE aggregate_public_id=(SELECT order_id FROM amuniva.plus_payments WHERE id=$1)`, a)
}

func TestConsolePaymentRaces(t *testing.T) {
	f := newSupport(t)
	_, _, billingToken := f.staff("Billing")
	_, _, adminToken := f.staff("Admin")
	u := f.register()
	id := f.purchase(u, "MONTH")
	p := f.payment(billingToken, id)
	path := "payments/" + id + "/refund"
	results := make(chan int, 2)
	for _, token := range []string{adminToken, billingToken} {
		go func() { results <- f.request(token, path, refundBody(p), f.origin).Code }()
	}
	x, y := <-results, <-results
	if min(x, y) != 204 || max(x, y) != 409 {
		t.Fatal("two actors recorded the same refund", x, y)
	}
	deletionAssert(t, f.budgetFixture, `SELECT count(*)=1 FROM amuniva.console_events WHERE action='PAYMENT_REFUND' AND success AND target_id=$1`, id)
	deletionAssert(t, f.budgetFixture, `SELECT plan='FREE' FROM amuniva.space_plans WHERE space_id=$1`, u.space)
	id = f.purchase(u, "MONTH")
	next := makePlusOrder(t, f.budgetFixture, u, "YEAR")
	p = f.payment(billingToken, id)
	go func() { results <- f.request(billingToken, "payments/"+id+"/refund", refundBody(p), f.origin).Code }()
	approvePlus(t, f.budgetFixture, next)
	switch result := <-results; result {
	case 409:
		f.refund(billingToken, id)
	case 204:
	default:
		t.Fatal("refund vs renewal", result)
	}
	deletionAssert(t, f.budgetFixture, `SELECT p.starts_at=greatest(p.recorded_at,r.refunded_at)
 AND p.ends_at=((p.starts_at AT TIME ZONE 'UTC')+interval '12 months') AT TIME ZONE 'UTC'
 FROM amuniva.plus_effective p JOIN amuniva.plus_refunds r ON r.payment_id=$1 WHERE p.order_id=$2`, id, next)
}

func TestConsolePaymentGraceAndAccountStates(t *testing.T) {
	f := newSupport(t)
	_, _, token := f.staff("Admin")
	for _, status := range []string{"ACTIVE", "SUSPENDED", "CLOSED"} {
		u := f.register()
		ref := makePlusOrder(t, f.budgetFixture, u, "MONTH")
		var old string
		f.exec("UPDATE amuniva.plus_orders SET status='PAID' WHERE id=$1", ref)
		if err := f.owner.QueryRow(t.Context(), `INSERT INTO amuniva.plus_payments(transaction_id,order_id,amount_minor,live,starts_at,ends_at)
 VALUES(uuidv7()::text,$1,699,false,now()-interval '32 days',now()-interval '2 days') RETURNING id::text`, ref).Scan(&old); err != nil {
			t.Fatal(err)
		}
		next := f.purchase(u, "YEAR")
		period := f.payment(token, next)
		if period.Start.After(time.Now()) || period.Preview.GraceUntil == nil {
			t.Fatal("missing grace")
		}
		switch status {
		case "SUSPENDED":
			f.exec("UPDATE amuniva.users SET status='SUSPENDED' WHERE id=$1", u.user)
		case "CLOSED":
			f.exec(`UPDATE amuniva.users SET status='CLOSED',deletion_scheduled_at=now()+interval '7 days',reminders_enabled=false,household_emails=false,marketing_emails=false WHERE id=$1`, u.user)
		}
		before := f.payment(token, old)
		if *before.Preview.Account != status || before.Preview.Moved != 0 {
			t.Fatal("wrong status or restarted period")
		}
		f.refund(token, old)
		after := f.payment(token, next)
		if after.Preview.GraceUntil != nil || after.Preview.PaidUntil != nil {
			t.Fatal("refunded period still in remaining")
		}
		if !after.Start.Equal(*period.Start) || !after.End.Equal(*period.End) {
			t.Fatal("already started period changed")
		}
		f.refund(token, next)
		deletionAssert(t, f.budgetFixture, `SELECT NOT EXISTS(SELECT FROM amuniva.plus_periods WHERE buyer=$1)`, u.user)
	}
}

func TestConsolePaymentPurgedAndPagination(t *testing.T) {
	f := newSupport(t)
	_, _, token := f.staff("Billing")
	u := f.register()
	id := f.purchase(u, "MONTH")
	f.exec(`INSERT INTO amuniva.plus_payments(transaction_id,order_id,amount_minor,live,review)
 SELECT uuidv7()::text,order_id,699,true,'MODE' FROM amuniva.plus_payments CROSS JOIN generate_series(1,51) WHERE id=$1`, id)
	filter := fmt.Sprintf(`{"userId":%q,"mode":"LIVE"`, u.user)
	list := func(extra string) platform.PaymentPage {
		return decodeBudgetFixture[platform.PaymentPage](t, f.post(token, "payments/search", filter+extra+"}", 200))
	}
	first := list("")
	if len(first.Items) != 50 || first.Next != first.Items[49].ID {
		t.Fatal("first page")
	}
	last := list(fmt.Sprintf(`,"cursor":%q`, first.Next))
	if len(last.Items) != 1 || last.Next != "" || last.Items[0].ID >= first.Next {
		t.Fatal("cursor boundary")
	}
	f.refund(token, first.Items[0].ID)
	f.exec(`UPDATE amuniva.plus_orders SET buyer=NULL WHERE buyer=$1`, u.user)
	deletionAssert(t, f.budgetFixture, `SELECT note IS NULL FROM amuniva.plus_refunds WHERE payment_id=$1`, first.Items[0].ID)
	var purged string
	if err := f.owner.QueryRow(t.Context(), `INSERT INTO amuniva.plus_payments(transaction_id,order_id,amount_minor,live,review)
 SELECT uuidv7()::text,order_id,699,false,'PURGED' FROM amuniva.plus_payments WHERE id=$1 RETURNING id::text`, id).Scan(&purged); err != nil {
		t.Fatal(err)
	}
	if len(list("").Items) != 0 {
		t.Fatal("purged buyer link")
	}
	for _, payment := range []string{id, purged} {
		item := f.payment(token, payment)
		if item.UserID != nil || item.Preview.Account != nil {
			t.Fatal("purged account exposed")
		}
		f.post(token, "payments/"+payment+"/refund", refundBody(item), 400)
		f.post(token, "payments/"+payment+"/refund", strings.Replace(refundBody(item), `"note":"Case A",`, "", 1), 204)
		deletionAssert(t, f.budgetFixture, `SELECT note IS NULL FROM amuniva.plus_refunds WHERE payment_id=$1`, payment)
		if f.payment(token, payment).Note != nil {
			t.Fatal("exposed note after purge")
		}
	}
}

func TestConsolePaymentProjections(t *testing.T) {
	f := newSupport(t)
	_, _, token := f.staff("Admin")
	u := f.register()
	first := f.purchase(u, "MONTH")
	second := f.purchase(u, "YEAR")
	f.refund(token, first)
	adjusted := f.payment(token, second)
	summary, err := (billing.Service{DB: f.runtime}).Summary(t.Context(), u.user)
	if err != nil || len(summary.History) != 2 || summary.History[1].State != "REFUNDED" || summary.History[1].End != nil || !summary.History[0].Start.Equal(*adjusted.Start) ||
		!summary.Paid.Equal(*adjusted.End) || !summary.Grace.Equal(adjusted.End.Add(72*time.Hour)) {
		t.Fatal("web projection", err)
	}
	w := f.send("POST", exportPath, u.token, "", proof)
	f.check(w, 200, "")
	z, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	file, err := z.Open("data.json")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	var data struct {
		Purchases []struct {
			End      time.Time  `json:"ends_at"`
			Refunded *time.Time `json:"refunded_at"`
		} `json:"plus_purchases"`
	}
	if err = json.NewDecoder(file).Decode(&data); err != nil || len(data.Purchases) != 2 || data.Purchases[0].Refunded == nil || !data.Purchases[1].End.Equal(*adjusted.End) {
		t.Fatal("export projection", err)
	}
}

func TestConsolePaymentStaleNotice(t *testing.T) {
	f := newSupport(t)
	_, _, token := f.staff("Billing")
	u := f.register()
	first := f.purchase(u, "MONTH")
	next := f.purchase(u, "MONTH")
	f.refund(token, first)
	e := outbox.Event{Type: "plus.week", AggregateType: "plus_order"}
	if err := f.owner.QueryRow(t.Context(), `UPDATE amuniva.outbox_events SET available_at=now(),claimed_until=now()+interval '1 minute',claim_token=uuidv7()
 WHERE aggregate_public_id=(SELECT order_id FROM amuniva.plus_payments WHERE id=$1) AND event_type='plus.week'
 RETURNING event_id::text,aggregate_public_id::text`, next).Scan(&e.EventID, &e.AggregateID); err != nil {
		t.Fatal(err)
	}
	mailbox := plusMailbox{}
	worker := billing.Worker{Service: billing.Service{DB: spaceTestPool(t, "DB_TEST_WORKER_URL")}, Origin: "https://app.example.test", Sender: mailbox}
	if err := worker.Handle(t.Context(), e); err != nil || len(mailbox) != 0 {
		t.Fatal("obsolete reminder delivered", err)
	}
	f.post(token, "payments/"+next+"/refund", refundBody(f.payment(token, next)), 409)
}

func TestConsolePaymentTargetAndSession(t *testing.T) {
	f := newSupport(t)
	actor, _, token := f.staff("Admin")
	a, b := f.register(), f.register()
	first := f.purchase(a, "MONTH")
	second := f.purchase(b, "YEAR")
	p := f.payment(token, first)
	// A valid version from one buyer cannot confirm a different payment.
	f.post(token, "payments/"+second+"/refund", refundBody(p), 409)
	f.get(token, "payments/"+a.user, 404)
	f.get(token, "payments/"+*p.Transaction, 404)
	f.exec("UPDATE amuniva.user_sessions SET revoked_at=now() WHERE user_id=$1 AND kind='CONSOLE'", actor.user)
	f.post(token, "payments/"+first+"/refund", refundBody(p), 401)
	deletionAssert(t, f.budgetFixture, `SELECT NOT EXISTS(SELECT FROM amuniva.plus_refunds WHERE payment_id IN ($1,$2))`, first, second)
}

func TestConsolePaymentManualAndHousehold(t *testing.T) {
	f := newSupport(t)
	staff, _, token := f.staff("Billing")
	buyer := f.register()
	home := createHouseholdFixture(t, f.budgetFixture, buyer, "paid-home", `{"name":"Home"}`).ID
	id := f.purchase(buyer, "MONTH")
	f.exec(`INSERT INTO amuniva.plan_grants(space_id,version,granted_by) VALUES($1,1,$2)`, buyer.space, staff.user)
	p := f.payment(token, id)
	if !p.Preview.Gift || p.Preview.GiftUntil != nil || p.Preview.GraceUntil != nil {
		t.Fatal("complimentary preview")
	}
	deletionAssert(t, f.budgetFixture, `SELECT plan='PLUS' FROM amuniva.space_plans WHERE space_id=$1`, home)
	f.refund(token, id)
	deletionAssert(t, f.budgetFixture, `SELECT plan='FREE' FROM amuniva.space_plans WHERE space_id=$1`, home)
	deletionAssert(t, f.budgetFixture, `SELECT plan='PLUS' AND manual_grant_id IS NOT NULL FROM amuniva.space_plans WHERE space_id=$1`, buyer.space)
}

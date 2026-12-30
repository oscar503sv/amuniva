//go:build integration

package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/oscar503sv/amuniva/backend/internal/billing"
	"github.com/oscar503sv/amuniva/backend/internal/infra/config"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db"
	"github.com/oscar503sv/amuniva/backend/internal/infra/email"
	"github.com/oscar503sv/amuniva/backend/internal/infra/outbox"
	"github.com/oscar503sv/amuniva/backend/internal/infra/wompi"
)

const plusPath = "/api/v1/me/plus"

type localWompi struct {
	url       *url.URL
	transport http.RoundTripper
}

func (l localWompi) RoundTrip(r *http.Request) (*http.Response, error) {
	req := r.Clone(r.Context())
	req.URL.Scheme, req.URL.Host = l.url.Scheme, l.url.Host
	return l.transport.RoundTrip(req)
}

func plusSign(secret, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(body))
	return hex.EncodeToString(mac.Sum(nil))
}
func plusID(t *testing.T, f budgetFixture) string {
	var v string
	if err := f.owner.QueryRow(t.Context(), "SELECT uuidv7()::text").Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

// Other integration fixtures may also have become due. Only send this order to the fixture server.
type fixtureBatch struct {
	billing.DB
	ref string
}

func (b fixtureBatch) Query(ctx context.Context, _ string, args ...any) (pgx.Rows, error) {
	return b.DB.Query(ctx, "SELECT ref::text,link,active FROM amuniva.plus_due($1) WHERE ref=$2", args[0], b.ref)
}
func TestPlusGatewayAndConcurrency(t *testing.T) {
	f := newBudgetFixture(t)
	a, b := f.register(), f.register()
	f.check(f.send("GET", plusPath, a.token, "", ""), 404, "NOT_FOUND")
	secret := rand.Text()
	cfg := contractConfig()
	cfg.AllowedOrigin = budgetOrigin
	cfg.Billing = config.Billing{Enabled: true, Secret: secret, ClientID: rand.Text()}
	cfg.PlanLimitsEnforced = true
	var mu sync.Mutex
	var order string
	var creates int
	var authCalls atomic.Int32
	link := fmt.Sprint(time.Now().UnixNano())
	tx := plusID(t, f)
	otherTx := plusID(t, f)
	otherOrder := makePlusOrder(t, f, b, "YEAR")
	mux := http.NewServeMux()
	mux.HandleFunc("POST /connect/token", func(w http.ResponseWriter, r *http.Request) {
		if authCalls.Add(1) == 1 {
			w.WriteHeader(503)
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"local","expires_in":3600}`))
	})
	mux.HandleFunc("POST /EnlacePago", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		creates++
		var body struct {
			DatosAdicionales struct{ Orden string }
			Monto            json.RawMessage
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || string(body.Monto) != "6.99" {
			t.Error("invalid link")
		}
		order = body.DatosAdicionales.Orden
		// Simulate a timeout after remote creation.
		w.WriteHeader(504)
	})
	mux.HandleFunc("GET /EnlacePago", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if order != r.URL.Query().Get("Nombre") {
			t.Error("recovery reference")
		}
		_, _ = fmt.Fprintf(w, `{"paginaActual":1,"totalPaginas":1,"resultado":[{"nombreEnlace":%q,"idEnlace":%s,"urlEnlace":"https://s.wompi.sv/fixture","estaProductivo":false}]}`, order, link)
	})
	mux.HandleFunc("GET /TransaccionCompra/{id}", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.PathValue("id") == otherTx {
			_, _ = fmt.Fprintf(w, `{"esAprobada":true,"resultadoTransaccion":"ExitosaAprobada","esReal":false,"formaPago":"PagoNormal","monto":59.99,"datosAdicionales":{"orden":%q}}`, otherOrder)
			return
		}
		_, _ = fmt.Fprintf(w, `{"esAprobada":true,"resultadoTransaccion":"ExitosaAprobada","esReal":false,"formaPago":"PagoNormal","monto":6.990,"datosAdicionales":{"orden":%q,"Nombre":"private","EMail":"private"}}`, order)
	})
	mux.HandleFunc("GET /EnlacePago/{id}", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"transacciones":[]}`))
	})
	mux.HandleFunc("GET /EnlacePago/"+link, func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `{"idEnlace":%s,"nombreEnlace":%q,"urlEnlace":"https://s.wompi.sv/test","estaProductivo":false,"transacciones":[],"transaccionCompra":{"idTransaccion":%q}}`, link, order, tx)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	saved := http.DefaultTransport
	http.DefaultTransport = localWompi{u, saved}
	defer func() { http.DefaultTransport = saved }()
	f.handler = newServer(cfg, slog.New(slog.DiscardHandler), f.runtime).Handler
	create := func(key, body string) *httptest.ResponseRecorder {
		return f.send("POST", plusPath+"/checkout", a.token, key, body)
	}
	const month = `{"term":"MONTH"}`
	f.check(create("bad", `{"term":"MONTH","price":"1"}`), 400, "INVALID_REQUEST")
	f.check(create("pay", month), 503, "TRANSIENT_CONFLICT")
	// Identity failed before the POST. The same reservation is immediately reusable.
	f.check(create("pay", month), 503, "TRANSIENT_CONFLICT")
	w := create("pay", month)
	f.check(w, 200, "")
	ref := decodeBudgetFixture[billing.Checkout](t, w).Order
	f.check(create("another", month), 200, "")
	f.check(create("pay", `{"term":"YEAR"}`), 409, "IDEMPOTENCY_KEY_REUSED")
	if creates != 1 || ref != order {
		t.Fatal("duplicate creation")
	}
	hook := func(body, sig string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/v1/billing/wompi/webhook", strings.NewReader(body))
		req.Header.Set("wompi_hash", sig)
		res := httptest.NewRecorder()
		f.handler.ServeHTTP(res, req)
		return res
	}
	body := fmt.Sprintf(`{"IdTransaccion":%q,"cliente":{"name":"private"}}`, tx)
	sig := plusSign(secret, body)
	f.check(hook(body+" ", sig), 400, "INVALID_REQUEST")
	f.check(hook(body, "x"), 400, "INVALID_REQUEST")
	f.check(hook(strings.Repeat("a", 33000), sig), 413, "PAYLOAD_TOO_LARGE")
	f.check(hook(body, sig), 202, "")
	f.check(hook(body, sig), 202, "")
	var internal string
	if err := f.owner.QueryRow(t.Context(), `SELECT id::text FROM amuniva.plus_verifications WHERE transaction_id=$1`, tx).Scan(&internal); err != nil || internal == tx {
		t.Fatal("missing internal verification")
	}
	f.exec(`UPDATE amuniva.outbox_events SET processed_at=now() WHERE aggregate_public_id=$1`, internal)
	f.check(hook(body, sig), 202, "")
	deletionAssert(t, f, `SELECT count(*)=1 AND bool_and(processed_at IS NULL AND payload='{}'::jsonb) FROM amuniva.outbox_events WHERE aggregate_public_id=$1`, internal)
	back := func(user, tx, signature string) *httptest.ResponseRecorder {
		input, _ := json.Marshal(billing.Return{Order: ref, Transaction: tx, Link: link, Amount: "6.990", Hash: signature})
		return f.send("POST", plusPath+"/return", user, "", string(input))
	}
	signature := plusSign(secret, ref+tx+link+"6.990")
	if back(a.token, tx, "bad").Body.String() != back(b.token, tx, signature).Body.String() {
		t.Fatal("order leak")
	}
	// Even a signed return must agree with the reference in the lookup.
	other := back(a.token, otherTx, plusSign(secret, ref+otherTx+link+"6.990"))
	f.check(other, 200, "")
	if !strings.Contains(other.Body.String(), "INCOMPLETE") {
		t.Fatal("foreign transaction accepted")
	}
	deletionAssert(t, f, `SELECT NOT EXISTS(SELECT FROM amuniva.plus_payments WHERE transaction_id=$1)`, otherTx)
	worker := billing.Worker{Service: billing.Service{DB: spaceTestPool(t, "DB_TEST_WORKER_URL"), Provider: wompi.New(cfg.Billing, budgetOrigin)}}
	event := outbox.Event{Type: "plus.verify", AggregateType: "plus_verification", AggregateID: internal}
	done := make(chan error, 1)
	go func() { done <- worker.Handle(t.Context(), event) }()
	res := back(a.token, tx, signature)
	f.check(res, 200, "")
	if err := <-done; err != nil || !strings.Contains(res.Body.String(), "CONFIRMED") {
		t.Fatalf("concurrent confirmation: %v", err)
	}
	f.check(hook(body, sig), 202, "")
	for range 6 {
		f.check(hook(body, sig), 202, "")
	}
	f.check(hook(body, sig), 429, "RATE_LIMITED")
	f.exec("UPDATE amuniva.plus_orders SET next_check='-infinity' WHERE id=$1", ref)
	worker.DB = fixtureBatch{worker.DB, ref}
	started := time.Now()
	inspected, err := worker.Provider.Inspect(t.Context(), link, ref)
	if err != nil || len(inspected.Transactions) != 1 || inspected.Transactions[0] != tx {
		t.Fatalf("inspect transaction: %v", err)
	}
	t.Logf("Inspect with one transaction took %v", time.Since(started))
	started = time.Now()
	if err := worker.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Logf("Reconcile with one inspected link and verified transaction took %v", time.Since(started))
	deletionAssert(t, f, `SELECT checks=1 FROM amuniva.plus_orders WHERE id=$1`, ref)
	deletionAssert(t, f, `SELECT count(*)=4 AND count(DISTINCT event_type)=4 AND bool_and(plus_scheduled_at IS NOT DISTINCT FROM available_at) FROM amuniva.outbox_events WHERE aggregate_public_id=$1`, ref)
	summary := func(tok string) billing.Summary {
		w := f.send("GET", plusPath, tok, "", "")
		f.check(w, 200, "")
		return decodeBudgetFixture[billing.Summary](t, w)
	}
	if got := summary(a.token); got.Plan != "PLUS" || len(got.History) != 1 || got.History[0].Amount != "6.99" {
		t.Fatal("missing Plus")
	}
	prior := makePlusOrder(t, f, a, "MONTH")
	f.exec(`INSERT INTO amuniva.plan_grants(space_id,version,granted_by) VALUES ($1,1,$2)`, a.space, b.user)
	f.handler = newServer(cfg, slog.New(slog.DiscardHandler), f.runtime).Handler
	f.check(create("indefinite", month), 409, "ORDER_UNAVAILABLE")
	approvePlus(t, f, prior)
	deletionAssert(t, f, `SELECT earlier.ends_at=later.starts_at FROM amuniva.plus_payments earlier, amuniva.plus_payments later WHERE earlier.order_id=$1 AND later.order_id=$2`, ref, prior)
	if got := summary(b.token); got.Plan != "FREE" || len(got.History) != 0 || got.Paid != nil {
		t.Fatal("private payment disclosed")
	}
}

func makePlusOrder(t *testing.T, f budgetFixture, a budgetUser, term string) string {
	t.Helper()
	var ref string
	if err := f.owner.QueryRow(t.Context(), `INSERT INTO amuniva.plus_orders(buyer,term,amount_minor,live,next_check)
 VALUES ($1,$2,CASE WHEN $2='MONTH' THEN 699 ELSE 5999 END,false,NULL) RETURNING id::text`, a.user, term).Scan(&ref); err != nil {
		t.Fatal(err)
	}
	return ref
}

func approvePlus(t *testing.T, f budgetFixture, ref string) {
	t.Helper()
	var result string
	if err := f.runtime.QueryRow(t.Context(), `SELECT amuniva.plus_confirm(id,uuidv7()::text,amount_minor,false,false,true,NULL)
 FROM amuniva.plus_orders WHERE id=$1`, ref).Scan(&result); err != nil || result != "CONFIRMED" {
		t.Fatalf("approve: %s %v", result, err)
	}
}

func TestPlusPeriodsAndReview(t *testing.T) {
	f := newBudgetFixture(t)
	a := f.register()
	ref := makePlusOrder(t, f, a, "MONTH")
	f.exec("UPDATE amuniva.plus_orders SET status='EXPIRED',expires_at=now()-interval '1 day' WHERE id=$1", ref)
	for _, tc := range []struct {
		amount     int
		live, mode bool
		reason     string
	}{{700, false, false, "AMOUNT"}, {699, true, false, "MODE"}, {699, false, true, "MODE"}, {699, true, true, "MODE"}} {
		tx := plusID(t, f)
		deletionAssert(t, f, `SELECT amuniva.plus_confirm($1,$2,$3,$4,$5,true,NULL) LIKE 'REVIEW_%'`, ref, tx, tc.amount, tc.live, tc.mode)
		deletionAssert(t, f, `SELECT review=$2 AND ends_at IS NULL FROM amuniva.plus_payments WHERE transaction_id=$1`, tx, tc.reason)
	}
	year := time.Now().UTC().Year() + 1
	for time.Date(year, 2, 29, 0, 0, 0, 0, time.UTC).Day() != 29 {
		year++
	}
	january := time.Date(year, 1, 31, 23, 45, 0, 0, time.UTC)
	february := time.Date(year, 2, 29, 23, 45, 0, 0, time.UTC)
	prior := makePlusOrder(t, f, a, "YEAR")
	f.exec(`UPDATE amuniva.plus_orders SET status='PAID' WHERE id=$1`, prior)
	f.exec(`INSERT INTO amuniva.plus_payments(transaction_id,order_id,amount_minor,live,starts_at,ends_at) VALUES(uuidv7()::text,$1,5999,false,now(),$2)`, prior, january)
	f.exec(`INSERT INTO amuniva.plan_grants(space_id,version,granted_by,expires_at) VALUES ($1,1,$2,$3)`, a.space, a.user, january)
	approvePlus(t, f, ref)
	deletionAssert(t, f, `SELECT starts_at=$2 AND ends_at=$3 FROM amuniva.plus_payments WHERE order_id=$1 AND review IS NULL`, ref, january, february)
	deletionAssert(t, f, `SELECT amuniva.plus_confirm($1,uuidv7()::text,699,false,false,true,NULL)='REVIEW_DUPLICATE'`, ref)
	deletionAssert(t, f, `SELECT count(*)=1 FROM amuniva.plus_payments WHERE order_id=$1 AND review='DUPLICATE'`, ref)
	next := makePlusOrder(t, f, a, "YEAR")
	approvePlus(t, f, next)
	deletionAssert(t, f, `SELECT starts_at=$2 AND ends_at=$3 FROM amuniva.plus_payments WHERE order_id=$1`, next, february, time.Date(year+1, 2, 28, 23, 45, 0, 0, time.UTC))
	// Advancing a delivery in a test cannot resurrect the superseded period.
	f.exec(`UPDATE amuniva.outbox_events SET available_at=now(),claim_token=uuidv7(),claimed_until=now()+interval '1 minute'
 WHERE aggregate_public_id=$1`, ref)
	deletionAssert(t, f, `SELECT count(*)=1 AND bool_and(event_type='plus.receipt') FROM amuniva.outbox_events e
 CROSS JOIN LATERAL amuniva.plus_notice(e.event_id,e.aggregate_public_id,e.event_type) WHERE e.aggregate_public_id=$1`, ref)
	for _, query := range []string{"DELETE FROM amuniva.plus_payments", "UPDATE amuniva.plus_orders SET amount_minor=0", "INSERT INTO amuniva.plus_refunds DEFAULT VALUES"} {
		if _, err := f.runtime.Exec(t.Context(), query); err == nil {
			t.Fatal("runtime can rewrite billing history")
		}
	}
}

func TestPlusGraceAndParallelRenewal(t *testing.T) {
	f := newBudgetFixture(t)
	for _, days := range []int{2, 4} {
		a := f.register()
		prior := makePlusOrder(t, f, a, "MONTH")
		f.exec(`UPDATE amuniva.plus_orders SET status='PAID' WHERE id=$1`, prior)
		f.exec(`INSERT INTO amuniva.plus_payments(transaction_id,order_id,amount_minor,live,starts_at,ends_at)
 VALUES(uuidv7()::text,$1,699,false,now()-interval '35 days',now()-$2::integer*interval '1 day')`, prior, days)
		deletionAssert(t, f, `SELECT (plan='PLUS')=$2 FROM amuniva.space_plans WHERE space_id=$1`, a.space, days == 2)
		first := makePlusOrder(t, f, a, "MONTH")
		f.exec("UPDATE amuniva.plus_orders SET status='REPLACED' WHERE id=$1", first)
		second := makePlusOrder(t, f, a, "MONTH")
		var wg sync.WaitGroup
		for _, id := range []string{first, second} {
			wg.Go(func() {
				var got string
				if err := f.runtime.QueryRow(t.Context(), `SELECT amuniva.plus_confirm($1,uuidv7()::text,699,false,false,true,NULL)`, id).Scan(&got); err != nil || got != "CONFIRMED" {
					t.Errorf("parallel: %s %v", got, err)
				}
			})
		}
		wg.Wait()
		deletionAssert(t, f, `SELECT count(*)=2 AND min(ends_at)=max(starts_at) AND
 min(starts_at)=CASE WHEN $4 THEN (SELECT ends_at FROM amuniva.plus_payments WHERE order_id=$3) ELSE min(recorded_at) END
 FROM amuniva.plus_payments WHERE order_id IN ($1,$2)`, first, second, prior, days == 2)
	}
}

func TestPlusHouseholdProjection(t *testing.T) {
	f := newBudgetFixture(t)
	a, b, c := f.register(), f.register(), f.register()
	h := createHouseholdFixture(t, f, b, "home", `{"name":"Home"}`).ID
	other := createHouseholdFixture(t, f, c, "other", `{"name":"Other"}`).ID
	addHouseholdFixtureMember(f, h, a.user, "MEMBER")
	plan := func(space, want string) {
		t.Helper()
		deletionAssert(t, f, `SELECT plan=$2 AND manual_grant_id IS NULL AND manual_expires_at IS NULL FROM amuniva.space_plans WHERE space_id=$1`, space, want)
	}
	f.exec(`INSERT INTO amuniva.plan_grants(space_id,version,granted_by,expires_at) VALUES ($1,1,$2,now()+interval '1 year')`, a.space, b.user)
	approvePlus(t, f, makePlusOrder(t, f, a, "MONTH"))
	plan(h, "PLUS")
	f.exec(`UPDATE amuniva.plan_grants SET revoked_at=statement_timestamp(),revoked_by=$2 WHERE space_id=$1`, a.space, b.user)
	plan(a.space, "PLUS")
	plan(h, "PLUS")
	plan(b.space, "FREE")
	plan(other, "FREE")
	f.exec("UPDATE amuniva.users SET status='SUSPENDED' WHERE id=$1", a.user)
	plan(h, "FREE")
	f.exec("UPDATE amuniva.users SET status='ACTIVE' WHERE id=$1", a.user)
	plan(h, "PLUS")
	approvePlus(t, f, makePlusOrder(t, f, b, "MONTH"))
	f.exec("UPDATE amuniva.space_memberships SET status='LEFT',left_at=now() WHERE user_id=$1 AND space_id=$2", a.user, h)
	plan(h, "PLUS")
	addHouseholdFixtureMember(f, other, a.user, "MEMBER")
	plan(other, "PLUS")
	plan(c.space, "FREE")
	f.exec("UPDATE amuniva.space_memberships SET status='LEFT',left_at=now() WHERE user_id=$1 AND space_id=$2", a.user, other)
	plan(other, "FREE")
	plan(a.space, "PLUS")
}

// Model the delivery adapter's idempotency contract across a worker restart.
type plusMailbox map[string]string

func (m plusMailbox) Send(_ context.Context, msg email.Message, key string) error {
	m[key] = msg.Text
	return nil
}

func TestPlusNoticeWindowsAndRestart(t *testing.T) {
	f := newBudgetFixture(t)
	db := spaceTestPool(t, "DB_TEST_WORKER_URL")
	for _, tc := range []struct {
		hours int
		want  string
	}{{160, "plus.week"}, {12, "plus.day"}, {-12, "plus.expiry"}, {-30, ""}} {
		a := f.register()
		ref := makePlusOrder(t, f, a, "MONTH")
		f.exec(`UPDATE amuniva.plus_orders SET status='PAID' WHERE id=$1`, ref)
		f.exec(`INSERT INTO amuniva.plus_payments(transaction_id,order_id,amount_minor,live,starts_at,ends_at)
 VALUES(uuidv7()::text,$1,699,false,now()-interval '30 days',now()+$2::integer*interval '1 hour')`, ref, tc.hours)
		f.exec(`INSERT INTO amuniva.outbox_events(event_type,aggregate_type,aggregate_public_id,payload,available_at,claimed_until,claim_token)
 SELECT kind,'plus_order',$1,'{}',p.ends_at-advance,now()+interval '1 minute',uuidv7()
 FROM amuniva.plus_payments p CROSS JOIN (VALUES('plus.week',interval '168 hours'),('plus.day',interval '24 hours'),('plus.expiry',interval '0 hours')) AS schedule(kind,advance)
 WHERE p.order_id=$1 AND p.ends_at-advance<=now()`, ref)
		mailbox := plusMailbox{}
		for _, kind := range []string{"plus.week", "plus.day", "plus.expiry"} {
			e := outbox.Event{Type: kind, AggregateType: "plus_order", AggregateID: ref}
			if err := f.owner.QueryRow(t.Context(), `SELECT coalesce((SELECT event_id::text FROM amuniva.outbox_events WHERE aggregate_public_id=$1 AND event_type=$2),'')`, ref, kind).Scan(&e.EventID); err != nil {
				t.Fatal(err)
			}
			if e.EventID == "" {
				continue
			}
			for range 2 {
				worker := billing.Worker{Service: billing.Service{DB: db}, Origin: "https://app.example.test", Sender: mailbox}
				if err := worker.Handle(t.Context(), e); err != nil {
					t.Fatal(err)
				}
			}
			if tc.want == kind {
				var date string
				if err := f.owner.QueryRow(t.Context(), `SELECT to_char(ends_at AT TIME ZONE 'America/El_Salvador','HH24:MI') FROM amuniva.plus_payments WHERE order_id=$1`, ref).Scan(&date); err != nil || !strings.Contains(mailbox[e.EventID], date) || strings.Contains(mailbox[e.EventID], " UTC") {
					t.Fatal("wrong local deadline")
				}
			}
			if (mailbox[e.EventID] != "") != (tc.want == kind) {
				t.Fatalf("unexpected delivery at %dh for %s", tc.hours, kind)
			}
		}
		if len(mailbox) > 1 || (tc.want != "" && len(mailbox) != 1) {
			t.Fatal("unexpected reminder count")
		}
	}
}

func TestPlusRefundModeAndPurge(t *testing.T) {
	f := newBudgetFixture(t)
	a := f.register()
	ref := makePlusOrder(t, f, a, "MONTH")
	worker := spaceTestPool(t, "DB_TEST_WORKER_URL")
	for _, db := range []billing.DB{worker, f.runtime} {
		if billing.CheckMode(t.Context(), db, false) != nil {
			t.Fatal("valid mode rejected")
		}
	}
	approvePlus(t, f, ref)
	for _, db := range []billing.DB{worker, f.runtime} {
		if billing.CheckMode(t.Context(), db, true) == nil {
			t.Fatal("mode guard bypassed")
		}
	}
	f.exec(`UPDATE amuniva.outbox_events SET claim_token=uuidv7(),claimed_until=now()+interval '1 minute' WHERE aggregate_public_id=$1 AND event_type='plus.receipt'`, ref)
	receipt := `SELECT count(*)=$2 FROM amuniva.outbox_events e CROSS JOIN LATERAL amuniva.plus_notice(e.event_id,e.aggregate_public_id,e.event_type)
 WHERE e.aggregate_public_id=$1 AND e.event_type='plus.receipt'`
	deletionAssert(t, f, receipt, ref, 1)
	f.exec(`INSERT INTO amuniva.plus_refunds(payment_id,reason) SELECT id,'REQUEST' FROM amuniva.plus_payments WHERE order_id=$1`, ref)
	deletionAssert(t, f, `SELECT plan='FREE' FROM amuniva.space_plans WHERE space_id=$1`, a.space)
	deletionAssert(t, f, receipt, ref, 0)
	neverSent := makePlusOrder(t, f, a, "MONTH")
	f.exec("UPDATE amuniva.plus_orders SET retry_create=true,status='REPLACED' WHERE id=$1", neverSent)
	uncertain := makePlusOrder(t, f, a, "MONTH")
	f.exec("UPDATE amuniva.plus_orders SET status='REPLACED' WHERE id=$1", uncertain)
	late := makePlusOrder(t, f, a, "MONTH")
	f.exec("UPDATE amuniva.plus_orders SET link_id=id::text, link_url='https://s.wompi.sv/fixture' WHERE id=$1", late)
	f.exec(`UPDATE amuniva.users SET status='CLOSED', deletion_scheduled_at=now()-interval '10 years', reminders_enabled=false, household_emails=false, marketing_emails=false WHERE id=$1`, a.user)
	var done bool
	for range 20 {
		if _, err := worker.Exec(t.Context(), "SELECT amuniva.purge_due_account()"); err != nil {
			t.Fatal(err)
		}
		if err := f.owner.QueryRow(t.Context(), "SELECT purged_at IS NOT NULL FROM amuniva.users WHERE id=$1", a.user).Scan(&done); err != nil {
			t.Fatal(err)
		}
		if done {
			break
		}
	}
	deletionAssert(t, f, `SELECT NOT EXISTS(SELECT FROM amuniva.plus_orders WHERE id=$1)`, neverSent)
	deletionAssert(t, f, `SELECT buyer IS NULL AND link_url IS NULL AND link_id IS NOT NULL AND next_check<=now()
 AND erase_after>now()+interval '89 days' FROM amuniva.plus_orders WHERE id=$1`, late)
	deletionAssert(t, f, `SELECT buyer IS NULL AND erase_after>now() FROM amuniva.plus_orders WHERE id=$1`, uncertain)
	deletionAssert(t, f, `SELECT amuniva.plus_confirm($1,'synthetic-'||uuidv7()::text,699,false,false,true,NULL)='REVIEW_PURGED'`, late)
	deletionAssert(t, f, `SELECT buyer IS NULL AND review='PURGED' AND ends_at IS NULL FROM amuniva.plus_orders o JOIN amuniva.plus_payments p ON o.id=p.order_id WHERE o.id=$1`, late)
	f.exec("UPDATE amuniva.plus_orders SET erase_after=now()-interval '1 day' WHERE id IN ($1,$2)", late, uncertain)
	if _, err := db.NewOutboxStore(worker).PurgeRetention(t.Context(), 1000); err != nil {
		t.Fatal(err)
	}
	deletionAssert(t, f, `SELECT NOT EXISTS(SELECT FROM amuniva.plus_orders WHERE id=$1)`, uncertain)
	deletionAssert(t, f, `SELECT link_id IS NULL AND erase_after IS NULL AND next_check IS NULL FROM amuniva.plus_orders WHERE id=$1`, late)
}

func TestPlusRetryAndLimit(t *testing.T) {
	f := newBudgetFixture(t)
	a := f.register()
	worker := spaceTestPool(t, "DB_TEST_WORKER_URL")
	tx := plusID(t, f)
	s := billing.Service{DB: f.runtime}
	if err := s.Enqueue(t.Context(), tx); err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE amuniva.outbox_events SET attempts=9,claim_token=uuidv7(),claimed_until=now()+interval '1 minute' WHERE aggregate_public_id=(SELECT id FROM amuniva.plus_verifications WHERE transaction_id=$1)`, tx)
	var id int64
	var token string
	if err := f.owner.QueryRow(t.Context(), `SELECT id,claim_token::text FROM amuniva.outbox_events WHERE aggregate_public_id=(SELECT id FROM amuniva.plus_verifications WHERE transaction_id=$1)`, tx).Scan(&id, &token); err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE amuniva.outbox_events SET available_at=now()+interval '1 hour' WHERE id=$1`, id)
	if err := s.Enqueue(t.Context(), tx); err != nil {
		t.Fatal(err)
	}
	deletionAssert(t, f, `SELECT attempts=9 AND claim_token=$2 AND available_at>now() FROM amuniva.outbox_events WHERE id=$1`, id, token)
	if _, err := worker.Exec(t.Context(), `SELECT amuniva.retry_outbox_event($1,$2,'failed')`, id, token); err != nil {
		t.Fatal(err)
	}
	deletionAssert(t, f, `SELECT dead_at IS NULL AND attempts=9 AND available_at>now() FROM amuniva.outbox_events WHERE id=$1`, id)
	if err := s.Enqueue(t.Context(), tx); err != nil {
		t.Fatal(err)
	}
	deletionAssert(t, f, `SELECT attempts=0 AND plus_exhausted_at IS NULL AND available_at<=now() FROM amuniva.outbox_events WHERE id=$1`, id)
	f.exec("UPDATE amuniva.outbox_events SET processed_at=now() WHERE id=$1", id)
	if err := s.Enqueue(t.Context(), tx); err != nil {
		t.Fatal(err)
	}
	deletionAssert(t, f, `SELECT processed_at IS NULL AND available_at<=now() FROM amuniva.outbox_events WHERE id=$1`, id)
	if err := (billing.Worker{Paused: true}).Handle(t.Context(), outbox.Event{Type: "plus.verify"}); err == nil {
		t.Fatal("paused billing acknowledged a verification")
	}
	for range 12 {
		ref := makePlusOrder(t, f, a, "MONTH")
		f.exec("UPDATE amuniva.plus_orders SET status='REPLACED' WHERE id=$1", ref)
	}
	if _, err := s.Checkout(t.Context(), a.user, "MONTH", "daily"); !errors.Is(err, billing.ErrDaily) {
		t.Fatal("missing daily limit", err)
	}
}

func TestPlusUserLock(t *testing.T) {
	f := newBudgetFixture(t)
	a := f.register()
	ref := makePlusOrder(t, f, a, "MONTH")
	tx, err := f.runtime.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	var result string
	if err = tx.QueryRow(t.Context(), `SELECT amuniva.plus_confirm($1,uuidv7()::text,699,false,false,true,NULL)`, ref).Scan(&result); err != nil || result != "CONFIRMED" {
		t.Fatal(err)
	}
	if _, err = f.owner.Exec(t.Context(), `SELECT id FROM amuniva.users WHERE id=$1 FOR UPDATE NOWAIT`, a.user); err == nil || !strings.Contains(err.Error(), "55P03") {
		t.Fatal("buyer not locked")
	}
}

func TestAPIStartupRejectsOtherBillingMode(t *testing.T) {
	f := newBudgetFixture(t)
	approvePlus(t, f, makePlusOrder(t, f, f.register(), "MONTH"))
	cfg := config.API{Addr: "invalid", DBConnectTimeout: time.Second, Billing: config.Billing{Enabled: true, Live: true}}
	err := run(t.Context(), cfg, slog.New(slog.DiscardHandler), func(context.Context) (databasePool, error) { return spaceTestPool(t, "DB_TEST_RUNTIME_URL"), nil })
	if err == nil || !strings.Contains(err.Error(), "WOMPI_MODE incompatible") {
		t.Fatal("API did not check payment mode before listening")
	}
}

type approvedFixture struct {
	billing.Provider
	order string
}

func (p approvedFixture) Lookup(_ context.Context, id string) (billing.Payment, error) {
	return billing.Payment{ID: id, Order: p.order, Approved: true, Currency: "USD", Amount: 699, Supported: true}, nil
}

func TestPlusUnknownOrderWarning(t *testing.T) {
	f := newBudgetFixture(t)
	var output bytes.Buffer
	saved := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
	defer slog.SetDefault(saved)
	for _, ref := range []string{plusID(t, f), ""} {
		output.Reset()
		s := billing.Service{DB: f.runtime, Provider: approvedFixture{order: ref}}
		status, err := s.Confirm(t.Context(), plusID(t, f), "", "")
		var entry map[string]string
		if err != nil || status != "INCOMPLETE" || json.Unmarshal(output.Bytes(), &entry) != nil || len(entry) != 4 || entry["level"] != "WARN" || entry["class"] != "unknown_order" || entry["msg"] != "payment verification failed" {
			t.Fatal("expected a fixed warning without payment details")
		}
	}
}

type reservationDB struct {
	billing.DB
	beforeCommit func()
}
type reservationTx struct {
	pgx.Tx
	beforeCommit func()
}

func (b reservationDB) BeginTx(ctx context.Context, options pgx.TxOptions) (pgx.Tx, error) {
	tx, err := b.DB.BeginTx(ctx, options)
	return reservationTx{tx, b.beforeCommit}, err
}
func (tx reservationTx) Commit(ctx context.Context) error {
	tx.beforeCommit()
	return tx.Tx.Commit(ctx)
}

type offlineProvider struct{ billing.Provider }

func (offlineProvider) Create(context.Context, string, string, int64, time.Time) (billing.Link, error) {
	return billing.Link{}, billing.ErrNotSent
}
func TestPlusReservationLockAndLinkMode(t *testing.T) {
	f := newBudgetFixture(t)
	a := f.register()
	checked := false
	s := billing.Service{Provider: offlineProvider{}, DB: reservationDB{f.runtime, func() {
		checked = true
		// FOR NO KEY UPDATE conflicts with the reservation lock but not FK KEY SHARE.
		if _, err := f.owner.Exec(t.Context(), `SELECT id FROM amuniva.users WHERE id=$1 FOR NO KEY UPDATE NOWAIT`, a.user); err == nil || !strings.Contains(err.Error(), "55P03") {
			t.Fatal("buyer not locked during reservation")
		}
	}}}
	if _, err := s.Checkout(t.Context(), a.user, "MONTH", "locked"); !checked || !errors.Is(err, billing.ErrNotSent) {
		t.Fatal("reservation failed", err)
	}
	deletionAssert(t, f, `SELECT amuniva.plus_link(id,id::text,'https://s.wompi.sv/fixture',true) IS NULL FROM amuniva.plus_orders WHERE buyer=$1`, a.user)
	deletionAssert(t, f, `SELECT link_id IS NULL AND retry_create FROM amuniva.plus_orders WHERE buyer=$1`, a.user)
}

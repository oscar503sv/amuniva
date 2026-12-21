//go:build integration

package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/planning"
)

const summaryPath = "/obligation-occurrences/summary"
const summaryRange = summaryPath + "?monthFrom=2026-11-30&monthTo=2026-12-31&overdueFrom=2026-11-30&overdueTo=2026-12-14"

func (f obligationFixture) summary(route string) planning.OccurrenceSummary {
	f.t.Helper()
	w := f.request("GET", route, "", "")
	f.check(w, 200, "")
	return decodeBudgetFixture[planning.OccurrenceSummary](f.t, w)
}

func (f obligationFixture) pendingTotal(from, to string) planning.PendingCurrencyTotal {
	f.t.Helper()
	path := "/obligation-occurrences?status=PENDING&from=" + from + "&to=" + to
	next := path
	var total planning.PendingCurrencyTotal
	var minor int64
	for {
		w := f.request("GET", next, "", "")
		f.check(w, 200, "")
		page := decodeBudgetFixture[planning.OccurrencePage](f.t, w)
		for _, item := range page.Occurrences {
			amount, err := money.Parse(item.ExpectedAmount, 2)
			if err != nil || item.Status != "PENDING" || (total.Currency != "" && item.Currency != total.Currency) {
				f.t.Fatal("invalid pending occurrence")
			}
			total.Currency = item.Currency
			total.PendingCount++
			minor += amount
		}
		if page.NextCursor == nil {
			total.PendingMinor = strconv.FormatInt(minor, 10)
			return total
		}
		next = path + "&cursor=" + *page.NextCursor
	}
}

func TestOccurrenceSummaryMatchesAllPendingPages(t *testing.T) {
	base := newBudgetFixture(t)
	f := obligationFixture{base, base.register()}
	empty := f.summary(summaryRange)
	if empty.Month == nil || len(empty.Month) != 0 || empty.OverdueCount != 0 {
		t.Fatalf("unexpected empty summary: %+v", empty)
	}
	bank := f.account(f.user, "BANK", "100")
	f.createWeekly("active")
	items := f.occurrences()
	f.check(f.request("PATCH", occurrenceRoute(items[0].ID), "", `{"expectedAmount":"16.22"}`), 204, "")
	f.check(f.request("POST", occurrenceRoute(items[1].ID)+"/pay", "pay", fmt.Sprintf(`{"accountId":%q,"amount":"12","effectiveDate":"2026-11-30"}`, bank)), 204, "")
	f.check(f.request("POST", occurrenceRoute(items[2].ID)+"/skip", "", ""), 204, "")
	paused := f.createWeekly("pause")
	archived := f.createWeekly("archive")
	f.check(f.request("PATCH", "/obligations/"+paused.ID, "", `{"status":"PAUSED"}`), 204, "")
	f.check(f.request("DELETE", "/obligations/"+archived.ID, "", ""), 204, "")
	for i := range 19 {
		f.createWeekly(fmt.Sprintf("additional-%d", i))
	}
	before := f.ledgerSnapshot()
	got := f.summary(summaryRange)
	// 21 schedules retain all five dates. The archived schedule retains only
	// November 30 (today in the profile zone), and two dates are closed.
	want := planning.PendingCurrencyTotal{Currency: "USD", PendingMinor: "156122", PendingCount: 104}
	if len(got.Month) != 1 || got.Month[0] != want || got.OverdueCount != 62 {
		t.Fatalf("unexpected totals: %+v", got)
	}
	if f.pendingTotal("2026-11-30", "2026-12-31") != got.Month[0] ||
		f.pendingTotal("2026-11-30", "2026-12-14").PendingCount != got.OverdueCount {
		t.Fatal("summary differs from paginated pending lists")
	}
	if f.ledgerSnapshot() != before {
		t.Fatal("summary or list changed the ledger")
	}
}

func TestOccurrenceSummaryCurrencyAndIsolation(t *testing.T) {
	base := newBudgetFixture(t)
	usd := obligationFixture{base, base.register()}
	usd.createWeekly("usd")
	// Registration defaults to USD. Composite keys require a separate space for MXN.
	mxn := obligationFixture{budgetFixture: base}
	err := base.owner.QueryRow(t.Context(), `
		WITH actor AS (INSERT INTO amuniva.users(email) VALUES (uuidv7()::text || '@example.test') RETURNING id)
		INSERT INTO amuniva.spaces(kind,currency_code,name,personal_owner_user_id)
		SELECT 'PERSONAL','MXN','Personal',id FROM actor RETURNING personal_owner_user_id::text,id::text`).Scan(&mxn.user.user, &mxn.user.space)
	if err != nil {
		t.Fatal(err)
	}
	base.exec(`INSERT INTO amuniva.user_credentials(user_id,password_hash) VALUES ($1,'$argon2id$fixture')`, mxn.user.user)
	base.exec(`INSERT INTO amuniva.legal_acceptances(user_id,text_version,source) VALUES ($1,$2,'registration')`, mxn.user.user, identity.LegalVersion)
	base.exec(`INSERT INTO amuniva.space_memberships(space_id,space_kind,user_id,role) VALUES ($1,'PERSONAL',$2,'OWNER')`, mxn.user.space, mxn.user.user)
	var token [32]byte
	rand.Read(token[:])
	hash := sha256.Sum256(token[:])
	base.exec(`INSERT INTO amuniva.user_sessions(user_id,token_hash,kind,idle_expires_at,absolute_expires_at)
		VALUES ($1,$2,'USER',now()+interval '1 hour',now()+interval '1 day')`, mxn.user.user, hash[:])
	mxn.user.token = base64.RawURLEncoding.EncodeToString(token[:])
	mxn.createWeekly("mxn")
	mxn.createWeekly("mxn-second")
	for currency, f := range map[string]obligationFixture{"USD": usd, "MXN": mxn} {
		got := f.summary(summaryRange)
		if len(got.Month) != 1 || got.Month[0].Currency != currency || got.Month[0] != f.pendingTotal("2026-11-30", "2026-12-31") ||
			got.OverdueCount != f.pendingTotal("2026-11-30", "2026-12-14").PendingCount {
			t.Fatalf("incorrect %s totals: %+v", currency, got)
		}
	}
	base.check(base.send("GET", mxn.user.path()+summaryRange, usd.user.token, "", ""), 404, "NOT_FOUND")
	base.check(base.send("GET", usd.user.path()+summaryPath, mxn.user.token, "", ""), 404, "NOT_FOUND")
	base.check(base.send("GET", "/api/v1/spaces/invalid"+summaryRange, usd.user.token, "", ""), 404, "NOT_FOUND")
	base.check(base.send("GET", usd.user.path()+summaryRange, "", "", ""), 401, "UNAUTHENTICATED")
}

func TestOccurrenceSummaryRecoveryAndValidation(t *testing.T) {
	base := newBudgetFixture(t)
	f := obligationFixture{base, base.register()}
	f.createWeekly("active")
	f.exec("DELETE FROM amuniva.obligation_occurrences WHERE space_id=$1", f.user.space)
	f.exec("UPDATE amuniva.obligations SET materialized_through=NULL WHERE space_id=$1", f.user.space)
	for _, route := range []string{
		summaryPath, summaryRange + "&cursor=x", summaryRange + "&monthTo=2026-12-31",
		strings.Replace(summaryRange, "monthFrom=2026-11-30", "monthFrom=2026-02-29", 1),
		strings.Replace(summaryRange, "monthTo=2026-12-31", "monthTo=2027-12-01", 1),
		strings.Replace(summaryRange, "overdueFrom=2026-11-30", "overdueFrom=2026-12-15", 1),
		strings.Replace(summaryRange, "overdueTo=2026-12-14", "overdueTo=2027-12-01", 1),
	} {
		f.check(f.request("GET", route, "", ""), 400, "VALIDATION_FAILED")
	}
	// Neither range intersects the window. March 1 is today + 91 in El Salvador,
	// although it is only 90 days away in UTC.
	const outside = summaryPath + "?monthFrom=2027-03-01&monthTo=2027-03-01&overdueFrom=2024-01-01&overdueTo=2024-12-31"
	f.summary(outside)
	var covered bool
	if err := f.owner.QueryRow(t.Context(), "SELECT materialized_through IS NOT NULL FROM amuniva.obligations WHERE space_id=$1", f.user.space).Scan(&covered); err != nil || covered {
		t.Fatalf("unexpected coverage before recovery: %v, %v", covered, err)
	}
	const overdueOnly = summaryPath + "?monthFrom=2027-03-01&monthTo=2027-03-01&overdueFrom=2026-11-30&overdueTo=2026-11-30"
	lock, err := f.owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Rollback(t.Context()) }()
	if _, err := lock.Exec(t.Context(), "SELECT id FROM amuniva.obligations WHERE space_id=$1 FOR UPDATE", f.user.space); err != nil {
		t.Fatal(err)
	}
	blocked := f.request("GET", overdueOnly, "", "")
	f.check(blocked, 503, "TRANSIENT_CONFLICT")
	if blocked.Header().Get("Retry-After") != "1" {
		t.Fatal("missing retry delay")
	}
	if err := lock.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := f.summary(overdueOnly)
	if got.Month == nil || len(got.Month) != 0 || got.OverdueCount != 1 {
		t.Fatalf("overdue recovery: %+v", got)
	}
	if err := f.owner.QueryRow(t.Context(), "SELECT materialized_through = DATE '2027-02-28' FROM amuniva.obligations WHERE space_id=$1", f.user.space).Scan(&covered); err != nil || !covered {
		t.Fatalf("wrong local coverage: %v, %v", covered, err)
	}
	f.exec("DELETE FROM amuniva.obligation_occurrences WHERE space_id=$1", f.user.space)
	f.exec("UPDATE amuniva.obligations SET materialized_through=NULL WHERE space_id=$1", f.user.space)
	replies := obligationRace(func() *httptest.ResponseRecorder { return f.request("GET", summaryRange, "", "") },
		func() *httptest.ResponseRecorder { return f.request("GET", occurrenceRange+"&status=PENDING", "", "") })
	for _, w := range replies {
		f.check(w, 200, "")
	}
	got = decodeBudgetFixture[planning.OccurrenceSummary](t, replies[0])
	page := decodeBudgetFixture[planning.OccurrencePage](t, replies[1])
	if len(page.Occurrences) != 5 || len(got.Month) != 1 || got.Month[0].PendingCount != 5 || got.Month[0].PendingMinor != "7500" || got.OverdueCount != 3 {
		t.Fatalf("concurrent recovery disagreed: %+v, %d occurrences", got, len(page.Occurrences))
	}
}

func TestOccurrenceSummaryOverflow(t *testing.T) {
	base := newBudgetFixture(t)
	f := obligationFixture{base, base.register()}
	// 1,800 weekly obligations at the per-occurrence maximum fit in int64
	// for 51 weeks, but not for 52. Keep the large fixture out of later tests.
	f.exec(`WITH schedules AS (
		INSERT INTO amuniva.obligations(space_id,currency_code,name,expected_minor,frequency,frequency_interval,day_of_week,start_date,status,reminder_enabled)
		SELECT $1,'USD','Weekly',100000000000000,'WEEKLY',1,1,'2025-01-06','PAUSED',false FROM generate_series(1,1800)
		RETURNING id,space_id,currency_code,expected_minor,start_date
	)
	INSERT INTO amuniva.obligation_occurrences(obligation_id,space_id,currency_code,due_date,expected_minor)
	SELECT id,space_id,currency_code,start_date+7*i,expected_minor FROM schedules CROSS JOIN generate_series(0,51) AS i`, f.user.space)
	defer f.exec("DELETE FROM amuniva.obligations WHERE space_id=$1", f.user.space)
	defer f.exec("DELETE FROM amuniva.obligation_occurrences WHERE space_id=$1", f.user.space)
	const route = summaryPath + "?overdueFrom=2025-01-06&overdueTo=2025-01-06&monthFrom=2025-01-06&monthTo="
	got := f.summary(route + "2025-12-22")
	if len(got.Month) != 1 || got.Month[0].PendingMinor != "9180000000000000000" || got.Month[0].PendingCount != 91800 || got.OverdueCount != 1800 {
		t.Fatalf("large total lost precision: %+v", got)
	}
	w := f.request("GET", route+"2025-12-29", "", "")
	f.check(w, 500, "INTERNAL_ERROR")
	if strings.Contains(w.Body.String(), "pendingMinor") {
		t.Fatal("returned a partial total")
	}
}

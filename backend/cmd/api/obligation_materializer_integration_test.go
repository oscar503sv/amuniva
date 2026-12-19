//go:build integration

package main

import (
	"errors"
	"fmt"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/recurrence"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db"
	"github.com/oscar503sv/amuniva/backend/internal/planning"
)

func (f obligationFixture) seedSchedule(status string, start time.Time, end *time.Time, weekday int) (int64, string) {
	f.t.Helper()
	var id int64
	var publicID string
	err := f.owner.QueryRow(f.t.Context(), `
		INSERT INTO amuniva.obligations
		    (space_id, currency_code, name, expected_minor, frequency, frequency_interval,
		     day_of_week, start_date, end_date, status, reminder_enabled)
		VALUES ($1, 'USD', 'Fixture', 1522, 'WEEKLY', 1, $2, $3, $4, $5, false)
		RETURNING id, public_id::text`, f.user.space, weekday, start, end, status).Scan(&id, &publicID)
	if err != nil {
		f.t.Fatal(err)
	}
	return id, publicID
}

type occurrenceProjection struct {
	Date, Currency string
	Minor          int64
}

func (f obligationFixture) projection(id int64) []occurrenceProjection {
	f.t.Helper()
	rows, err := f.owner.Query(f.t.Context(), `
		SELECT due_date::text, currency_code, expected_minor
		FROM amuniva.obligation_occurrences WHERE obligation_id=$1 ORDER BY due_date`, id)
	if err != nil {
		f.t.Fatal(err)
	}
	result, err := pgx.CollectRows(rows, pgx.RowToStructByPos[occurrenceProjection])
	if err != nil {
		f.t.Fatal(err)
	}
	return result
}

func (f obligationFixture) materializedThrough(id int64) string {
	f.t.Helper()
	var through string
	if err := f.owner.QueryRow(f.t.Context(),
		"SELECT coalesce(materialized_through::text, '') FROM amuniva.obligations WHERE id=$1", id).Scan(&through); err != nil {
		f.t.Fatal(err)
	}
	return through
}

func (f obligationFixture) listAt(today time.Time) {
	f.t.Helper()
	route := fmt.Sprintf("/obligation-occurrences?from=%s&to=%s",
		today.Format(time.DateOnly), today.AddDate(0, 0, 90).Format(time.DateOnly))
	f.check(f.request("GET", route, "", ""), 200, "")
}

func TestObligationMaterializerMatchesLazyProjection(t *testing.T) {
	now := time.Now()
	base := newBudgetFixtureWithClock(t, func() time.Time { return now })
	workerPool := spaceTestPool(t, "DB_TEST_WORKER_URL")
	store := db.NewObligationMaterializerStore(workerPool)
	var civilDays []time.Time
	for _, zone := range []string{"Pacific/Kiritimati", "Etc/GMT+12"} {
		loc, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatal(err)
		}
		today := recurrence.LocalDate(now, loc)
		civilDays = append(civilDays, today)
		f := obligationFixture{base, base.register()}
		lazy := obligationFixture{base, base.register()}
		f.exec("UPDATE amuniva.users SET time_zone=$1 WHERE id IN ($2,$3)", zone, f.user.user, lazy.user.user)
		start := today.AddDate(0, 0, -400)
		through := today.AddDate(0, 0, 90)
		weekday := (int(through.Weekday())+6)%7 + 1
		active, _ := f.seedSchedule("ACTIVE", start, nil, weekday)
		lazyID, _ := lazy.seedSchedule("ACTIVE", start, nil, weekday)
		yesterday := today.AddDate(0, 0, -1)
		expired, _ := f.seedSchedule("ACTIVE", start, &yesterday, weekday)
		paused, _ := f.seedSchedule("PAUSED", start, nil, weekday)
		archived, _ := f.seedSchedule("ARCHIVED", start, nil, weekday)
		if len(f.projection(active)) != 0 {
			t.Fatal("fixture was already materialized")
		}

		spaces, err := store.PendingSpaces(t.Context(), 100)
		if err != nil || !slices.Contains(spaces, planning.ParseID(f.user.space)) {
			t.Fatalf("worker did not discover pending space: %v", err)
		}
		first, err := store.MaterializeSpace(t.Context(), planning.ParseID(f.user.space))
		workerProjection := f.projection(active)
		if err != nil || first.Obligations != 1 || first.Inserted != int64(len(workerProjection)) || first.Inserted == 0 {
			t.Fatalf("sweep: %+v, %v", first, err)
		}
		if got := f.materializedThrough(active); got != through.Format(time.DateOnly) ||
			workerProjection[len(workerProjection)-1].Date != got {
			t.Fatalf("sweep did not reach %s: %s", through.Format(time.DateOnly), got)
		}
		second, err := store.MaterializeSpace(t.Context(), planning.ParseID(f.user.space))
		if err != nil || second != (db.ObligationMaterializeCounts{}) {
			t.Fatalf("repeat sweep: %+v, %v", second, err)
		}
		for _, id := range []int64{expired, paused, archived} {
			if f.materializedThrough(id) != "" || len(f.projection(id)) != 0 {
				t.Fatal("sweep materialized an ineligible schedule")
			}
		}

		const write = "SELECT amuniva.materialize_obligation_occurrences($1, $2, ARRAY[]::date[], $3)"
		for _, input := range []struct {
			id    int64
			space string
		}{{active, lazy.user.space}, {paused, f.user.space}, {archived, f.user.space}, {expired, f.user.space}} {
			_, err := workerPool.Exec(t.Context(), write, input.id, input.space, through)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "22023" {
				t.Fatalf("ineligible write returned %v", err)
			}
		}
		// The HTTP fallback still processes expired history. Keep those fixtures
		// out of the assertion about the active schedule's no-op GET.
		f.exec("UPDATE amuniva.obligations SET status='ARCHIVED' WHERE id=$1", expired)
		f.listAt(today)
		for _, id := range []int64{expired, paused, archived} {
			if len(f.projection(id)) != 0 {
				t.Fatal("GET materialized an inactive schedule")
			}
		}
		if got := f.projection(active); !slices.Equal(workerProjection, got) {
			t.Fatal("GET changed the worker projection")
		}
		lazy.listAt(today)
		if got := lazy.projection(lazyID); !slices.Equal(workerProjection, got) {
			t.Fatal("lazy and scheduled projections differ")
		}
	}
	if !civilDays[0].After(civilDays[1]) {
		t.Fatal("profile timezone fixtures must span different civil days")
	}
}

func TestObligationMaterializerSkipsLockedAndRacesEdits(t *testing.T) {
	now := time.Now()
	base := newBudgetFixtureWithClock(t, func() time.Time { return now })
	f := obligationFixture{base, base.register()}
	f.exec("UPDATE amuniva.users SET time_zone='UTC' WHERE id=$1", f.user.user)
	today := recurrence.LocalDate(now, time.UTC)
	start := today.AddDate(0, 0, 1)
	id, publicID := f.seedSchedule("ACTIVE", start, nil, 1)
	store := db.NewObligationMaterializerStore(spaceTestPool(t, "DB_TEST_WORKER_URL"))
	spaceID := planning.ParseID(f.user.space)
	tx, err := f.runtime.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err := tx.Exec(t.Context(), "SELECT id FROM amuniva.obligations WHERE id=$1 FOR NO KEY UPDATE", id); err != nil {
		t.Fatal(err)
	}
	counts, err := store.MaterializeSpace(t.Context(), spaceID)
	if err != nil || counts.Obligations != 0 || f.materializedThrough(id) != "" {
		t.Fatalf("locked space: %+v, %v", counts, err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	counts, err = store.MaterializeSpace(t.Context(), spaceID)
	if err != nil || counts.Inserted == 0 {
		t.Fatalf("retry after unlock: %+v, %v", counts, err)
	}

	for i := range 30 {
		f.exec("UPDATE amuniva.obligations SET materialized_through=NULL WHERE id=$1", id)
		weekday := 2 + i%2
		var sweepErr error
		results := obligationRace(func() *httptest.ResponseRecorder {
			_, sweepErr = store.MaterializeSpace(t.Context(), spaceID)
			return nil
		}, func() *httptest.ResponseRecorder {
			body := fmt.Sprintf(`{"recurrence":{"frequency":"WEEKLY","interval":1,"dayOfWeek":%d}}`, weekday)
			return f.request("PATCH", "/obligations/"+publicID, "", body)
		})
		f.check(results[1], 204, "")
		if sweepErr != nil {
			var pgErr *pgconn.PgError
			if !errors.As(sweepErr, &pgErr) || pgErr.Code != "40001" {
				t.Fatalf("iteration %d: %v", i, sweepErr)
			}
		}
		dates := f.projection(id)
		wantWeekday := int16(weekday)
		schedule := recurrence.Schedule{
			Recurrence: recurrence.Recurrence{Frequency: "WEEKLY", Interval: 1, DayOfWeek: &wantWeekday},
			Start:      start,
		}
		want := schedule.Dates(start, today.AddDate(0, 0, 90))
		if len(dates) != len(want) {
			t.Fatalf("iteration %d has %d dates, want %d", i, len(dates), len(want))
		}
		for j, row := range dates {
			if row.Date != want[j].Format(time.DateOnly) {
				t.Fatalf("iteration %d retained a stale date: %s", i, row.Date)
			}
		}
	}
}

func TestObligationMaterializerPrioritizesOldestSpace(t *testing.T) {
	base := newBudgetFixture(t)
	first := obligationFixture{base, base.register()}
	last := obligationFixture{base, base.register()}
	if first.user.space >= last.user.space {
		first, last = last, first
	}
	start := time.Date(2020, time.January, 1, 0, 0, 0, 0, time.UTC)
	newer, _ := first.seedSchedule("ACTIVE", start, nil, 1)
	older, _ := last.seedSchedule("ACTIVE", start, nil, 1)
	defer base.exec("UPDATE amuniva.obligations SET status='ARCHIVED' WHERE id IN ($1,$2)", newer, older)
	base.exec("UPDATE amuniva.obligations SET materialized_through='2021-01-01' WHERE id=$1", newer)
	base.exec("UPDATE amuniva.obligations SET materialized_through='2020-02-01' WHERE id=$1", older)

	store := db.NewObligationMaterializerStore(spaceTestPool(t, "DB_TEST_WORKER_URL"))
	assertFirst := func(space string) {
		t.Helper()
		got, err := store.PendingSpaces(t.Context(), 1)
		if err != nil || !slices.Equal(got, []pgtype.UUID{planning.ParseID(space)}) {
			t.Fatalf("batch of one did not select the space with oldest coverage: %v", err)
		}
	}
	assertFirst(last.user.space)
	base.exec("UPDATE amuniva.obligations SET materialized_through=NULL WHERE id=$1", newer)
	assertFirst(first.user.space)
}

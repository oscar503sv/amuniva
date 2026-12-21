//go:build integration

package db_test

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

const (
	journalClosed     = "AM002"
	invalidShape      = "AM101"
	invalidAmount     = "AM102"
	unbalancedJournal = "AM103"
	invalidAccount    = "AM104"
	currencyMismatch  = "AM105"
	inactiveAccount   = "AM106"
	invalidActor      = "AM107"
	invalidReversal   = "AM108"
	balanceOverflow   = "AM109"
	missingBalance    = "AM110"
	invalidHeader     = "AM111"
)

const insertPostingAccount = `
	INSERT INTO amuniva.ledger_accounts (space_id, currency_code, name, class)
	VALUES ($1, $2, 'Cuenta de prueba', 'ASSET') RETURNING id`

func journalFixture(t *testing.T, runtime *pgx.Conn) dbgen.PostJournalEntryParams {
	t.Helper()
	q := dbgen.New(runtime)
	user := createTestUser(t, q)
	space := createPersonalTestSpace(t, q, user.ID)
	return dbgen.PostJournalEntryParams{
		SpaceID: space, CurrencyCode: "USD", Kind: "OPENING", ActorUserID: user.ID,
		EffectiveDate: pgtype.Date{Time: time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC), Valid: true},
		LedgerAccountIds: []int64{
			scalar[int64](t, runtime, insertPostingAccount, space, "USD"),
			scalar[int64](t, runtime, insertPostingAccount, space, "USD"),
		},
		DebitMinor: []int64{10, 0}, CreditMinor: []int64{0, 10},
	}
}

func requireJournalState(t *testing.T, err error, want string) {
	t.Helper()
	if got := sqlState(err); got != want {
		t.Fatalf("SQLSTATE %q, se esperaba %s (%v)", got, want, err)
	}
}

func assertJournalCounts(t *testing.T, conn *pgx.Conn, space pgtype.UUID, entries, postings int64) {
	t.Helper()
	gotEntries := scalar[int64](t, conn, "SELECT count(*) FROM amuniva.journal_entries WHERE space_id = $1", space)
	gotPostings := scalar[int64](t, conn, "SELECT count(*) FROM amuniva.journal_postings WHERE space_id = $1", space)
	if gotEntries != entries || gotPostings != postings {
		t.Fatalf("asientos/partidas = %d/%d, se esperaba %d/%d", gotEntries, gotPostings, entries, postings)
	}
}

func assertJournalBalance(t *testing.T, q *dbgen.Queries, space pgtype.UUID, account, debit, credit int64) {
	t.Helper()
	got, err := q.GetLedgerAccountBalance(t.Context(), dbgen.GetLedgerAccountBalanceParams{
		SpaceID: space, LedgerAccountID: account,
	})
	if err != nil || got.DebitTotalMinor != debit || got.CreditTotalMinor != credit {
		t.Fatalf("totales = %d/%d, se esperaba %d/%d (%v)", got.DebitTotalMinor, got.CreditTotalMinor, debit, credit, err)
	}
}

func assertJournalConsistency(t *testing.T, q *dbgen.Queries, space pgtype.UUID) {
	t.Helper()
	mismatches, err := q.ListLedgerBalanceMismatches(t.Context(), space)
	if err != nil || len(mismatches) != 0 {
		t.Fatalf("discrepancias en saldos: %v (%v)", mismatches, err)
	}
}

func TestPostJournalEntryValidation(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	q := dbgen.New(runtime)
	post := dbgen.New(connect(t, "DB_TEST_MIGRATE_URL"))
	base := journalFixture(t, runtime)
	other := journalFixture(t, runtime)
	gtqUser := createTestUser(t, q)
	gtqSpace := createGTQTestSpace(t, q, gtqUser.ID)
	gtqAccount := scalar[int64](t, runtime, insertPostingAccount, gtqSpace, "GTQ")
	archived := scalar[int64](t, runtime, insertPostingAccount, base.SpaceID, "USD")
	mustExec(t, runtime, "UPDATE amuniva.ledger_accounts SET status = 'ARCHIVED' WHERE id = $1", archived)

	for _, tc := range []struct {
		name   string
		code   string
		change func(*dbgen.PostJournalEntryParams)
	}{
		{"array nulo", invalidShape, func(p *dbgen.PostJournalEntryParams) { p.DebitMinor = nil }},
		{"longitud distinta", invalidShape, func(p *dbgen.PostJournalEntryParams) { p.CreditMinor = []int64{0} }},
		{"pocas partidas", invalidShape, func(p *dbgen.PostJournalEntryParams) {
			p.LedgerAccountIds, p.DebitMinor, p.CreditMinor = []int64{1}, []int64{1}, []int64{0}
		}},
		{"demasiadas partidas", invalidShape, func(p *dbgen.PostJournalEntryParams) {
			p.LedgerAccountIds = make([]int64, 101)
			p.DebitMinor, p.CreditMinor = make([]int64, 101), make([]int64, 101)
		}},
		{"importes cero", invalidAmount, func(p *dbgen.PostJournalEntryParams) {
			p.DebitMinor, p.CreditMinor = []int64{0, 0}, []int64{0, 0}
		}},
		{"tipo de asiento inválido", invalidHeader, func(p *dbgen.PostJournalEntryParams) { p.Kind = "INVALID" }},
		{"fecha nula", invalidHeader, func(p *dbgen.PostJournalEntryParams) { p.EffectiveDate = pgtype.Date{} }},
		{"fecha infinita", invalidHeader, func(p *dbgen.PostJournalEntryParams) {
			p.EffectiveDate = pgtype.Date{InfinityModifier: pgtype.Infinity, Valid: true}
		}},
		{"fecha menos infinita", invalidHeader, func(p *dbgen.PostJournalEntryParams) {
			p.EffectiveDate = pgtype.Date{InfinityModifier: pgtype.NegativeInfinity, Valid: true}
		}},
		{"fecha anterior a 1900", invalidHeader, func(p *dbgen.PostJournalEntryParams) {
			p.EffectiveDate.Time = time.Date(1899, 12, 31, 0, 0, 0, 0, time.UTC)
		}},
		{"fecha posterior a 9999", invalidHeader, func(p *dbgen.PostJournalEntryParams) {
			p.EffectiveDate.Time = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
		}},
		{"dos lados", invalidAmount, func(p *dbgen.PostJournalEntryParams) { p.DebitMinor = []int64{10, 10} }},
		{"importe excesivo", invalidAmount, func(p *dbgen.PostJournalEntryParams) {
			p.DebitMinor = []int64{maxEnteredMinor + 1, 0}
		}},
		{"FIN-006 desbalance", unbalancedJournal, func(p *dbgen.PostJournalEntryParams) { p.CreditMinor = []int64{0, 9} }},
		{"FIN-007 cuenta inexistente", invalidAccount, func(p *dbgen.PostJournalEntryParams) {
			p.LedgerAccountIds = []int64{base.LedgerAccountIds[0], -1}
		}},
		{"FIN-017 cuenta ajena", invalidAccount, func(p *dbgen.PostJournalEntryParams) {
			p.LedgerAccountIds = []int64{base.LedgerAccountIds[0], other.LedgerAccountIds[0]}
		}},
		{"FIN-018 moneda ajena", currencyMismatch, func(p *dbgen.PostJournalEntryParams) {
			p.SpaceID, p.ActorUserID = gtqSpace, gtqUser.ID
			p.LedgerAccountIds = []int64{gtqAccount, gtqAccount}
		}},
		{"cuenta archivada", inactiveAccount, func(p *dbgen.PostJournalEntryParams) {
			p.LedgerAccountIds = []int64{base.LedgerAccountIds[0], archived}
		}},
		{"actor ajeno", invalidActor, func(p *dbgen.PostJournalEntryParams) { p.ActorUserID = other.ActorUserID }},
		{"reversión directa", invalidReversal, func(p *dbgen.PostJournalEntryParams) { p.Kind = "REVERSAL" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := base
			tc.change(&p)
			_, err := post.PostJournalEntry(t.Context(), p)
			requireJournalState(t, err, tc.code)
			assertJournalCounts(t, runtime, p.SpaceID, 0, 0)
			for _, id := range base.LedgerAccountIds {
				assertJournalBalance(t, q, base.SpaceID, id, 0, 0)
			}
		})
	}
}

func TestJournalReversalAndScopedReads(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	q := dbgen.New(runtime)
	post := dbgen.New(connect(t, "DB_TEST_MIGRATE_URL"))
	p := journalFixture(t, runtime)
	other := journalFixture(t, runtime)
	first, second := p.LedgerAccountIds[0], p.LedgerAccountIds[1]
	// Se conservan dos partidas de débito para la misma cuenta.
	p.LedgerAccountIds = []int64{first, second, first}
	p.DebitMinor, p.CreditMinor = []int64{4, 0, 6}, []int64{0, 10, 0}
	entry, err := post.PostJournalEntry(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	assertJournalBalance(t, q, p.SpaceID, first, 10, 0)
	assertJournalBalance(t, q, p.SpaceID, second, 0, 10)
	got, err := q.GetJournalEntryByPublicID(t.Context(), dbgen.GetJournalEntryByPublicIDParams{
		PublicID: entry.PublicID, SpaceID: p.SpaceID,
	})
	if err != nil || got.ID != entry.ID {
		t.Fatalf("lectura del asiento: %+v (%v)", got, err)
	}
	_, err = q.GetJournalEntryByPublicID(t.Context(), dbgen.GetJournalEntryByPublicIDParams{
		PublicID: entry.PublicID, SpaceID: other.SpaceID,
	})
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("lectura cruzada de asiento: %v", err)
	}
	for space, count := range map[pgtype.UUID]int{p.SpaceID: 3, other.SpaceID: 0} {
		rows, err := q.ListJournalPostingsByEntry(t.Context(), dbgen.ListJournalPostingsByEntryParams{
			JournalEntryID: entry.ID, SpaceID: space,
		})
		if err != nil || len(rows) != count {
			t.Fatalf("partidas = %d, se esperaba %d (%v)", len(rows), count, err)
		}
	}

	r := dbgen.ReverseJournalEntryParams{
		SpaceID: other.SpaceID, ActorUserID: other.ActorUserID, EffectiveDate: p.EffectiveDate, PublicID: entry.PublicID,
	}
	_, err = post.ReverseJournalEntry(t.Context(), r)
	requireJournalState(t, err, invalidReversal)
	r.SpaceID, r.ActorUserID = p.SpaceID, p.ActorUserID
	reversal, err := post.ReverseJournalEntry(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	got, err = q.GetJournalEntryByPublicID(t.Context(), dbgen.GetJournalEntryByPublicIDParams{
		PublicID: reversal.PublicID, SpaceID: p.SpaceID,
	})
	if err != nil || got.Kind != "REVERSAL" || !got.ReversalOfID.Valid || got.ReversalOfID.Int64 != entry.ID {
		t.Fatalf("referencia de reversión incorrecta: %+v (%v)", got, err)
	}
	assertJournalBalance(t, q, p.SpaceID, first, 10, 10)
	assertJournalBalance(t, q, p.SpaceID, second, 10, 10)

	_, err = post.ReverseJournalEntry(t.Context(), r)
	requireJournalState(t, err, invalidReversal)
	r.PublicID = reversal.PublicID
	_, err = post.ReverseJournalEntry(t.Context(), r)
	requireJournalState(t, err, invalidReversal)
	assertJournalCounts(t, runtime, p.SpaceID, 2, 6)
	assertJournalConsistency(t, q, p.SpaceID)
}

func TestJournalOwnerDefenses(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	p := journalFixture(t, runtime)
	entry, err := dbgen.New(owner).PostJournalEntry(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}

	const insertPosting = `
		INSERT INTO amuniva.journal_postings (journal_entry_id, ledger_account_id, space_id, currency_code, debit_minor, credit_minor)
		VALUES ($1, $2, $3, 'USD', 1, 0), ($1, $2, $3, 'USD', 0, 1)`
	requireSQLState(t, runtime, insertPosting, insufficientPrivilege, entry.ID, p.LedgerAccountIds[0], p.SpaceID)
	requireSQLState(t, owner, insertPosting, journalClosed, entry.ID, p.LedgerAccountIds[0], p.SpaceID)

	for _, mutation := range []string{
		"UPDATE amuniva.journal_entries SET kind = kind WHERE space_id = $1",
		"UPDATE amuniva.journal_postings SET debit_minor = debit_minor WHERE space_id = $1",
		"DELETE FROM amuniva.journal_entries WHERE space_id = $1",
		"DELETE FROM amuniva.journal_postings WHERE space_id = $1",
	} {
		requireRollbackSQLState(t, owner, mutation, journalClosed, p.SpaceID)
	}
	requireRollbackSQLState(t, owner, "TRUNCATE amuniva.journal_postings", journalClosed)
	// CASCADE takes exclusive locks across several tables. Yield to concurrent
	// API tests instead of deadlocking with readers that visit them in reverse.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for {
		err := pgx.BeginFunc(ctx, owner, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout = '50ms'"); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, "TRUNCATE amuniva.journal_entries CASCADE")
			if err == nil {
				return errors.New("unexpected successful truncate")
			}
			return err
		})
		if sqlState(err) != "55P03" {
			requireJournalState(t, err, journalClosed)
			break
		}
	}

	for _, withPostings := range []bool{false, true} {
		tx, err := owner.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(t.Context()) }()
		unbalanced := scalar[int64](t, tx, `
			INSERT INTO amuniva.journal_entries (space_id, currency_code, kind, effective_date, created_by_user_id)
			VALUES ($1, 'USD', 'OPENING', CURRENT_DATE, $2) RETURNING id`, p.SpaceID, p.ActorUserID)
		if withPostings {
			mustExec(t, tx, `
				INSERT INTO amuniva.journal_postings (journal_entry_id, ledger_account_id, space_id, currency_code, debit_minor, credit_minor)
				VALUES ($1, $2, $3, 'USD', 2, 0), ($1, $2, $3, 'USD', 0, 1)`,
				unbalanced, p.LedgerAccountIds[0], p.SpaceID)
		}
		requireJournalState(t, tx.Commit(t.Context()), unbalancedJournal)
	}
	assertJournalCounts(t, runtime, p.SpaceID, 1, 2)
}

func TestJournalBalanceOverflowRollsBack(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	q := dbgen.New(runtime)
	p := journalFixture(t, runtime)
	first, second := p.LedgerAccountIds[0], p.LedgerAccountIds[1]
	// La segunda cuenta desborda después de aplicar el débito en la primera.
	mustExec(t, owner, "UPDATE amuniva.ledger_account_balances SET credit_total_minor = $1 WHERE ledger_account_id = $2", int64(math.MaxInt64-1), second)
	_, err := dbgen.New(owner).PostJournalEntry(t.Context(), p)
	requireJournalState(t, err, balanceOverflow)
	assertJournalCounts(t, runtime, p.SpaceID, 0, 0)
	assertJournalBalance(t, q, p.SpaceID, first, 0, 0)
	assertJournalBalance(t, q, p.SpaceID, second, 0, math.MaxInt64-1)
	mismatches, err := q.ListLedgerBalanceMismatches(t.Context(), p.SpaceID)
	if err != nil || len(mismatches) != 1 || mismatches[0] != second {
		t.Fatalf("discrepancias esperadas en la segunda cuenta: %v (%v)", mismatches, err)
	}

	mustExec(t, owner, "DELETE FROM amuniva.ledger_account_balances WHERE ledger_account_id = $1", second)
	_, err = dbgen.New(owner).PostJournalEntry(t.Context(), p)
	requireJournalState(t, err, missingBalance)
	assertJournalCounts(t, runtime, p.SpaceID, 0, 0)
	assertJournalBalance(t, q, p.SpaceID, first, 0, 0)
	mustExec(t, owner, "INSERT INTO amuniva.ledger_account_balances (ledger_account_id, space_id, currency_code) VALUES ($1, $2, 'USD')", second, p.SpaceID)
	assertJournalConsistency(t, q, p.SpaceID)
}

func TestConcurrentJournalPosting(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	firstConn := connect(t, "DB_TEST_MIGRATE_URL")
	secondConn := connect(t, "DB_TEST_MIGRATE_URL")
	p := journalFixture(t, runtime)
	// Provoca un orden físico distinto al orden de los IDs.
	for _, id := range []int64{p.LedgerAccountIds[1], p.LedgerAccountIds[0]} {
		mustExec(t, owner, "UPDATE amuniva.ledger_account_balances SET updated_at = now() WHERE ledger_account_id = $1", id)
	}
	inverse := p
	inverse.LedgerAccountIds = []int64{p.LedgerAccountIds[1], p.LedgerAccountIds[0]}

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	first, err := firstConn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = first.Rollback(t.Context()) }()
	// Una partida en cada lado de la cuenta menor, dejando libre la mayor.
	hold := p
	hold.LedgerAccountIds = []int64{p.LedgerAccountIds[0], p.LedgerAccountIds[0]}
	if _, err := dbgen.New(first).PostJournalEntry(ctx, hold); err != nil {
		t.Fatal(err)
	}
	post := func(conn *pgx.Conn, params dbgen.PostJournalEntryParams) error {
		tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := dbgen.New(tx).PostJournalEntry(ctx, params); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	firstPID := scalar[int32](t, first, "SELECT pg_backend_pid()")
	secondPID := scalar[int32](t, secondConn, "SELECT pg_backend_pid()")
	done := make(chan error, 1)
	go func() {
		defer close(done)
		done <- post(secondConn, inverse)
	}()
	defer func() {
		// Si falla la sonda, libera el bloqueo y espera antes de cerrar la conexión.
		_ = first.Rollback(t.Context())
		for range done {
		}
	}()
	poll := time.NewTicker(10 * time.Millisecond)
	defer poll.Stop()
	for {
		var blocked bool
		err := runtime.QueryRow(ctx, "SELECT $1::int = ANY(pg_blocking_pids($2::int))",
			firstPID, secondPID).Scan(&blocked)
		if err != nil {
			t.Fatal(err)
		}
		if blocked {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("la segunda conexión debía esperar: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-poll.C:
		}
	}

	// La cuenta mayor debe seguir libre aunque aparezca primero en el orden físico.
	probe, err := owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = probe.Rollback(t.Context()) }()
	mustExec(t, probe, "SELECT 1 FROM amuniva.ledger_account_balances WHERE ledger_account_id = $1 FOR UPDATE NOWAIT", p.LedgerAccountIds[1])
	if err := probe.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := first.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	const workers = 8
	start := make(chan struct{})
	results := make(chan error, workers)
	for i := range workers {
		conn := connect(t, "DB_TEST_MIGRATE_URL")
		params := p
		if i%2 != 0 {
			params = inverse
		}
		go func() {
			select {
			case <-start:
				results <- post(conn, params)
			case <-ctx.Done():
				results <- ctx.Err()
			}
		}()
	}
	close(start)
	for range workers {
		if err := <-results; err != nil {
			t.Errorf("contabilización concurrente SQLSTATE %s: %v", sqlState(err), err)
		}
	}
	assertJournalCounts(t, runtime, p.SpaceID, 10, 20)
	q := dbgen.New(runtime)
	assertJournalBalance(t, q, p.SpaceID, p.LedgerAccountIds[0], 50, 60)
	assertJournalBalance(t, q, p.SpaceID, p.LedgerAccountIds[1], 50, 40)
	assertJournalConsistency(t, q, p.SpaceID)
}

func TestJournalOpenMarkerFollowsSavepoint(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	p := journalFixture(t, runtime)

	const insertEntry = `
		INSERT INTO amuniva.journal_entries (space_id, currency_code, kind, effective_date, created_by_user_id)
		VALUES ($1, 'USD', 'OPENING', CURRENT_DATE, $2) RETURNING id`
	const insertPostings = `
		INSERT INTO amuniva.journal_postings
			(journal_entry_id, ledger_account_id, space_id, currency_code, debit_minor, credit_minor)
		VALUES ($1, $2, $3, 'USD', 1, 0), ($1, $2, $3, 'USD', 0, 1)`
	tx, err := owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	first := scalar[int64](t, tx, insertEntry, p.SpaceID, p.ActorUserID)

	savepoint, err := tx.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	second := scalar[int64](t, savepoint, insertEntry, p.SpaceID, p.ActorUserID)
	mustExec(t, savepoint, insertPostings, second, p.LedgerAccountIds[0], p.SpaceID)
	if err := savepoint.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}

	// El rollback recupera la marca de la primera cabecera. La segunda deja de ser visible.
	mustExec(t, tx, insertPostings, first, p.LedgerAccountIds[0], p.SpaceID)
	// Manual postings bypass the normal balance update. Repair the fixture
	// before commit so concurrent verification never observes a discrepancy.
	if _, err := dbgen.New(tx).RebuildLedgerBalances(t.Context(), dbgen.RebuildLedgerBalancesParams{SpaceID: p.SpaceID}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	assertJournalCounts(t, runtime, p.SpaceID, 1, 2)
	requireSQLState(t, owner, insertPostings, fkViolation, second, p.LedgerAccountIds[0], p.SpaceID)
	requireSQLState(t, owner, insertPostings, journalClosed, first, p.LedgerAccountIds[0], p.SpaceID)
	assertJournalConsistency(t, dbgen.New(runtime), p.SpaceID)
}

func TestPostingPinsAccountStatusUntilCommit(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	p := journalFixture(t, runtime)
	tx, err := owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err := dbgen.New(tx).PostJournalEntry(t.Context(), p); err != nil {
		t.Fatal(err)
	}

	const archive = "UPDATE amuniva.ledger_accounts SET status = 'ARCHIVED' WHERE id = $1"
	mustExec(t, runtime, "SET lock_timeout = '250ms'")
	requireSQLState(t, runtime, archive, "55P03", p.LedgerAccountIds[0])
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	mustExec(t, runtime, archive, p.LedgerAccountIds[0])
}

func TestJournalEffectiveDateConstraint(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	p := journalFixture(t, runtime)
	const insertEntry = `
		INSERT INTO amuniva.journal_entries (space_id, currency_code, kind, effective_date, created_by_user_id)
		VALUES ($1, 'USD', 'OPENING', $2::text::date, $3)`
	for _, date := range []string{"infinity", "-infinity", "1899-12-31", "10000-01-01"} {
		requireSQLState(t, owner, insertEntry, checkViolation, p.SpaceID, date, p.ActorUserID)
	}
	assertJournalCounts(t, runtime, p.SpaceID, 0, 0)
}

//go:build integration

package db_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

const (
	invalidMovementKind = "AM112"
	invalidAccountRole  = "AM113"
	invalidCategory     = "AM114"
	invalidDescription  = "AM115"
)

type movementFixture struct {
	params                                     dbgen.RecordFinancialTransactionParams
	destination, card, liability               pgtype.UUID
	bankLedger, destinationLedger              int64
	cardLedger, liabilityLedger                int64
	openingLedger, incomeLedger, expenseLedger int64
}

func createMovementFixture(t *testing.T, runtime *pgx.Conn) movementFixture {
	t.Helper()
	q := dbgen.New(runtime)
	journal := journalFixture(t, runtime)
	if err := q.ProvisionSystemLedgerAccounts(t.Context(), journal.SpaceID); err != nil {
		t.Fatal(err)
	}

	account := func(ledgerID int64, class, kind string) pgtype.UUID {
		return scalar[pgtype.UUID](t, runtime, `
			INSERT INTO amuniva.financial_accounts (space_id, currency_code, ledger_account_id, ledger_class, name, kind)
			VALUES ($1, 'USD', $2, $3, 'Cuenta de prueba', $4) RETURNING id`, journal.SpaceID, ledgerID, class, kind)
	}
	liability := func() int64 {
		return scalar[int64](t, runtime, `
			INSERT INTO amuniva.ledger_accounts (space_id, currency_code, name, class)
			VALUES ($1, 'USD', 'Pasivo de prueba', 'LIABILITY') RETURNING id`, journal.SpaceID)
	}
	system := func(key string) int64 {
		return scalar[int64](t, runtime, "SELECT id FROM amuniva.ledger_accounts WHERE space_id = $1 AND system_key = $2", journal.SpaceID, key)
	}

	cardLedger, liabilityLedger := liability(), liability()
	return movementFixture{
		params: dbgen.RecordFinancialTransactionParams{
			SpaceID: journal.SpaceID, ActorUserID: journal.ActorUserID, Kind: "OPENING",
			PrimaryAccountID: account(journal.LedgerAccountIds[0], "ASSET", "BANK"),
			EffectiveDate:    journal.EffectiveDate, AmountMinor: 10,
		},
		destination: account(journal.LedgerAccountIds[1], "ASSET", "BANK"),
		card:        account(cardLedger, "LIABILITY", "CREDIT_CARD"), liability: account(liabilityLedger, "LIABILITY", "OTHER_LIABILITY"),
		bankLedger: journal.LedgerAccountIds[0], destinationLedger: journal.LedgerAccountIds[1],
		cardLedger: cardLedger, liabilityLedger: liabilityLedger,
		openingLedger: system("OPENING_EQUITY"), incomeLedger: system("INCOME"), expenseLedger: system("EXPENSE"),
	}
}

func createMovementCategory(t *testing.T, q *dbgen.Queries, space pgtype.UUID, kind, name string) pgtype.UUID {
	t.Helper()
	id, err := q.CreateTransactionCategory(t.Context(), dbgen.CreateTransactionCategoryParams{
		SpaceID: space, Kind: kind, Name: name,
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestFinancialTransactionPostingTemplates(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	q := dbgen.New(runtime)
	f := createMovementFixture(t, runtime)
	income := createMovementCategory(t, q, f.params.SpaceID, "INCOME", "Sueldo")
	expense := createMovementCategory(t, q, f.params.SpaceID, "EXPENSE", "Alimentos")
	for _, tc := range []struct {
		name, kind               string
		primary, other, category pgtype.UUID
		debit, credit            int64
		amount                   int64
	}{
		{"Apertura activo al importe máximo", "OPENING", f.params.PrimaryAccountID, pgtype.UUID{}, pgtype.UUID{}, f.bankLedger, f.openingLedger, maxEnteredMinor},
		{"Apertura tarjeta", "OPENING", f.card, pgtype.UUID{}, pgtype.UUID{}, f.openingLedger, f.cardLedger, 30},
		{"Apertura otro pasivo", "OPENING", f.liability, pgtype.UUID{}, pgtype.UUID{}, f.openingLedger, f.liabilityLedger, 5},
		{"FIN-001 ingreso", "INCOME", f.params.PrimaryAccountID, pgtype.UUID{}, income, f.bankLedger, f.incomeLedger, 20},
		{"FIN-002 gasto banco", "EXPENSE", f.params.PrimaryAccountID, pgtype.UUID{}, expense, f.expenseLedger, f.bankLedger, 15},
		{"FIN-004 gasto tarjeta", "EXPENSE", f.card, pgtype.UUID{}, pgtype.UUID{}, f.expenseLedger, f.cardLedger, 25},
		{"FIN-003 transferencia", "TRANSFER", f.params.PrimaryAccountID, f.destination, pgtype.UUID{}, f.destinationLedger, f.bankLedger, 20},
		{"FIN-005 pago tarjeta", "CARD_PAYMENT", f.params.PrimaryAccountID, f.card, pgtype.UUID{}, f.cardLedger, f.bankLedger, 40},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := f.params
			p.Kind, p.PrimaryAccountID, p.OtherAccountID, p.CategoryPublicID = tc.kind, tc.primary, tc.other, tc.category
			p.AmountMinor = tc.amount
			result, err := q.RecordFinancialTransaction(t.Context(), p)
			if err != nil || !result.TransactionPublicID.Valid || !result.JournalEntryPublicID.Valid {
				t.Fatalf("fachada: %v", err)
			}
			entry, err := q.GetJournalEntryByPublicID(t.Context(), dbgen.GetJournalEntryByPublicIDParams{
				SpaceID: p.SpaceID, PublicID: result.JournalEntryPublicID,
			})
			if err != nil || entry.Kind != p.Kind {
				t.Fatalf("asiento: %v (%v)", entry, err)
			}
			movement, err := q.GetFinancialTransactionByPublicID(t.Context(), dbgen.GetFinancialTransactionByPublicIDParams{
				SpaceID: p.SpaceID, PublicID: result.TransactionPublicID,
			})
			if err != nil || movement.JournalEntryID != entry.ID || movement.AmountMinor != tc.amount ||
				movement.Kind != p.Kind || movement.CategoryID.Valid != tc.category.Valid ||
				movement.PrimaryAccountID != tc.primary || movement.OtherAccountID != tc.other {
				t.Fatalf("movimiento no coincide con la entrada: %v", err)
			}
			if tc.category.Valid {
				categoryID := scalar[int64](t, runtime, "SELECT id FROM amuniva.transaction_categories WHERE public_id = $1", tc.category)
				if movement.CategoryID.Int64 != categoryID {
					t.Fatal("categoría incorrecta")
				}
			}
			lines, err := q.ListJournalPostingsByEntry(t.Context(), dbgen.ListJournalPostingsByEntryParams{
				SpaceID: p.SpaceID, JournalEntryID: entry.ID,
			})
			if err != nil || len(lines) != 2 {
				t.Fatalf("partidas: %v (%v)", lines, err)
			}
			if lines[0].LedgerAccountID != tc.debit || lines[0].DebitMinor != tc.amount || lines[0].CreditMinor != 0 ||
				lines[1].LedgerAccountID != tc.credit || lines[1].CreditMinor != tc.amount || lines[1].DebitMinor != 0 {
				t.Fatalf("partidas inesperadas: %v", lines)
			}
		})
	}
	for _, balance := range []struct{ id, debit, credit int64 }{
		{f.bankLedger, maxEnteredMinor + 20, 75}, {f.destinationLedger, 20, 0}, {f.cardLedger, 40, 55}, {f.liabilityLedger, 0, 5},
		{f.openingLedger, 35, maxEnteredMinor}, {f.incomeLedger, 0, 20}, {f.expenseLedger, 40, 0},
	} {
		assertJournalBalance(t, q, f.params.SpaceID, balance.id, balance.debit, balance.credit)
	}
	assertJournalCounts(t, runtime, f.params.SpaceID, 8, 16)
	assertJournalConsistency(t, q, f.params.SpaceID)
}

func TestFinancialTransactionValidation(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	q := dbgen.New(runtime)
	f, other := createMovementFixture(t, runtime), createMovementFixture(t, runtime)
	household := createTestHousehold(t, runtime, f.params.ActorUserID)
	expense := createMovementCategory(t, q, f.params.SpaceID, "EXPENSE", "Alimentos")
	foreignCategory := createMovementCategory(t, q, other.params.SpaceID, "INCOME", "Sueldo")
	archived := createMovementCategory(t, q, f.params.SpaceID, "INCOME", "Archivada")
	if n, err := q.ArchiveTransactionCategory(t.Context(), dbgen.ArchiveTransactionCategoryParams{
		PublicID: archived, SpaceID: f.params.SpaceID,
	}); err != nil || n != 1 {
		t.Fatalf("archivo de categoría: %d (%v)", n, err)
	}
	_, err := q.CreateTransactionCategory(t.Context(), dbgen.CreateTransactionCategoryParams{
		SpaceID: f.params.SpaceID, Kind: "EXPENSE", Name: "ALIMENTOS",
	})
	requireJournalState(t, err, uniqueViolation)
	for _, name := range []string{"", "   ", strings.Repeat("á", 81)} {
		_, err := q.CreateTransactionCategory(t.Context(), dbgen.CreateTransactionCategoryParams{
			SpaceID: f.params.SpaceID, Kind: "EXPENSE", Name: name,
		})
		requireJournalState(t, err, checkViolation)
	}
	_, err = q.CreateTransactionCategory(t.Context(), dbgen.CreateTransactionCategoryParams{
		SpaceID: household, Kind: "EXPENSE", Name: "Hogar",
	})
	requireJournalState(t, err, fkViolation)

	for _, tc := range []struct {
		name, code string
		change     func(*dbgen.RecordFinancialTransactionParams)
	}{
		{"importe cero", invalidAmount, func(p *dbgen.RecordFinancialTransactionParams) { p.AmountMinor = 0 }},
		{"importe negativo", invalidAmount, func(p *dbgen.RecordFinancialTransactionParams) { p.AmountMinor = -1 }},
		{"importe excesivo", invalidAmount, func(p *dbgen.RecordFinancialTransactionParams) { p.AmountMinor = 100000000000001 }},
		{"fecha ausente", invalidHeader, func(p *dbgen.RecordFinancialTransactionParams) { p.EffectiveDate = pgtype.Date{} }},
		{"reversión directa", invalidMovementKind, func(p *dbgen.RecordFinancialTransactionParams) { p.Kind = "REVERSAL" }},
		{"ajuste", invalidMovementKind, func(p *dbgen.RecordFinancialTransactionParams) { p.Kind = "ADJUSTMENT" }},
		{"transferencia a tarjeta", invalidAccountRole, func(p *dbgen.RecordFinancialTransactionParams) { p.Kind, p.OtherAccountID = "TRANSFER", f.card }},
		{"pago desde tarjeta", invalidAccountRole, func(p *dbgen.RecordFinancialTransactionParams) {
			p.Kind, p.PrimaryAccountID, p.OtherAccountID = "CARD_PAYMENT", f.card, f.liability
		}},
		{"pago de otro pasivo", invalidAccountRole, func(p *dbgen.RecordFinancialTransactionParams) {
			p.Kind, p.OtherAccountID = "CARD_PAYMENT", f.liability
		}},
		{"ingreso a pasivo", invalidAccountRole, func(p *dbgen.RecordFinancialTransactionParams) { p.Kind, p.PrimaryAccountID = "INCOME", f.card }},
		{"misma cuenta", invalidAccountRole, func(p *dbgen.RecordFinancialTransactionParams) {
			p.Kind, p.OtherAccountID = "TRANSFER", p.PrimaryAccountID
		}},
		{"segunda cuenta obligatoria", invalidAccountRole, func(p *dbgen.RecordFinancialTransactionParams) { p.Kind = "TRANSFER" }},
		{"segunda cuenta prohibida", invalidAccountRole, func(p *dbgen.RecordFinancialTransactionParams) { p.OtherAccountID = f.card }},
		{"categoría en apertura", invalidCategory, func(p *dbgen.RecordFinancialTransactionParams) { p.CategoryPublicID = expense }},
		{"categoría en transferencia", invalidCategory, func(p *dbgen.RecordFinancialTransactionParams) {
			p.Kind, p.OtherAccountID, p.CategoryPublicID = "TRANSFER", f.destination, expense
		}},
		{"categoría en pago", invalidCategory, func(p *dbgen.RecordFinancialTransactionParams) {
			p.Kind, p.OtherAccountID, p.CategoryPublicID = "CARD_PAYMENT", f.card, expense
		}},
		{"categoría de otro tipo", invalidCategory, func(p *dbgen.RecordFinancialTransactionParams) { p.Kind, p.CategoryPublicID = "INCOME", expense }},
		{"categoría ajena", invalidCategory, func(p *dbgen.RecordFinancialTransactionParams) {
			p.Kind, p.CategoryPublicID = "INCOME", foreignCategory
		}},
		{"categoría archivada", invalidCategory, func(p *dbgen.RecordFinancialTransactionParams) { p.Kind, p.CategoryPublicID = "INCOME", archived }},
		{"origen ajeno", invalidAccount, func(p *dbgen.RecordFinancialTransactionParams) { p.PrimaryAccountID = other.params.PrimaryAccountID }},
		{"destino ajeno", invalidAccount, func(p *dbgen.RecordFinancialTransactionParams) {
			p.Kind, p.OtherAccountID = "TRANSFER", other.destination
		}},
		{"hogar", invalidActor, func(p *dbgen.RecordFinancialTransactionParams) { p.SpaceID = household }},
		{"actor ajeno", invalidActor, func(p *dbgen.RecordFinancialTransactionParams) { p.ActorUserID = other.params.ActorUserID }},
		{"cuenta archivada", inactiveAccount, func(p *dbgen.RecordFinancialTransactionParams) {
			mustExec(t, runtime, "UPDATE amuniva.financial_accounts SET status = 'ARCHIVED' WHERE id = $1", f.liability)
			p.PrimaryAccountID = f.liability
		}},
		{"descripción extensa", invalidDescription, func(p *dbgen.RecordFinancialTransactionParams) {
			p.Description = pgtype.Text{String: strings.Repeat("á", 501), Valid: true}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := f.params
			tc.change(&p)
			_, err := q.RecordFinancialTransaction(t.Context(), p)
			requireJournalState(t, err, tc.code)
			if p.Description.Valid && strings.Contains(err.Error(), p.Description.String) {
				t.Fatal("el error expuso la descripción")
			}
			assertJournalCounts(t, runtime, p.SpaceID, 0, 0)
			if got := scalar[int64](t, runtime, "SELECT count(*) FROM amuniva.financial_transactions WHERE space_id = $1", p.SpaceID); got != 0 {
				t.Fatalf("movimientos persistidos: %d", got)
			}
			assertJournalConsistency(t, q, p.SpaceID)
		})
	}
}

func TestReverseFinancialTransaction(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	q := dbgen.New(runtime)
	f, other := createMovementFixture(t, runtime), createMovementFixture(t, runtime)
	f.params.Kind, f.params.PrimaryAccountID = "EXPENSE", f.card
	f.params.CategoryPublicID = createMovementCategory(t, q, f.params.SpaceID, "EXPENSE", "Prueba")
	original, err := q.RecordFinancialTransaction(t.Context(), f.params)
	if err != nil {
		t.Fatal(err)
	}
	assertJournalBalance(t, q, f.params.SpaceID, f.cardLedger, 0, 10)
	if n, err := q.ArchiveTransactionCategory(t.Context(), dbgen.ArchiveTransactionCategoryParams{
		SpaceID: f.params.SpaceID, PublicID: f.params.CategoryPublicID,
	}); err != nil || n != 1 {
		t.Fatalf("archivo de categoría del original: %d (%v)", n, err)
	}
	_, err = q.GetFinancialTransactionByPublicID(t.Context(), dbgen.GetFinancialTransactionByPublicIDParams{
		SpaceID: other.params.SpaceID, PublicID: original.TransactionPublicID,
	})
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("lectura fuera de espacio: %v", err)
	}
	reverse := dbgen.ReverseFinancialTransactionParams{
		SpaceID: other.params.SpaceID, ActorUserID: other.params.ActorUserID,
		EffectiveDate: f.params.EffectiveDate, TransactionPublicID: original.TransactionPublicID,
	}
	_, err = q.ReverseFinancialTransaction(t.Context(), reverse)
	requireJournalState(t, err, invalidReversal)
	reverse.SpaceID = f.params.SpaceID
	_, err = q.ReverseFinancialTransaction(t.Context(), reverse)
	requireJournalState(t, err, invalidActor)
	reverse.ActorUserID = f.params.ActorUserID
	result, err := q.ReverseFinancialTransaction(t.Context(), reverse)
	if err != nil {
		t.Fatal(err)
	}
	old, err := q.GetFinancialTransactionByPublicID(t.Context(), dbgen.GetFinancialTransactionByPublicIDParams{
		SpaceID: reverse.SpaceID, PublicID: original.TransactionPublicID,
	})
	if err != nil || !old.CategoryID.Valid {
		t.Fatalf("original: %v", err)
	}
	oldID := scalar[int64](t, runtime,
		"SELECT id FROM amuniva.financial_transactions WHERE public_id = $1 AND space_id = $2",
		original.TransactionPublicID, reverse.SpaceID)
	got, err := q.GetFinancialTransactionByPublicID(t.Context(), dbgen.GetFinancialTransactionByPublicIDParams{
		SpaceID: reverse.SpaceID, PublicID: result.TransactionPublicID,
	})
	if err != nil || got.Kind != "REVERSAL" || got.CategoryID.Valid || got.ReversalOfTransactionID.Int64 != oldID ||
		got.PrimaryAccountID != old.PrimaryAccountID || got.AmountMinor != old.AmountMinor {
		t.Fatalf("movimiento de reversión incorrecto: %v (%v)", got, err)
	}
	entry, err := q.GetJournalEntryByPublicID(t.Context(), dbgen.GetJournalEntryByPublicIDParams{
		SpaceID: reverse.SpaceID, PublicID: result.JournalEntryPublicID,
	})
	if err != nil || entry.ID != got.JournalEntryID || entry.ReversalOfID.Int64 != old.JournalEntryID {
		t.Fatalf("asiento de reversión incorrecto: %v (%v)", entry, err)
	}
	_, err = q.ReverseFinancialTransaction(t.Context(), reverse)
	requireJournalState(t, err, invalidReversal)
	reverse.TransactionPublicID = result.TransactionPublicID
	_, err = q.ReverseFinancialTransaction(t.Context(), reverse)
	requireJournalState(t, err, invalidReversal)
	assertJournalCounts(t, runtime, reverse.SpaceID, 2, 4)
	assertJournalBalance(t, q, reverse.SpaceID, f.cardLedger, 10, 10)
	assertJournalBalance(t, q, reverse.SpaceID, f.expenseLedger, 10, 10)
	assertJournalConsistency(t, q, reverse.SpaceID)
}

func TestListFinancialTransactionsBySpacePagination(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	q := dbgen.New(runtime)
	f, other := createMovementFixture(t, runtime), createMovementFixture(t, runtime)

	// Fechas con empates para ejercitar el desempate por id interno sin exponerlo.
	dates := []time.Time{
		time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC),
	}
	inserted := make([]pgtype.UUID, len(dates))
	for i, date := range dates {
		p := f.params
		p.EffectiveDate = pgtype.Date{Time: date, Valid: true}
		result, err := q.RecordFinancialTransaction(t.Context(), p)
		if err != nil {
			t.Fatal(err)
		}
		inserted[i] = result.TransactionPublicID
	}
	// Movimientos de otro espacio que el historial no debe revelar.
	for i := 0; i < 3; i++ {
		p := other.params
		p.EffectiveDate = pgtype.Date{Time: dates[len(dates)-1], Valid: true}
		if _, err := q.RecordFinancialTransaction(t.Context(), p); err != nil {
			t.Fatal(err)
		}
	}

	// Orden esperado: effective_date DESC y, en empate, id DESC (inserción inversa).
	expected := []pgtype.UUID{
		inserted[6], inserted[5], inserted[4],
		inserted[3], inserted[2],
		inserted[1], inserted[0],
	}
	const pageSize int32 = 3
	params := dbgen.ListFinancialTransactionsBySpaceParams{SpaceID: f.params.SpaceID, PageSize: pageSize}
	var got []pgtype.UUID
	for page := 0; ; page++ {
		if page > len(expected)/int(pageSize)+1 {
			t.Fatal("la paginación no avanzó")
		}
		rows, err := q.ListFinancialTransactionsBySpace(t.Context(), params)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			got = append(got, row.PublicID)
		}
		if len(rows) < int(pageSize) {
			break
		}
		params.CursorPublicID = rows[len(rows)-1].PublicID
	}
	if len(got) != len(expected) {
		t.Fatalf("filas paginadas = %d, se esperaban %d", len(got), len(expected))
	}
	seen := make(map[pgtype.UUID]struct{}, len(got))
	for i := range expected {
		if got[i] != expected[i] {
			t.Fatalf("posición %d = %v, se esperaba %v (sin duplicados ni saltos)", i, got[i], expected[i])
		}
		if _, duplicate := seen[got[i]]; duplicate {
			t.Fatalf("movimiento duplicado en la página: %v", got[i])
		}
		seen[got[i]] = struct{}{}
	}

	// Un cursor del propio espacio devuelve solo movimientos anteriores; el más
	// antiguo no tiene predecesores.
	oldest, err := q.ListFinancialTransactionsBySpace(t.Context(), dbgen.ListFinancialTransactionsBySpaceParams{
		SpaceID: f.params.SpaceID, PageSize: pageSize, CursorPublicID: inserted[0],
	})
	if err != nil || len(oldest) != 0 {
		t.Fatalf("cursor del movimiento más antiguo devolvió %d filas (%v)", len(oldest), err)
	}
	// Un cursor de otro espacio no resuelve: cero filas, sin filtrar datos ajenos.
	crossSpace := otherFirstPublicID(t, q, other.params.SpaceID)
	empty, err := q.ListFinancialTransactionsBySpace(t.Context(), dbgen.ListFinancialTransactionsBySpaceParams{
		SpaceID: f.params.SpaceID, PageSize: pageSize, CursorPublicID: crossSpace,
	})
	if err != nil || len(empty) != 0 {
		t.Fatalf("cursor de otro espacio devolvió %d filas (%v)", len(empty), err)
	}
}

// otherFirstPublicID obtiene el public_id del primer movimiento de un espacio.
func otherFirstPublicID(t *testing.T, q *dbgen.Queries, space pgtype.UUID) pgtype.UUID {
	t.Helper()
	rows, err := q.ListFinancialTransactionsBySpace(t.Context(), dbgen.ListFinancialTransactionsBySpaceParams{
		SpaceID: space, PageSize: 1,
	})
	if err != nil || len(rows) != 1 {
		t.Fatalf("movimiento del otro espacio: %d (%v)", len(rows), err)
	}
	return rows[0].PublicID
}

func TestFinancialTransactionTableConstraints(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	q := dbgen.New(runtime)
	f := createMovementFixture(t, runtime)

	t.Run("categoría del tipo incorrecto", func(t *testing.T) {
		category := createMovementCategory(t, q, f.params.SpaceID, "INCOME", "Sueldo")
		tx := beginTestTx(t, owner)
		entry, err := dbgen.New(tx).PostJournalEntry(t.Context(), dbgen.PostJournalEntryParams{
			SpaceID: f.params.SpaceID, CurrencyCode: "USD", Kind: "EXPENSE",
			EffectiveDate: f.params.EffectiveDate, ActorUserID: f.params.ActorUserID,
			LedgerAccountIds: []int64{f.expenseLedger, f.bankLedger},
			DebitMinor:       []int64{10, 0}, CreditMinor: []int64{0, 10},
		})
		if err != nil {
			t.Fatal(err)
		}
		requireSQLState(t, tx, `
			INSERT INTO amuniva.financial_transactions
				(space_id, currency_code, journal_entry_id, kind, primary_account_id, category_id, amount_minor, effective_date)
			VALUES ($1, 'USD', $2, 'EXPENSE', $3,
				(SELECT id FROM amuniva.transaction_categories WHERE public_id = $4), 10, $5)`,
			fkViolation, f.params.SpaceID, entry.ID, f.params.PrimaryAccountID, category, f.params.EffectiveDate)
	})

	t.Run("segunda reversión visible del mismo movimiento", func(t *testing.T) {
		first, err := q.RecordFinancialTransaction(t.Context(), f.params)
		if err != nil {
			t.Fatal(err)
		}
		other, err := q.RecordFinancialTransaction(t.Context(), f.params)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := q.ReverseFinancialTransaction(t.Context(), dbgen.ReverseFinancialTransactionParams{
			SpaceID: f.params.SpaceID, TransactionPublicID: first.TransactionPublicID,
			ActorUserID: f.params.ActorUserID, EffectiveDate: f.params.EffectiveDate,
		}); err != nil {
			t.Fatal(err)
		}
		tx := beginTestTx(t, owner)
		// Revertir otro asiento deja libre el vínculo único de asiento del movimiento nuevo.
		entry, err := dbgen.New(tx).ReverseJournalEntry(t.Context(), dbgen.ReverseJournalEntryParams{
			SpaceID: f.params.SpaceID, PublicID: other.JournalEntryPublicID,
			ActorUserID: f.params.ActorUserID, EffectiveDate: f.params.EffectiveDate,
		})
		if err != nil {
			t.Fatal(err)
		}
		requireSQLState(t, tx, `
			INSERT INTO amuniva.financial_transactions
				(space_id, currency_code, journal_entry_id, kind, primary_account_id,
				reversal_of_transaction_id, amount_minor, effective_date)
			SELECT space_id, currency_code, $1, 'REVERSAL', primary_account_id, id, amount_minor, effective_date
			FROM amuniva.financial_transactions WHERE public_id = $2`,
			uniqueViolation, entry.ID, first.TransactionPublicID)
	})
}

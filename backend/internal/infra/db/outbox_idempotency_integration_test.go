//go:build integration

package db_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

var errIdempotencyConflict = errors.New("la clave ya identifica otra solicitud")

func recordIdempotentMovement(ctx context.Context, tx pgx.Tx, p dbgen.RecordFinancialTransactionParams,
	reserve dbgen.ReserveIdempotencyRecordParams,
) (pgtype.UUID, error) {
	q := dbgen.New(tx)
	id, err := q.ReserveIdempotencyRecord(ctx, reserve)
	if errors.Is(err, pgx.ErrNoRows) {
		prior, err := q.GetIdempotencyRecord(ctx, dbgen.GetIdempotencyRecordParams{
			ActorUserID: reserve.ActorUserID, Operation: reserve.Operation, IdempotencyKey: reserve.IdempotencyKey,
		})
		if err != nil {
			return pgtype.UUID{}, err
		}
		if !bytes.Equal(prior.RequestHash, reserve.RequestHash) {
			return pgtype.UUID{}, errIdempotencyConflict
		}
		if prior.ResourceType.String != "financial_transaction" || !prior.ResourcePublicID.Valid || prior.ResponseCode.Int16 != 201 {
			return pgtype.UUID{}, errors.New("referencia de idempotencia incompleta")
		}
		return prior.ResourcePublicID, nil
	}
	if err != nil {
		return pgtype.UUID{}, err
	}

	movement, err := q.RecordFinancialTransaction(ctx, p)
	if err != nil {
		return pgtype.UUID{}, err
	}
	payload, err := json.Marshal(map[string]pgtype.UUID{
		"transaction_id": movement.TransactionPublicID, "space_id": p.SpaceID,
	})
	if err != nil {
		return pgtype.UUID{}, err
	}
	if err := q.InsertOutboxEvent(ctx, dbgen.InsertOutboxEventParams{
		EventType: "financial_transaction.recorded", AggregateType: "financial_transaction",
		AggregatePublicID: movement.TransactionPublicID, Payload: payload,
	}); err != nil {
		return pgtype.UUID{}, err
	}
	rows, err := q.CompleteIdempotencyRecord(ctx, dbgen.CompleteIdempotencyRecordParams{
		ID: id, ActorUserID: reserve.ActorUserID, ResourcePublicID: movement.TransactionPublicID,
		ResourceType: pgtype.Text{String: "financial_transaction", Valid: true},
		ResponseCode: pgtype.Int2{Int16: 201, Valid: true},
	})
	if err != nil {
		return pgtype.UUID{}, err
	}
	if rows != 1 {
		return pgtype.UUID{}, fmt.Errorf("se completaron %d reservas", rows)
	}
	return movement.TransactionPublicID, nil
}

func beginTestTx(t *testing.T, conn *pgx.Conn) pgx.Tx {
	t.Helper()
	tx, err := conn.BeginTx(t.Context(), pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	return tx
}

func TestIdempotentFinancialTransaction(t *testing.T) {
	for _, tc := range []struct {
		name               string
		rollback, conflict bool
	}{
		{"FIN-008 mismo hash", false, false},
		{"FIN-009 hash distinto", false, true},
		{"rollback y reintento", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			firstConn := connect(t, "DB_TEST_RUNTIME_URL")
			secondConn := connect(t, "DB_TEST_RUNTIME_URL")
			owner := connect(t, "DB_TEST_MIGRATE_URL")
			f := createMovementFixture(t, firstConn)
			t.Cleanup(func() {
				if _, err := owner.Exec(context.Background(), `DELETE FROM amuniva.outbox_events
					WHERE payload->>'space_id' = $1::uuid::text`, f.params.SpaceID); err != nil {
					t.Error(err)
				}
			})
			firstPID := scalar[int32](t, firstConn, "SELECT pg_backend_pid()")
			secondPID := scalar[int32](t, secondConn, "SELECT pg_backend_pid()")
			first, second := beginTestTx(t, firstConn), beginTestTx(t, secondConn)
			firstHash, otherHash := sha256.Sum256([]byte("10")), sha256.Sum256([]byte("11"))
			reserve := dbgen.ReserveIdempotencyRecordParams{
				ActorUserID: f.params.ActorUserID, Operation: "record_movement", IdempotencyKey: "prueba",
				RequestHash: firstHash[:],
			}
			initial, err := recordIdempotentMovement(t.Context(), first, f.params, reserve)
			if err != nil {
				t.Fatal(err)
			}
			if tc.conflict {
				reserve.RequestHash = otherHash[:]
				f.params.AmountMinor++
			}
			type attempt struct {
				id  pgtype.UUID
				err error
			}
			done := make(chan attempt, 1)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			go func() {
				defer close(done)
				id, err := recordIdempotentMovement(ctx, second, f.params, reserve)
				done <- attempt{id, err}
			}()
			t.Cleanup(func() {
				cancel()
				// Espera la salida de la goroutine antes de devolver su conexión.
				<-done
			})
			waitCtx, stopWaiting := context.WithTimeout(ctx, 1500*time.Millisecond)
			defer stopWaiting()
			for {
				var blocked bool
				err := first.QueryRow(waitCtx, "SELECT $1::int = ANY(pg_blocking_pids($2::int))",
					firstPID, secondPID).Scan(&blocked)
				if err != nil {
					t.Fatalf("la segunda reserva debía esperar por la primera: %v", err)
				}
				if blocked {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}

			if tc.rollback {
				err = first.Rollback(t.Context())
			} else {
				err = first.Commit(t.Context())
			}
			if err != nil {
				t.Fatal(err)
			}
			got := <-done
			switch {
			case tc.conflict:
				if !errors.Is(got.err, errIdempotencyConflict) {
					t.Fatalf("conflicto esperado: %v", got.err)
				}
				if err := second.Rollback(t.Context()); err != nil {
					t.Fatal(err)
				}
			default:
				if got.err != nil || !got.id.Valid || (got.id == initial) == tc.rollback {
					t.Fatalf("referencia inesperada (%v)", got.err)
				}
				if err := second.Commit(t.Context()); err != nil {
					t.Fatal(err)
				}
			}

			assertJournalCounts(t, firstConn, f.params.SpaceID, 1, 2)
			if count := scalar[int64](t, firstConn, "SELECT count(*) FROM amuniva.financial_transactions WHERE space_id = $1", f.params.SpaceID); count != 1 {
				t.Fatalf("movimientos: %d", count)
			}
			if tc.rollback {
				initial = got.id
			}
			stored := scalar[bool](t, owner, `
				SELECT count(*) = 1 AND coalesce(bool_and(aggregate_public_id = $1
					AND payload = jsonb_build_object('transaction_id', $1::uuid, 'space_id', $2::uuid)), false)
				FROM amuniva.outbox_events WHERE payload->>'space_id' = $2::uuid::text`,
				initial, f.params.SpaceID)
			if !stored {
				t.Fatal("se esperaba un único evento con los IDs de la operación")
			}
		})
	}
}

func claimOutbox(t *testing.T, q *dbgen.Queries, n int32) []dbgen.ClaimOutboxEventsRow {
	t.Helper()
	rows, err := q.ClaimOutboxEvents(t.Context(), n)
	if err != nil || len(rows) != int(n) {
		t.Fatalf("claim: %d filas, se esperaban %d (%v)", len(rows), n, err)
	}
	return rows
}

func TestOutboxClaimsRetriesAndRetention(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	workerA, workerB := connect(t, "DB_TEST_WORKER_URL"), connect(t, "DB_TEST_WORKER_URL")
	q := dbgen.New(runtime)
	aggregate := scalar[pgtype.UUID](t, runtime, "SELECT uuidv7()")
	t.Cleanup(func() {
		if _, err := owner.Exec(context.Background(), "DELETE FROM amuniva.outbox_events WHERE aggregate_public_id = $1", aggregate); err != nil {
			t.Error(err)
		}
	})
	event := dbgen.InsertOutboxEventParams{
		EventType: "prueba.creada", AggregateType: "prueba", AggregatePublicID: aggregate, Payload: []byte("{}"),
	}
	for _, payload := range []string{
		`[]`, `{"description":"texto"}`, `{"resource_id":{"id":"texto"}}`, `{"resource_id":123}`,
		`{"resource_id":["01900000-1234-7000-8000-123456781234"]}`, `{"resource_id":null}`,
		`{"description":"01900000-1234-7000-8000-123456781234"}`,
	} {
		invalid := event
		invalid.Payload = []byte(payload)
		requireJournalState(t, q.InsertOutboxEvent(t.Context(), invalid), "23514")
	}
	// Give these fixtures priority over events from packages exercising real
	// registration concurrently against the same integration database.
	for id := int64(-4); id < 0; id++ {
		mustExec(t, owner, `INSERT INTO amuniva.outbox_events
			(id, event_type, aggregate_type, aggregate_public_id, payload)
			OVERRIDING SYSTEM VALUE VALUES ($1, $2, $3, $4, $5)`,
			id, event.EventType, event.AggregateType, event.AggregatePublicID, event.Payload)
	}
	txA, txB := beginTestTx(t, workerA), beginTestTx(t, workerB)
	batchA := claimOutbox(t, dbgen.New(txA), 2)
	// A retiene sus locks; B debe reclamar otras filas sin esperar el commit de A.
	batchB := claimOutbox(t, dbgen.New(txB), 2)
	for _, row := range append(batchA, batchB...) {
		if row.AggregatePublicID != aggregate || !row.ClaimToken.Valid {
			t.Fatal("claim de agregado o token inesperado")
		}
	}
	if batchA[1].ID >= batchB[0].ID {
		t.Fatal("los dos lotes deben ser disjuntos y seguir el orden de ID")
	}
	for _, tx := range []pgx.Tx{txA, txB} {
		if err := tx.Commit(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	worker := dbgen.New(workerA)
	ack := func(row dbgen.ClaimOutboxEventsRow, token pgtype.UUID, want bool) {
		t.Helper()
		got, err := worker.AckOutboxEvent(t.Context(), dbgen.AckOutboxEventParams{ID: row.ID, ClaimToken: token})
		if err != nil || got != want {
			t.Fatalf("ack = %v, se esperaba %v (%v)", got, want, err)
		}
	}
	retry := func(row dbgen.ClaimOutboxEventsRow, token pgtype.UUID, want bool) {
		t.Helper()
		got, err := worker.RetryOutboxEvent(t.Context(), dbgen.RetryOutboxEventParams{
			ID: row.ID, ClaimToken: token, LastError: strings.Repeat("x", 501),
		})
		if err != nil || got != want {
			t.Fatalf("retry = %v, se esperaba %v (%v)", got, want, err)
		}
	}
	target := batchA[0]
	ack(target, batchB[0].ClaimToken, false)
	retry(target, batchB[0].ClaimToken, false)
	for _, row := range []dbgen.ClaimOutboxEventsRow{batchA[1], batchB[0], batchB[1]} {
		ack(row, row.ClaimToken, true)
	}
	mustExec(t, owner, "UPDATE amuniva.outbox_events SET claimed_until = now() - interval '1 second' WHERE id = $1", target.ID)
	ack(target, target.ClaimToken, false)
	retry(target, target.ClaimToken, false)
	reclaimed := claimOutbox(t, worker, 1)[0]
	if reclaimed.ID != target.ID || reclaimed.ClaimToken == target.ClaimToken {
		t.Fatal("el reclamo vencido debía emitir un token nuevo")
	}
	ack(reclaimed, target.ClaimToken, false)
	retry(reclaimed, target.ClaimToken, false)

	for i := range 10 {
		if reclaimed.Attempts != int32(i) {
			t.Fatalf("intentos: %d, esperado %d", reclaimed.Attempts, i)
		}
		retry(reclaimed, reclaimed.ClaimToken, true)
		retry(reclaimed, reclaimed.ClaimToken, false)
		if !scalar[bool](t, owner, `SELECT available_at - (interval '1 minute' * least(1 << $2::integer, 60))
			BETWEEN now() - interval '5 seconds' AND now() AND char_length(last_error) = 500
			AND claim_token IS NULL AND claimed_until IS NULL
			FROM amuniva.outbox_events WHERE id = $1`, target.ID, i) {
			t.Fatal("backoff, longitud del error o limpieza del reclamo incorrectos")
		}
		if i < 9 {
			mustExec(t, owner, "UPDATE amuniva.outbox_events SET available_at = now() WHERE id = $1", target.ID)
			reclaimed = claimOutbox(t, worker, 1)[0]
		}
	}
	if !scalar[bool](t, owner, "SELECT attempts = 10 AND dead_at IS NOT NULL FROM amuniva.outbox_events WHERE id = $1", target.ID) {
		t.Fatal("décimo fallo no quedó marcado")
	}
	mustExec(t, owner, "UPDATE amuniva.outbox_events SET available_at = now() WHERE id = $1", target.ID)
	check := beginTestTx(t, workerB)
	claimed, err := dbgen.New(check).ClaimOutboxEvents(t.Context(), 1)
	if err != nil || slices.ContainsFunc(claimed, func(row dbgen.ClaimOutboxEventsRow) bool { return row.ID == target.ID }) {
		t.Fatalf("el evento muerto no debe reclamarse: %v", err)
	}
	if err := check.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Un evento antiguo sin procesar debe sobrevivir la purga.
	pending := scalar[int64](t, owner, `
		INSERT INTO amuniva.outbox_events (event_type, aggregate_type, aggregate_public_id, payload, created_at)
		VALUES ('prueba.creada', 'prueba', $1, '{}', now() - interval '31 days') RETURNING id`, aggregate)
	mustExec(t, owner, "UPDATE amuniva.outbox_events SET processed_at = now() - interval '31 days' WHERE id = $1", batchA[1].ID)
	if count, err := worker.PurgeProcessedOutboxEvents(t.Context(), 10); err != nil || count != 1 {
		t.Fatalf("purga de procesados: %d (%v)", count, err)
	}
	if count := scalar[int64](t, owner, "SELECT count(*) FROM amuniva.outbox_events WHERE aggregate_public_id = $1", aggregate); count != 4 {
		t.Fatalf("retención inesperada: %d eventos", count)
	}
	// Future notices must not appear stuck even if their purchase was made long ago.
	mustExec(t, owner, `INSERT INTO amuniva.outbox_events(event_type,aggregate_type,aggregate_public_id,payload,created_at,available_at)
 VALUES ('plus.week','plus_order',uuidv7(),'{}',now()-interval '2 years',now()+interval '1 month')`)
	stats, err := worker.OutboxStats(t.Context())
	if err == nil && stats.OldestPendingAgeSeconds >= 365*24*60*60 {
		t.Fatal("future reminder counted as lag")
	}
	if err != nil || stats.PendingCount < 1 || stats.DeadCount < 1 || stats.OldestPendingAgeSeconds < 31*24*60*60 {
		t.Fatalf("outbox lag inesperado: %+v (%T)", stats, err)
	}
	if !scalar[bool](t, owner, "SELECT EXISTS (SELECT 1 FROM amuniva.outbox_events WHERE id = $1 AND processed_at IS NULL)", pending) {
		t.Fatal("la purga eliminó un evento sin procesar")
	}
}

func TestIdempotencyExpiryAndPurge(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	worker := dbgen.New(connect(t, "DB_TEST_WORKER_URL"))
	q := dbgen.New(runtime)
	user := createTestUser(t, q)
	key := dbgen.ReserveIdempotencyRecordParams{
		ActorUserID: user.ID, Operation: "prueba", IdempotencyKey: "vencida", RequestHash: make([]byte, 32),
	}
	mustExec(t, owner, `INSERT INTO amuniva.idempotency_records (actor_user_id, operation, idempotency_key, request_hash, expires_at,
		resource_type, resource_public_id, response_code)
		VALUES ($1, $2, $3, $4, now() - interval '1 second', 'prueba', uuidv7(), 201)`,
		key.ActorUserID, key.Operation, key.IdempotencyKey, key.RequestHash)
	if _, err := q.ReserveIdempotencyRecord(t.Context(), key); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("la clave vencida sigue ocupada: %v", err)
	}
	controlID := scalar[int64](t, owner, `INSERT INTO amuniva.idempotency_records
		(actor_user_id, operation, idempotency_key, request_hash, resource_type, resource_public_id, response_code)
		VALUES ($1, $2, 'vigente', $3, 'prueba', uuidv7(), 201) RETURNING id`,
		key.ActorUserID, key.Operation, key.RequestHash)
	if n, err := worker.PurgeIdempotencyRecords(t.Context(), 2); err != nil || n != 1 {
		t.Fatalf("purga de idempotencia: %d (%v)", n, err)
	}
	if !scalar[bool](t, owner, "SELECT EXISTS (SELECT 1 FROM amuniva.idempotency_records WHERE id = $1)", controlID) {
		t.Fatal("la purga eliminó una clave vigente")
	}
	tx := beginTestTx(t, runtime)
	if _, err := dbgen.New(tx).ReserveIdempotencyRecord(t.Context(), key); err != nil {
		t.Fatalf("reutilización tras purga: %v", err)
	}
}

func TestIdempotencyResultCanOnlyBeCompletedOnce(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	user := createTestUser(t, dbgen.New(runtime))
	resourceID := scalar[pgtype.UUID](t, runtime, "SELECT uuidv7()")

	tx := beginTestTx(t, runtime)
	q := dbgen.New(tx)
	id, err := q.ReserveIdempotencyRecord(t.Context(), dbgen.ReserveIdempotencyRecordParams{
		ActorUserID: user.ID, Operation: "prueba", IdempotencyKey: "completar", RequestHash: make([]byte, 32),
	})
	if err != nil {
		t.Fatal(err)
	}
	savepoint, err := tx.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	requireSQLState(t, savepoint, "UPDATE amuniva.idempotency_records SET response_code = 201 WHERE id = $1", "AM003", id)
	if err := savepoint.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}

	if n, err := q.CompleteIdempotencyRecord(t.Context(), dbgen.CompleteIdempotencyRecordParams{
		ID: id, ActorUserID: user.ID, ResourcePublicID: resourceID, ResourceType: pgtype.Text{String: "prueba", Valid: true},
		ResponseCode: pgtype.Int2{Int16: 201, Valid: true},
	}); err != nil || n != 1 {
		t.Fatalf("se debía completar la reserva: %d (%v)", n, err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}

	for _, conn := range []*pgx.Conn{runtime, owner} {
		requireSQLState(t, conn, "UPDATE amuniva.idempotency_records SET resource_public_id = uuidv7() WHERE id = $1", "AM003", id)
		requireSQLState(t, conn, `UPDATE amuniva.idempotency_records
			SET resource_type = NULL, resource_public_id = NULL, response_code = NULL WHERE id = $1`, "AM003", id)
	}
	if !scalar[bool](t, runtime, `SELECT resource_type = 'prueba' AND resource_public_id = $2 AND response_code = 201
		FROM amuniva.idempotency_records WHERE id = $1`, id, resourceID) {
		t.Fatal("la referencia completada cambió")
	}
}

// A fixed snapshot allows other packages to exercise the outbox concurrently.
// Synthetic ages predate all ordinary fixtures so each oldest-age check is exact.
func TestOutboxHealthByDeliveryState(t *testing.T) {
	ctx := t.Context()
	tx, err := connect(t, "DB_TEST_MIGRATE_URL").BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	type stats struct{ pending, age, dead, mail, mailAge, failed int64 }
	read := func() stats {
		t.Helper()
		var r stats
		err := tx.QueryRow(ctx, `SELECT pending_count,oldest_pending_age_seconds,dead_count,pending,age_seconds,failed
 FROM amuniva.outbox_stats() CROSS JOIN amuniva.console_health()`).Scan(&r.pending, &r.age, &r.dead, &r.mail, &r.mailAge, &r.failed)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	baseline := read()
	check := func(label string, want stats) {
		t.Helper()
		got := read()
		got.pending -= baseline.pending
		got.dead -= baseline.dead
		got.mail -= baseline.mail
		got.failed -= baseline.failed
		// now() is fixed at transaction start, while the views use statement_timestamp().
		var elapsed int64
		if err := tx.QueryRow(ctx, "SELECT ceil(extract(epoch FROM statement_timestamp()-now()))::bigint").Scan(&elapsed); err != nil {
			t.Fatal(err)
		}
		if got.age >= want.age && got.age <= want.age+elapsed {
			got.age = want.age
		}
		if got.mailAge >= want.mailAge && got.mailAge <= want.mailAge+elapsed {
			got.mailAge = want.mailAge
		}
		if got != want {
			t.Fatalf("%s: got %+v want %+v", label, got, want)
		}
	}
	const age int64 = 100 * 365 * 86400
	add := func(kind string, created, available int64, attempts int) int64 {
		t.Helper()
		var id int64
		err := tx.QueryRow(ctx, `INSERT INTO amuniva.outbox_events(event_type,aggregate_type,aggregate_public_id,payload,created_at,available_at,attempts,plus_scheduled_at)
 VALUES($1,'fixture',uuidv7(),'{}',now()-$2::bigint*interval '1 second',now()-$3::bigint*interval '1 second',$4,
 CASE WHEN $1='plus.day' THEN now()-$3::bigint*interval '1 second' END) RETURNING id`, kind, created, available, attempts).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	exec := func(q string, id int64) {
		t.Helper()
		if _, err := tx.Exec(ctx, q, id); err != nil {
			t.Fatal(err)
		}
	}
	for _, kind := range []string{"plus.week", "plus.day", "plus.expiry"} {
		add(kind, age*4, -3600, 0)
	}
	check("future notices", stats{age: baseline.age, mailAge: baseline.mailAge})
	add("identity.welcome", age, -3600, 1)
	check("ordinary mail in backoff", stats{pending: 1, age: age, mail: 1, mailAge: age})
	for i, kind := range []string{"plus.receipt", "plus.week", "plus.day", "plus.expiry"} {
		n := int64(i + 2)
		add(kind, age*4, age+n*3600, 0)
		check(kind, stats{pending: n, age: age + n*3600, mail: n, mailAge: age + n*3600})
	}
	notice := add("plus.day", age*4, age+6*3600, 0)
	exec(`UPDATE amuniva.outbox_events SET attempts=1,available_at=now()+interval '1 hour' WHERE id=$1`, notice)
	check("notice in backoff", stats{pending: 6, age: age + 6*3600, mail: 6, mailAge: age + 6*3600})
	verify := add("plus.verify", age+7*3600, -3600, 1)
	check("verification in backoff", stats{pending: 7, age: age + 7*3600, mail: 6, mailAge: age + 6*3600})
	exec(`UPDATE amuniva.outbox_events SET attempts=9 WHERE id=$1`, verify)
	check("final regular attempt outstanding", stats{pending: 7, age: age + 7*3600, mail: 6, mailAge: age + 6*3600})
	for _, id := range []int64{verify, notice} {
		exec(`UPDATE amuniva.outbox_events SET attempts=10,dead_at=now() WHERE id=$1`, id)
	}
	check("hourly recovery", stats{pending: 5, age: age + 5*3600, dead: 2, mail: 5, mailAge: age + 5*3600, failed: 1})
}

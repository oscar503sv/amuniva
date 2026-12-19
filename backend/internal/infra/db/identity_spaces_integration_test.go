//go:build integration

package db_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

const (
	uniqueViolation    = "23505"
	checkViolation     = "23514"
	fkViolation        = "23503"
	finalizedTimestamp = "AM003"
)

func testHash() []byte {
	hash := make([]byte, 32)
	if _, err := rand.Read(hash); err != nil {
		panic(err)
	}
	return hash
}

func createTestUser(t *testing.T, q *dbgen.Queries) dbgen.CreateUserRow {
	t.Helper()
	user, err := q.CreateUser(t.Context(), hex.EncodeToString(testHash()[:16])+"@example.test")
	if err != nil {
		t.Fatal(err)
	}
	return user
}

func createPersonalTestSpace(t *testing.T, q *dbgen.Queries, owner pgtype.UUID) pgtype.UUID {
	t.Helper()
	space, err := q.CreatePersonalSpace(t.Context(), dbgen.CreatePersonalSpaceParams{
		CurrencyCode: "USD", Name: "Personal", PersonalOwnerUserID: owner,
	})
	if err != nil {
		t.Fatal(err)
	}
	return space.ID
}

func createTestHousehold(t *testing.T, conn *pgx.Conn, creator pgtype.UUID) pgtype.UUID {
	t.Helper()
	id := scalar[pgtype.UUID](t, conn, `
		INSERT INTO amuniva.spaces (kind, currency_code, name) VALUES ('HOUSEHOLD', 'USD', 'Hogar')
		RETURNING id`)
	mustExec(t, conn, "INSERT INTO amuniva.households (space_id, created_by_user_id) VALUES ($1, $2)", id, creator)
	return id
}

func mustExec(t *testing.T, conn sqlExecutor, sql string, args ...any) {
	t.Helper()
	if _, err := conn.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func addTestMembership(t *testing.T, q *dbgen.Queries, space, user pgtype.UUID, kind, role string) dbgen.CreateMembershipRow {
	t.Helper()
	membership, err := q.CreateMembership(t.Context(), dbgen.CreateMembershipParams{
		SpaceID: space, SpaceKind: kind, UserID: user, Role: role,
	})
	if err != nil {
		t.Fatal(err)
	}
	return membership
}

func runConcurrent(t *testing.T, attempt func(context.Context, *dbgen.Queries) error) []error {
	t.Helper()
	ctx := t.Context()
	first := connect(t, "DB_TEST_RUNTIME_URL")
	second := connect(t, "DB_TEST_RUNTIME_URL")
	// Los límites de esta conexión de prueba deben superar la espera de 5 s.
	mustExec(t, second, "SET lock_timeout = '10s'; SET statement_timeout = '12s'")

	tx, err := first.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Mantén el lock de la primera escritura hasta que PostgreSQL confirme
	// que la segunda conexión está esperando por ella.
	firstErr := attempt(ctx, dbgen.New(tx))
	if firstErr != nil {
		t.Fatalf("la primera escritura falló: %v", firstErr)
	}
	secondPID := second.PgConn().PID()
	result := make(chan error, 1)
	secondCtx, cancelSecond := context.WithTimeout(ctx, 12*time.Second)
	done := make(chan struct{})
	defer func() {
		cancelSecond()
		<-done
	}()
	go func() {
		defer close(done)
		result <- attempt(secondCtx, dbgen.New(second))
	}()

	wait, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()

	for {
		var blocked bool
		err := tx.QueryRow(wait, "SELECT pg_backend_pid() = ANY(pg_blocking_pids($1))", secondPID).Scan(&blocked)
		if err != nil {
			t.Fatalf("comprobando el lock de la segunda conexión: %v", err)
		}
		if blocked {
			break
		}
		select {
		case err := <-result:
			t.Fatalf("la segunda escritura terminó sin esperar el lock: %v", err)
		case <-wait.Done():
			t.Fatal("la segunda escritura no esperó el lock")
		case <-tick.C:
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	return []error{firstErr, <-result}
}

func requireOneSuccess(t *testing.T, results []error, expectedRejection func(error) bool) {
	t.Helper()
	successes := 0
	for _, err := range results {
		switch {
		case err == nil:
			successes++
		case !expectedRejection(err):
			t.Errorf("resultado concurrente imprevisto: %v", err)
		}
	}
	if successes != 1 {
		t.Fatalf("se esperaba un solo éxito, se obtuvieron %d", successes)
	}
}

func TestOnePersonalSpacePerUser(t *testing.T) {
	conn := connect(t, "DB_TEST_RUNTIME_URL")
	user := createTestUser(t, dbgen.New(conn))
	results := runConcurrent(t, func(ctx context.Context, q *dbgen.Queries) error {
		_, err := q.CreatePersonalSpace(ctx, dbgen.CreatePersonalSpaceParams{
			CurrencyCode: "USD", Name: "Personal", PersonalOwnerUserID: user.ID,
		})
		return err
	})
	requireOneSuccess(t, results, func(err error) bool { return sqlState(err) == uniqueViolation })
	if got := scalar[int64](t, conn, "SELECT count(*) FROM amuniva.spaces WHERE personal_owner_user_id = $1", user.ID); got != 1 {
		t.Fatalf("espacios personales persistidos: %d", got)
	}
}

func TestHouseholdAndMembershipDiscriminators(t *testing.T) {
	conn := connect(t, "DB_TEST_RUNTIME_URL")
	q := dbgen.New(conn)
	owner := createTestUser(t, q)
	other := createTestUser(t, q)
	personal := createPersonalTestSpace(t, q, owner.ID)
	household := createTestHousehold(t, conn, owner.ID)

	requireSQLState(t, conn,
		"INSERT INTO amuniva.households (space_id, created_by_user_id) VALUES ($1, $2)",
		fkViolation, personal, owner.ID)
	const membership = "INSERT INTO amuniva.space_memberships (space_id, space_kind, user_id, role) VALUES ($1, $2, $3, $4)"
	requireSQLState(t, conn, membership, checkViolation, personal, "PERSONAL", owner.ID, "MEMBER")
	requireSQLState(t, conn, membership, checkViolation, household, "HOUSEHOLD", owner.ID, "OWNER")
	requireSQLState(t, conn, membership, fkViolation, personal, "HOUSEHOLD", other.ID, "ADMIN")
	requireSQLState(t, conn, membership, fkViolation, personal, "PERSONAL", other.ID, "OWNER")
	addTestMembership(t, q, personal, owner.ID, "PERSONAL", "OWNER")
	addTestMembership(t, q, household, owner.ID, "HOUSEHOLD", "ADMIN")
}

func TestListSpacesDoesNotInferPersonalAccessFromSharedHousehold(t *testing.T) {
	conn := connect(t, "DB_TEST_RUNTIME_URL")
	q := dbgen.New(conn)
	a := createTestUser(t, q)
	b := createTestUser(t, q)
	personalA := createPersonalTestSpace(t, q, a.ID)
	personalB := createPersonalTestSpace(t, q, b.ID)
	household := createTestHousehold(t, conn, a.ID)
	addTestMembership(t, q, personalA, a.ID, "PERSONAL", "OWNER")
	addTestMembership(t, q, personalB, b.ID, "PERSONAL", "OWNER")
	addTestMembership(t, q, household, a.ID, "HOUSEHOLD", "ADMIN")
	membershipB := addTestMembership(t, q, household, b.ID, "HOUSEHOLD", "MEMBER")

	assertSpaces := func(user pgtype.UUID, ids ...pgtype.UUID) {
		t.Helper()
		spaces, err := q.ListSpacesForUser(t.Context(), user)
		if err != nil {
			t.Fatal(err)
		}
		want := make(map[pgtype.UUID]bool, len(ids))
		for _, id := range ids {
			want[id] = true
		}
		for _, space := range spaces {
			if !want[space.ID] {
				t.Errorf("espacio sin membresía activa: %v", space.ID)
			}
			delete(want, space.ID)
		}
		if len(want) != 0 {
			t.Errorf("faltan %d espacios con membresía activa", len(want))
		}
	}

	assertSpaces(a.ID, personalA, household)
	assertSpaces(b.ID, personalB, household)
	mustExec(t, conn, "UPDATE amuniva.space_memberships SET status = 'LEFT', left_at = now() WHERE id = $1", membershipB.ID)
	assertSpaces(a.ID, personalA, household)
	assertSpaces(b.ID, personalB)
	mustExec(t, conn, "UPDATE amuniva.space_memberships SET status = 'ACTIVE', left_at = NULL WHERE id = $1", membershipB.ID)
	assertSpaces(b.ID, personalB, household)
}

func TestConsumeUserTokenOnce(t *testing.T) {
	conn := connect(t, "DB_TEST_RUNTIME_URL")
	q := dbgen.New(conn)
	user := createTestUser(t, q)
	hash := testHash()
	const purpose = "EMAIL_VERIFY"
	token, err := q.CreateUserToken(t.Context(), dbgen.CreateUserTokenParams{
		UserID: user.ID, Purpose: purpose, TokenHash: hash,
		ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = q.ConsumeUserToken(t.Context(), dbgen.ConsumeUserTokenParams{TokenHash: hash, Purpose: "PASSWORD_RESET"})
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("un propósito distinto no debe consumir el token: %v", err)
	}

	params := dbgen.ConsumeUserTokenParams{TokenHash: hash, Purpose: purpose}
	results := runConcurrent(t, func(ctx context.Context, q *dbgen.Queries) error {
		consumed, err := q.ConsumeUserToken(ctx, params)
		if err == nil && (consumed.ID != token.ID || consumed.UserID != user.ID || !consumed.ConsumedAt.Valid) {
			return errors.New("el consumo devolvió datos inesperados")
		}
		return err
	})
	requireOneSuccess(t, results, func(err error) bool { return errors.Is(err, pgx.ErrNoRows) })
	requireRollbackSQLState(t, conn, "UPDATE amuniva.user_tokens SET consumed_at = NULL WHERE id = $1",
		finalizedTimestamp, token.ID)
	requireRollbackSQLState(t, conn, "UPDATE amuniva.user_tokens SET consumed_at = consumed_at + interval '1 second' WHERE id = $1",
		finalizedTimestamp, token.ID)
	_, err = q.ConsumeUserToken(t.Context(), params)
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("un token consumido no debe devolver una fila: %v", err)
	}

	expiredHash := testHash()
	mustExec(t, conn, `
		INSERT INTO amuniva.user_tokens (user_id, purpose, token_hash, created_at, expires_at)
		VALUES ($1, $2, $3, now() - interval '2 hours', now() - interval '1 hour')`, user.ID, purpose, expiredHash)
	_, err = q.ConsumeUserToken(t.Context(), dbgen.ConsumeUserTokenParams{TokenHash: expiredHash, Purpose: purpose})
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("un token expirado no debe devolver una fila: %v", err)
	}
}

func TestSessionLookupAndRevocationAreScoped(t *testing.T) {
	conn := connect(t, "DB_TEST_RUNTIME_URL")
	q := dbgen.New(conn)
	user := createTestUser(t, q)
	other := createTestUser(t, q)
	now := time.Now()
	args := dbgen.CreateSessionParams{
		UserID: user.ID, TokenHash: testHash(), Kind: "USER",
		IdleExpiresAt:     pgtype.Timestamptz{Time: now.Add(time.Hour), Valid: true},
		AbsoluteExpiresAt: pgtype.Timestamptz{Time: now.Add(2 * time.Hour), Valid: true},
	}
	session, err := q.CreateSession(t.Context(), args)
	if err != nil {
		t.Fatal(err)
	}
	lookup := dbgen.GetActiveSessionByTokenHashParams{TokenHash: args.TokenHash, Kind: args.Kind}
	active, err := q.GetActiveSessionByTokenHash(t.Context(), lookup)
	if err != nil || active.ID != session.ID {
		t.Fatalf("sesión activa no encontrada: %v", err)
	}
	_, err = q.GetActiveSessionByTokenHash(t.Context(), dbgen.GetActiveSessionByTokenHashParams{
		TokenHash: args.TokenHash, Kind: "CONSOLE",
	})
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("una sesión USER no debe servir para CONSOLE: %v", err)
	}
	revoke := dbgen.RevokeSessionParams{ID: session.ID, UserID: other.ID, Kind: args.Kind}
	if n, err := q.RevokeSession(t.Context(), revoke); err != nil || n != 0 {
		t.Fatalf("revocación por otro usuario afectó %d filas (%v)", n, err)
	}
	revoke.UserID = user.ID
	if n, err := q.RevokeSession(t.Context(), revoke); err != nil || n != 1 {
		t.Fatalf("revocación del usuario afectó %d filas (%v)", n, err)
	}
	requireRollbackSQLState(t, conn, "UPDATE amuniva.user_sessions SET revoked_at = NULL WHERE id = $1",
		finalizedTimestamp, session.ID)
	requireRollbackSQLState(t, conn, "UPDATE amuniva.user_sessions SET revoked_at = revoked_at + interval '1 second' WHERE id = $1",
		finalizedTimestamp, session.ID)
	if n, err := q.RevokeSession(t.Context(), revoke); err != nil || n != 0 {
		t.Fatalf("la segunda revocación afectó %d filas (%v)", n, err)
	}
	if _, err := q.GetActiveSessionByTokenHash(t.Context(), lookup); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("una sesión revocada no debe devolver una fila: %v", err)
	}

	args.TokenHash = testHash()
	args.IdleExpiresAt.Time = now.Add(-time.Minute)
	if _, err := q.CreateSession(t.Context(), args); err != nil {
		t.Fatal(err)
	}
	lookup.TokenHash = args.TokenHash
	if _, err := q.GetActiveSessionByTokenHash(t.Context(), lookup); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("una sesión con inactividad vencida no debe devolver una fila: %v", err)
	}
}

func TestImmutableIdentityAndSpaceData(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	q := dbgen.New(runtime)
	user := createTestUser(t, q)
	space := createPersonalTestSpace(t, q, user.ID)
	household := createTestHousehold(t, runtime, user.ID)
	membership := addTestMembership(t, q, space, user.ID, "PERSONAL", "OWNER")
	session := scalar[int64](t, runtime, `
		INSERT INTO amuniva.user_sessions (user_id, token_hash, kind, idle_expires_at, absolute_expires_at)
		VALUES ($1, $2, 'USER', now() + interval '1 hour', now() + interval '2 hours') RETURNING id`, user.ID, testHash())
	token := scalar[int64](t, runtime, `
		INSERT INTO amuniva.user_tokens (user_id, purpose, token_hash, expires_at)
		VALUES ($1, 'EMAIL_VERIFY', $2, now() + interval '1 hour') RETURNING id`, user.ID, testHash())
	invitation := scalar[pgtype.UUID](t, owner, `
		INSERT INTO amuniva.household_invitations (household_space_id, email, invited_by_user_id, token_hash, expires_at)
		VALUES ($1, $2, $3, $4, now() + interval '1 hour') RETURNING id`, household, user.Email, user.ID, testHash())
	authEvent, err := q.InsertAuthEvent(t.Context(), dbgen.InsertAuthEventParams{UserID: user.ID, EventType: "LOGIN_SUCCEEDED"})
	if err != nil {
		t.Fatal(err)
	}
	membershipEvent := scalar[int64](t, runtime, `
		INSERT INTO amuniva.space_membership_events (membership_id, space_id, user_id, event_type)
		VALUES ($1, $2, $3, 'JOINED') RETURNING id`, membership.ID, space, user.ID)

	for _, change := range []struct {
		name string
		sql  string
		args []any
	}{
		{"users/created_at", "UPDATE amuniva.users SET created_at = created_at - interval '1 second' WHERE id = $1", []any{user.ID}},
		{"user_sessions/kind", "UPDATE amuniva.user_sessions SET kind = 'CONSOLE' WHERE id = $1", []any{session}},
		{"user_tokens/purpose", "UPDATE amuniva.user_tokens SET purpose = 'PASSWORD_RESET' WHERE id = $1", []any{token}},
		{"spaces/kind", "UPDATE amuniva.spaces SET kind = 'HOUSEHOLD' WHERE id = $1", []any{space}},
		{"spaces/currency_code", "UPDATE amuniva.spaces SET currency_code = 'EUR' WHERE id = $1", []any{space}},
		{"households/created_at", "UPDATE amuniva.households SET created_at = created_at - interval '1 second' WHERE space_id = $1", []any{household}},
		{"space_memberships/user_id", "UPDATE amuniva.space_memberships SET user_id = uuidv7() WHERE id = $1", []any{membership.ID}},
		{"space_memberships/joined_at", "UPDATE amuniva.space_memberships SET joined_at = joined_at - interval '1 second' WHERE id = $1", []any{membership.ID}},
		{"household_invitations/token_hash", "UPDATE amuniva.household_invitations SET token_hash = $2 WHERE id = $1", []any{invitation, testHash()}},
		{"household_invitations/expires_at", "UPDATE amuniva.household_invitations SET expires_at = expires_at + interval '1 hour' WHERE id = $1", []any{invitation}},
	} {
		t.Run(change.name, func(t *testing.T) {
			t.Run("runtime", func(t *testing.T) {
				requireRollbackSQLState(t, runtime, change.sql, insufficientPrivilege, change.args...)
			})
			t.Run("migrator", func(t *testing.T) {
				requireRollbackSQLState(t, owner, change.sql, "AM001", change.args...)
			})
		})
	}

	for _, event := range []struct {
		id     int64
		update string
		delete string
	}{
		{authEvent.ID, "UPDATE amuniva.auth_events SET event_type = 'LOGOUT' WHERE id = $1",
			"DELETE FROM amuniva.auth_events WHERE id = $1"},
		{membershipEvent, "UPDATE amuniva.space_membership_events SET event_type = 'LEFT' WHERE id = $1",
			"DELETE FROM amuniva.space_membership_events WHERE id = $1"},
	} {
		for _, change := range []string{event.update, event.delete} {
			requireRollbackSQLState(t, runtime, change, insufficientPrivilege, event.id)
			requireRollbackSQLState(t, owner, change, "AM002", event.id)
		}
	}
	other := createTestUser(t, q)
	requireSQLState(t, runtime, `
		INSERT INTO amuniva.space_membership_events (membership_id, space_id, user_id, event_type)
		VALUES ($1, $2, $3, 'JOINED')`, fkViolation, membership.ID, space, other.ID)
}

func TestMFAConstraints(t *testing.T) {
	conn := connect(t, "DB_TEST_RUNTIME_URL")
	q := dbgen.New(conn)
	user := createTestUser(t, q)
	other := createTestUser(t, q)

	const insertFactor = `
		INSERT INTO amuniva.mfa_totp_factors (user_id, secret_ciphertext, key_id)
		VALUES ($1, $2, 'test')`
	factor := scalar[int64](t, conn, insertFactor+" RETURNING id", user.ID, testHash())
	requireSQLState(t, conn, insertFactor, uniqueViolation, user.ID, testHash())
	mustExec(t, conn, "UPDATE amuniva.mfa_totp_factors SET disabled_at = now() WHERE id = $1", factor)
	mustExec(t, conn, insertFactor, user.ID, testHash())

	const insertCode = "INSERT INTO amuniva.mfa_recovery_codes (user_id, code_hash) VALUES ($1, $2)"
	hash := testHash()
	code := scalar[int64](t, conn, insertCode+" RETURNING id", user.ID, hash)
	requireSQLState(t, conn, insertCode, uniqueViolation, other.ID, hash)
	mustExec(t, conn, "UPDATE amuniva.mfa_recovery_codes SET used_at = now() WHERE id = $1", code)
	requireRollbackSQLState(t, conn, "UPDATE amuniva.mfa_recovery_codes SET used_at = NULL WHERE id = $1",
		finalizedTimestamp, code)
	requireRollbackSQLState(t, conn, "UPDATE amuniva.mfa_recovery_codes SET used_at = used_at + interval '1 second' WHERE id = $1",
		finalizedTimestamp, code)
}

func TestIdentityAndMembershipConstraints(t *testing.T) {
	conn := connect(t, "DB_TEST_RUNTIME_URL")
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	q := dbgen.New(conn)
	user := createTestUser(t, q)
	household := createTestHousehold(t, conn, user.ID)

	const insertUser = "INSERT INTO amuniva.users (email) VALUES ($1)"
	requireSQLState(t, conn, insertUser, checkViolation, " "+user.Email)
	requireSQLState(t, conn, insertUser, checkViolation, "A"+user.Email)
	requireSQLState(t, conn, insertUser, uniqueViolation, user.Email)
	requireSQLState(t, conn, `
		INSERT INTO amuniva.space_memberships (space_id, space_kind, user_id, role, status, left_at)
		VALUES ($1, 'HOUSEHOLD', $2, 'ADMIN', 'ACTIVE', now())`, checkViolation, household, user.ID)
	requireSQLState(t, conn, `
		INSERT INTO amuniva.space_memberships (space_id, space_kind, user_id, role, status)
		VALUES ($1, 'HOUSEHOLD', $2, 'ADMIN', 'LEFT')`, checkViolation, household, user.ID)

	const insertInvitation = `
		INSERT INTO amuniva.household_invitations (household_space_id, email, invited_by_user_id, token_hash, expires_at)
		VALUES ($1, $2, $3, $4, now() + interval '1 hour')`
	hash := testHash()
	mustExec(t, owner, insertInvitation, household, user.Email, user.ID, hash)
	requireSQLState(t, owner, insertInvitation, uniqueViolation, household, user.Email, user.ID, testHash())
	requireSQLState(t, owner, insertInvitation, checkViolation, household, " "+user.Email, user.ID, testHash())

	invitation, err := q.GetPendingInvitationByTokenHash(t.Context(), hash)
	if err != nil || invitation.HouseholdSpaceID != household || invitation.Email != user.Email {
		t.Fatalf("no se encontró la invitación pendiente: %v", err)
	}
	requireSQLState(t, conn, "UPDATE amuniva.household_invitations SET status = 'EXPIRED', responded_at = now() WHERE id = $1",
		checkViolation, invitation.ID)
	requireSQLState(t, conn, "UPDATE amuniva.household_invitations SET status = 'ACCEPTED' WHERE id = $1",
		checkViolation, invitation.ID)
	mustExec(t, conn, "UPDATE amuniva.household_invitations SET status = 'EXPIRED' WHERE id = $1", invitation.ID)
	if _, err := q.GetPendingInvitationByTokenHash(t.Context(), hash); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("una invitación expirada no debe devolver una fila: %v", err)
	}
	mustExec(t, owner, insertInvitation, household, user.Email, user.ID, testHash())
}

//go:build integration

package repository

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

var errInjectedAuditFailure = errors.New("injected failure after audit insert")

// failAuditDB ejecuta el INSERT de auditoría y luego devuelve un error, para
// comprobar que el cambio y su evento revierten juntos.
type failAuditDB struct {
	*pgxpool.Pool
}

func (d failAuditDB) BeginTx(ctx context.Context, options pgx.TxOptions) (pgx.Tx, error) {
	tx, err := d.Pool.BeginTx(ctx, options)
	if err != nil {
		return nil, err
	}
	return failAuditTx{Tx: tx}, nil
}

type failAuditTx struct {
	pgx.Tx
}

func (t failAuditTx) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	tag, err := t.Tx.Exec(ctx, sql, args...)
	if err == nil && strings.Contains(sql, "INSERT INTO amuniva.audit_events") {
		return tag, errInjectedAuditFailure
	}
	return tag, err
}

func TestUpdateProfileRollsBackAuditWithChange(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), os.Getenv("DB_TEST_RUNTIME_URL"))
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	t.Cleanup(pool.Close)

	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		t.Fatal(err)
	}
	var actor pgtype.UUID
	err = pool.QueryRow(t.Context(), `INSERT INTO amuniva.users (email) VALUES ($1) RETURNING id`,
		"audit-rollback-"+hex.EncodeToString(random[:])+"@example.test").Scan(&actor)
	if err != nil {
		t.Fatal(err)
	}

	if err := InTx(t.Context(), pool, func(tx Tx) error {
		return tx.provisionPersonalSpace(t.Context(), actor, "$argon2id$fixture", "es", "2026-12-24")
	}); err != nil {
		t.Fatal(err)
	}
	name := "Rollback Name"
	locale := "en"
	_, err = UpdateProfile(t.Context(), failAuditDB{Pool: pool}, actor, ProfilePatch{SetDisplayName: true, DisplayName: &name, PreferredLocale: &locale})
	if !errors.Is(err, errInjectedAuditFailure) {
		t.Fatalf("UpdateProfile error = %v, want injected failure", err)
	}

	var nameUnchanged, localeUnchanged bool
	var events int64
	if err := pool.QueryRow(t.Context(), `SELECT display_name IS NULL, preferred_locale = 'es',
		(SELECT count(*) FROM amuniva.audit_events WHERE actor_user_id = $1)
		FROM amuniva.users WHERE id = $1`, actor).Scan(&nameUnchanged, &localeUnchanged, &events); err != nil {
		t.Fatal(err)
	}
	if !nameUnchanged || !localeUnchanged {
		t.Fatal("el cambio de perfil no revirtió")
	}
	var unchanged bool
	if err := pool.QueryRow(t.Context(), `SELECT count(*)=1 FROM amuniva.transaction_categories c
		JOIN amuniva.spaces s ON s.id=c.space_id WHERE s.personal_owner_user_id=$1 AND c.name='Comida'`, actor).Scan(&unchanged); err != nil || !unchanged {
		t.Fatalf("category rollback: %v", err)
	}
	if events != 0 {
		t.Fatalf("audit_events persistidos = %d, want 0", events)
	}
}

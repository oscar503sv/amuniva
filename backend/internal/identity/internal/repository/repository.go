package repository

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/identity/internal/categorycatalog"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

type DB interface {
	dbgen.DBTX
	BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error)
}

type Tx struct {
	queries *dbgen.Queries
	raw     pgx.Tx
}

func InTx(ctx context.Context, db DB, fn func(Tx) error) error {
	return pgx.BeginTxFunc(ctx, db, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		return fn(Tx{queries: dbgen.New(tx), raw: tx})
	})
}

// Register performs the same provisioning for both paths. The duplicate path
// rolls back the throwaway identity and never touches the existing account.
func Register(ctx context.Context, db DB, email, throwawayEmail, hash, version, locale string, proof []byte, open bool) error {
	raw, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer func() { _ = raw.Rollback(ctx) }()
	tx := Tx{queries: dbgen.New(raw), raw: raw}
	user, err := tx.queries.CreateUserForRegistration(ctx, dbgen.CreateUserForRegistrationParams{
		Email: email, ThrowawayEmail: throwawayEmail, PreferredLocale: locale,
	})
	if err != nil {
		return err
	}
	if err := tx.provisionPersonalSpace(ctx, user.ID, hash, user.PreferredLocale, version); err != nil {
		return err
	}
	if err := tx.enqueueEmail(ctx, user.ID, verifyRequested); err != nil {
		return err
	}
	household, err := tx.registerWithHousehold(ctx, email, proof)
	if err != nil {
		return err
	}
	// Use the console's recipient lock before looking up the current generation.
	// Even a public or household registration must close a concurrent resend.
	if err := tx.queries.LockBetaRecipient(ctx, email); err != nil {
		return err
	}
	admitted := open || household
	beta, err := tx.queries.AcceptBetaInvitation(ctx, dbgen.AcceptBetaInvitationParams{
		Email: email, TokenHash: proof, AcceptedBy: user.ID, Admitted: admitted,
	})
	if err != nil {
		return err
	}
	if user.Duplicate || (!admitted && beta != 1) {
		return raw.Rollback(ctx)
	}
	return raw.Commit(ctx)
}

func (tx Tx) registerWithHousehold(ctx context.Context, email string, proof []byte) (bool, error) {
	if proof == nil {
		return false, nil
	}
	household, err := tx.queries.LockRegistrationSponsor(ctx, dbgen.LockRegistrationSponsorParams{Email: email, TokenHash: proof})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	locked, err := tx.queries.LockHousehold(ctx, household)
	if err != nil || !locked.Valid {
		return false, err
	}
	n, err := tx.queries.RegisterWithHouseholdInvitation(ctx, dbgen.RegisterWithHouseholdInvitationParams{
		Email: email, TokenHash: proof, HouseholdSpaceID: household,
	})
	return n == 1, err
}

func (tx Tx) provisionPersonalSpace(ctx context.Context, id pgtype.UUID, hash, locale, version string) error {
	if err := tx.queries.CreateUserCredential(ctx, dbgen.CreateUserCredentialParams{
		UserID: id, PasswordHash: hash,
	}); err != nil {
		return err
	}
	if err := tx.RecordAcceptance(ctx, id, version, "registration"); err != nil {
		return err
	}
	space, err := tx.queries.CreatePersonalSpace(ctx, dbgen.CreatePersonalSpaceParams{
		CurrencyCode: "USD", Name: "Espacio personal", PersonalOwnerUserID: id,
	})
	if err != nil {
		return err
	}
	if _, err := tx.queries.CreateMembership(ctx, dbgen.CreateMembershipParams{
		SpaceID: space.ID, SpaceKind: space.Kind, UserID: id, Role: "OWNER",
	}); err != nil {
		return err
	}
	if err := tx.queries.ProvisionSystemLedgerAccounts(ctx, space.ID); err != nil {
		return err
	}
	params := dbgen.InsertDefaultCategoriesParams{SpaceID: space.ID}
	for _, category := range categorycatalog.Defaults {
		params.Kinds = append(params.Kinds, string(category.Kind))
		params.Names = append(params.Names, category.Name(locale))
	}
	if err := tx.queries.InsertDefaultCategories(ctx, params); err != nil {
		return err
	}
	return tx.Event(ctx, id, "REGISTRATION_SUCCEEDED")
}

type Account struct {
	ID          pgtype.UUID
	Active      bool
	MFAVerified bool
}

func (tx Tx) LockAccount(ctx context.Context, email string) (Account, error) {
	user, err := tx.queries.LockUserForLogin(ctx, email)
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, nil
	}
	return Account{ID: user.ID, Active: user.Status == "ACTIVE"}, err
}

func (tx Tx) LockHash(ctx context.Context, account Account) (string, error) {
	hash, err := tx.queries.LockPasswordHashForLogin(ctx, account.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return hash, err
}

func (tx Tx) Rehash(ctx context.Context, account Account, hash string) error {
	return tx.queries.RehashUserPassword(ctx, dbgen.RehashUserPasswordParams{
		UserID: account.ID, PasswordHash: hash,
	})
}

type Throttle struct {
	Failures, Level int32
	Until           time.Time
}

func (tx Tx) Throttle(ctx context.Context, account Account) (Throttle, error) {
	row, err := tx.queries.GetLoginThrottle(ctx, account.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Throttle{}, nil
	}
	return Throttle{Failures: row.FailedAttempts, Level: row.LockLevel, Until: row.LockedUntil.Time}, err
}

func (tx Tx) SaveThrottle(ctx context.Context, account Account, throttle Throttle) error {
	return tx.queries.SaveLoginThrottle(ctx, dbgen.SaveLoginThrottleParams{
		UserID: account.ID, FailedAttempts: throttle.Failures, LockLevel: throttle.Level,
		LockedUntil: pgtype.Timestamptz{Time: throttle.Until, Valid: !throttle.Until.IsZero()},
	})
}

func (tx Tx) Event(ctx context.Context, id pgtype.UUID, kind string) error {
	_, err := tx.queries.InsertAuthEvent(ctx, dbgen.InsertAuthEventParams{UserID: id, EventType: kind})
	return err
}

func (tx Tx) CreateUserSession(ctx context.Context, account Account, hash []byte, browser string, idle, absolute time.Time) error {
	_, err := tx.queries.CreateSession(ctx, dbgen.CreateSessionParams{
		UserID: account.ID, TokenHash: hash, Kind: "USER", Browser: browser, MfaVerified: account.MFAVerified,
		IdleExpiresAt:     pgtype.Timestamptz{Time: idle, Valid: true},
		AbsoluteExpiresAt: pgtype.Timestamptz{Time: absolute, Valid: true},
	})
	return err
}

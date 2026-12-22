package db

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
	"github.com/oscar503sv/amuniva/backend/internal/infra/outbox"
)

type OutboxStore struct {
	pool    *pgxpool.Pool
	queries *dbgen.Queries
}

func NewOutboxStore(pool *pgxpool.Pool) *OutboxStore {
	return &OutboxStore{pool: pool, queries: dbgen.New(pool)}
}

func (s *OutboxStore) Claim(ctx context.Context, batchSize int32) ([]outbox.Claim, error) {
	rows, err := s.queries.ClaimOutboxEvents(ctx, batchSize)
	if err != nil {
		return nil, err
	}
	claims := make([]outbox.Claim, 0, len(rows))
	for _, row := range rows {
		claims = append(claims, outbox.Claim{
			ID: row.ID, Token: row.ClaimToken.Bytes,
			Event: outbox.Event{
				EventID: row.EventID.String(), Type: row.EventType, AggregateType: row.AggregateType,
				AggregateID: row.AggregatePublicID.String(), Payload: string(row.Payload), Attempts: row.Attempts,
			},
		})
	}
	return claims, nil
}

func (s *OutboxStore) Ack(ctx context.Context, claim outbox.Claim) (bool, error) {
	return s.queries.AckOutboxEvent(ctx, dbgen.AckOutboxEventParams{
		ID: claim.ID, ClaimToken: pgtype.UUID{Bytes: claim.Token, Valid: true},
	})
}

func (s *OutboxStore) Retry(ctx context.Context, claim outbox.Claim, failure string) (bool, error) {
	return s.queries.RetryOutboxEvent(ctx, dbgen.RetryOutboxEventParams{
		ID: claim.ID, ClaimToken: pgtype.UUID{Bytes: claim.Token, Valid: true}, LastError: failure,
	})
}

func (s *OutboxStore) Stats(ctx context.Context) (outbox.Stats, error) {
	row, err := s.queries.OutboxStats(ctx)
	return outbox.Stats(row), err
}

func (s *OutboxStore) PurgeSessions(ctx context.Context, limit int32) (int64, error) {
	n, err := s.queries.PurgeExpiredMFA(ctx, limit)
	if err != nil {
		return 0, err
	}
	sessions, err := s.queries.PurgeExpiredSessions(ctx, limit)
	return n + sessions, err
}

func (s *OutboxStore) PurgeIdempotency(ctx context.Context, limit int32) (int64, error) {
	return s.queries.PurgeIdempotencyRecords(ctx, limit)
}

func (s *OutboxStore) PurgeProcessed(ctx context.Context, limit int32) (int64, error) {
	return s.queries.PurgeProcessedOutboxEvents(ctx, limit)
}

func (s *OutboxStore) PurgeUserTokens(ctx context.Context, limit int32) (int64, error) {
	return s.queries.PurgeExpiredUserTokens(ctx, limit)
}

func (s *OutboxStore) IssueUserToken(ctx context.Context, eventID, userID pgtype.UUID, purpose string, hash []byte) (string, string, time.Time, bool, error) {
	if purpose == "BETA_INVITATION" {
		row, err := s.queries.IssueBetaInvitation(ctx, dbgen.IssueBetaInvitationParams{EventID: eventID, InvitationID: userID, TokenHash: hash})
		if errors.Is(err, pgx.ErrNoRows) {
			return "", "", time.Time{}, false, nil
		}
		return row.Recipient, row.Locale, row.ExpiresAt.Time, err == nil, err
	}
	if purpose == "EMAIL_CHANGE" {
		row, err := s.queries.IssueEmailChange(ctx, dbgen.IssueEmailChangeParams{EventID: eventID, UserID: userID, TokenHash: hash})
		if errors.Is(err, pgx.ErrNoRows) {
			return "", "", time.Time{}, false, nil
		}
		return row.Recipient, row.Locale, row.ExpiresAt.Time, err == nil, err
	}
	row, err := s.queries.IssueUserToken(ctx, dbgen.IssueUserTokenParams{
		EventID: eventID, UserID: userID, Purpose: purpose, TokenHash: hash,
	})
	return row.Recipient, row.Locale, row.ExpiresAt.Time, row.ShouldSend, err
}

func (s *OutboxStore) IssueHouseholdInvitation(ctx context.Context, eventID, invitationID pgtype.UUID, hash []byte) (string, string, time.Time, string, string, bool, error) {
	row, err := s.queries.IssueHouseholdInvitation(ctx, dbgen.IssueHouseholdInvitationParams{
		EventID: eventID, InvitationID: invitationID, TokenHash: hash,
	})
	return row.Recipient, row.Locale, row.ExpiresAt.Time, row.HouseholdName, row.InviterName, row.ShouldSend, err
}

func (s *OutboxStore) AccountEmail(ctx context.Context, eventID, userID pgtype.UUID, eventType string) (string, string, error) {
	row, err := s.queries.AccountEmail(ctx, dbgen.AccountEmailParams{EventID: eventID, UserID: userID, EventType: eventType})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	return row.Recipient, row.Locale, err
}

type HouseholdEmail = dbgen.HouseholdEmailRow

func (s *OutboxStore) HouseholdEmail(ctx context.Context, eventID, spaceID pgtype.UUID) (HouseholdEmail, error) {
	row, err := s.queries.HouseholdEmail(ctx, dbgen.HouseholdEmailParams{EventID: eventID, SpaceID: spaceID})
	if errors.Is(err, pgx.ErrNoRows) {
		return HouseholdEmail{}, nil
	}
	return row, err
}

func (s *OutboxStore) EmailChangeNotice(ctx context.Context, event, user pgtype.UUID) (string, string, string, error) {
	row, err := s.queries.EmailChangeNotice(ctx, dbgen.EmailChangeNoticeParams{EventID: event, UserID: user})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", "", nil
	}
	return row.Recipient, row.Locale, row.MaskedEmail, err
}

func (s *OutboxStore) FactorNotice(ctx context.Context, id, user pgtype.UUID, kind string) (string, string, int, error) {
	row, err := s.queries.FactorNotice(ctx, dbgen.FactorNoticeParams{EventID: id, UserID: user, EventType: kind})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", 0, nil
	}
	return row.Recipient, row.Locale, int(row.Remaining), err
}

// Only these two bounded maintenance operations may exceed the role's 5s
// statement timeout. SET LOCAL expires on commit and on rollback.
func runPrivacyPurge[T any](ctx context.Context, pool *pgxpool.Pool, query func(*dbgen.Queries, context.Context) (T, error)) (T, error) {
	var result T
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout = '120s'"); err != nil {
			return err
		}
		var err error
		result, err = query(dbgen.New(tx), ctx)
		return err
	})
	return result, err
}

func (s *OutboxStore) PurgeDueAccount(ctx context.Context) (bool, error) {
	result, err := runPrivacyPurge(ctx, s.pool, (*dbgen.Queries).PurgeDueAccount)
	if err != nil {
		return false, err
	}
	switch result {
	case "PURGED":
		return true, nil
	case "EMPTY":
		return false, nil
	case "DEFERRED":
		return false, outbox.ErrPurgeDeferred
	default:
		return false, errors.New("unexpected account purge result")
	}
}

func (s *OutboxStore) PurgeRetention(ctx context.Context, _ int32) (int64, error) {
	return runPrivacyPurge(ctx, s.pool, (*dbgen.Queries).PurgeRetention)
}

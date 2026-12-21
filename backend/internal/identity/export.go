package identity

import (
	"context"
	"io"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/identity/internal/repository"
)

type ExportLimit struct{ Retry time.Duration }

func (*ExportLimit) Error() string { return "export limit reached" }

// ExportData always requires fresh credentials. A successful authorization is
// recorded before the first byte, even if the client disconnects later.
func (s *Service) ExportData(ctx context.Context, actor Principal, current, code string, dst io.Writer) error {
	if !actor.userID.Valid {
		return ErrUnauthenticated
	}
	if !validPassword(current, 1) {
		return ErrInvalidCredentials
	}
	if _, busy := s.exports.LoadOrStore(actor.userID, struct{}{}); busy {
		return &ExportLimit{time.Second}
	}
	defer s.exports.Delete(actor.userID)
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	var authorized bool
	err := s.withLockedSession(ctx, actor, func(tx repository.Tx) error {
		seconds, err := tx.ExportRetrySeconds(ctx, actor.userID)
		if err != nil {
			return err
		}
		if seconds > 0 {
			return &ExportLimit{time.Duration(seconds) * time.Second}
		}
		authorized, err = s.verifyLocked(ctx, tx, actor, "identity.export", current, code)
		if err != nil || !authorized {
			return err
		}
		return tx.RecordExport(ctx, actor.userID)
	})
	if err != nil {
		return err
	}
	if !authorized {
		return ErrInvalidCredentials
	}
	return sessionError(repository.Export(ctx, s.db, actor.userID, actor.sessionID, dst))
}

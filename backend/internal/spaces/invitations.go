package spaces

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/audit"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/idempotency"
	"github.com/oscar503sv/amuniva/backend/internal/spaces/internal/repository"
)

const (
	householdInvitationResource      = "HOUSEHOLD_INVITATION"
	householdInvitationCreatedStatus = 201
	invitationHouseholdHourlyMax     = 5
	invitationRecipientPendingMax    = 5
	invitationRecipientDailyMax      = 10
	invitationEmailInvalidField      = "email"
	invitationIdempotencyKeyField    = "Idempotency-Key"
)

var (
	ErrInvitationUnavailable    = errors.New("invitation unavailable")
	ErrEmailNotVerified         = errors.New("email is not verified")
	ErrHouseholdMemberExists    = errors.New("email already belongs to an active member")
	ErrInvitationAlreadyPending = errors.New("invitation already pending")
	ErrInvitationState          = errors.New("invitation state conflict")
)

// InvitationThrottled carries the wait required before another invitation can
// be sent for the same household or email. The HTTP layer maps it to 429.
type InvitationThrottled struct {
	RetryAfter time.Duration
}

func (e InvitationThrottled) Error() string { return "invitation delivery throttled" }

type Invitation struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type PendingInvitation struct {
	ID            string    `json:"id"`
	HouseholdName string    `json:"householdName"`
	InviterName   *string   `json:"inviterName"`
	ExpiresAt     time.Time `json:"expiresAt"`
}

type InvitationPreview struct {
	HouseholdName string    `json:"householdName"`
	InviterName   *string   `json:"inviterName"`
	ExpiresAt     time.Time `json:"expiresAt"`
}

type invitationData struct {
	id        pgtype.UUID
	email     string
	createdAt time.Time
	expiresAt time.Time
}

func (d invitationData) public() Invitation {
	return Invitation{
		ID: d.id.String(), Email: d.email,
		CreatedAt: d.createdAt.UTC(), ExpiresAt: d.expiresAt.UTC(),
	}
}

func optionalText(value pgtype.Text) *string {
	if !value.Valid {
		return nil
	}
	text := value.String
	return &text
}

func invitationTokenHash(raw string) ([32]byte, bool) {
	var token [32]byte
	if len(raw) != base64.RawURLEncoding.EncodedLen(len(token)) || strings.ContainsAny(raw, "\r\n") {
		return [32]byte{}, false
	}
	n, err := base64.RawURLEncoding.Strict().Decode(token[:], []byte(raw))
	if err != nil || n != len(token) {
		return [32]byte{}, false
	}
	return sha256.Sum256([]byte(raw)), true
}

// The household is already locked. Use a separate statement for the recipient
// lock so READ COMMITTED takes a fresh snapshot after another household commits.
func checkInvitationQuota(ctx context.Context, q *repository.Queries, params repository.HouseholdInvitationSendStateParams) error {
	if err := q.LockInvitationRecipient(ctx, params.Email); err != nil {
		return err
	}
	state, err := q.HouseholdInvitationSendState(ctx, params)
	if err != nil {
		return err
	}
	if retry := invitationThrottle(state); retry > 0 {
		return InvitationThrottled{RetryAfter: retry}
	}
	return nil
}

func invitationThrottle(state repository.HouseholdInvitationSendStateRow) time.Duration {
	seconds := int32(0)
	if state.RecentCount >= invitationHouseholdHourlyMax && state.HourlyRetryAfter > seconds {
		seconds = state.HourlyRetryAfter
	}
	if state.EmailRetryAfter > seconds {
		seconds = state.EmailRetryAfter
	}
	if seconds <= 0 && (state.RecentCount >= invitationHouseholdHourlyMax || state.EmailRetryAfter > 0) {
		seconds = 1
	}
	// Never expose the age or expiration of another household's invitations.
	if state.RecipientPending >= invitationRecipientPendingMax || state.RecipientDaily >= invitationRecipientDailyMax {
		seconds = max(seconds, 60)
	}
	return time.Duration(seconds) * time.Second
}

func mapInvitationMembershipError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		switch pgErr.ConstraintName {
		case "space_memberships_one_active_household_per_user", "space_memberships_space_id_user_id_key":
			return ErrHouseholdLimit
		}
	}
	return err
}

func mapInvitationUniqueError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" &&
		pgErr.ConstraintName == "household_invitations_pending_email_key" {
		return ErrInvitationAlreadyPending
	}
	return err
}

func readInvitationInSpace(ctx context.Context, q *repository.Queries, spaceID, invitationID pgtype.UUID) (invitationData, error) {
	row, err := q.GetHouseholdInvitationInSpace(ctx, repository.GetHouseholdInvitationInSpaceParams{
		ID: invitationID, HouseholdSpaceID: spaceID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return invitationData{}, ErrSpaceNotFound
	}
	if err != nil {
		return invitationData{}, err
	}
	return invitationData{id: row.ID, email: row.Email, createdAt: row.CreatedAt.Time, expiresAt: row.ExpiresAt.Time}, nil
}

func (s *Households) Invite(ctx context.Context, space AuthorizedSpace, key, rawEmail string) (Invitation, error) {
	if !idempotency.ValidKey(key) {
		return Invitation{}, InvalidHouseholdField(invitationIdempotencyKeyField)
	}
	email, valid := identity.NormalizeEmail(rawEmail)
	if !valid {
		return Invitation{}, InvalidHouseholdField(invitationEmailInvalidField)
	}
	// Bind the canonical payload to the household so reusing the same key in
	// another household is a conflict instead of a replay from a foreign space.
	hash := sha256.Sum256([]byte(space.SpaceID().String() + "\x00" + email))
	var result invitationData
	err := s.withAdmin(ctx, space, func(tx pgx.Tx) error {
		actor := space.ActorUserID()
		reservation, replayID, err := idempotency.Reserve(ctx, tx, actor, "INVITE_HOUSEHOLD_MEMBER",
			householdInvitationResource, key, hash[:], householdInvitationCreatedStatus)
		if err != nil {
			return err
		}
		if replayID.Valid {
			result, err = readInvitationInSpace(ctx, repository.New(tx), space.SpaceID(), replayID)
			return err
		}
		result, err = s.createInvitationTx(ctx, tx, space.SpaceID(), actor, email, audit.ActionHouseholdInvitationCreated)
		if err != nil {
			return err
		}
		return idempotency.Complete(ctx, tx, actor, householdInvitationResource, reservation, result.id, householdInvitationCreatedStatus)
	})
	return result.public(), err
}

func (s *Households) createInvitationTx(ctx context.Context, tx pgx.Tx, spaceID, actorID pgtype.UUID, email string, action audit.Action) (invitationData, error) {
	q := repository.New(tx)
	member, err := q.HouseholdHasActiveMemberEmail(ctx, repository.HouseholdHasActiveMemberEmailParams{
		SpaceID: spaceID, Email: email,
	})
	if err != nil {
		return invitationData{}, err
	}
	if member {
		return invitationData{}, ErrHouseholdMemberExists
	}

	existing, existingErr := q.LockPendingHouseholdInvitationByEmail(ctx, repository.LockPendingHouseholdInvitationByEmailParams{
		HouseholdSpaceID: spaceID, Email: email,
	})
	hasExisting := existingErr == nil
	if existingErr != nil && !errors.Is(existingErr, pgx.ErrNoRows) {
		return invitationData{}, existingErr
	}
	if hasExisting && existing.ExpiresAt.Time.After(time.Now()) {
		return invitationData{}, ErrInvitationAlreadyPending
	}

	usage, err := q.HouseholdInvitationUsage(ctx, repository.HouseholdInvitationUsageParams{SpaceID: spaceID})
	if err != nil {
		return invitationData{}, err
	}
	if err := s.policy.CheckMember(ctx, tx, spaceID, int64(usage.ActiveCount)+int64(usage.PendingCount)); err != nil {
		return invitationData{}, err
	}

	if err := checkInvitationQuota(ctx, q, repository.HouseholdInvitationSendStateParams{
		SpaceID: spaceID, Email: email,
	}); err != nil {
		return invitationData{}, err
	}

	if hasExisting {
		rows, err := q.ExpireHouseholdInvitation(ctx, repository.ExpireHouseholdInvitationParams{
			ID: existing.ID, HouseholdSpaceID: spaceID,
		})
		if err != nil {
			return invitationData{}, err
		}
		if rows != 1 {
			return invitationData{}, ErrInvitationState
		}
	}

	row, err := q.InsertHouseholdInvitation(ctx, repository.InsertHouseholdInvitationParams{
		HouseholdSpaceID: spaceID, Email: email, InvitedByUserID: actorID,
	})
	if err != nil {
		return invitationData{}, mapInvitationUniqueError(err)
	}
	if err := q.InsertHouseholdInvitationEvent(ctx, row.ID); err != nil {
		return invitationData{}, err
	}
	if err := audit.Record(ctx, tx, audit.Event{
		ActorUserID: actorID, SpaceID: spaceID, ResourceID: row.ID,
		ResourceType: audit.ResourceHouseholdInvitation, Action: action,
	}); err != nil {
		return invitationData{}, err
	}
	return invitationData{id: row.ID, email: row.Email, createdAt: row.CreatedAt.Time, expiresAt: row.ExpiresAt.Time}, nil
}

func (s *Households) ListInvitations(ctx context.Context, space AuthorizedSpace) ([]Invitation, error) {
	var result []Invitation
	err := s.withAdmin(ctx, space, func(tx pgx.Tx) error {
		rows, err := repository.New(tx).ListPendingHouseholdInvitations(ctx, space.SpaceID())
		if err != nil {
			return err
		}
		result = make([]Invitation, len(rows))
		for i, row := range rows {
			result[i] = invitationData{id: row.ID, email: row.Email, createdAt: row.CreatedAt.Time, expiresAt: row.ExpiresAt.Time}.public()
		}
		return nil
	})
	return result, err
}

func (s *Households) ResendInvitation(ctx context.Context, space AuthorizedSpace, invitationID pgtype.UUID) (Invitation, error) {
	var result invitationData
	err := s.withAdmin(ctx, space, func(tx pgx.Tx) error {
		q := repository.New(tx)
		old, err := q.LockHouseholdInvitation(ctx, repository.LockHouseholdInvitationParams{
			ID: invitationID, HouseholdSpaceID: space.SpaceID(),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrSpaceNotFound
		}
		if err != nil {
			return err
		}
		if old.Status != "PENDING" {
			return ErrInvitationState
		}
		member, err := q.HouseholdHasActiveMemberEmail(ctx, repository.HouseholdHasActiveMemberEmailParams{
			SpaceID: space.SpaceID(), Email: old.Email,
		})
		if err != nil {
			return err
		}
		if member {
			return ErrHouseholdMemberExists
		}
		usage, err := q.HouseholdInvitationUsage(ctx, repository.HouseholdInvitationUsageParams{
			SpaceID: space.SpaceID(), ExcludeInvitationID: old.ID,
		})
		if err != nil {
			return err
		}
		if err := s.policy.CheckMember(ctx, tx, space.SpaceID(), int64(usage.ActiveCount)+int64(usage.PendingCount)); err != nil {
			return err
		}
		if err := checkInvitationQuota(ctx, q, repository.HouseholdInvitationSendStateParams{
			SpaceID: space.SpaceID(), Email: old.Email, ReplacingID: old.ID,
		}); err != nil {
			return err
		}
		if old.ExpiresAt.Time.After(time.Now()) {
			rows, err := q.RevokeHouseholdInvitation(ctx, repository.RevokeHouseholdInvitationParams{
				ID: old.ID, HouseholdSpaceID: space.SpaceID(),
			})
			if err != nil {
				return err
			}
			if rows != 1 {
				return ErrInvitationState
			}
		} else {
			rows, err := q.ExpireHouseholdInvitation(ctx, repository.ExpireHouseholdInvitationParams{
				ID: old.ID, HouseholdSpaceID: space.SpaceID(),
			})
			if err != nil {
				return err
			}
			if rows != 1 {
				return ErrInvitationState
			}
		}
		row, err := q.InsertHouseholdInvitation(ctx, repository.InsertHouseholdInvitationParams{
			HouseholdSpaceID: space.SpaceID(), Email: old.Email, InvitedByUserID: space.ActorUserID(),
		})
		if err != nil {
			return mapInvitationUniqueError(err)
		}
		if err := q.InsertHouseholdInvitationEvent(ctx, row.ID); err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, audit.Event{
			ActorUserID: space.ActorUserID(), SpaceID: space.SpaceID(), ResourceID: row.ID,
			ResourceType: audit.ResourceHouseholdInvitation, Action: audit.ActionHouseholdInvitationResent,
		}); err != nil {
			return err
		}
		result = invitationData{id: row.ID, email: row.Email, createdAt: row.CreatedAt.Time, expiresAt: row.ExpiresAt.Time}
		return nil
	})
	return result.public(), err
}

func (s *Households) RevokeInvitation(ctx context.Context, space AuthorizedSpace, invitationID pgtype.UUID) error {
	return s.withAdmin(ctx, space, func(tx pgx.Tx) error {
		q := repository.New(tx)
		invitation, err := q.LockHouseholdInvitation(ctx, repository.LockHouseholdInvitationParams{
			ID: invitationID, HouseholdSpaceID: space.SpaceID(),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrSpaceNotFound
		}
		if err != nil {
			return err
		}
		if invitation.Status != "PENDING" {
			return ErrInvitationState
		}
		rows, err := q.RevokeHouseholdInvitation(ctx, repository.RevokeHouseholdInvitationParams{
			ID: invitation.ID, HouseholdSpaceID: space.SpaceID(),
		})
		if err != nil {
			return err
		}
		if rows != 1 {
			return ErrInvitationState
		}
		return audit.Record(ctx, tx, audit.Event{
			ActorUserID: space.ActorUserID(), SpaceID: space.SpaceID(), ResourceID: invitation.ID,
			ResourceType: audit.ResourceHouseholdInvitation, Action: audit.ActionHouseholdInvitationRevoked,
		})
	})
}

func invitationActorID(principal identity.Principal) (pgtype.UUID, error) {
	var actor pgtype.UUID
	if err := actor.Scan(principal.UserID()); err != nil || !actor.Valid || actor.Bytes == [16]byte{} {
		return pgtype.UUID{}, ErrUnavailable
	}
	return actor, nil
}

func requireVerifiedInvitationEmail(ctx context.Context, q *repository.Queries, actor pgtype.UUID) (string, error) {
	row, err := q.GetInvitationActorEmail(ctx, actor)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrUnavailable
	}
	if err != nil {
		return "", err
	}
	if !row.EmailVerified {
		return "", ErrEmailNotVerified
	}
	return row.Email, nil
}

func (s *Households) ListMyInvitations(ctx context.Context, principal identity.Principal) ([]PendingInvitation, error) {
	actor, err := invitationActorID(principal)
	if err != nil {
		return nil, err
	}
	var result []PendingInvitation
	err = householdTx(ctx, s.db, func(tx pgx.Tx) error {
		q := repository.New(tx)
		email, err := requireVerifiedInvitationEmail(ctx, q, actor)
		if err != nil {
			return err
		}
		rows, err := q.ListPendingInvitationsForEmail(ctx, email)
		if err != nil {
			return err
		}
		result = make([]PendingInvitation, len(rows))
		for i, row := range rows {
			result[i] = PendingInvitation{
				ID: row.ID.String(), HouseholdName: row.HouseholdName,
				InviterName: optionalText(row.InviterName), ExpiresAt: row.ExpiresAt.Time.UTC(),
			}
		}
		return nil
	})
	return result, err
}

func (s *Households) PreviewInvitation(ctx context.Context, principal identity.Principal, rawToken string) (InvitationPreview, error) {
	actor, err := invitationActorID(principal)
	if err != nil {
		return InvitationPreview{}, err
	}
	var result InvitationPreview
	err = householdTx(ctx, s.db, func(tx pgx.Tx) error {
		q := repository.New(tx)
		email, err := requireVerifiedInvitationEmail(ctx, q, actor)
		if err != nil {
			return err
		}
		hash, valid := invitationTokenHash(rawToken)
		if !valid {
			return ErrSpaceNotFound
		}
		row, err := q.PreviewHouseholdInvitationByTokenHash(ctx, repository.PreviewHouseholdInvitationByTokenHashParams{
			TokenHash: hash[:], Email: email,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrSpaceNotFound
		}
		if err != nil {
			return err
		}
		result = InvitationPreview{
			HouseholdName: row.HouseholdName, InviterName: optionalText(row.InviterName),
			ExpiresAt: row.ExpiresAt.Time.UTC(),
		}
		return nil
	})
	return result, err
}

func (s *Households) AcceptInvitationByToken(ctx context.Context, principal identity.Principal, rawToken string) error {
	return s.respondInvitation(ctx, principal, rawToken, pgtype.UUID{}, true)
}

func (s *Households) DeclineInvitationByToken(ctx context.Context, principal identity.Principal, rawToken string) error {
	return s.respondInvitation(ctx, principal, rawToken, pgtype.UUID{}, false)
}

func (s *Households) AcceptInvitationByID(ctx context.Context, principal identity.Principal, invitationID pgtype.UUID) error {
	return s.respondInvitation(ctx, principal, "", invitationID, true)
}

func (s *Households) DeclineInvitationByID(ctx context.Context, principal identity.Principal, invitationID pgtype.UUID) error {
	return s.respondInvitation(ctx, principal, "", invitationID, false)
}

func (s *Households) respondInvitation(ctx context.Context, principal identity.Principal, rawToken string, byID pgtype.UUID, accept bool) error {
	actor, err := invitationActorID(principal)
	if err != nil {
		return err
	}
	return householdTx(ctx, s.db, func(tx pgx.Tx) error {
		q := repository.New(tx)
		if _, err := repository.New(tx).LockActiveSessionUser(ctx, actor); err != nil {
			return householdNotFound(err)
		}
		email, err := requireVerifiedInvitationEmail(ctx, q, actor)
		if err != nil {
			return err
		}
		var invitationID, householdID pgtype.UUID
		if rawToken != "" || !byID.Valid {
			hash, valid := invitationTokenHash(rawToken)
			if !valid {
				return ErrSpaceNotFound
			}
			row, err := q.GetPendingInvitationByTokenHash(ctx, hash[:])
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrSpaceNotFound
			}
			if err != nil {
				return err
			}
			if row.Email != email {
				return ErrSpaceNotFound
			}
			invitationID, householdID = row.ID, row.HouseholdSpaceID
		} else {
			row, err := q.GetPendingInvitationForEmailByID(ctx, repository.GetPendingInvitationForEmailByIDParams{
				ID: byID, Email: email,
			})
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrSpaceNotFound
			}
			if err != nil {
				return err
			}
			invitationID, householdID = row.ID, row.HouseholdSpaceID
		}
		if err := lockHousehold(ctx, q, householdID); err != nil {
			return err
		}
		locked, err := q.LockHouseholdInvitation(ctx, repository.LockHouseholdInvitationParams{
			ID: invitationID, HouseholdSpaceID: householdID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrSpaceNotFound
		}
		if err != nil {
			return err
		}
		if locked.Status != "PENDING" || !locked.ExpiresAt.Time.After(time.Now()) || locked.Email != email {
			return ErrSpaceNotFound
		}

		if accept {
			count, err := q.CountActiveHouseholdMembers(ctx, householdID)
			if err != nil {
				return err
			}
			if err := s.policy.CheckMember(ctx, tx, householdID, count.Total); err != nil {
				var limit *PlanLimit
				if errors.As(err, &limit) || (s.policy.Enforced && errors.Is(err, ErrHouseholdFull)) {
					return ErrInvitationUnavailable
				}
				return err
			}
			if _, err := q.GetOtherActiveHouseholdMembershipForUser(ctx, repository.GetOtherActiveHouseholdMembershipForUserParams{
				UserID: actor, SpaceID: householdID,
			}); err == nil {
				return ErrHouseholdLimit
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}

			membership, err := q.LockHouseholdMembershipForUser(ctx, repository.LockHouseholdMembershipForUserParams{
				SpaceID: householdID, UserID: actor,
			})
			switch {
			case err == nil:
				if membership.Status != "ACTIVE" {
					reactivated, err := q.ReactivateHouseholdMembership(ctx, repository.ReactivateHouseholdMembershipParams{
						ID: membership.ID, SpaceID: householdID,
					})
					if err != nil {
						return mapInvitationMembershipError(err)
					}
					if err := q.InsertHouseholdMembershipEvent(ctx, repository.InsertHouseholdMembershipEventParams{
						MembershipID: reactivated, SpaceID: householdID, UserID: actor,
						ActorUserID: actor, EventType: "REJOINED",
					}); err != nil {
						return err
					}
				}
			case errors.Is(err, pgx.ErrNoRows):
				created, err := q.CreateMembership(ctx, repository.CreateMembershipParams{
					SpaceID: householdID, SpaceKind: string(KindHousehold), UserID: actor, Role: string(RoleMember),
				})
				if err != nil {
					return mapInvitationMembershipError(err)
				}
				if err := q.InsertHouseholdMembershipEvent(ctx, repository.InsertHouseholdMembershipEventParams{
					MembershipID: created.ID, SpaceID: householdID, UserID: actor,
					ActorUserID: actor, EventType: "JOINED",
				}); err != nil {
					return err
				}
			default:
				return err
			}
		}

		status, action := "DECLINED", audit.ActionHouseholdInvitationDeclined
		if accept {
			status, action = "ACCEPTED", audit.ActionHouseholdInvitationAccepted
		}
		rows, err := q.RespondHouseholdInvitation(ctx, repository.RespondHouseholdInvitationParams{
			ID: invitationID, HouseholdSpaceID: householdID, Status: status,
		})
		if err != nil {
			return err
		}
		if rows != 1 {
			return ErrSpaceNotFound
		}
		return audit.Record(ctx, tx, audit.Event{
			ActorUserID: actor, SpaceID: householdID, ResourceID: invitationID,
			ResourceType: audit.ResourceHouseholdInvitation, Action: action,
		})
	})
}

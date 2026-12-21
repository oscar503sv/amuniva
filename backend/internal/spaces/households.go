package spaces

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/audit"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/idempotency"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/posting"
	"github.com/oscar503sv/amuniva/backend/internal/spaces/internal/repository"
)

const (
	MaxActiveHouseholdMembers = 6
	householdResource         = "HOUSEHOLD"
	householdCreatedStatus    = 201
)

var (
	ErrHouseholdLimit     = errors.New("actor already has an active household")
	ErrHouseholdFull      = errors.New("household is at capacity")
	ErrLastAdmin          = errors.New("household must retain an active admin")
	ErrSelfRemoval        = errors.New("an admin cannot remove their own membership")
	ErrHouseholdForbidden = errors.New("household admin required")
	ErrHouseholdTransient = posting.ErrTransientConflict
)

type InvalidHouseholdField string

func (e InvalidHouseholdField) Error() string { return "invalid household field: " + string(e) }

type HouseholdMember struct {
	ID          string    `json:"id"`
	DisplayName *string   `json:"displayName"`
	Role        Role      `json:"role"`
	JoinedAt    time.Time `json:"joinedAt"`
	IsSelf      bool      `json:"isSelf"`
}

type HouseholdDB interface {
	repository.DB
	BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error)
}

type Households struct {
	policy PlanPolicy
	db     HouseholdDB
}

func NewHouseholdsWithPlans(db HouseholdDB, policy PlanPolicy) *Households {
	return &Households{db: db, policy: policy}
}

func NewHouseholds(db HouseholdDB) *Households { return &Households{db: db} }

func householdName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 80 || strings.ContainsFunc(raw, unicode.IsControl) {
		return "", InvalidHouseholdField("name")
	}
	return name, nil
}

func (s *Households) Create(ctx context.Context, principal identity.Principal, key, rawName string) (Space, error) {
	if !idempotency.ValidKey(key) {
		return Space{}, InvalidHouseholdField("Idempotency-Key")
	}
	name, err := householdName(rawName)
	if err != nil {
		return Space{}, err
	}
	var actor pgtype.UUID
	if err := actor.Scan(principal.UserID()); err != nil || !actor.Valid || actor.Bytes == [16]byte{} {
		return Space{}, ErrUnavailable
	}

	// The validated name is the entire canonical payload for this operation.
	hash := sha256.Sum256([]byte(name))
	var result Space
	err = householdTx(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := repository.New(tx).LockActiveSessionUser(ctx, actor); err != nil {
			return householdNotFound(err)
		}
		reservation, replayID, err := idempotency.Reserve(ctx, tx, actor, "CREATE_HOUSEHOLD",
			householdResource, key, hash[:], householdCreatedStatus)
		if err != nil {
			return err
		}
		if replayID.Valid {
			result, err = readHousehold(ctx, tx, replayID, actor)
			return err
		}
		result, err = createHousehold(ctx, tx, actor, name)
		if err != nil {
			return err
		}
		return idempotency.Complete(ctx, tx, actor, householdResource, reservation, result.ID, householdCreatedStatus)
	})
	return result, err
}

func createHousehold(ctx context.Context, tx pgx.Tx, actor pgtype.UUID, name string) (Space, error) {
	q := repository.New(tx)
	currency, err := q.GetPersonalCurrencyForHousehold(ctx, actor)
	if err != nil {
		return Space{}, householdNotFound(err)
	}
	id, err := q.CreateHouseholdSpace(ctx, repository.CreateHouseholdSpace{CurrencyCode: currency, Name: name})
	if err != nil {
		return Space{}, err
	}
	if err := q.CreateHousehold(ctx, repository.CreateHousehold{SpaceID: id, CreatedByUserID: actor}); err != nil {
		return Space{}, err
	}
	membership, err := q.CreateMembership(ctx, repository.CreateMembership{
		SpaceID: id, SpaceKind: string(KindHousehold), UserID: actor, Role: string(RoleAdmin),
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "space_memberships_one_active_household_per_user" {
			return Space{}, ErrHouseholdLimit
		}
		return Space{}, err
	}
	if err := q.InsertHouseholdMembershipEvent(ctx, repository.InsertHouseholdMembershipEvent{
		MembershipID: membership.ID, SpaceID: id, UserID: actor, ActorUserID: actor, EventType: "JOINED",
	}); err != nil {
		return Space{}, err
	}
	if err := audit.Record(ctx, tx, audit.Event{
		ActorUserID: actor, SpaceID: id, ResourceID: id, ResourceType: audit.ResourceHousehold, Action: audit.ActionHouseholdCreated,
	}); err != nil {
		return Space{}, err
	}
	return Space{ID: id, Name: name, Kind: KindHousehold, Role: RoleAdmin, CurrencyCode: currency}, nil
}

func (s *Households) ListMembers(ctx context.Context, space AuthorizedSpace) ([]HouseholdMember, error) {
	if space.Kind() != KindHousehold {
		return nil, ErrSpaceNotFound
	}
	rows, err := repository.New(s.db).ListHouseholdMembers(ctx, repository.ListHouseholdMembers{
		SpaceID: space.SpaceID(), UserID: space.ActorUserID(),
	})
	if err != nil {
		return nil, posting.MapTransientConflict(err)
	}
	if len(rows) == 0 {
		return nil, ErrSpaceNotFound
	}
	members := make([]HouseholdMember, len(rows))
	for i, row := range rows {
		members[i] = HouseholdMember{ID: row.UserID.String(), Role: Role(row.Role), JoinedAt: row.JoinedAt.Time.UTC(), IsSelf: row.UserID == space.ActorUserID()}
		if row.DisplayName.Valid {
			members[i].DisplayName = &row.DisplayName.String
		}
	}
	return members, nil
}

func (s *Households) Rename(ctx context.Context, space AuthorizedSpace, rawName string) (Space, error) {
	var result Space
	err := s.withAdmin(ctx, space, func(tx pgx.Tx) error {
		name, err := householdName(rawName)
		if err != nil {
			return err
		}
		q := repository.New(tx)
		count, err := q.RenameHouseholdSpace(ctx, repository.RenameHouseholdSpace{ID: space.SpaceID(), Name: name})
		if err != nil {
			return err
		}
		if count > 0 {
			if err := audit.Record(ctx, tx, audit.Event{
				ActorUserID: space.ActorUserID(), SpaceID: space.SpaceID(), ResourceID: space.SpaceID(),
				ResourceType: audit.ResourceHousehold, Action: audit.ActionHouseholdRenamed,
			}); err != nil {
				return err
			}
		}
		result, err = readHousehold(ctx, tx, space.SpaceID(), space.ActorUserID())
		return err
	})
	return result, err
}

func (s *Households) ChangeMemberRole(ctx context.Context, space AuthorizedSpace, memberID pgtype.UUID, role Role) error {
	return s.changeMember(ctx, space, memberID, role, false)
}

func (s *Households) RemoveMember(ctx context.Context, space AuthorizedSpace, memberID pgtype.UUID) error {
	return s.changeMember(ctx, space, memberID, "", true)
}

func (s *Households) changeMember(ctx context.Context, space AuthorizedSpace, memberID pgtype.UUID, role Role, remove bool) error {
	return s.withAdmin(ctx, space, func(tx pgx.Tx) error {
		q := repository.New(tx)
		spaceID := space.SpaceID()
		member, err := q.GetActiveHouseholdMember(ctx, repository.GetActiveHouseholdMember{SpaceID: spaceID, UserID: memberID})
		if err != nil {
			return householdNotFound(err)
		}
		if remove {
			if memberID == space.ActorUserID() {
				return ErrSelfRemoval
			}
		} else {
			if role != RoleAdmin && role != RoleMember {
				return InvalidHouseholdField("role")
			}
			if role == Role(member.Role) {
				return nil
			}
		}
		if Role(member.Role) == RoleAdmin {
			count, err := q.CountActiveHouseholdMembers(ctx, spaceID)
			if err != nil {
				return err
			}
			if count.Admins <= 1 {
				return ErrLastAdmin
			}
		}
		eventType, action := "ROLE_CHANGED", audit.ActionHouseholdMemberRoleChanged
		var revokedInvitations []pgtype.UUID
		if remove {
			eventType, action = "REMOVED", audit.ActionHouseholdMemberRemoved
			err = q.RemoveHouseholdMember(ctx, repository.RemoveHouseholdMember{SpaceID: spaceID, UserID: memberID})
			if err == nil {
				revokedInvitations, err = q.RevokePendingHouseholdInvitationsForUserEmail(ctx,
					repository.RevokePendingHouseholdInvitationsForUserEmailParams{
						HouseholdSpaceID: spaceID, ID: memberID,
					})
			}
		} else {
			err = q.UpdateHouseholdMemberRole(ctx, repository.UpdateHouseholdMemberRole{
				SpaceID: spaceID, UserID: memberID, Role: string(role),
			})
		}
		if err != nil {
			return err
		}
		if err := q.InsertHouseholdMembershipEvent(ctx, repository.InsertHouseholdMembershipEvent{
			MembershipID: member.ID, SpaceID: spaceID, UserID: memberID, ActorUserID: space.ActorUserID(), EventType: eventType,
		}); err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, audit.Event{
			ActorUserID: space.ActorUserID(), SpaceID: spaceID, ResourceID: memberID,
			ResourceType: audit.ResourceHouseholdMember, Action: action,
		}); err != nil {
			return err
		}
		for _, invitationID := range revokedInvitations {
			if err := audit.Record(ctx, tx, audit.Event{
				ActorUserID: space.ActorUserID(), SpaceID: spaceID, ResourceID: invitationID,
				ResourceType: audit.ResourceHouseholdInvitation, Action: audit.ActionHouseholdInvitationRevoked,
			}); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Households) withAdmin(ctx context.Context, space AuthorizedSpace, run func(pgx.Tx) error) error {
	if space.Kind() != KindHousehold {
		return ErrSpaceNotFound
	}
	return householdTx(ctx, s.db, func(tx pgx.Tx) error {
		q := repository.New(tx)
		if err := lockHousehold(ctx, q, space.SpaceID()); err != nil {
			return err
		}
		// A fresh READ COMMITTED snapshot after the lock sees a concurrent removal or demotion.
		actor, err := q.GetActiveHouseholdMember(ctx, repository.GetActiveHouseholdMember{
			SpaceID: space.SpaceID(), UserID: space.ActorUserID(),
		})
		if err != nil {
			return householdNotFound(err)
		}
		if Role(actor.Role) != RoleAdmin {
			return ErrHouseholdForbidden
		}
		return run(tx)
	})
}

// CheckHouseholdCapacity locks the household until the caller's transaction ends.
// An invitation acceptance must call this after authorizing the invitation and
// before inserting or reactivating a membership in the same transaction.
func CheckHouseholdCapacity(ctx context.Context, tx pgx.Tx, spaceID pgtype.UUID) error {
	q := repository.New(tx)
	if err := lockHousehold(ctx, q, spaceID); err != nil {
		return err
	}
	count, err := q.CountActiveHouseholdMembers(ctx, spaceID)
	if err == nil && count.Total >= MaxActiveHouseholdMembers {
		return ErrHouseholdFull
	}
	return err
}

func lockHousehold(ctx context.Context, q *repository.Queries, id pgtype.UUID) error {
	locked, err := q.LockHousehold(ctx, id)
	if err == nil && !locked.Valid {
		return ErrSpaceNotFound
	}
	return err
}

func readHousehold(ctx context.Context, db repository.DB, spaceID, actor pgtype.UUID) (Space, error) {
	row, err := repository.GetActive(ctx, db, spaceID, actor)
	if err != nil {
		return Space{}, householdNotFound(err)
	}
	if Kind(row.Kind) != KindHousehold {
		return Space{}, ErrSpaceNotFound
	}
	return visibleSpace(row), nil
}

func householdNotFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrSpaceNotFound
	}
	return err
}

func householdTx(ctx context.Context, db HouseholdDB, run func(pgx.Tx) error) error {
	return posting.MapTransientConflict(pgx.BeginTxFunc(ctx, db, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, run))
}

func (s *Households) Leave(ctx context.Context, space AuthorizedSpace) error {
	if space.Kind() != KindHousehold {
		return ErrSpaceNotFound
	}
	return householdTx(ctx, s.db, func(tx pgx.Tx) error {
		q := repository.New(tx)
		householdID, actorID := space.SpaceID(), space.ActorUserID()
		if err := lockHousehold(ctx, q, householdID); err != nil {
			return err
		}
		member, err := q.GetActiveHouseholdMember(ctx, repository.GetActiveHouseholdMember{SpaceID: householdID, UserID: actorID})
		if err != nil {
			return householdNotFound(err)
		}
		count, err := q.CountActiveHouseholdMembers(ctx, householdID)
		if err != nil {
			return err
		}
		if count.Total > 1 && count.Admins == 1 && Role(member.Role) == RoleAdmin {
			return ErrLastAdmin
		}
		if err := q.LeaveHouseholdMembership(ctx, repository.LeaveHouseholdMembershipParams{
			HouseholdID: householdID, ActorID: actorID,
		}); err != nil {
			return err
		}
		if err := q.InsertHouseholdMembershipEvent(ctx, repository.InsertHouseholdMembershipEvent{
			MembershipID: member.ID, SpaceID: householdID, UserID: actorID, ActorUserID: actorID, EventType: "LEFT",
		}); err != nil {
			return err
		}
		if count.Total == 1 {
			return q.ArchiveEmptyHousehold(ctx, repository.ArchiveEmptyHouseholdParams{
				HouseholdID: householdID, ActorID: actorID,
			})
		}
		revoked, err := q.RevokePendingHouseholdInvitationsForUserEmail(ctx, repository.RevokePendingHouseholdInvitationsForUserEmailParams{
			HouseholdSpaceID: householdID, ID: actorID,
		})
		if err != nil {
			return err
		}
		for _, invitationID := range revoked {
			if err := audit.Record(ctx, tx, audit.Event{
				ActorUserID: actorID, SpaceID: householdID, ResourceID: invitationID,
				ResourceType: audit.ResourceHouseholdInvitation, Action: audit.ActionHouseholdInvitationRevoked,
			}); err != nil {
				return err
			}
		}
		return nil
	})
}

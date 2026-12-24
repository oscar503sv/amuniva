package sharedexpenses

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/audit"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/split"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/idempotency"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/posting"
	"github.com/oscar503sv/amuniva/backend/internal/sharedexpenses/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

type Action string

const (
	Edit             Action = "EDIT"
	AcceptEdit       Action = "ACCEPT_EDIT"
	RejectEdit       Action = "REJECT_EDIT"
	Register         Action = "REGISTER"
	Adjust           Action = "ADJUST"
	ConfirmPayer     Action = "CONFIRM_PAYER"
	RejectPayer      Action = "REJECT_PAYER"
	Accept           Action = "ACCEPT"
	Reject           Action = "REJECT"
	Void             Action = "VOID"
	ConfirmVoid      Action = "CONFIRM_VOID"
	AdminClose       Action = "ADMIN_CLOSE"
	ConfirmAdminVoid Action = "CONFIRM_ADMIN_VOID"

	resource = "SHARED_EXPENSE"
)

var (
	ErrReimbursement          = errors.New("shared expense has a reimbursement")
	ErrReplacementPending     = errors.New("previous shared expense reversal pending")
	ErrUnavailable            = errors.New("shared expense unavailable")
	ErrCommand                = errors.New("invalid shared expense command")
	ErrTransient              = posting.ErrTransientConflict
	ErrDisputeReason          = errors.New("invalid reimbursement dispute reason")
	ErrOpenPaymentLimit       = errors.New("too many open reimbursements")
	ErrState                  = errors.New("shared expense action unavailable in current state")
	ErrAccount                = errors.New("funding account unavailable")
	ErrAmount                 = errors.New("invalid shared expense amount")
	ErrFundingAccountArchived = errors.New("shared expense funding account archived")
	ErrCursor                 = errors.New("invalid shared expense inbox cursor")
	ErrExpenseDate            = errors.New("invalid expense date")
	ErrCategory               = errors.New("expense category unavailable")
)

type MemberParameter struct {
	UserID pgtype.UUID
	Value  int64
	Gift   bool `json:",omitempty"`
}

type Command struct {
	EventBudgetID *pgtype.UUID `json:",omitempty"`
	GoalID        *pgtype.UUID `json:",omitempty"`
	Negative      bool         `json:",omitempty"`
	Action        Action
	ExpenseID     pgtype.UUID
	AccountID     pgtype.UUID
	CategoryID    pgtype.UUID
	PayerID       pgtype.UUID
	Description   string
	Date          string
	TotalMinor    int64
	Method        split.Method
	Members       []MemberParameter
}

type DB interface {
	repository.DB
	BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error)
}

type Service struct {
	db  DB
	now func() time.Time
}

func New(db DB, now func() time.Time) *Service { return &Service{db: db, now: now} }

func (s *Service) Execute(ctx context.Context, scope spaces.AuthorizedSpace, key string, command Command) (pgtype.UUID, error) {
	id, err := s.execute(ctx, scope, key, command)
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return id, ErrTransient
	}
	if command.Action == Void || command.Action == Edit {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "AM106" {
			return id, ErrFundingAccountArchived
		}
	}
	return id, mapDatabaseError(err)
}

func (s *Service) execute(ctx context.Context, scope spaces.AuthorizedSpace, key string, command Command) (pgtype.UUID, error) {
	if scope.Kind() != spaces.KindHousehold || !scope.ActorUserID().Valid {
		return pgtype.UUID{}, ErrUnavailable
	}
	if !idempotency.ValidKey(key) {
		return pgtype.UUID{}, ErrCommand
	}
	if command.Action == AdminClose && scope.Role() != spaces.RoleAdmin {
		return pgtype.UUID{}, spaces.ErrHouseholdForbidden
	}
	if command.EventBudgetID != nil && (command.Action != Register || !command.EventBudgetID.Valid) {
		return pgtype.UUID{}, ErrCommand
	}
	if command.GoalID != nil && (!command.GoalID.Valid || command.Action != Register || command.PayerID != scope.ActorUserID() || len(command.Members) != 0 || command.Method != "") {
		return pgtype.UUID{}, ErrCommand
	}
	date, err := command.normalize()
	if err != nil {
		return pgtype.UUID{}, err
	}
	// ADR-049 amendment: a payer confirmation always names an own funding account.
	fundedByActor := (command.Action == Register || command.Action == Edit) && command.PayerID == scope.ActorUserID()
	if (command.Action == ConfirmPayer || fundedByActor) && !command.AccountID.Valid {
		return pgtype.UUID{}, ErrAccount
	}

	for _, member := range command.Members {
		if member.Gift && (command.Action != Register || command.PayerID != scope.ActorUserID() || member.UserID == command.PayerID) {
			return pgtype.UUID{}, ErrCommand
		}
	}

	fingerprint, err := json.Marshal(struct {
		Household, Actor pgtype.UUID
		Command          Command
	}{scope.SpaceID(), scope.ActorUserID(), command})
	if err != nil {
		return pgtype.UUID{}, err
	}
	hash := sha256.Sum256(fingerprint)

	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return pgtype.UUID{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	q := repository.New(tx)
	mayBeRegistrar := command.Action == Void || command.Action == Edit
	switch command.Action {
	case Edit, Adjust, ConfirmPayer, RejectPayer, Void:
		if err := checkExpensePayer(ctx, q, scope.SpaceID(), scope.ActorUserID(), command.ExpenseID, mayBeRegistrar); err != nil {
			return pgtype.UUID{}, err
		}
	case AcceptEdit, RejectEdit, Accept, Reject, ConfirmVoid:
		allowed, err := q.HasSharedExpenseAllocation(ctx, repository.HasSharedExpenseAllocationParams{
			HouseholdID: scope.SpaceID(), ActorID: scope.ActorUserID(), ExpenseID: command.ExpenseID,
		})
		if err != nil {
			return pgtype.UUID{}, err
		}
		if !allowed {
			return pgtype.UUID{}, ErrUnavailable
		}
	case ConfirmAdminVoid:
		allowed, err := q.HasPersonalAdminVoid(ctx, repository.HasPersonalAdminVoidParams{
			HouseholdID: scope.SpaceID(), ActorID: scope.ActorUserID(), ExpenseID: command.ExpenseID,
		})
		if err != nil {
			return pgtype.UUID{}, err
		}
		if !allowed {
			return pgtype.UUID{}, ErrUnavailable
		}
	}
	if err := lockMembership(ctx, q, scope); err != nil {
		return pgtype.UUID{}, err
	}

	if command.Action == AdminClose {
		member, err := q.GetActiveHouseholdMember(ctx, repository.GetActiveHouseholdMemberParams{
			SpaceID: scope.SpaceID(), UserID: scope.ActorUserID(),
		})
		if err != nil {
			return pgtype.UUID{}, err
		}
		if spaces.Role(member.Role) != spaces.RoleAdmin {
			return pgtype.UUID{}, spaces.ErrHouseholdForbidden
		}
	}

	createsExpense := command.Action == Register || command.Action == Adjust || command.Action == Edit
	status := int16(200)
	operation := "shared_expense.command"
	if createsExpense {
		status = 201
		operation = "shared_expense." + string(command.Action)
	}
	var use goalUse
	if command.GoalID != nil {
		use, err = command.lockGoal(ctx, q, scope)
		if err != nil {
			return pgtype.UUID{}, err
		}
	}
	reservation, replay, err := idempotency.Reserve(ctx, tx, scope.ActorUserID(), operation, resource, key, hash[:], status)
	if err != nil {
		return pgtype.UUID{}, err
	}
	if replay.Valid {
		return replay, tx.Commit(ctx)
	}

	event, err := command.eventForExpense(ctx, q, scope.SpaceID())
	if err != nil {
		return pgtype.UUID{}, err
	}

	// A registrar can replay a successful void or edit after the state changes. For
	// a new command, check the exception under the household lock.
	if mayBeRegistrar {
		allowed, err := q.CanVoidSharedExpense(ctx, repository.CanVoidSharedExpenseParams{
			HouseholdID: scope.SpaceID(), ActorID: scope.ActorUserID(), ExpenseID: command.ExpenseID,
		})
		if err != nil {
			return pgtype.UUID{}, err
		}
		if !allowed {
			return pgtype.UUID{}, ErrUnavailable
		}
	}

	if command.GoalID != nil {
		use, err = command.prepareGoal(ctx, q, scope, use)
		if err != nil {
			return pgtype.UUID{}, err
		}
	}
	params := repository.CommandSharedExpenseParams{
		HouseholdID: scope.SpaceID(), ActorID: scope.ActorUserID(), Action: string(command.Action),
		ExpenseID: command.ExpenseID, AccountID: command.AccountID, CategoryID: command.CategoryID,
	}
	if createsExpense {
		if err := s.validateExpenseDate(ctx, tx, scope.ActorUserID(), date); err != nil {
			return pgtype.UUID{}, err
		}
		if command.Action == Adjust && len(command.Members) == 0 {
			if err := command.loadAdjustmentSplit(ctx, q, scope); err != nil {
				return pgtype.UUID{}, err
			}
		}
		if err := command.allocate(ctx, q, date, &params); err != nil {
			return pgtype.UUID{}, err
		}
	}
	var reversal pgtype.UUID
	if command.Action == AcceptEdit || command.Action == RejectEdit {
		reversal, err = q.PendingEditReversal(ctx, repository.PendingEditReversalParams{
			HouseholdID: scope.SpaceID(), ActorID: scope.ActorUserID(), ExpenseID: command.ExpenseID,
		})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return pgtype.UUID{}, err
		}
	}
	var id pgtype.UUID
	switch command.Action {
	case AdminClose, ConfirmAdminVoid:
		id, err = q.CommandSharedExpenseAdminClosure(ctx, repository.CommandSharedExpenseAdminClosureParams{
			HouseholdID: scope.SpaceID(), ActorID: scope.ActorUserID(), ExpenseID: command.ExpenseID,
			Confirm: command.Action == ConfirmAdminVoid,
		})
	case Adjust:
		id, err = q.RegisterSharedExpenseAdjustment(ctx, repository.RegisterSharedExpenseAdjustmentParams{
			HouseholdID: scope.SpaceID(), ActorID: scope.ActorUserID(), OriginalID: command.ExpenseID,
			Negative: command.Negative, AccountID: command.AccountID, CategoryID: command.CategoryID,
			Description: command.Description, ExpenseDate: params.ExpenseDate, TotalMinor: command.TotalMinor, SplitMethod: string(command.Method),
			MemberIds: params.MemberIds, SplitParameters: params.SplitParameters, Allocations: params.Allocations,
		})
	default:
		id, err = q.CommandSharedExpense(ctx, params)
	}
	if err != nil {
		return pgtype.UUID{}, err
	}

	if err := command.linkEvent(ctx, tx, scope, event, id); err != nil {
		return pgtype.UUID{}, err
	}
	if err := use.commit(ctx, q, id); err != nil {
		return pgtype.UUID{}, err
	}
	for _, member := range command.Members {
		if member.Gift {
			if _, err := q.CommandSharedExpenseGift(ctx, repository.CommandSharedExpenseGiftParams{
				HouseholdID: scope.SpaceID(), ActorID: scope.ActorUserID(), ExpenseID: id,
				ParticipantID: member.UserID, CategoryID: command.CategoryID,
			}); err != nil {
				return pgtype.UUID{}, err
			}
		}
	}

	// Record both sides with the existing audit vocabulary and outbox contract.
	if command.Action == Edit {
		if err := recordChange(ctx, tx, Void, scope, command.ExpenseID); err != nil {
			return pgtype.UUID{}, err
		}
	}
	if reversal.Valid {
		if err := recordChange(ctx, tx, ConfirmVoid, scope, reversal); err != nil {
			return pgtype.UUID{}, err
		}
	}
	if command.Action != AdminClose && command.Action != ConfirmAdminVoid {
		if err := recordChange(ctx, tx, command.Action, scope, id); err != nil {
			return pgtype.UUID{}, err
		}
	}
	if err := idempotency.Complete(ctx, tx, scope.ActorUserID(), resource, reservation, id, status); err != nil {
		return pgtype.UUID{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return pgtype.UUID{}, err
	}
	return id, nil
}

// Household routes first authorize active membership in RequireSpace.
func lockMembership(ctx context.Context, q *repository.Queries, scope spaces.AuthorizedSpace) error {
	if err := lockHousehold(ctx, q, scope.SpaceID()); err != nil {
		return err
	}
	_, err := q.GetActiveHouseholdMember(ctx, repository.GetActiveHouseholdMemberParams{
		SpaceID: scope.SpaceID(), UserID: scope.ActorUserID(),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrUnavailable
	}
	return err
}

func lockHousehold(ctx context.Context, q *repository.Queries, household pgtype.UUID) error {
	id, err := q.LockHousehold(ctx, household)
	if err == nil && !id.Valid {
		return ErrUnavailable
	}
	return err
}

func (c *Command) normalize() (time.Time, error) {
	switch c.Action {
	case Edit, Register, Adjust:
		if ((c.Action == Register || c.Action == Edit) && (c.ExpenseID.Valid != (c.Action == Edit) || c.Negative || (len(c.Members) == 0 && c.GoalID == nil))) ||
			(c.Action == Adjust && (!c.ExpenseID.Valid || !c.AccountID.Valid || (len(c.Members) == 0 && c.Method != ""))) ||
			!c.PayerID.Valid || len(c.Members) > spaces.MaxActiveHouseholdMembers || !utf8.ValidString(c.Description) {
			return time.Time{}, ErrCommand
		}
		c.Description = strings.TrimSpace(c.Description)
		if c.Description == "" || utf8.RuneCountInString(c.Description) > 500 || strings.ContainsRune(c.Description, 0) {
			return time.Time{}, ErrCommand
		}
		day, err := time.Parse(time.DateOnly, c.Date)
		if err != nil || day.Year() < 1900 || day.Year() > 9999 {
			return time.Time{}, ErrExpenseDate
		}
		c.Members = slices.Clone(c.Members)
		slices.SortFunc(c.Members, func(a, b MemberParameter) int {
			return bytes.Compare(a.UserID.Bytes[:], b.UserID.Bytes[:])
		})
		for index, member := range c.Members {
			if !member.UserID.Valid || (index > 0 && member.UserID == c.Members[index-1].UserID) {
				return time.Time{}, ErrCommand
			}
		}
		return day, nil
	case ConfirmPayer, RejectPayer, Accept, Reject, AcceptEdit, RejectEdit, Void, ConfirmVoid, AdminClose, ConfirmAdminVoid:
		if c.ExpenseID.Valid {
			return time.Time{}, nil
		}
	}
	return time.Time{}, ErrCommand
}

func (c Command) allocate(ctx context.Context, q *repository.Queries, date time.Time, p *repository.CommandSharedExpenseParams) error {
	values := make(map[pgtype.UUID]int64, len(c.Members))
	ids := make([]pgtype.UUID, 0, len(c.Members))
	for _, member := range c.Members {
		values[member.UserID] = member.Value
		ids = append(ids, member.UserID)
	}
	ordered, err := q.ListSharedExpenseMemberOrder(ctx, repository.ListSharedExpenseMemberOrderParams{SpaceID: p.HouseholdID, MemberIds: ids})
	if err != nil {
		return err
	}
	if len(ordered) != len(ids) {
		return ErrCommand
	}

	payerIndex := -1
	weights := make([]int64, len(ordered))
	for index, id := range ordered {
		if id == c.PayerID {
			payerIndex = index
		}
		weights[index] = values[id]
	}

	allocations, err := split.Allocate(c.TotalMinor, c.Method, weights, payerIndex)
	if err != nil {
		return ErrCommand
	}

	if payerIndex < 0 || allocations[payerIndex] == 0 {
		for _, member := range c.Members {
			if member.Gift {
				p.CategoryID = pgtype.UUID{}
				break
			}
		}
	}
	p.PayerID = c.PayerID
	p.Description = pgtype.Text{String: c.Description, Valid: true}
	p.ExpenseDate = pgtype.Date{Time: date, Valid: true}
	p.TotalMinor = pgtype.Int8{Int64: c.TotalMinor, Valid: true}
	p.SplitMethod = pgtype.Text{String: string(c.Method), Valid: true}
	p.MemberIds, p.SplitParameters, p.Allocations = ordered, weights, allocations
	return nil
}

func mapDatabaseError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, idempotency.ErrPurged) {
		return ErrTransient
	}
	err = posting.MapError(err)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return err
	}
	switch pgErr.Code {
	case "AM107", "AM130":
		return ErrUnavailable
	case "AM102", "AM109":
		return ErrAmount
	case "AM105", "AM106", "AM113", "AM135":
		return ErrAccount
	case "AM111":
		return ErrExpenseDate
	case "AM114":
		return ErrCategory
	case "AM134":
		return spaces.ErrHouseholdForbidden
	case "AM132", "23514":
		return ErrCommand
	case "AM162":
		return ErrReimbursement
	case "AM163":
		return ErrReplacementPending
	case "AM161":
		return ErrOpenPaymentLimit
	case "AM131", "AM133":
		return ErrState
	default:
		return err
	}
}

func (s *Service) validateExpenseDate(ctx context.Context, tx pgx.Tx, actor pgtype.UUID, date time.Time) error {
	zone, err := identity.TimeZone(ctx, tx, actor)
	if err != nil {
		return err
	}
	location, err := time.LoadLocation(zone)
	if err != nil {
		return err
	}
	local := s.now().In(location)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
	if date.After(today) {
		return ErrExpenseDate
	}
	return nil
}

func recordChange(ctx context.Context, tx pgx.Tx, action Action, scope spaces.AuthorizedSpace, id pgtype.UUID) error {
	actions := map[Action]audit.Action{
		Edit: audit.ActionSharedExpenseRegistered, AcceptEdit: audit.ActionSharedExpenseAllocationAccepted, RejectEdit: audit.ActionSharedExpenseAllocationRejected,
		Register: audit.ActionSharedExpenseRegistered, ConfirmPayer: audit.ActionSharedExpensePayerConfirmed,
		RejectPayer: audit.ActionSharedExpensePayerRejected, Accept: audit.ActionSharedExpenseAllocationAccepted,
		Reject: audit.ActionSharedExpenseAllocationRejected, Void: audit.ActionSharedExpenseVoidRequested,
		ConfirmVoid: audit.ActionSharedExpenseAllocationVoidConfirmed,
	}
	if action != Adjust {
		if err := audit.Record(ctx, tx, audit.Event{
			Action: actions[action], ResourceType: audit.ResourceSharedExpense, ResourceID: id,
			ActorUserID: scope.ActorUserID(), SpaceID: scope.SpaceID(),
		}); err != nil {
			return err
		}
	}
	payload, err := json.Marshal(struct {
		ExpenseID   string `json:"expense_id"`
		HouseholdID string `json:"household_id"`
	}{id.String(), scope.SpaceID().String()})
	if err != nil {
		return err
	}
	return repository.New(tx).InsertOutboxEvent(ctx, repository.InsertOutboxEventParams{
		EventType: "household.shared_expense.changed", AggregateType: "shared_expense",
		AggregatePublicID: id, Payload: payload,
	})
}

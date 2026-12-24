package transactions

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/audit"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/idempotency"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/posting"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	"github.com/oscar503sv/amuniva/backend/internal/transactions/internal/repository"
	"golang.org/x/text/unicode/norm"
)

var (
	ErrAlreadyReversed       = errors.New("transaction already reversed")
	ErrSharedExpenseReversal = errors.New("shared expense must be reversed through its household")
	ErrNotReversible         = errors.New("transaction cannot be reversed")
)

type ValidationError string

func (e ValidationError) Error() string { return "invalid transaction field: " + string(e) }

type Movement struct {
	EventBudgetID        *string               `json:"eventBudgetId,omitempty"`
	ID                   string                `json:"id"`
	Type                 string                `json:"type"`
	AccountID            string                `json:"accountId"`
	CounterAccountID     *string               `json:"counterAccountId"`
	CategoryID           *string               `json:"categoryId"`
	Amount               string                `json:"amount"`
	Currency             string                `json:"currency"`
	EffectiveDate        string                `json:"effectiveDate"`
	Description          *string               `json:"description"`
	ReversalOf           *string               `json:"reversalOf"`
	ReversedBy           *string               `json:"reversedBy"`
	ObligationPayment    *ObligationPayment    `json:"obligationPayment"`
	Adjustment           *Adjustment           `json:"adjustment"`
	LoanPayment          *LoanPayment          `json:"loanPayment"`
	ReceivableCollection *ReceivableCollection `json:"receivableCollection"`
	InstallmentPlan      *InstallmentPlan      `json:"installmentPlan"`
	SharedExpense        *SharedExpenseLink    `json:"sharedExpense,omitempty"`
	GoalUse              *MovementGoalUse      `json:"goalUse,omitempty"`
	CreatedAt            time.Time             `json:"createdAt"`
}

// MarshalJSON keeps the API account nullable for a share settled against a
// household system account. Ordinary movements always have a financial account.
func (m Movement) MarshalJSON() ([]byte, error) {
	type movementJSON Movement
	var account *string
	if m.AccountID != "" {
		account = &m.AccountID
	}
	return json.Marshal(struct {
		movementJSON
		AccountID *string `json:"accountId"`
	}{movementJSON(m), account})
}

type SharedExpenseLink struct {
	ExpenseID   string `json:"expenseId"`
	HouseholdID string `json:"householdId"`
}

type Adjustment struct {
	Direction string `json:"direction"`
}

type LoanPayment struct {
	Principal  string  `json:"principal"`
	Interest   string  `json:"interest"`
	Fees       string  `json:"fees"`
	CategoryID *string `json:"categoryId"`
}

type ReceivableCollection struct {
	Principal  string  `json:"principal"`
	Interest   string  `json:"interest"`
	CategoryID *string `json:"categoryId"`
}

type ObligationPayment struct {
	OccurrenceID   string `json:"occurrenceId"`
	ObligationID   string `json:"obligationId"`
	ObligationName string `json:"obligationName"`
	DueDate        string `json:"dueDate"`
}

type MovementKind string

const (
	MovementIncome               MovementKind = "INCOME"
	MovementExpense              MovementKind = "EXPENSE"
	MovementTransfer             MovementKind = "TRANSFER"
	MovementCardPayment          MovementKind = "CARD_PAYMENT"
	MovementBalanceAdjustment    MovementKind = "ADJUSTMENT"
	MovementLoanPayment          MovementKind = "LOAN_PAYMENT"
	MovementLoanDisbursement     MovementKind = "LOAN_DISBURSEMENT"
	MovementReceivableCollection MovementKind = "RECEIVABLE_COLLECTION"
)

func (kind MovementKind) Valid() bool {
	switch kind {
	case MovementIncome, MovementExpense, MovementTransfer, MovementCardPayment:
		return true
	default:
		return false
	}
}

func (kind MovementKind) hasCounterAccount() bool {
	return kind == MovementTransfer || kind == MovementCardPayment
}

type CreateMovement struct {
	EventBudgetID    *string      `json:"eventBudgetId"`
	Type             MovementKind `json:"type"`
	AccountID        string       `json:"accountId"`
	CounterAccountID *string      `json:"counterAccountId"`
	CategoryID       *string      `json:"categoryId"`
	Amount           string       `json:"amount"`
	EffectiveDate    string       `json:"effectiveDate"`
	Description      *string      `json:"description"`
}

type movementTxDB interface {
	BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error)
}

type MovementDB interface {
	movementTxDB
	repository.DB
}

type Movements struct {
	db  MovementDB
	now func() time.Time
}

func NewMovements(db MovementDB, now func() time.Time) *Movements {
	return &Movements{db: db, now: now}
}

func ParseID(raw string) pgtype.UUID {
	var id pgtype.UUID
	if len(raw) != 36 || id.Scan(raw) != nil || id.String() != raw {
		return pgtype.UUID{}
	}
	return id
}

func optionalID(id pgtype.UUID) *string {
	if !id.Valid {
		return nil
	}
	value := id.String()
	return &value
}

func movement(row repository.MovementRow, today time.Time) Movement {
	var description *string
	if row.Description.Valid {
		description = &row.Description.String
	}
	var obligationPayment *ObligationPayment
	if row.ObligationOccurrencePublicID.Valid && row.ObligationPublicID.Valid && row.ObligationName.Valid && row.ObligationDueDate.Valid {
		obligationPayment = &ObligationPayment{
			OccurrenceID: row.ObligationOccurrencePublicID.String(), ObligationID: row.ObligationPublicID.String(),
			ObligationName: row.ObligationName.String, DueDate: row.ObligationDueDate.Time.Format(time.DateOnly),
		}
	}
	var adjustment *Adjustment
	if row.AdjustmentDirection != "" {
		adjustment = &Adjustment{Direction: row.AdjustmentDirection}
	}
	var loanPayment *LoanPayment
	if row.LoanPrincipalMinor.Valid && row.LoanInterestMinor.Valid && row.LoanFeesMinor.Valid {
		exponent := int(row.MinorUnits)
		loanPayment = &LoanPayment{
			Principal:  money.Format(row.LoanPrincipalMinor.Int64, exponent),
			Interest:   money.Format(row.LoanInterestMinor.Int64, exponent),
			Fees:       money.Format(row.LoanFeesMinor.Int64, exponent),
			CategoryID: optionalID(row.LoanCategoryPublicID),
		}
	}
	var receivableCollection *ReceivableCollection
	if row.ReceivablePrincipalMinor.Valid && row.ReceivableInterestMinor.Valid {
		exponent := int(row.MinorUnits)
		receivableCollection = &ReceivableCollection{
			Principal:  money.Format(row.ReceivablePrincipalMinor.Int64, exponent),
			Interest:   money.Format(row.ReceivableInterestMinor.Int64, exponent),
			CategoryID: optionalID(row.ReceivableCategoryPublicID),
		}
	}
	return Movement{
		EventBudgetID: optionalID(row.EventBudgetID), ID: row.PublicID.String(), Type: row.Kind, AccountID: row.PrimaryAccountID.String(),
		CounterAccountID: optionalID(row.OtherAccountID), CategoryID: optionalID(row.CategoryPublicID), Amount: money.Format(row.AmountMinor, int(row.MinorUnits)),
		Currency: row.CurrencyCode, EffectiveDate: row.EffectiveDate.Time.Format(time.DateOnly),
		Description: description, ReversalOf: optionalID(row.ReversalOfPublicID),
		ReversedBy: optionalID(row.ReversedByPublicID), ObligationPayment: obligationPayment, Adjustment: adjustment,
		LoanPayment: loanPayment, ReceivableCollection: receivableCollection,
		InstallmentPlan: installmentPlanFromRow(row, today), CreatedAt: row.CreatedAt.Time.UTC(),
	}
}

func (s *Movements) List(ctx context.Context, space spaces.AuthorizedSpace, filter ListFilter, cursor pgtype.UUID, limit int32) ([]Movement, error) {
	if !space.IsPersonalOwner() {
		return nil, spaces.ErrSpaceNotFound
	}
	if limit < 1 || limit > 101 {
		return nil, ValidationError("limit")
	}
	if err := filter.Validate(); err != nil {
		return nil, err
	}
	var result []Movement
	err := pgx.BeginTxFunc(ctx, s.db, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		result, err = s.listHistory(ctx, tx, space, filter, cursor, limit)
		return err
	})
	return result, err
}

func (s *Movements) Get(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID) (Movement, error) {
	if !space.IsPersonalOwner() || !id.Valid {
		return Movement{}, spaces.ErrSpaceNotFound
	}
	row, err := getMovement(ctx, s.db, space, id)
	if errors.Is(err, spaces.ErrSpaceNotFound) {
		share, err := repository.GetSharedMovement(ctx, s.db, space, id)
		if err != nil {
			return Movement{}, err
		}
		return sharedMovement(share), nil
	}
	if err != nil {
		return Movement{}, err
	}
	today, err := s.todayFor(ctx, s.db, space)
	if err != nil {
		return Movement{}, err
	}
	result := movement(row, today)
	if result.Type == string(MovementExpense) && result.ReversedBy == nil {
		result.GoalUse, err = s.goalUseDetails(ctx, space, id, int(row.MinorUnits))
		if err != nil {
			return Movement{}, err
		}
	}
	return result, nil
}

func getMovement(ctx context.Context, db repository.DB, space spaces.AuthorizedSpace, id pgtype.UUID) (repository.MovementRow, error) {
	row, err := repository.GetMovement(ctx, db, space, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return row, spaces.ErrSpaceNotFound
	}
	return row, err
}

func validateCreate(input CreateMovement, exponent int) (repository.NewMovement, error) {
	var result repository.NewMovement
	if !input.Type.Valid() {
		return result, ValidationError("type")
	}
	if input.EventBudgetID != nil {
		result.EventBudget = ParseID(*input.EventBudgetID)
		if input.Type != MovementExpense || !result.EventBudget.Valid {
			return result, ValidationError("eventBudgetId")
		}
	}
	result.Kind = string(input.Type)
	result.Account = ParseID(input.AccountID)
	if !result.Account.Valid {
		return result, ValidationError("accountId")
	}
	if err := validateAccountPairFields(input, &result); err != nil {
		return result, err
	}
	if input.CategoryID != nil {
		result.Category = ParseID(*input.CategoryID)
		if !result.Category.Valid {
			return result, ValidationError("categoryId")
		}
	}
	amount, err := money.Parse(input.Amount, exponent)
	if err != nil || amount <= 0 {
		return result, ValidationError("amount")
	}
	result.Amount = amount
	day, err := time.Parse(time.DateOnly, input.EffectiveDate)
	if err != nil || day.Format(time.DateOnly) != input.EffectiveDate || input.EffectiveDate < "1970-01-01" {
		return result, ValidationError("effectiveDate")
	}
	result.Date = pgtype.Date{Time: day, Valid: true}
	if input.Description != nil {
		result.Description, err = validateDescription(*input.Description)
	}
	return result, err
}

func validateDescription(raw string) (pgtype.Text, error) {
	description, err := NormalizeDescription(raw)
	if err != nil {
		return pgtype.Text{}, err
	}
	return pgtype.Text{String: description, Valid: true}, nil
}

// NormalizeDescription applies the movement description rules: valid UTF-8,
// only graphic runes, NFC normalization, trimmed edges, and 1 to 500 runes.
func NormalizeDescription(raw string) (string, error) {
	if !utf8.ValidString(raw) {
		return "", ValidationError("description")
	}
	for _, r := range raw {
		if !unicode.IsGraphic(r) {
			return "", ValidationError("description")
		}
	}
	description := strings.TrimSpace(norm.NFC.String(raw))
	if description == "" || utf8.RuneCountInString(description) > 500 {
		return "", ValidationError("description")
	}
	return description, nil
}

func validateNotFuture(date, today string) error {
	if date > today {
		return ValidationError("effectiveDate")
	}
	return nil
}

func profileDate(now time.Time, zone string) (string, error) {
	location, err := time.LoadLocation(zone)
	if err != nil {
		return "", err
	}
	return now.In(location).Format(time.DateOnly), nil
}

func (s *Movements) Create(ctx context.Context, space spaces.AuthorizedSpace, key string, input CreateMovement) (Movement, error) {
	return s.write(ctx, space, key, "financial_transaction.create", audit.ActionFinancialTransactionRecorded,
		func(tx pgx.Tx, currency, today string) (writeCommand, error) {
			exponent, err := repository.CurrencyExponent(ctx, tx, currency)
			if err != nil {
				return writeCommand{}, err
			}
			validated, err := validateCreate(input, exponent)
			if err != nil {
				return writeCommand{}, err
			}
			return writeCommand{canonical: validated, run: func() (pgtype.UUID, error) {
				id, err := runCreate(ctx, tx, space, validated, input.EffectiveDate, today)
				if err == nil && validated.EventBudget.Valid {
					err = SetEventBudget(ctx, tx, space, validated.EventBudget, id, true)
				}
				return id, err
			}}, nil
		})
}

func runCreate(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, validated repository.NewMovement, date, today string) (pgtype.UUID, error) {
	if err := validateNotFuture(date, today); err != nil {
		return pgtype.UUID{}, err
	}
	if MovementKind(validated.Kind).hasCounterAccount() {
		return recordPairedMovement(ctx, tx, space, validated)
	}
	allowed, err := repository.IsAccountAllowed(ctx, tx, space, validated.Account, validated.Kind)
	if err != nil {
		return pgtype.UUID{}, err
	}
	if !allowed {
		return pgtype.UUID{}, ValidationError("accountId")
	}
	return repository.RecordMovement(ctx, tx, space, validated)
}

func (s *Movements) Reverse(ctx context.Context, space spaces.AuthorizedSpace, key string, id pgtype.UUID) (Movement, error) {
	if !id.Valid {
		return Movement{}, spaces.ErrSpaceNotFound
	}
	return s.write(ctx, space, key, "financial_transaction.reverse", audit.ActionFinancialTransactionReversed,
		func(tx pgx.Tx, _, today string) (writeCommand, error) {
			original, err := getMovement(ctx, tx, space, id)
			if errors.Is(err, spaces.ErrSpaceNotFound) {
				shared, lookupErr := repository.IsPersonalSharedExpenseEntry(ctx, tx, space, id)
				if lookupErr != nil {
					return writeCommand{}, lookupErr
				}
				if shared {
					return writeCommand{}, ErrSharedExpenseReversal
				}
			}
			if err != nil {
				return writeCommand{}, err
			}
			day, err := time.Parse(time.DateOnly, today)
			if err != nil {
				return writeCommand{}, err
			}
			return writeCommand{canonical: id.String(), run: func() (pgtype.UUID, error) {
				kind := MovementKind(original.Kind)
				if !kind.Valid() && kind != MovementBalanceAdjustment &&
					kind != MovementLoanPayment && kind != MovementLoanDisbursement &&
					kind != MovementReceivableCollection {
					return pgtype.UUID{}, ErrNotReversible
				}
				if original.ReversedByPublicID.Valid {
					return pgtype.UUID{}, ErrAlreadyReversed
				}
				var goalUse bool
				if kind == MovementExpense {
					goalUse, err = lockGoalUseForReversal(ctx, tx, space, id, original.PrimaryAccountID)
					if err != nil {
						return pgtype.UUID{}, err
					}
				}
				if kind == MovementExpense || kind == MovementCardPayment || kind == MovementLoanPayment {
					// Metadata and posting acquire accounts before locking the movement.
					if _, err := repository.LockAccountPair(ctx, tx, space, original.PrimaryAccountID, original.OtherAccountID); err != nil {
						return pgtype.UUID{}, err
					}
					if err := reopenPaidOccurrence(ctx, tx, space, id); err != nil {
						return pgtype.UUID{}, err
					}
				}
				if goalUse {
					return repository.ReverseMovement(ctx, tx, space, id, pgtype.Date{Time: day, Valid: true})
				}
				if kind.hasCounterAccount() {
					return reversePairedMovement(ctx, tx, space, original, pgtype.Date{Time: day, Valid: true})
				}
				if kind == MovementBalanceAdjustment {
					movementID, err := repository.ReverseMovement(ctx, tx, space, id, pgtype.Date{Time: day, Valid: true})
					var pgErr *pgconn.PgError
					if errors.As(err, &pgErr) && pgErr.Code == "AM106" {
						return pgtype.UUID{}, ErrAdjustmentAccountArchived
					}
					return movementID, err
				}
				if kind == MovementLoanPayment || kind == MovementLoanDisbursement {
					movementID, err := repository.ReverseMovement(ctx, tx, space, id, pgtype.Date{Time: day, Valid: true})
					return movementID, mapLoanMovementError(err)
				}
				if kind == MovementReceivableCollection {
					movementID, err := repository.ReverseMovement(ctx, tx, space, id, pgtype.Date{Time: day, Valid: true})
					return movementID, mapReceivableCollectionError(err)
				}
				// Reversal requires the original account to stay active and to
				// match the original movement kind: assets for income, assets or
				// liabilities for expenses (including credit card purchases).
				allowed, err := repository.IsAccountAllowed(ctx, tx, space, original.PrimaryAccountID, original.Kind)
				if err != nil {
					return pgtype.UUID{}, err
				}
				if !allowed {
					return pgtype.UUID{}, ValidationError("accountId")
				}
				return repository.ReverseMovement(ctx, tx, space, id, pgtype.Date{Time: day, Valid: true})
			}}, nil
		})
}

type writeCommand struct {
	canonical any
	run       func() (pgtype.UUID, error)
	result    func(Movement, int64, bool) error
}

type prepareWrite func(pgx.Tx, string, string) (writeCommand, error)

func (s *Movements) write(ctx context.Context, space spaces.AuthorizedSpace, key, operation string, action audit.Action, prepare prepareWrite) (Movement, error) {
	return writeMovement(ctx, s.db, s.now, space, key, operation, action, prepare)
}

func writeMovement(ctx context.Context, db movementTxDB, now func() time.Time, space spaces.AuthorizedSpace, key, operation string, action audit.Action, prepare prepareWrite) (Movement, error) {
	if !space.IsPersonalOwner() {
		return Movement{}, spaces.ErrSpaceNotFound
	}
	if !idempotency.ValidKey(key) {
		return Movement{}, ValidationError("Idempotency-Key")
	}
	for {
		result, err := writeMovementOnce(ctx, db, now, space, key, operation, action, prepare)
		if !errors.Is(err, idempotency.ErrPurged) {
			return result, mapPostingError(err)
		}
		if err := ctx.Err(); err != nil {
			return Movement{}, err
		}
	}
}

func writeMovementOnce(ctx context.Context, db movementTxDB, now func() time.Time, space spaces.AuthorizedSpace, key, operation string, action audit.Action, prepare prepareWrite) (Movement, error) {
	tx, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return Movement{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	currency, err := space.LockPersonalOwner(ctx, tx)
	if err != nil {
		return Movement{}, err
	}
	zone, err := identity.TimeZone(ctx, tx, space.ActorUserID())
	if err != nil {
		return Movement{}, err
	}
	today, err := profileDate(now(), zone)
	if err != nil {
		return Movement{}, err
	}
	command, err := prepare(tx, currency, today)
	if err != nil {
		return Movement{}, err
	}
	payload, err := json.Marshal(struct {
		Space   string
		Request any
	}{Space: space.SpaceID().String(), Request: command.canonical})
	if err != nil {
		return Movement{}, err
	}
	hash := sha256.Sum256(payload)
	resource := audit.ResourceFinancialTransaction
	reservation, id, err := idempotency.Reserve(ctx, tx, space.ActorUserID(), operation, string(resource), key, hash[:], 201)
	if err != nil {
		return Movement{}, err
	}
	replay := id.Valid
	if !replay {
		id, err = command.run()
		if err != nil {
			return Movement{}, err
		}
		if err := audit.Record(ctx, tx, audit.Event{
			ActorUserID: space.ActorUserID(), SpaceID: space.SpaceID(), ResourceID: id, Action: action, ResourceType: resource,
		}); err != nil {
			return Movement{}, err
		}
		if err := idempotency.Complete(ctx, tx, space.ActorUserID(), string(resource), reservation, id, 201); err != nil {
			return Movement{}, err
		}
	}
	row, err := getMovement(ctx, tx, space, id)
	if err != nil {
		return Movement{}, err
	}
	todayDate, err := time.Parse(time.DateOnly, today)
	if err != nil {
		return Movement{}, err
	}
	result := movement(row, todayDate)
	// A subsequent reversal must not change the original creation response.
	result.ReversedBy = nil
	if command.result != nil {
		if err := command.result(result, reservation, replay); err != nil {
			return Movement{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Movement{}, err
	}
	return result, nil
}

func mapPostingError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "AM102", "AM109":
			return ValidationError("amount")
		case "AM104", "AM105", "AM106", "AM113":
			return ValidationError("accountId")
		case "AM107":
			return spaces.ErrSpaceNotFound
		case "AM108":
			return ErrAlreadyReversed
		case "AM114":
			return ValidationError("categoryId")
		case "AM170":
			return ErrGoalUseAccountArchived
		case "AM171":
			return ErrGoalUseGoalArchived
		case "AM172":
			return ErrGoalUseNoEarmark
		case "AM174":
			return ErrGoalUseInsufficientAvailable
		case "AM121":
			return ValidationError("accountId")
		}
	}
	return posting.MapError(err)
}

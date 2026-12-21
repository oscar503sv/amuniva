package ledger

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/audit"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/loan"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/idempotency"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/posting"
	"github.com/oscar503sv/amuniva/backend/internal/ledger/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/skins"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	"golang.org/x/text/unicode/norm"
)

var (
	ErrInsufficientCash      = posting.ErrInsufficientCash
	ErrReceivableOverpayment = posting.ErrReceivableOverpayment
	ErrTransientConflict     = posting.ErrTransientConflict
	ErrAccountNotFound       = spaces.ErrSpaceNotFound
	ErrIdempotencyConflict   = idempotency.ErrConflict
)

type ValidationError string

func (e ValidationError) Error() string { return "invalid account field: " + string(e) }

type AccountType string

func (t AccountType) class() AccountClass {
	switch t {
	case "CASH", "BANK", "OTHER_ASSET", "RECEIVABLE":
		return ClassAsset
	case "CREDIT_CARD", "OTHER_LIABILITY", "LOAN", "INFORMAL_DEBT":
		return ClassLiability
	default:
		return ""
	}
}

type CreditCardMetadata struct {
	Limit         *string `json:"limit"`
	StatementDay  *int16  `json:"statementDay"`
	PaymentDueDay *int16  `json:"paymentDueDay"`
}

type CreditCard struct {
	CreditCardMetadata
	Color string `json:"color"`
}

type InstallmentSummary struct {
	MonthlyDue          string `json:"monthlyDue"`
	ActivePlans         int    `json:"activePlans"`
	PendingAmount       string `json:"pendingAmount"`
	PendingInstallments int    `json:"pendingInstallments"`
}

type CreditCardInput struct {
	CreditCardMetadata
	Color *string `json:"color"`
}

type Account struct {
	ID                     string              `json:"id"`
	Name                   string              `json:"name"`
	Type                   AccountType         `json:"type"`
	Class                  AccountClass        `json:"class"`
	Status                 string              `json:"status"`
	IncludeInOverview      bool                `json:"includeInOverview"`
	Currency               string              `json:"currency"`
	Balance                string              `json:"balance"`
	Earmarked              *string             `json:"earmarked"`
	Available              *string             `json:"available"`
	EarmarksOverdrawn      bool                `json:"earmarksOverdrawn"`
	OpeningBalanceEditable bool                `json:"openingBalanceEditable"`
	CreditCard             *CreditCard         `json:"creditCard"`
	Installments           *InstallmentSummary `json:"installments"`
	PaymentObligationID    *string             `json:"paymentObligationId"`
	CreatedAt              time.Time           `json:"createdAt"`
}

type CreateAccount struct {
	Name              string           `json:"name"`
	Type              AccountType      `json:"type"`
	OpeningBalance    string           `json:"openingBalance"`
	IncludeInOverview *bool            `json:"includeInOverview"`
	CreditCard        *CreditCardInput `json:"creditCard"`
	Loan              *LoanInput       `json:"loan"`
	Receivable        *ReceivableInput `json:"receivable"`
}

type AccountDB interface {
	repository.DB
	BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error)
}

type Accounts struct {
	db  AccountDB
	now func() time.Time
}

func NewAccounts(db AccountDB) *Accounts { return NewAccountsWithClock(db, time.Now) }

func NewAccountsWithClock(db AccountDB, now func() time.Time) *Accounts {
	if now == nil {
		now = time.Now
	}
	return &Accounts{db: db, now: now}
}

func CanAccessAccounts(space spaces.AuthorizedSpace) bool {
	return space.IsPersonalOwner()
}

func (s *Accounts) List(ctx context.Context, space spaces.AuthorizedSpace, status string) ([]Account, error) {
	if !CanAccessAccounts(space) {
		return nil, ErrAccountNotFound
	}
	switch status {
	case "ACTIVE", "ARCHIVED", "ALL":
	default:
		return nil, ValidationError("status")
	}
	rows, err := repository.ListAccounts(ctx, s.db, space, status)
	if err != nil {
		return nil, err
	}
	items := make([]Account, len(rows))
	for i, row := range rows {
		item, err := accountFromRow(row)
		if err != nil {
			return nil, err
		}
		items[i] = item
	}
	return items, nil
}

func (s *Accounts) Get(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID) (Account, error) {
	if !CanAccessAccounts(space) || !id.Valid {
		return Account{}, ErrAccountNotFound
	}
	var account Account
	err := pgx.BeginTxFunc(ctx, s.db, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		account, err = s.getAccount(ctx, tx, space, id)
		return err
	})
	return account, posting.MapTransientConflict(err)
}

func (s *Accounts) getAccount(ctx context.Context, db repository.DB, space spaces.AuthorizedSpace, id pgtype.UUID) (Account, error) {
	row, err := repository.GetAccount(ctx, db, space, id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Account{}, ErrAccountNotFound
	case err != nil:
		return Account{}, err
	default:
		account, err := accountFromRow(row)
		if err != nil || account.Type != "CREDIT_CARD" {
			return account, err
		}
		summary, err := s.installmentSummary(ctx, db, space, id, int(row.MinorUnits))
		if err != nil {
			return Account{}, err
		}
		account.Installments = summary
		obligationID, err := repository.FindActiveCardPaymentObligation(ctx, db, space, id)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return Account{}, err
		}
		if err == nil && obligationID.Valid {
			value := obligationID.String()
			account.PaymentObligationID = &value
		}
		return account, nil
	}
}

func (s *Accounts) installmentSummary(ctx context.Context, db repository.DB, space spaces.AuthorizedSpace, cardID pgtype.UUID, exponent int) (*InstallmentSummary, error) {
	today, err := s.todayFor(ctx, db, space)
	if err != nil {
		return nil, err
	}
	plans, err := repository.ListCardInstallmentPlans(ctx, db, space, cardID)
	if err != nil {
		return nil, err
	}
	summary := &InstallmentSummary{}
	var pendingAmount int64
	installmentPlans := make([]loan.InstallmentPlan, 0, len(plans))
	for _, row := range plans {
		var rate *int32
		if row.AnnualRateE4.Valid {
			value := row.AnnualRateE4.Int32
			rate = &value
		}
		plan := loan.InstallmentPlan{
			Total: row.AmountMinor, Installment: row.InstallmentMinor,
			Count: int(row.InstallmentCount), RateE4: rate,
			FirstDate: row.FirstInstallmentDate.Time,
		}
		installmentPlans = append(installmentPlans, plan)
		state := plan.Evaluate(today)
		if state.Pending > 0 {
			summary.ActivePlans++
			summary.PendingInstallments += state.Pending
			pendingAmount, err = addInstallmentMinor(pendingAmount, state.PendingMinor)
			if err != nil {
				return nil, err
			}
		}
	}
	monthlyDue, _, err := loan.SumDueInMonth(installmentPlans, today.Year(), today.Month())
	if err != nil {
		return nil, err
	}
	summary.MonthlyDue = money.Format(monthlyDue, exponent)
	summary.PendingAmount = money.Format(pendingAmount, exponent)
	return summary, nil
}

func addInstallmentMinor(total, value int64) (int64, error) {
	if value > 0 && total > math.MaxInt64-value {
		return 0, errors.New("installment summary overflow")
	}
	return total + value, nil
}

func accountFromRow(row repository.AccountRow) (Account, error) {
	// Both totals are nonnegative BIGINTs, so their difference always fits int64.
	if row.DebitTotalMinor < 0 || row.CreditTotalMinor < 0 {
		return Account{}, errors.New("invalid ledger account totals")
	}
	balance := row.DebitTotalMinor - row.CreditTotalMinor
	if row.LedgerClass == string(ClassLiability) {
		balance = -balance
	}
	exponent := int(row.MinorUnits)
	account := Account{
		ID: row.ID.String(), Name: row.Name, Type: AccountType(row.Kind), Class: AccountClass(row.LedgerClass),
		Status: row.Status, Currency: row.CurrencyCode, IncludeInOverview: row.IncludeInOverview,
		CreatedAt: row.CreatedAt.Time.UTC(), Balance: money.Format(balance, exponent),
		OpeningBalanceEditable: row.OpeningBalanceEditable,
		EarmarksOverdrawn:      row.EarmarkedMinor > 0 && row.EarmarkedMinor > balance,
	}
	switch account.Type {
	case "BANK", "CASH", "OTHER_ASSET":
		earmarked := money.Format(row.EarmarkedMinor, exponent)
		account.Earmarked, account.Available = &earmarked, &row.Available
	}
	if account.Type == "CREDIT_CARD" {
		card := &CreditCard{Color: row.CardColor.String}
		if row.CreditLimitMinor.Valid {
			limit := money.Format(row.CreditLimitMinor.Int64, exponent)
			card.Limit = &limit
		}
		if row.StatementDay.Valid {
			card.StatementDay = &row.StatementDay.Int16
		}
		if row.DueDay.Valid {
			card.PaymentDueDay = &row.DueDay.Int16
		}
		account.CreditCard = card
	}
	return account, nil
}

func normalizeAccountName(name string) (string, bool) {
	if !utf8.ValidString(name) {
		return "", false
	}
	for _, r := range name {
		if !unicode.IsGraphic(r) {
			return "", false
		}
	}
	name = strings.TrimSpace(norm.NFC.String(name))
	return name, name != "" && utf8.RuneCountInString(name) <= 60
}

func validateAccount(input CreateAccount, currency string, exponent int) (repository.AccountInsert, error) {
	name, valid := normalizeAccountName(input.Name)
	if !valid {
		return repository.AccountInsert{}, ValidationError("name")
	}
	class := input.Type.class()
	if class == "" {
		return repository.AccountInsert{}, ValidationError("type")
	}
	opening, err := money.Parse(input.OpeningBalance, exponent)
	if err != nil {
		return repository.AccountInsert{}, ValidationError("openingBalance")
	}
	account := repository.AccountInsert{
		Currency: currency, Name: name, Kind: string(input.Type), Class: string(class), Opening: opening,
		Overview: input.IncludeInOverview == nil || *input.IncludeInOverview,
	}
	if input.Type == "LOAN" || input.Type == "INFORMAL_DEBT" {
		if input.CreditCard != nil {
			return repository.AccountInsert{}, ValidationError("creditCard")
		}
		if input.Receivable != nil {
			return repository.AccountInsert{}, ValidationError("receivable")
		}
		if input.Loan == nil {
			return repository.AccountInsert{}, ValidationError("loan")
		}
		if err := validateLoanInput(input, &account, exponent); err != nil {
			return repository.AccountInsert{}, err
		}
		return account, nil
	}
	if input.Type == "RECEIVABLE" {
		if input.CreditCard != nil {
			return repository.AccountInsert{}, ValidationError("creditCard")
		}
		if input.Loan != nil {
			return repository.AccountInsert{}, ValidationError("loan")
		}
		if input.Receivable == nil {
			return repository.AccountInsert{}, ValidationError("receivable")
		}
		if err := validateReceivableInput(input, &account, exponent); err != nil {
			return repository.AccountInsert{}, err
		}
		return account, nil
	}
	if input.Loan != nil {
		return repository.AccountInsert{}, ValidationError("loan")
	}
	if input.Receivable != nil {
		return repository.AccountInsert{}, ValidationError("receivable")
	}
	if input.Type == "CREDIT_CARD" {
		account.Color = skins.Default
	}
	if input.CreditCard == nil {
		return account, nil
	}
	if input.Type != "CREDIT_CARD" {
		return repository.AccountInsert{}, ValidationError("creditCard")
	}
	card := input.CreditCard
	if card.Color != nil {
		if !skins.Valid(*card.Color) {
			return repository.AccountInsert{}, ValidationError("creditCard.color")
		}
		account.Color = *card.Color
	}
	if !validCardDay(card.StatementDay) {
		return repository.AccountInsert{}, ValidationError("creditCard.statementDay")
	}
	if !validCardDay(card.PaymentDueDay) {
		return repository.AccountInsert{}, ValidationError("creditCard.paymentDueDay")
	}
	account.Statement, account.Due = card.StatementDay, card.PaymentDueDay
	if card.Limit != nil {
		limit, err := money.Parse(*card.Limit, exponent)
		if err != nil {
			return repository.AccountInsert{}, ValidationError("creditCard.limit")
		}
		account.Limit = &limit
	}
	return account, nil
}

func validCardDay(day *int16) bool { return day == nil || (*day >= 1 && *day <= 31) }

func ValidIdempotencyKey(key string) bool { return idempotency.ValidKey(key) }

func (s *Accounts) Create(ctx context.Context, space spaces.AuthorizedSpace, key string, input CreateAccount) (Account, error) {
	if !CanAccessAccounts(space) {
		return Account{}, ErrAccountNotFound
	}
	if !ValidIdempotencyKey(key) {
		return Account{}, ValidationError("Idempotency-Key")
	}
	for {
		account, err := s.create(ctx, space, key, input)
		if !errors.Is(err, idempotency.ErrPurged) {
			return account, posting.MapTransientConflict(err)
		}
		if err := ctx.Err(); err != nil {
			return Account{}, err
		}
	}
}

func (s *Accounts) create(ctx context.Context, space spaces.AuthorizedSpace, key string, input CreateAccount) (Account, error) {
	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return Account{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	currency, err := space.LockPersonalOwner(ctx, tx)
	if err != nil {
		return Account{}, err
	}
	exponent, err := repository.CurrencyExponent(ctx, tx, currency)
	if err != nil {
		return Account{}, err
	}
	validated, err := validateAccount(input, currency, exponent)
	if err != nil {
		return Account{}, err
	}
	if validated.DisbursementAccountID != nil && validated.Loan != nil &&
		validated.Loan.StartDate != nil && validated.Loan.StartDate.Valid {
		today, err := s.todayFor(ctx, tx, space)
		if err != nil {
			return Account{}, err
		}
		if validated.Loan.StartDate.Time.Format(time.DateOnly) > today.Format(time.DateOnly) {
			return Account{}, ValidationError("loan.startDate")
		}
	}
	var limit *string
	if validated.Limit != nil {
		formatted := money.Format(*validated.Limit, exponent)
		limit = &formatted
	}
	cardMetadata := CreditCardMetadata{Limit: limit, StatementDay: validated.Statement, PaymentDueDay: validated.Due}
	// Omit the default color from the hash to preserve existing reservations.
	color := validated.Color
	if color == skins.Default {
		color = ""
	}
	canonical, err := json.Marshal(struct {
		SpaceID        string
		Name           string
		Type           string
		OpeningBalance string
		Overview       bool
		CreditCardMetadata
		Color      string                      `json:"color,omitempty"`
		Loan       *loanRequestCanonical       `json:"loan,omitempty"`
		Receivable *receivableRequestCanonical `json:"receivable,omitempty"`
	}{
		SpaceID: space.SpaceID().String(), Name: validated.Name, Type: validated.Kind,
		OpeningBalance: money.Format(validated.Opening, exponent), Overview: validated.Overview,
		CreditCardMetadata: cardMetadata, Color: color, Loan: canonicalLoan(validated, exponent),
		Receivable: canonicalReceivable(validated, exponent),
	})
	if err != nil {
		return Account{}, err
	}
	hash := sha256.Sum256(canonical)
	reservation, id, err := repository.ReserveAccountCreation(ctx, tx, space, key, hash[:])
	if err != nil {
		return Account{}, err
	}
	replay := id.Valid
	if !replay {
		if err := checkAccountIncrease(ctx, tx, space, validated.Kind); err != nil {
			return Account{}, err
		}
		if validated.DisbursementAccountID != nil && validated.DisbursementAccountID.Valid {
			if _, err := repository.FindSpaceFinancialAccount(ctx, tx, space, *validated.DisbursementAccountID); errors.Is(err, pgx.ErrNoRows) {
				return Account{}, ErrAccountNotFound
			} else if err != nil {
				return Account{}, err
			}
		}
		if validated.SourceAccountID != nil && validated.SourceAccountID.Valid {
			source, err := repository.FindSpaceFinancialAccount(ctx, tx, space, *validated.SourceAccountID)
			if errors.Is(err, pgx.ErrNoRows) {
				return Account{}, ErrAccountNotFound
			} else if err != nil {
				return Account{}, err
			}
			if source.Kind == "RECEIVABLE" {
				return Account{}, ValidationError("receivable.sourceAccountId")
			}
		}
		id, err = repository.InsertAccount(ctx, tx, space, validated)
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "AM109" {
				return Account{}, ValidationError("openingBalance")
			}
			return Account{}, posting.MapError(err)
		}
		if err := audit.Record(ctx, tx, audit.Event{
			ActorUserID: space.ActorUserID(), SpaceID: space.SpaceID(), ResourceID: id,
			Action: audit.ActionFinancialAccountCreated, ResourceType: audit.ResourceFinancialAccount,
		}); err != nil {
			return Account{}, err
		}
		if validated.DisbursementAccountID != nil && validated.DisbursementAccountID.Valid && validated.Loan != nil {
			if err := s.recordAccountDisbursement(ctx, tx, space, id, *validated.DisbursementAccountID, *validated.Loan); err != nil {
				return Account{}, err
			}
		}
		if validated.SourceAccountID != nil && validated.SourceAccountID.Valid && validated.Receivable != nil {
			if err := s.recordAccountLending(ctx, tx, space, id, *validated.SourceAccountID, *validated.Receivable); err != nil {
				return Account{}, err
			}
		}
		if err := repository.CompleteAccountCreation(ctx, tx, space, reservation, id); err != nil {
			return Account{}, err
		}
	}
	account, err := s.getAccount(ctx, tx, space, id)
	if err != nil {
		return Account{}, err
	}
	if replay {
		// The matching request supplies the original values. The scoped row
		// supplies the creation timestamp and proves the resource still exists.
		account.Name = validated.Name
		account.Status = "ACTIVE"
		account.OpeningBalanceEditable = validated.DisbursementAccountID == nil && validated.SourceAccountID == nil
		account.IncludeInOverview = validated.Overview
		account.Balance = money.Format(validated.Opening, exponent)
		if validated.Loan != nil && validated.DisbursementAccountID != nil && validated.DisbursementAccountID.Valid {
			account.Balance = money.Format(validated.Loan.OriginalMinor, exponent)
		}
		if validated.Receivable != nil && validated.SourceAccountID != nil && validated.SourceAccountID.Valid {
			account.Balance = money.Format(validated.Receivable.OriginalMinor, exponent)
		}
		if account.Type == "CREDIT_CARD" {
			account.CreditCard = &CreditCard{CreditCardMetadata: cardMetadata, Color: validated.Color}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Account{}, err
	}
	return account, nil
}

func checkAccountIncrease(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, kind string) error {
	switch kind {
	case "CASH", "BANK", "OTHER_ASSET", "CREDIT_CARD":
		return space.CheckIncrease(ctx, tx, spaces.Accounts)
	default:
		return nil
	}
}

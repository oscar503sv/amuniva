package ledger

import (
	"context"
	"errors"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/audit"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/loan"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/posting"
	"github.com/oscar503sv/amuniva/backend/internal/ledger/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	"golang.org/x/text/unicode/norm"
)

type LoanInput struct {
	Creditor              string  `json:"creditor"`
	OriginalAmount        string  `json:"originalAmount"`
	AnnualRate            *string `json:"annualRate"`
	TermMonths            *int16  `json:"termMonths"`
	Installment           *string `json:"installment"`
	PaymentDay            *int16  `json:"paymentDay"`
	StartDate             *string `json:"startDate"`
	DisbursementAccountID *string `json:"disbursementAccountId"`
}

type LoanPatch struct {
	Creditor       *string
	OriginalAmount *string
	AnnualRate     NullableChange[string]
	TermMonths     NullableChange[int16]
	Installment    NullableChange[string]
	PaymentDay     NullableChange[int16]
	StartDate      NullableChange[string]
}

type Loan struct {
	AccountID             string    `json:"accountId"`
	Name                  string    `json:"name"`
	Type                  string    `json:"type"`
	Currency              string    `json:"currency"`
	Status                string    `json:"status"`
	Creditor              string    `json:"creditor"`
	OriginalAmount        string    `json:"originalAmount"`
	AnnualRate            *string   `json:"annualRate"`
	TermMonths            *int16    `json:"termMonths"`
	Installment           *string   `json:"installment"`
	PaymentDay            *int16    `json:"paymentDay"`
	StartDate             *string   `json:"startDate"`
	PendingBalance        string    `json:"pendingBalance"`
	PaidPercentage        string    `json:"paidPercentage"`
	PrincipalPaid         string    `json:"principalPaid"`
	InterestPaid          string    `json:"interestPaid"`
	FeesPaid              string    `json:"feesPaid"`
	RemainingInstallments int       `json:"remainingInstallments"`
	NextPaymentDate       *string   `json:"nextPaymentDate"`
	SuggestedInstallment  string    `json:"suggestedInstallment"`
	UpdatedAt             time.Time `json:"updatedAt"`
}

type LoanSuggestion struct {
	Principal string `json:"principal"`
	Interest  string `json:"interest"`
	Fees      string `json:"fees"`
	Total     string `json:"total"`
}

type LoanScheduleRow struct {
	Number           int     `json:"number"`
	Date             *string `json:"date"`
	Payment          string  `json:"payment"`
	Principal        string  `json:"principal"`
	Interest         string  `json:"interest"`
	Fees             string  `json:"fees"`
	RemainingBalance string  `json:"remainingBalance"`
}

type LoanSchedule struct {
	Rows []LoanScheduleRow `json:"rows"`
}

type loanRequestCanonical struct {
	Creditor              string  `json:"creditor"`
	OriginalAmount        string  `json:"originalAmount"`
	AnnualRate            *string `json:"annualRate"`
	TermMonths            *int16  `json:"termMonths"`
	Installment           *string `json:"installment"`
	PaymentDay            *int16  `json:"paymentDay"`
	StartDate             *string `json:"startDate"`
	DisbursementAccountID *string `json:"disbursementAccountId,omitempty"`
}

func parseLedgerID(raw string) pgtype.UUID {
	var id pgtype.UUID
	if len(raw) != 36 || id.Scan(raw) != nil || id.String() != raw {
		return pgtype.UUID{}
	}
	return id
}

func validateLoanDate(raw string) (pgtype.Date, error) {
	day, err := time.Parse(time.DateOnly, raw)
	if err != nil || day.Format(time.DateOnly) != raw || day.Year() < 1900 || day.Year() > 9999 {
		return pgtype.Date{}, ValidationError("startDate")
	}
	return pgtype.Date{Time: day, Valid: true}, nil
}

func normalizeCreditor(raw string) (string, bool) {
	if !utf8.ValidString(raw) {
		return "", false
	}
	for _, r := range raw {
		if !unicode.IsGraphic(r) {
			return "", false
		}
	}
	value := norm.NFC.String(raw)
	for len(value) > 0 && (value[0] == ' ' || value[0] == '\t' || value[0] == '\n' || value[0] == '\r') {
		value = value[1:]
	}
	value = trimUnicodeSpace(value)
	return value, value != "" && utf8.RuneCountInString(value) <= 120
}

func trimUnicodeSpace(value string) string {
	start, end := 0, len(value)
	for start < end {
		r, size := utf8.DecodeRuneInString(value[start:])
		if !unicode.IsSpace(r) {
			break
		}
		start += size
	}
	for end > start {
		r, size := utf8.DecodeLastRuneInString(value[start:end])
		if !unicode.IsSpace(r) {
			break
		}
		end -= size
	}
	return value[start:end]
}

func validateLoanInput(input CreateAccount, account *repository.AccountInsert, exponent int) error {
	loanInput := input.Loan
	creditor, ok := normalizeCreditor(loanInput.Creditor)
	if !ok {
		return ValidationError("loan.creditor")
	}
	original, err := money.Parse(loanInput.OriginalAmount, exponent)
	if err != nil || original <= 0 {
		return ValidationError("loan.originalAmount")
	}
	details := repository.LoanDetailsInsert{Creditor: creditor, OriginalMinor: original}
	if loanInput.AnnualRate == nil {
		if input.Type == "LOAN" {
			return ValidationError("loan.annualRate")
		}
	} else {
		rate, err := loan.ParseRate(*loanInput.AnnualRate)
		if err != nil {
			return ValidationError("loan.annualRate")
		}
		details.AnnualRateE4 = &rate
	}
	if loanInput.TermMonths == nil {
		if input.Type == "LOAN" {
			return ValidationError("loan.termMonths")
		}
	} else {
		if *loanInput.TermMonths < 1 || *loanInput.TermMonths > 600 {
			return ValidationError("loan.termMonths")
		}
		term := *loanInput.TermMonths
		details.TermMonths = &term
	}
	if loanInput.Installment != nil {
		installment, err := money.Parse(*loanInput.Installment, exponent)
		if err != nil || installment <= 0 {
			return ValidationError("loan.installment")
		}
		details.InstallmentMinor = &installment
	}
	if loanInput.PaymentDay == nil {
		if input.Type == "LOAN" {
			return ValidationError("loan.paymentDay")
		}
	} else {
		if *loanInput.PaymentDay < 1 || *loanInput.PaymentDay > 31 {
			return ValidationError("loan.paymentDay")
		}
		day := *loanInput.PaymentDay
		details.PaymentDay = &day
	}
	if loanInput.StartDate == nil {
		if input.Type == "LOAN" {
			return ValidationError("loan.startDate")
		}
	} else {
		start, err := validateLoanDate(*loanInput.StartDate)
		if err != nil {
			return ValidationError("loan.startDate")
		}
		details.StartDate = &start
	}
	if loanInput.DisbursementAccountID != nil {
		id := parseLedgerID(*loanInput.DisbursementAccountID)
		if !id.Valid {
			return ValidationError("loan.disbursementAccountId")
		}
		if account.Opening != 0 {
			return ValidationError("openingBalance")
		}
		account.DisbursementAccountID = &id
	}
	account.Loan = &details
	return nil
}

func canonicalLoan(validated repository.AccountInsert, exponent int) *loanRequestCanonical {
	if validated.Loan == nil {
		return nil
	}
	result := &loanRequestCanonical{
		Creditor:       validated.Loan.Creditor,
		OriginalAmount: money.Format(validated.Loan.OriginalMinor, exponent),
	}
	if validated.Loan.AnnualRateE4 != nil {
		value := loan.FormatRate(*validated.Loan.AnnualRateE4)
		result.AnnualRate = &value
	}
	if validated.Loan.TermMonths != nil {
		value := *validated.Loan.TermMonths
		result.TermMonths = &value
	}
	if validated.Loan.InstallmentMinor != nil {
		value := money.Format(*validated.Loan.InstallmentMinor, exponent)
		result.Installment = &value
	}
	if validated.Loan.PaymentDay != nil {
		value := *validated.Loan.PaymentDay
		result.PaymentDay = &value
	}
	if validated.Loan.StartDate != nil && validated.Loan.StartDate.Valid {
		value := validated.Loan.StartDate.Time.Format(time.DateOnly)
		result.StartDate = &value
	}
	if validated.DisbursementAccountID != nil && validated.DisbursementAccountID.Valid {
		value := validated.DisbursementAccountID.String()
		result.DisbursementAccountID = &value
	}
	return result
}

func loanDateValue(value pgtype.Date) *time.Time {
	if !value.Valid {
		return nil
	}
	t := value.Time
	return &t
}

func formatLoanDate(value pgtype.Date) *string {
	if !value.Valid {
		return nil
	}
	s := value.Time.Format(time.DateOnly)
	return &s
}

func profileDateInZone(now time.Time, zone string) (time.Time, error) {
	location, err := time.LoadLocation(zone)
	if err != nil {
		return time.Time{}, err
	}
	local := now.In(location)
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC), nil
}

func (s *Accounts) todayFor(ctx context.Context, db repository.DB, space spaces.AuthorizedSpace) (time.Time, error) {
	zone, err := repository.TimeZone(ctx, db, space.ActorUserID())
	if err != nil {
		return time.Time{}, err
	}
	return profileDateInZone(s.now(), zone)
}

func pendingLiabilityBalance(creditTotal, debitTotal int64) int64 {
	return creditTotal - debitTotal
}

func loanFromRow(row repository.LoanRow, totals repository.LoanTotalsRow, today time.Time) (Loan, error) {
	if row.DebitTotalMinor < 0 || row.CreditTotalMinor < 0 {
		return Loan{}, errors.New("invalid ledger account totals")
	}
	exponent := int(row.MinorUnits)
	pending := pendingLiabilityBalance(row.CreditTotalMinor, row.DebitTotalMinor)
	var rate *int32
	if row.AnnualRateE4.Valid {
		rate = &row.AnnualRateE4.Int32
	}
	var term *int16
	if row.TermMonths.Valid {
		term = &row.TermMonths.Int16
	}
	var installment *int64
	if row.InstallmentMinor.Valid {
		installment = &row.InstallmentMinor.Int64
	}
	var paymentDay *int16
	if row.PaymentDay.Valid {
		paymentDay = &row.PaymentDay.Int16
	}
	startDate := loanDateValue(row.StartDate)
	suggestion := loan.BuildSuggestion(pending, rate, installment, term, startDate, paymentDay, today)
	var annualRate *string
	if row.AnnualRateE4.Valid {
		value := loan.FormatRate(row.AnnualRateE4.Int32)
		annualRate = &value
	}
	var installmentFormatted *string
	if row.InstallmentMinor.Valid {
		value := money.Format(row.InstallmentMinor.Int64, exponent)
		installmentFormatted = &value
	}
	var nextPaymentDate *string
	if next := loan.NextPaymentDate(startDate, paymentDay, today); next != nil {
		value := next.Format(time.DateOnly)
		nextPaymentDate = &value
	}
	return Loan{
		AccountID: row.ID.String(), Name: row.Name, Type: row.Kind, Currency: row.CurrencyCode,
		Status: row.Status, Creditor: row.Creditor,
		OriginalAmount: money.Format(row.OriginalMinor, exponent),
		AnnualRate:     annualRate, TermMonths: termPointer(row.TermMonths),
		Installment: installmentFormatted, PaymentDay: termPointer(row.PaymentDay),
		StartDate:             formatLoanDate(row.StartDate),
		PendingBalance:        money.Format(pending, exponent),
		PaidPercentage:        loan.PaidPercentage(row.OriginalMinor, pending),
		PrincipalPaid:         money.Format(totals.PrincipalMinor, exponent),
		InterestPaid:          money.Format(totals.InterestMinor, exponent),
		FeesPaid:              money.Format(totals.FeesMinor, exponent),
		RemainingInstallments: suggestion.RemainingInstallments,
		NextPaymentDate:       nextPaymentDate,
		SuggestedInstallment:  money.Format(suggestion.Total, exponent),
		UpdatedAt:             row.UpdatedAt.Time.UTC(),
	}, nil
}

func termPointer(value pgtype.Int2) *int16 {
	if !value.Valid {
		return nil
	}
	v := value.Int16
	return &v
}

func getLoan(ctx context.Context, db repository.DB, space spaces.AuthorizedSpace, id pgtype.UUID, today time.Time) (Loan, error) {
	row, err := repository.GetLoan(ctx, db, space, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Loan{}, ErrAccountNotFound
	}
	if err != nil {
		return Loan{}, err
	}
	totals, err := repository.GetLoanTotals(ctx, db, space, id)
	if err != nil {
		return Loan{}, err
	}
	return loanFromRow(row, totals, today)
}

func (s *Accounts) GetLoan(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID) (Loan, error) {
	if !CanAccessAccounts(space) || !id.Valid {
		return Loan{}, ErrAccountNotFound
	}
	today, err := s.todayFor(ctx, s.db, space)
	if err != nil {
		return Loan{}, err
	}
	return getLoan(ctx, s.db, space, id, today)
}

func (s *Accounts) UpdateLoan(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID, patch LoanPatch) (Loan, error) {
	if !CanAccessAccounts(space) || !id.Valid {
		return Loan{}, ErrAccountNotFound
	}
	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return Loan{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	currency, err := space.LockPersonalOwner(ctx, tx)
	if err != nil {
		return Loan{}, err
	}
	account, err := repository.LockAccount(ctx, tx, space, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Loan{}, ErrAccountNotFound
	}
	if err != nil {
		return Loan{}, err
	}
	if account.Kind != "LOAN" && account.Kind != "INFORMAL_DEBT" {
		return Loan{}, ErrAccountNotFound
	}
	exponent, err := repository.CurrencyExponent(ctx, tx, currency)
	if err != nil {
		return Loan{}, err
	}
	current, err := repository.LockLoan(ctx, tx, space, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Loan{}, ErrAccountNotFound
	}
	if err != nil {
		return Loan{}, err
	}
	update, changed, err := validateLoanPatch(account.Kind, exponent, current, patch)
	if err != nil {
		return Loan{}, err
	}
	if changed {
		if err := repository.UpdateLoan(ctx, tx, space, id, update); err != nil {
			return Loan{}, err
		}
		if err := audit.Record(ctx, tx, audit.Event{
			ActorUserID: space.ActorUserID(), SpaceID: space.SpaceID(), ResourceID: id,
			Action: audit.ActionLoanDetailsUpdated, ResourceType: audit.ResourceFinancialAccount,
		}); err != nil {
			return Loan{}, err
		}
	}
	today, err := s.todayFor(ctx, tx, space)
	if err != nil {
		return Loan{}, err
	}
	result, err := getLoan(ctx, tx, space, id, today)
	if err != nil {
		return Loan{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Loan{}, err
	}
	return result, nil
}

func loanRowPointers(row repository.LoanRow) (*int32, *int16, *int64, *int16, *time.Time) {
	var rate *int32
	if row.AnnualRateE4.Valid {
		rate = &row.AnnualRateE4.Int32
	}
	var term *int16
	if row.TermMonths.Valid {
		v := row.TermMonths.Int16
		term = &v
	}
	var installment *int64
	if row.InstallmentMinor.Valid {
		v := row.InstallmentMinor.Int64
		installment = &v
	}
	var paymentDay *int16
	if row.PaymentDay.Valid {
		v := row.PaymentDay.Int16
		paymentDay = &v
	}
	return rate, term, installment, paymentDay, loanDateValue(row.StartDate)
}

func (s *Accounts) loadLoanRow(ctx context.Context, db repository.DB, space spaces.AuthorizedSpace, id pgtype.UUID) (repository.LoanRow, error) {
	row, err := repository.GetLoan(ctx, db, space, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return row, ErrAccountNotFound
	}
	return row, err
}

func parseSuggestionDate(raw string) (time.Time, error) {
	day, err := time.Parse(time.DateOnly, raw)
	if err != nil || day.Format(time.DateOnly) != raw || day.Year() < 1900 || day.Year() > 9999 {
		return time.Time{}, ValidationError("date")
	}
	return day, nil
}

func (s *Accounts) LoanSuggestion(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID, date string) (LoanSuggestion, error) {
	if !CanAccessAccounts(space) || !id.Valid {
		return LoanSuggestion{}, ErrAccountNotFound
	}
	var onDate time.Time
	if date == "" {
		var err error
		onDate, err = s.todayFor(ctx, s.db, space)
		if err != nil {
			return LoanSuggestion{}, err
		}
	} else {
		parsed, err := parseSuggestionDate(date)
		if err != nil {
			return LoanSuggestion{}, err
		}
		onDate = parsed
	}
	row, err := s.loadLoanRow(ctx, s.db, space, id)
	if err != nil {
		return LoanSuggestion{}, err
	}
	rate, term, installment, paymentDay, startDate := loanRowPointers(row)
	pending := pendingLiabilityBalance(row.CreditTotalMinor, row.DebitTotalMinor)
	suggestion := loan.BuildSuggestion(pending, rate, installment, term, startDate, paymentDay, onDate)
	exponent := int(row.MinorUnits)
	return LoanSuggestion{
		Principal: money.Format(suggestion.Principal, exponent),
		Interest:  money.Format(suggestion.Interest, exponent),
		Fees:      money.Format(suggestion.Fees, exponent),
		Total:     money.Format(suggestion.Total, exponent),
	}, nil
}

func (s *Accounts) LoanSchedule(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID) (LoanSchedule, error) {
	if !CanAccessAccounts(space) || !id.Valid {
		return LoanSchedule{}, ErrAccountNotFound
	}
	row, err := s.loadLoanRow(ctx, s.db, space, id)
	if err != nil {
		return LoanSchedule{}, err
	}
	today, err := s.todayFor(ctx, s.db, space)
	if err != nil {
		return LoanSchedule{}, err
	}
	rate, term, installment, paymentDay, startDate := loanRowPointers(row)
	pending := pendingLiabilityBalance(row.CreditTotalMinor, row.DebitTotalMinor)
	rows := loan.BuildSchedule(pending, rate, installment, term, startDate, paymentDay, today, loan.MaxScheduleRows)
	exponent := int(row.MinorUnits)
	result := LoanSchedule{Rows: make([]LoanScheduleRow, 0, len(rows))}
	for _, row := range rows {
		item := LoanScheduleRow{
			Number: row.Number, Payment: money.Format(row.Payment, exponent),
			Principal: money.Format(row.Principal, exponent), Interest: money.Format(row.Interest, exponent),
			Fees: money.Format(row.Fees, exponent), RemainingBalance: money.Format(row.Balance, exponent),
		}
		if !row.Date.IsZero() {
			value := row.Date.Format(time.DateOnly)
			item.Date = &value
		}
		result.Rows = append(result.Rows, item)
	}
	return result, nil
}

func mapLoanMovementError(err error, accountField, amountField, categoryField string) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "AM102", "AM109":
			return ValidationError(amountField)
		case "AM104", "AM105", "AM106", "AM113":
			return ValidationError(accountField)
		case "AM107":
			return ErrAccountNotFound
		case "AM111":
			return ValidationError("effectiveDate")
		case "AM114":
			return ValidationError(categoryField)
		case "AM115":
			return ValidationError("description")
		case "40P01", "40001", "55P03":
			return posting.ErrTransientConflict
		}
	}
	return posting.MapError(err)
}

func (s *Accounts) recordAccountDisbursement(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, loanAccountID, assetAccountID pgtype.UUID, details repository.LoanDetailsInsert) error {
	var effectiveDate pgtype.Date
	if details.StartDate != nil && details.StartDate.Valid {
		effectiveDate = *details.StartDate
	} else {
		today, err := s.todayFor(ctx, tx, space)
		if err != nil {
			return err
		}
		effectiveDate = pgtype.Date{Time: today, Valid: true}
	}
	result, err := repository.RecordLoanMovement(ctx, tx, space, repository.RecordLoanMovementParams{
		Kind: "LOAN_DISBURSEMENT", AssetAccountID: assetAccountID, LoanAccountID: loanAccountID,
		Principal: details.OriginalMinor, Interest: 0, Fees: 0, EffectiveDate: effectiveDate,
	})
	if err != nil {
		return mapLoanMovementError(err, "loan.disbursementAccountId", "loan.originalAmount", "categoryId")
	}
	return audit.Record(ctx, tx, audit.Event{
		ActorUserID: space.ActorUserID(), SpaceID: space.SpaceID(), ResourceID: result.TransactionPublicID,
		Action: audit.ActionFinancialTransactionRecorded, ResourceType: audit.ResourceFinancialTransaction,
	})
}

func validateLoanPatch(kind string, exponent int, current repository.LoanDetails, patch LoanPatch) (repository.LoanUpdate, bool, error) {
	update := repository.LoanUpdate{
		Creditor: current.Creditor, OriginalMinor: current.OriginalMinor,
		AnnualRateE4: current.AnnualRateE4, TermMonths: current.TermMonths,
		InstallmentMinor: current.InstallmentMinor, PaymentDay: current.PaymentDay,
		StartDate: current.StartDate,
	}
	if patch.Creditor == nil && patch.OriginalAmount == nil && !patch.AnnualRate.Set &&
		!patch.TermMonths.Set && !patch.Installment.Set && !patch.PaymentDay.Set && !patch.StartDate.Set {
		return update, false, ValidationError("body")
	}
	if patch.Creditor != nil {
		creditor, ok := normalizeCreditor(*patch.Creditor)
		if !ok {
			return update, false, ValidationError("creditor")
		}
		update.Creditor = creditor
	}
	if patch.OriginalAmount != nil {
		original, err := money.Parse(*patch.OriginalAmount, exponent)
		if err != nil || original <= 0 {
			return update, false, ValidationError("originalAmount")
		}
		update.OriginalMinor = original
	}
	if patch.AnnualRate.Set {
		if patch.AnnualRate.Value == nil {
			if kind == "LOAN" {
				return update, false, ValidationError("annualRate")
			}
			update.AnnualRateE4 = pgtype.Int4{}
		} else {
			rate, err := loan.ParseRate(*patch.AnnualRate.Value)
			if err != nil {
				return update, false, ValidationError("annualRate")
			}
			update.AnnualRateE4 = pgtype.Int4{Int32: rate, Valid: true}
		}
	}
	if patch.TermMonths.Set {
		if patch.TermMonths.Value == nil {
			if kind == "LOAN" {
				return update, false, ValidationError("termMonths")
			}
			update.TermMonths = pgtype.Int2{}
		} else {
			term := *patch.TermMonths.Value
			if term < 1 || term > 600 {
				return update, false, ValidationError("termMonths")
			}
			update.TermMonths = pgtype.Int2{Int16: term, Valid: true}
		}
	}
	if patch.Installment.Set {
		if patch.Installment.Value == nil {
			update.InstallmentMinor = pgtype.Int8{}
		} else {
			installment, err := money.Parse(*patch.Installment.Value, exponent)
			if err != nil || installment <= 0 {
				return update, false, ValidationError("installment")
			}
			update.InstallmentMinor = pgtype.Int8{Int64: installment, Valid: true}
		}
	}
	if patch.PaymentDay.Set {
		if patch.PaymentDay.Value == nil {
			if kind == "LOAN" {
				return update, false, ValidationError("paymentDay")
			}
			update.PaymentDay = pgtype.Int2{}
		} else {
			day := *patch.PaymentDay.Value
			if day < 1 || day > 31 {
				return update, false, ValidationError("paymentDay")
			}
			update.PaymentDay = pgtype.Int2{Int16: day, Valid: true}
		}
	}
	if patch.StartDate.Set {
		if patch.StartDate.Value == nil {
			if kind == "LOAN" {
				return update, false, ValidationError("startDate")
			}
			update.StartDate = pgtype.Date{}
		} else {
			start, err := validateLoanDate(*patch.StartDate.Value)
			if err != nil {
				return update, false, ValidationError("startDate")
			}
			update.StartDate = start
		}
	}
	if kind == "LOAN" {
		if !update.AnnualRateE4.Valid {
			return update, false, ValidationError("annualRate")
		}
		if !update.TermMonths.Valid {
			return update, false, ValidationError("termMonths")
		}
		if !update.PaymentDay.Valid {
			return update, false, ValidationError("paymentDay")
		}
		if !update.StartDate.Valid {
			return update, false, ValidationError("startDate")
		}
	}
	changed := update.Creditor != current.Creditor || update.OriginalMinor != current.OriginalMinor ||
		update.AnnualRateE4 != current.AnnualRateE4 || update.TermMonths != current.TermMonths ||
		update.InstallmentMinor != current.InstallmentMinor || update.PaymentDay != current.PaymentDay ||
		update.StartDate != current.StartDate
	return update, changed, nil
}

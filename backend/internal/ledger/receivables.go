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

type ReceivableInput struct {
	Debtor          string  `json:"debtor"`
	OriginalAmount  string  `json:"originalAmount"`
	ExpectedDate    *string `json:"expectedDate"`
	Note            *string `json:"note"`
	SourceAccountID *string `json:"sourceAccountId"`
}

type ReceivablePatch struct {
	Debtor         *string
	OriginalAmount *string
	ExpectedDate   NullableChange[string]
	Note           NullableChange[string]
}

type Receivable struct {
	AccountID           string    `json:"accountId"`
	Name                string    `json:"name"`
	Type                string    `json:"type"`
	Currency            string    `json:"currency"`
	Status              string    `json:"status"`
	Debtor              string    `json:"debtor"`
	OriginalAmount      string    `json:"originalAmount"`
	ExpectedDate        *string   `json:"expectedDate"`
	Note                *string   `json:"note"`
	PendingBalance      string    `json:"pendingBalance"`
	CollectedPercentage string    `json:"collectedPercentage"`
	PrincipalCollected  string    `json:"principalCollected"`
	InterestCollected   string    `json:"interestCollected"`
	ForgivenAmount      string    `json:"forgivenAmount"`
	UpdatedAt           time.Time `json:"updatedAt"`
}

type receivableRequestCanonical struct {
	Debtor          string  `json:"debtor"`
	OriginalAmount  string  `json:"originalAmount"`
	ExpectedDate    *string `json:"expectedDate,omitempty"`
	Note            *string `json:"note,omitempty"`
	SourceAccountID *string `json:"sourceAccountId,omitempty"`
}

func validateExpectedDate(raw string) (pgtype.Date, error) {
	day, err := time.Parse(time.DateOnly, raw)
	if err != nil || day.Format(time.DateOnly) != raw || day.Year() < 1900 || day.Year() > 9999 {
		return pgtype.Date{}, ValidationError("expectedDate")
	}
	return pgtype.Date{Time: day, Valid: true}, nil
}

func normalizeReceivableNote(raw string) (string, bool) {
	if !utf8.ValidString(raw) {
		return "", false
	}
	for _, r := range raw {
		if !unicode.IsGraphic(r) {
			return "", false
		}
	}
	value := trimUnicodeSpace(norm.NFC.String(raw))
	return value, value != "" && utf8.RuneCountInString(value) <= 500
}

func validateReceivableInput(input CreateAccount, account *repository.AccountInsert, exponent int) error {
	receivableInput := input.Receivable
	debtor, ok := normalizeCreditor(receivableInput.Debtor)
	if !ok {
		return ValidationError("receivable.debtor")
	}
	original, err := money.Parse(receivableInput.OriginalAmount, exponent)
	if err != nil || original <= 0 {
		return ValidationError("receivable.originalAmount")
	}
	details := repository.ReceivableDetailsInsert{Debtor: debtor, OriginalMinor: original}
	if receivableInput.ExpectedDate != nil {
		expected, err := validateExpectedDate(*receivableInput.ExpectedDate)
		if err != nil {
			return ValidationError("receivable.expectedDate")
		}
		details.ExpectedDate = &expected
	}
	if receivableInput.Note != nil {
		note, ok := normalizeReceivableNote(*receivableInput.Note)
		if !ok {
			return ValidationError("receivable.note")
		}
		details.Note = &pgtype.Text{String: note, Valid: true}
	}
	if receivableInput.SourceAccountID != nil {
		id := parseLedgerID(*receivableInput.SourceAccountID)
		if !id.Valid {
			return ValidationError("receivable.sourceAccountId")
		}
		if account.Opening != 0 {
			return ValidationError("openingBalance")
		}
		account.SourceAccountID = &id
	} else if account.Opening > original {
		return ValidationError("openingBalance")
	}
	account.Receivable = &details
	return nil
}

func canonicalReceivable(validated repository.AccountInsert, exponent int) *receivableRequestCanonical {
	if validated.Receivable == nil {
		return nil
	}
	result := &receivableRequestCanonical{
		Debtor:         validated.Receivable.Debtor,
		OriginalAmount: money.Format(validated.Receivable.OriginalMinor, exponent),
	}
	if validated.Receivable.ExpectedDate != nil && validated.Receivable.ExpectedDate.Valid {
		value := validated.Receivable.ExpectedDate.Time.Format(time.DateOnly)
		result.ExpectedDate = &value
	}
	if validated.Receivable.Note != nil && validated.Receivable.Note.Valid {
		value := validated.Receivable.Note.String
		result.Note = &value
	}
	if validated.SourceAccountID != nil && validated.SourceAccountID.Valid {
		value := validated.SourceAccountID.String()
		result.SourceAccountID = &value
	}
	return result
}

func receivableFromRow(row repository.ReceivableRow, totals repository.ReceivableTotalsRow, forgiven int64) (Receivable, error) {
	if row.DebitTotalMinor < 0 || row.CreditTotalMinor < 0 {
		return Receivable{}, errors.New("invalid ledger account totals")
	}
	exponent := int(row.MinorUnits)
	pending := row.DebitTotalMinor - row.CreditTotalMinor
	var note *string
	if row.Note.Valid {
		value := row.Note.String
		note = &value
	}
	return Receivable{
		AccountID: row.ID.String(), Name: row.Name, Type: row.Kind, Currency: row.CurrencyCode,
		Status: row.Status, Debtor: row.Debtor,
		OriginalAmount:      money.Format(row.OriginalMinor, exponent),
		ExpectedDate:        formatLoanDate(row.ExpectedDate),
		Note:                note,
		PendingBalance:      money.Format(pending, exponent),
		CollectedPercentage: loan.PaidPercentage(row.OriginalMinor, pending),
		PrincipalCollected:  money.Format(totals.PrincipalMinor, exponent),
		InterestCollected:   money.Format(totals.InterestMinor, exponent),
		ForgivenAmount:      money.Format(forgiven, exponent),
		UpdatedAt:           row.UpdatedAt.Time.UTC(),
	}, nil
}

func getReceivable(ctx context.Context, db repository.DB, space spaces.AuthorizedSpace, id pgtype.UUID) (Receivable, error) {
	row, err := repository.GetReceivable(ctx, db, space, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Receivable{}, ErrAccountNotFound
	}
	if err != nil {
		return Receivable{}, err
	}
	totals, err := repository.GetReceivableTotals(ctx, db, space, id)
	if err != nil {
		return Receivable{}, err
	}
	forgiven, err := repository.GetReceivableForgiven(ctx, db, space, id)
	if err != nil {
		return Receivable{}, err
	}
	return receivableFromRow(row, totals, forgiven)
}

func (s *Accounts) GetReceivable(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID) (Receivable, error) {
	if !CanAccessAccounts(space) || !id.Valid {
		return Receivable{}, ErrAccountNotFound
	}
	return getReceivable(ctx, s.db, space, id)
}

func (s *Accounts) UpdateReceivable(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID, patch ReceivablePatch) (Receivable, error) {
	if !CanAccessAccounts(space) || !id.Valid {
		return Receivable{}, ErrAccountNotFound
	}
	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return Receivable{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	currency, err := space.LockPersonalOwner(ctx, tx)
	if err != nil {
		return Receivable{}, err
	}
	account, err := repository.LockAccount(ctx, tx, space, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Receivable{}, ErrAccountNotFound
	}
	if err != nil {
		return Receivable{}, err
	}
	if account.Kind != "RECEIVABLE" {
		return Receivable{}, ErrAccountNotFound
	}
	exponent, err := repository.CurrencyExponent(ctx, tx, currency)
	if err != nil {
		return Receivable{}, err
	}
	current, err := repository.LockReceivable(ctx, tx, space, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Receivable{}, ErrAccountNotFound
	}
	if err != nil {
		return Receivable{}, err
	}
	update, changed, err := validateReceivablePatch(exponent, current, patch)
	if err != nil {
		return Receivable{}, err
	}
	if changed {
		if err := repository.UpdateReceivable(ctx, tx, space, id, update); err != nil {
			return Receivable{}, err
		}
		if err := audit.Record(ctx, tx, audit.Event{
			ActorUserID: space.ActorUserID(), SpaceID: space.SpaceID(), ResourceID: id,
			Action: audit.ActionReceivableDetailsUpdated, ResourceType: audit.ResourceFinancialAccount,
		}); err != nil {
			return Receivable{}, err
		}
	}
	result, err := getReceivable(ctx, tx, space, id)
	if err != nil {
		return Receivable{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Receivable{}, err
	}
	return result, nil
}

func validateReceivablePatch(exponent int, current repository.ReceivableDetails, patch ReceivablePatch) (repository.ReceivableUpdate, bool, error) {
	update := repository.ReceivableUpdate{
		Debtor: current.Debtor, OriginalMinor: current.OriginalMinor,
		ExpectedDate: current.ExpectedDate, Note: current.Note,
	}
	if patch.Debtor == nil && patch.OriginalAmount == nil && !patch.ExpectedDate.Set && !patch.Note.Set {
		return update, false, ValidationError("body")
	}
	if patch.Debtor != nil {
		debtor, ok := normalizeCreditor(*patch.Debtor)
		if !ok {
			return update, false, ValidationError("debtor")
		}
		update.Debtor = debtor
	}
	if patch.OriginalAmount != nil {
		original, err := money.Parse(*patch.OriginalAmount, exponent)
		if err != nil || original <= 0 {
			return update, false, ValidationError("originalAmount")
		}
		update.OriginalMinor = original
	}
	if patch.ExpectedDate.Set {
		if patch.ExpectedDate.Value == nil {
			update.ExpectedDate = pgtype.Date{}
		} else {
			expected, err := validateExpectedDate(*patch.ExpectedDate.Value)
			if err != nil {
				return update, false, ValidationError("expectedDate")
			}
			update.ExpectedDate = expected
		}
	}
	if patch.Note.Set {
		if patch.Note.Value == nil {
			update.Note = pgtype.Text{}
		} else {
			note, ok := normalizeReceivableNote(*patch.Note.Value)
			if !ok {
				return update, false, ValidationError("note")
			}
			update.Note = pgtype.Text{String: note, Valid: true}
		}
	}
	changed := update.Debtor != current.Debtor || update.OriginalMinor != current.OriginalMinor ||
		update.ExpectedDate != current.ExpectedDate || update.Note != current.Note
	return update, changed, nil
}

func mapReceivableAccountError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "AM102", "AM109":
			return ValidationError("receivable.originalAmount")
		case "AM104", "AM105", "AM106", "AM113":
			return ValidationError("receivable.sourceAccountId")
		case "AM107":
			return ErrAccountNotFound
		case "AM111":
			return ValidationError("effectiveDate")
		case "AM114":
			return ValidationError("categoryId")
		case "40P01", "40001", "55P03":
			return posting.ErrTransientConflict
		}
	}
	return posting.MapError(err)
}

func (s *Accounts) recordAccountLending(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, receivableAccountID, sourceAccountID pgtype.UUID, details repository.ReceivableDetailsInsert) error {
	today, err := s.todayFor(ctx, tx, space)
	if err != nil {
		return err
	}
	transactionID, err := repository.RecordTransfer(ctx, tx, space, sourceAccountID, receivableAccountID,
		details.OriginalMinor, pgtype.Date{Time: today, Valid: true})
	if err != nil {
		return mapReceivableAccountError(err)
	}
	return audit.Record(ctx, tx, audit.Event{
		ActorUserID: space.ActorUserID(), SpaceID: space.SpaceID(), ResourceID: transactionID,
		Action: audit.ActionFinancialTransactionRecorded, ResourceType: audit.ResourceFinancialTransaction,
	})
}

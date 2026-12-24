package transactions

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/audit"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/loan"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/posting"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	"github.com/oscar503sv/amuniva/backend/internal/transactions/internal/repository"
)

const (
	DefaultInstallmentPageSize int32 = 20
	MaxInstallmentPageSize     int32 = 100
)

const (
	installmentCursorVersion      byte = 1
	installmentCursorDateSize          = 10
	installmentCursorPayloadSize       = 1 + 16 + 16 + installmentCursorDateSize + 16
	installmentCursorChecksumSize      = 16
	installmentCursorSize              = installmentCursorPayloadSize + installmentCursorChecksumSize
)

type InstallmentPlan struct {
	Installments         int     `json:"installments"`
	Installment          string  `json:"installment"`
	FirstInstallmentDate string  `json:"firstInstallmentDate"`
	PaidInstallments     int     `json:"paidInstallments"`
	AnnualRate           *string `json:"annualRate"`
}

type CreateInstallmentPurchase struct {
	EventBudgetID        *string `json:"eventBudgetId"`
	Amount               string  `json:"amount"`
	Installments         int     `json:"installments"`
	FirstInstallmentDate *string `json:"firstInstallmentDate"`
	AnnualRate           *string `json:"annualRate"`
	Installment          *string `json:"installment"`
	CategoryID           *string `json:"categoryId"`
	EffectiveDate        *string `json:"effectiveDate"`
	Description          *string `json:"description"`
}

type InstallmentPurchase struct {
	TransactionID         string    `json:"transactionId"`
	AccountID             string    `json:"accountId"`
	Amount                string    `json:"amount"`
	Currency              string    `json:"currency"`
	EffectiveDate         string    `json:"effectiveDate"`
	CategoryID            *string   `json:"categoryId"`
	Description           *string   `json:"description"`
	Installments          int       `json:"installments"`
	Installment           string    `json:"installment"`
	FirstInstallmentDate  string    `json:"firstInstallmentDate"`
	AnnualRate            *string   `json:"annualRate"`
	PaidInstallments      int       `json:"paidInstallments"`
	PendingInstallments   int       `json:"pendingInstallments"`
	PendingAmount         string    `json:"pendingAmount"`
	NextInstallmentDate   *string   `json:"nextInstallmentDate"`
	NextInstallmentAmount *string   `json:"nextInstallmentAmount"`
	CreatedAt             time.Time `json:"createdAt"`
}

type InstallmentPurchaseList struct {
	InstallmentPurchases []InstallmentPurchase `json:"installmentPurchases"`
	NextCursor           *string               `json:"nextCursor"`
}

type installmentPurchaseCanonical struct {
	EventBudgetID        pgtype.UUID `json:",omitzero"`
	CardID               string
	Amount               int64
	Installments         int
	FirstInstallmentDate *string
	AnnualRate           *int32
	Installment          int64
	CategoryID           *string
	EffectiveDate        *string
	Description          *string
}

type installmentPurchaseCommand struct {
	CardID        pgtype.UUID
	CardStatus    string
	CardCurrency  string
	Amount        int64
	Installments  int16
	Installment   int64
	AnnualRate    *int32
	FirstDate     pgtype.Date
	EffectiveDate pgtype.Date
	Category      pgtype.UUID
	Description   pgtype.Text
	Canonical     installmentPurchaseCanonical
}

func normalizeInstallmentFirstDate(raw string) (string, error) {
	date, valid := ParseFilterDate(raw)
	if !valid || date.Time.Year() < 1900 || date.Time.Year() > 9999 {
		return "", ValidationError("firstInstallmentDate")
	}
	return date.Time.Format(time.DateOnly), nil
}

func prepareInstallmentPurchase(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, cardID pgtype.UUID, input CreateInstallmentPurchase, exponent int, currency, today string) (installmentPurchaseCommand, error) {
	var command installmentPurchaseCommand
	card, err := repository.GetCardInstallmentAccount(ctx, tx, space, cardID)
	if errors.Is(err, pgx.ErrNoRows) {
		return command, spaces.ErrSpaceNotFound
	}
	if err != nil {
		return command, err
	}
	if card.CurrencyCode != currency {
		return command, ValidationError("accountId")
	}
	todayDate, err := time.Parse(time.DateOnly, today)
	if err != nil {
		return command, err
	}
	amount, err := money.Parse(input.Amount, exponent)
	if err != nil || amount <= 0 {
		return command, ValidationError("amount")
	}
	if input.Installments < 2 || input.Installments > 60 {
		return command, ValidationError("installments")
	}
	installments := int16(input.Installments)

	var annualRate *int32
	if input.AnnualRate != nil {
		parsed, err := loan.ParseRate(*input.AnnualRate)
		if err != nil {
			return command, ValidationError("annualRate")
		}
		annualRate = &parsed
	}
	var installment int64
	if input.Installment != nil {
		parsed, err := money.Parse(*input.Installment, exponent)
		if err != nil || parsed <= 0 {
			return command, ValidationError("installment")
		}
		installment = parsed
	} else {
		installment, err = loan.SuggestedInstallment(amount, annualRate, input.Installments)
		if err != nil {
			if errors.Is(err, loan.ErrRate) {
				return command, ValidationError("annualRate")
			}
			return command, ValidationError("installments")
		}
	}
	if annualRate == nil || *annualRate == 0 {
		if installment*int64(installments-1) >= amount {
			return command, ValidationError("installment")
		}
	}

	effectiveDate := today
	var canonicalEffective *string
	if input.EffectiveDate != nil {
		date, valid := ParseFilterDate(*input.EffectiveDate)
		if !valid || *input.EffectiveDate < "1970-01-01" {
			return command, ValidationError("effectiveDate")
		}
		if err := validateNotFuture(*input.EffectiveDate, today); err != nil {
			return command, err
		}
		effectiveDate = date.Time.Format(time.DateOnly)
		canonicalEffective = &effectiveDate
	}
	effectiveParsed, _ := ParseFilterDate(effectiveDate)

	var firstDate pgtype.Date
	var canonicalFirst *string
	if input.FirstInstallmentDate != nil {
		normalized, err := normalizeInstallmentFirstDate(*input.FirstInstallmentDate)
		if err != nil {
			return command, err
		}
		parsed, _ := ParseFilterDate(normalized)
		firstDate = parsed
		canonicalFirst = &normalized
	} else {
		var dueDay *int16
		if card.DueDay.Valid {
			value := card.DueDay.Int16
			dueDay = &value
		}
		next := loan.NextCardInstallmentDate(dueDay, todayDate)
		firstDate = pgtype.Date{Time: next, Valid: true}
	}

	command = installmentPurchaseCommand{
		CardID: cardID, CardStatus: card.Status, CardCurrency: card.CurrencyCode,
		Amount: amount, Installments: installments, Installment: installment,
		AnnualRate: annualRate, FirstDate: firstDate, EffectiveDate: effectiveParsed,
		Canonical: installmentPurchaseCanonical{
			CardID: cardID.String(), Amount: amount, Installments: input.Installments,
			FirstInstallmentDate: canonicalFirst, AnnualRate: annualRate, Installment: installment,
			EffectiveDate: canonicalEffective,
		},
	}
	if input.CategoryID != nil {
		category := ParseID(*input.CategoryID)
		if !category.Valid {
			return command, ValidationError("categoryId")
		}
		command.Category = category
		value := category.String()
		command.Canonical.CategoryID = &value
	}
	if input.Description != nil {
		description, err := validateDescription(*input.Description)
		if err != nil {
			return command, err
		}
		command.Description = description
		value := description.String
		command.Canonical.Description = &value
	}
	return command, nil
}

func mapInstallmentPlanError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "AM102":
			return ValidationError("installments")
		case "AM107":
			return spaces.ErrSpaceNotFound
		case "AM121":
			return ValidationError("accountId")
		case "23514":
			if pgErr.ConstraintName == "card_installment_plans_purchase_check" {
				return ValidationError("accountId")
			}
		}
	}
	return posting.MapTransientConflict(err)
}

func (cmd installmentPurchaseCommand) run(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace) (pgtype.UUID, error) {
	if cmd.CardStatus != "ACTIVE" {
		return pgtype.UUID{}, ValidationError("accountId")
	}
	movement := repository.NewMovement{
		Kind: string(MovementExpense), Account: cmd.CardID, Category: cmd.Category,
		Amount: cmd.Amount, Description: cmd.Description, Date: cmd.EffectiveDate,
	}
	transactionID, err := repository.RecordMovement(ctx, tx, space, movement)
	if err != nil {
		return pgtype.UUID{}, mapPostingError(err)
	}
	if err := repository.CreateCardInstallmentPlan(ctx, tx, space, transactionID,
		cmd.Installments, cmd.Installment, cmd.FirstDate, cmd.AnnualRate); err != nil {
		return pgtype.UUID{}, mapInstallmentPlanError(err)
	}
	return transactionID, nil
}

func (s *Movements) CreateInstallmentPurchase(ctx context.Context, space spaces.AuthorizedSpace, cardID pgtype.UUID, key string, input CreateInstallmentPurchase) (Movement, error) {
	if !cardID.Valid {
		return Movement{}, spaces.ErrSpaceNotFound
	}
	return s.write(ctx, space, key, "financial_transaction.create_installment_purchase",
		audit.ActionFinancialTransactionRecorded,
		func(tx pgx.Tx, currency, today string) (writeCommand, error) {
			exponent, err := repository.CurrencyExponent(ctx, tx, currency)
			if err != nil {
				return writeCommand{}, err
			}
			command, err := prepareInstallmentPurchase(ctx, tx, space, cardID, input, exponent, currency, today)
			if err != nil {
				return writeCommand{}, err
			}
			if input.EventBudgetID != nil {
				command.Canonical.EventBudgetID = ParseID(*input.EventBudgetID)
				if !command.Canonical.EventBudgetID.Valid {
					return writeCommand{}, ValidationError("eventBudgetId")
				}
			}
			return writeCommand{canonical: command.Canonical, run: func() (pgtype.UUID, error) {
				id, err := command.run(ctx, tx, space)
				if err == nil && command.Canonical.EventBudgetID.Valid {
					err = SetEventBudget(ctx, tx, space, command.Canonical.EventBudgetID, id, true)
				}
				return id, err
			}}, nil
		})
}

func installmentPlanFromRow(row repository.MovementRow, today time.Time) *InstallmentPlan {
	if !row.InstallmentCount.Valid || !row.InstallmentMinor.Valid || !row.FirstInstallmentDate.Valid {
		return nil
	}
	var rate *int32
	var rateText *string
	if row.InstallmentAnnualRateE4.Valid {
		value := row.InstallmentAnnualRateE4.Int32
		rate = &value
		formatted := loan.FormatRate(value)
		rateText = &formatted
	}
	plan := loan.InstallmentPlan{
		Total: row.AmountMinor, Installment: row.InstallmentMinor.Int64,
		Count: int(row.InstallmentCount.Int16), RateE4: rate,
		FirstDate: row.FirstInstallmentDate.Time,
	}
	state := plan.Evaluate(today)
	return &InstallmentPlan{
		Installments:         int(row.InstallmentCount.Int16),
		Installment:          money.Format(row.InstallmentMinor.Int64, int(row.MinorUnits)),
		FirstInstallmentDate: row.FirstInstallmentDate.Time.Format(time.DateOnly),
		PaidInstallments:     state.Paid, AnnualRate: rateText,
	}
}

func encodeInstallmentCursor(spaceID, cardID pgtype.UUID, date time.Time, transactionID pgtype.UUID) string {
	var payload [installmentCursorPayloadSize]byte
	payload[0] = installmentCursorVersion
	copy(payload[1:17], spaceID.Bytes[:])
	copy(payload[17:33], cardID.Bytes[:])
	copy(payload[33:33+installmentCursorDateSize], date.Format(time.DateOnly))
	copy(payload[43:59], transactionID.Bytes[:])
	sum := sha256.Sum256(payload[:])
	var encoded [installmentCursorSize]byte
	copy(encoded[:], payload[:])
	copy(encoded[installmentCursorPayloadSize:], sum[:installmentCursorChecksumSize])
	return base64.RawURLEncoding.EncodeToString(encoded[:])
}

func decodeInstallmentCursor(value string, spaceID, cardID pgtype.UUID) (pgtype.UUID, bool) {
	var transactionID pgtype.UUID
	if value == "" || len(value) > 128 {
		return transactionID, false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(value)
	if err != nil || len(raw) != installmentCursorSize || raw[0] != installmentCursorVersion {
		return transactionID, false
	}
	payload := raw[:installmentCursorPayloadSize]
	sum := sha256.Sum256(payload)
	if !bytes.Equal(raw[installmentCursorPayloadSize:], sum[:installmentCursorChecksumSize]) {
		return transactionID, false
	}
	if !bytes.Equal(payload[1:17], spaceID.Bytes[:]) || !bytes.Equal(payload[17:33], cardID.Bytes[:]) {
		return transactionID, false
	}
	if _, valid := ParseFilterDate(string(payload[33:43])); !valid {
		return transactionID, false
	}
	copy(transactionID.Bytes[:], payload[43:59])
	if transactionID.Bytes == [16]byte{} {
		return transactionID, false
	}
	transactionID.Valid = true
	return transactionID, true
}

func (s *Movements) todayFor(ctx context.Context, db repository.DB, space spaces.AuthorizedSpace) (time.Time, error) {
	zone, err := repository.TimeZone(ctx, db, space.ActorUserID())
	if err != nil {
		return time.Time{}, err
	}
	location, err := time.LoadLocation(zone)
	if err != nil {
		return time.Time{}, err
	}
	local := s.now().In(location)
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC), nil
}

func installmentPurchaseFromRow(row repository.InstallmentPurchaseRow, cardID pgtype.UUID, today time.Time) InstallmentPurchase {
	exponent := int(row.MinorUnits)
	var rate *int32
	var rateText *string
	if row.AnnualRateE4.Valid {
		value := row.AnnualRateE4.Int32
		rate = &value
		formatted := loan.FormatRate(value)
		rateText = &formatted
	}
	plan := loan.InstallmentPlan{
		Total: row.AmountMinor, Installment: row.InstallmentMinor,
		Count: int(row.InstallmentCount), RateE4: rate, FirstDate: row.FirstInstallmentDate.Time,
	}
	state := plan.Evaluate(today)
	item := InstallmentPurchase{
		TransactionID: row.PublicID.String(), AccountID: cardID.String(),
		Amount: money.Format(row.AmountMinor, exponent), Currency: row.CurrencyCode,
		EffectiveDate: row.EffectiveDate.Time.Format(time.DateOnly),
		CategoryID:    optionalID(row.CategoryPublicID),
		Installments:  int(row.InstallmentCount), Installment: money.Format(row.InstallmentMinor, exponent),
		FirstInstallmentDate: row.FirstInstallmentDate.Time.Format(time.DateOnly),
		AnnualRate:           rateText, PaidInstallments: state.Paid, PendingInstallments: state.Pending,
		PendingAmount: money.Format(state.PendingMinor, exponent),
		CreatedAt:     row.CreatedAt.Time.UTC(),
	}
	if row.Description.Valid {
		value := row.Description.String
		item.Description = &value
	}
	if state.NextDate != nil {
		date := state.NextDate.Format(time.DateOnly)
		item.NextInstallmentDate = &date
		amount := money.Format(state.NextInstallmentDue, exponent)
		item.NextInstallmentAmount = &amount
	}
	return item
}

func (s *Movements) ListInstallmentPurchases(ctx context.Context, space spaces.AuthorizedSpace, cardID pgtype.UUID, pageSize int32, cursor string) (InstallmentPurchaseList, error) {
	result := InstallmentPurchaseList{InstallmentPurchases: []InstallmentPurchase{}}
	if !space.IsPersonalOwner() || !cardID.Valid {
		return result, spaces.ErrSpaceNotFound
	}
	if pageSize < 1 || pageSize > MaxInstallmentPageSize {
		return result, ValidationError("pageSize")
	}
	if _, err := repository.GetCardInstallmentAccount(ctx, s.db, space, cardID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return result, spaces.ErrSpaceNotFound
		}
		return result, err
	}
	today, err := s.todayFor(ctx, s.db, space)
	if err != nil {
		return result, err
	}
	var after pgtype.UUID
	if cursor != "" {
		decoded, valid := decodeInstallmentCursor(cursor, space.SpaceID(), cardID)
		if !valid {
			return result, ValidationError("cursor")
		}
		after = decoded
	}
	rows, err := repository.ListCardInstallmentPurchases(ctx, s.db, space, cardID, after, pageSize+1)
	if err != nil {
		return result, err
	}
	limit := int(pageSize)
	if len(rows) > limit {
		last := rows[limit-1]
		next := encodeInstallmentCursor(space.SpaceID(), cardID, last.EffectiveDate.Time, last.PublicID)
		result.NextCursor = &next
		rows = rows[:limit]
	}
	result.InstallmentPurchases = make([]InstallmentPurchase, len(rows))
	for i, row := range rows {
		result.InstallmentPurchases[i] = installmentPurchaseFromRow(row, cardID, today)
	}
	return result, nil
}

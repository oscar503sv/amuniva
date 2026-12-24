package repository

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/audit"
	"github.com/oscar503sv/amuniva/backend/internal/identity/internal/categorycatalog"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

type Profile struct {
	HouseholdEmails      bool
	MarketingEmails      bool
	Email                string
	DisplayName          *string
	PreferredLocale      string
	TimeZone             string
	RemindersEnabled     bool
	EmailVerified        bool
	AvatarIcon           *string
	AvatarColor          *string
	WeekStart            string
	HideAmountsByDefault bool
}

type ProfilePatch struct {
	HouseholdEmails      *bool
	MarketingEmails      *bool
	SetDisplayName       bool
	DisplayName          *string
	PreferredLocale      *string
	TimeZone             *string
	RemindersEnabled     *bool
	SetAvatarIcon        bool
	AvatarIcon           *string
	SetAvatarColor       bool
	AvatarColor          *string
	WeekStart            *string
	HideAmountsByDefault *bool
}

func GetProfile(ctx context.Context, db DB, actor pgtype.UUID) (Profile, error) {
	row, err := dbgen.New(db).GetUserProfile(ctx, actor)
	return profile(row), err
}

// UpdateProfile writes the change and its audit events in the same transaction.
// A patch produces one event when any stored profile value changes.
func UpdateProfile(ctx context.Context, db DB, actor pgtype.UUID, patch ProfilePatch) (Profile, error) {
	var result Profile
	err := InTx(ctx, db, func(tx Tx) error {
		old, err := tx.queries.LockUserProfile(ctx, actor)
		if err != nil {
			return err
		}
		row, err := tx.queries.UpdateUserProfile(ctx, dbgen.UpdateUserProfileParams{
			UserID: actor, SetDisplayName: patch.SetDisplayName, DisplayName: nullableText(patch.DisplayName),
			PreferredLocale: nullableText(patch.PreferredLocale), TimeZone: nullableText(patch.TimeZone),
			HouseholdEmails: nullableBool(patch.HouseholdEmails), MarketingEmails: nullableBool(patch.MarketingEmails),
			RemindersEnabled: nullableBool(patch.RemindersEnabled),
			SetAvatarIcon:    patch.SetAvatarIcon, AvatarIcon: nullableText(patch.AvatarIcon),
			SetAvatarColor: patch.SetAvatarColor, AvatarColor: nullableText(patch.AvatarColor),
			WeekStart: nullableText(patch.WeekStart), HideAmountsByDefault: nullableBool(patch.HideAmountsByDefault),
		})
		if err != nil {
			return err
		}
		if old.PreferredLocale != row.PreferredLocale {
			if err := tx.translateDefaults(ctx, actor, old.PreferredLocale, row.PreferredLocale); err != nil {
				return err
			}
		}
		if old.MarketingEmails != row.MarketingEmails {
			if err := tx.queries.RecordMarketingConsent(ctx, dbgen.RecordMarketingConsentParams{UserID: actor, Granted: row.MarketingEmails}); err != nil {
				return err
			}
		}
		if old.HouseholdEmails != row.HouseholdEmails || old.MarketingEmails != row.MarketingEmails ||
			old.DisplayName != row.DisplayName || old.PreferredLocale != row.PreferredLocale ||
			old.TimeZone != row.TimeZone || old.RemindersEnabled != row.RemindersEnabled ||
			old.AvatarIcon != row.AvatarIcon || old.AvatarColor != row.AvatarColor ||
			old.WeekStart != row.WeekStart || old.HideAmountsByDefault != row.HideAmountsByDefault {
			if err := audit.Record(ctx, tx.raw, audit.Event{
				ActorUserID: actor, Action: audit.ActionProfileChanged,
				ResourceType: audit.ResourceUser, ResourceID: actor,
			}); err != nil {
				return err
			}
		}
		result = profile(dbgen.GetUserProfileRow(row))
		return nil
	})
	return result, err
}

func (tx Tx) translateDefaults(ctx context.Context, actor pgtype.UUID, from, to string) error {
	params := dbgen.LockDefaultCategoryTranslationsParams{Actor: actor}
	for _, c := range categorycatalog.Defaults {
		params.Kinds = append(params.Kinds, string(c.Kind))
		params.SourceNames = append(params.SourceNames, c.Name(from))
		params.TargetNames = append(params.TargetNames, c.Name(to))
	}
	// Lock all sources in id order before changing any unique index entries.
	rows, err := tx.queries.LockDefaultCategoryTranslations(ctx, params)
	if err != nil {
		return err
	}
	for _, row := range rows {
		// An insert or rename can still claim a missing target. A nested pgx
		// transaction rolls back only that rename to its savepoint.
		err := pgx.BeginFunc(ctx, tx.raw, func(sp pgx.Tx) error {
			return dbgen.New(sp).TranslateDefaultCategory(ctx, dbgen.TranslateDefaultCategoryParams{
				SpaceID: row.SpaceID, ID: row.ID, Name: row.TargetName,
			})
		})
		if err != nil {
			var conflict *pgconn.PgError
			if !errors.As(err, &conflict) || conflict.Code != "23505" || conflict.ConstraintName != "transaction_categories_name_key" {
				return err
			}
		}
	}
	return nil
}

func profile(row dbgen.GetUserProfileRow) Profile {
	return Profile{HouseholdEmails: row.HouseholdEmails, MarketingEmails: row.MarketingEmails,
		Email: row.Email, DisplayName: textPointer(row.DisplayName), PreferredLocale: row.PreferredLocale,
		TimeZone: row.TimeZone, RemindersEnabled: row.RemindersEnabled, EmailVerified: row.EmailVerified,
		AvatarIcon: textPointer(row.AvatarIcon), AvatarColor: textPointer(row.AvatarColor),
		WeekStart: row.WeekStart, HideAmountsByDefault: row.HideAmountsByDefault}
}

func textPointer(value pgtype.Text) *string {
	if !value.Valid {
		return nil
	}
	return &value.String
}

func nullableText(value *string) pgtype.Text {
	if value == nil {
		return pgtype.Text{}
	}
	return pgtype.Text{String: *value, Valid: true}
}

func nullableBool(value *bool) pgtype.Bool {
	if value == nil {
		return pgtype.Bool{}
	}
	return pgtype.Bool{Bool: *value, Valid: true}
}

func Unsubscribe(ctx context.Context, db DB, id pgtype.UUID, category string) error {
	return dbgen.New(db).UnsubscribeEmail(ctx, dbgen.UnsubscribeEmailParams{UserID: id, Category: category})
}

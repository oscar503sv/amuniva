package repository

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/audit"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

type Profile struct {
	Email            string
	DisplayName      *string
	PreferredLocale  string
	TimeZone         string
	RemindersEnabled bool
	EmailVerified    bool
}

func GetProfile(ctx context.Context, db DB, actor pgtype.UUID) (Profile, error) {
	row, err := dbgen.New(db).GetUserProfile(ctx, actor)
	return profile(row), err
}

// UpdateProfile writes the change and its audit events in the same transaction.
// Only the fields whose value actually changed produce an event.
func UpdateProfile(ctx context.Context, db DB, actor pgtype.UUID, setName bool, name, locale, zone *string, remindersEnabled *bool) (Profile, error) {
	var result Profile
	err := InTx(ctx, db, func(tx Tx) error {
		old, err := tx.queries.LockUserProfile(ctx, actor)
		if err != nil {
			return err
		}
		row, err := tx.queries.UpdateUserProfile(ctx, dbgen.UpdateUserProfileParams{
			UserID: actor, SetDisplayName: setName, DisplayName: nullableText(name),
			PreferredLocale: nullableText(locale), TimeZone: nullableText(zone),
			RemindersEnabled: nullableBool(remindersEnabled),
		})
		if err != nil {
			return err
		}
		for _, change := range []struct {
			action  audit.Action
			changed bool
		}{
			{audit.ActionProfileDisplayNameChanged, old.DisplayName != row.DisplayName},
			{audit.ActionProfileLocaleChanged, old.PreferredLocale != row.PreferredLocale},
			{audit.ActionProfileTimeZoneChanged, old.TimeZone != row.TimeZone},
			{audit.ActionProfileRemindersChanged, old.RemindersEnabled != row.RemindersEnabled},
		} {
			if !change.changed {
				continue
			}
			if err := audit.Record(ctx, tx.raw, audit.Event{
				ActorUserID: actor, Action: change.action,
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

func profile(row dbgen.GetUserProfileRow) Profile {
	var name *string
	if row.DisplayName.Valid {
		name = &row.DisplayName.String
	}
	return Profile{Email: row.Email, DisplayName: name, PreferredLocale: row.PreferredLocale, TimeZone: row.TimeZone,
		RemindersEnabled: row.RemindersEnabled, EmailVerified: row.EmailVerified}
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

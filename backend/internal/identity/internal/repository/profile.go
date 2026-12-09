package repository

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

type Profile struct {
	Email           string
	DisplayName     *string
	PreferredLocale string
	TimeZone        string
}

func GetProfile(ctx context.Context, db DB, actor pgtype.UUID) (Profile, error) {
	row, err := dbgen.New(db).GetUserProfile(ctx, actor)
	return profile(row), err
}

func UpdateProfile(ctx context.Context, db DB, actor pgtype.UUID, setName bool, name, locale, zone *string) (Profile, error) {
	row, err := dbgen.New(db).UpdateUserProfile(ctx, dbgen.UpdateUserProfileParams{
		UserID: actor, SetDisplayName: setName, DisplayName: nullableText(name),
		PreferredLocale: nullableText(locale), TimeZone: nullableText(zone),
	})
	return profile(dbgen.GetUserProfileRow(row)), err
}

func profile(row dbgen.GetUserProfileRow) Profile {
	var name *string
	if row.DisplayName.Valid {
		name = &row.DisplayName.String
	}
	return Profile{Email: row.Email, DisplayName: name, PreferredLocale: row.PreferredLocale, TimeZone: row.TimeZone}
}

func nullableText(value *string) pgtype.Text {
	if value == nil {
		return pgtype.Text{}
	}
	return pgtype.Text{String: *value, Valid: true}
}

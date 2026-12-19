package repository

import "github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"

func New(db DB) *dbgen.Queries { return dbgen.New(db) }

type (
	Queries                        = dbgen.Queries
	CreateHouseholdSpace           = dbgen.CreateHouseholdSpaceParams
	CreateHousehold                = dbgen.CreateHouseholdParams
	CreateMembership               = dbgen.CreateMembershipParams
	InsertHouseholdMembershipEvent = dbgen.InsertHouseholdMembershipEventParams
	ListHouseholdMembers           = dbgen.ListHouseholdMembersParams
	RenameHouseholdSpace           = dbgen.RenameHouseholdSpaceParams
	GetActiveHouseholdMember       = dbgen.GetActiveHouseholdMemberParams
	RemoveHouseholdMember          = dbgen.RemoveHouseholdMemberParams
	UpdateHouseholdMemberRole      = dbgen.UpdateHouseholdMemberRoleParams
)

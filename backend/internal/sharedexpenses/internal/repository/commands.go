package repository

import "github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"

type (
	DB                                 = dbgen.DBTX
	Queries                            = dbgen.Queries
	CommandSharedExpenseParams         = dbgen.CommandSharedExpenseParams
	ListSharedExpenseMemberOrderParams = dbgen.ListSharedExpenseMemberOrderParams
	GetActiveHouseholdMemberParams     = dbgen.GetActiveHouseholdMemberParams
)

func New(db DB) *Queries { return dbgen.New(db) }

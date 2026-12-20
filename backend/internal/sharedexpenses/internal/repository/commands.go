package repository

import "github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"

type (
	InsertOutboxEventParams                 = dbgen.InsertOutboxEventParams
	DB                                      = dbgen.DBTX
	Queries                                 = dbgen.Queries
	CommandSharedExpenseParams              = dbgen.CommandSharedExpenseParams
	ListSharedExpenseMemberOrderParams      = dbgen.ListSharedExpenseMemberOrderParams
	GetActiveHouseholdMemberParams          = dbgen.GetActiveHouseholdMemberParams
	GetHouseholdSplitRuleParams             = dbgen.GetHouseholdSplitRuleParams
	ReadHouseholdSharedExpensesParams       = dbgen.ReadHouseholdSharedExpensesParams
	ReadSharedExpenseInboxParams            = dbgen.ReadSharedExpenseInboxParams
	ListPersonalSharedExpenseActivityParams = dbgen.ListPersonalSharedExpenseActivityParams
	ReadHouseholdContributionsParams        = dbgen.ReadHouseholdContributionsParams
	ReadHouseholdPairBalancesParams         = dbgen.ReadHouseholdPairBalancesParams
	PutHouseholdSplitRuleParams             = dbgen.PutHouseholdSplitRuleParams
)

func New(db DB) *Queries { return dbgen.New(db) }

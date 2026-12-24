package repository

import "github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"

type (
	PendingEditReversalParams                   = dbgen.PendingEditReversalParams
	ReadSharedExpenseFundingParams              = dbgen.ReadSharedExpenseFundingParams
	ReadAdjustmentRefundSplitParams             = dbgen.ReadAdjustmentRefundSplitParams
	HasPersonalAdminVoidParams                  = dbgen.HasPersonalAdminVoidParams
	CanVoidSharedExpenseParams                  = dbgen.CanVoidSharedExpenseParams
	IsSharedExpensePayerParams                  = dbgen.IsSharedExpensePayerParams
	HasSharedExpenseAllocationParams            = dbgen.HasSharedExpenseAllocationParams
	HasHouseholdReimbursementRoleParams         = dbgen.HasHouseholdReimbursementRoleParams
	HasHouseholdReimbursementRelationshipParams = dbgen.HasHouseholdReimbursementRelationshipParams
	HasPersonalGiftParams                       = dbgen.HasPersonalGiftParams
	ReadOriginalAdjustmentSplitParams           = dbgen.ReadOriginalAdjustmentSplitParams
	RegisterSharedExpenseAdjustmentParams       = dbgen.RegisterSharedExpenseAdjustmentParams
	CommandSharedExpenseGiftParams              = dbgen.CommandSharedExpenseGiftParams
	CommandSharedExpenseAdminClosureParams      = dbgen.CommandSharedExpenseAdminClosureParams
	InsertOutboxEventParams                     = dbgen.InsertOutboxEventParams
	DB                                          = dbgen.DBTX
	Queries                                     = dbgen.Queries
	CommandSharedExpenseParams                  = dbgen.CommandSharedExpenseParams
	CommandHouseholdReimbursementParams         = dbgen.CommandHouseholdReimbursementParams
	ListSharedExpenseMemberOrderParams          = dbgen.ListSharedExpenseMemberOrderParams
	GetActiveHouseholdMemberParams              = dbgen.GetActiveHouseholdMemberParams
	GetHouseholdSplitRuleParams                 = dbgen.GetHouseholdSplitRuleParams
	ReadHouseholdSharedExpensesParams           = dbgen.ReadHouseholdSharedExpensesParams
	ReadSharedExpenseInboxParams                = dbgen.ReadSharedExpenseInboxParams
	ListPersonalSharedExpenseActivityParams     = dbgen.ListPersonalSharedExpenseActivityParams
	ReadHouseholdContributionsParams            = dbgen.ReadHouseholdContributionsParams
	ReadHouseholdPairBalancesParams             = dbgen.ReadHouseholdPairBalancesParams
	ReadHouseholdReimbursementsParams           = dbgen.ReadHouseholdReimbursementsParams
	CheckHouseholdMembershipHistoryParams       = dbgen.CheckHouseholdMembershipHistoryParams
	PutHouseholdSplitRuleParams                 = dbgen.PutHouseholdSplitRuleParams
)

func New(db DB) *Queries { return dbgen.New(db) }

type (
	CommitHouseholdGoalShareParams = dbgen.CommitHouseholdGoalShareParams
	LockHouseholdGoalParams        = dbgen.LockHouseholdGoalParams
	HouseholdGoalWeightsParams     = dbgen.HouseholdGoalWeightsParams
	HouseholdGoalFundingParams     = dbgen.HouseholdGoalFundingParams
)

type (
	LockHouseholdEventBudgetParams    = dbgen.LockHouseholdEventBudgetParams
	HouseholdEventExpenseParams       = dbgen.HouseholdEventExpenseParams
	AssignHouseholdEventExpenseParams = dbgen.AssignHouseholdEventExpenseParams
	RemoveHouseholdEventExpenseParams = dbgen.RemoveHouseholdEventExpenseParams
)

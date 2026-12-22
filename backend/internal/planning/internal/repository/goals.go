package repository

import "github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"

type (
	LockEarmarkAccount     = dbgen.LockUserFinancialAccountParams
	EarmarkAccount         = dbgen.LockUserFinancialAccountRow
	GetGoalAccountFunds    = dbgen.GetGoalAccountFundsParams
	GetLegacyGoalProgress  = dbgen.GetLegacyGoalProgressParams
	ReadGoals              = dbgen.ReadGoalsParams
	Goal                   = dbgen.ReadGoalsRow
	LockGoal               = dbgen.LockGoalParams
	CreateGoal             = dbgen.CreateGoalParams
	ClearOtherFeaturedGoal = dbgen.ClearOtherFeaturedGoalParams
	UpdateGoal             = dbgen.UpdateGoalParams
	CreateGoalContribution = dbgen.CreateGoalContributionParams
	GetGoalContribution    = dbgen.GetGoalContributionParams
	ListGoalContributions  = dbgen.ListGoalContributionsParams
	GoalContribution       = dbgen.GetGoalContributionRow
	VoidGoalContribution   = dbgen.VoidGoalContributionParams
	SaveGoalUseResponse    = dbgen.SaveGoalUseResponseParams
)

type (
	HouseholdGoalHistoryScopeParams = dbgen.HouseholdGoalHistoryScopeParams
	HouseholdGoalHistoryParams      = dbgen.HouseholdGoalHistoryParams
	AddHouseholdLotParams           = dbgen.AddHouseholdLotParams
	WithdrawHouseholdLotParams      = dbgen.WithdrawHouseholdLotParams
	LockHouseholdGoalParams         = dbgen.LockHouseholdGoalParams
	GetActiveHouseholdMemberParams  = dbgen.GetActiveHouseholdMemberParams
	CreateHouseholdGoalParams       = dbgen.CreateHouseholdGoalParams
	MyHouseholdEarmarksParams       = dbgen.MyHouseholdEarmarksParams
	HouseholdGoalProgressFitsParams = dbgen.HouseholdGoalProgressFitsParams
)

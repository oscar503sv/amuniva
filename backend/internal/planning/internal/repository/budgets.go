package repository

import "github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"

// Keep the generated dependency private to the planning module.
func New(db dbgen.DBTX) *dbgen.Queries { return dbgen.New(db) }

type (
	Budget                 = dbgen.GetBudgetRow
	Breakdown              = dbgen.GetBudgetBreakdownRow
	ListBudgets            = dbgen.ListBudgetsParams
	GetBudget              = dbgen.GetBudgetParams
	LockBudget             = dbgen.LockBudgetParams
	GetBudgetBreakdown     = dbgen.GetBudgetBreakdownParams
	CreateBudget           = dbgen.CreateBudgetParams
	LockPreviousBudget     = dbgen.LockPreviousBudgetParams
	CopyBudgetAllocations  = dbgen.CopyBudgetAllocationsParams
	UpdateBudgetLimit      = dbgen.UpdateBudgetLimitParams
	DeleteBudget           = dbgen.DeleteBudgetParams
	LockBudgetCategory     = dbgen.LockBudgetCategoryParams
	GetBudgetAllocation    = dbgen.GetBudgetAllocationParams
	UpsertBudgetAllocation = dbgen.UpsertBudgetAllocationParams
	DeleteBudgetAllocation = dbgen.DeleteBudgetAllocationParams
	TouchBudget            = dbgen.TouchBudgetParams
)

type (
	Queries                              = dbgen.Queries
	CopyHouseholdAllocationsParams       = dbgen.CopyHouseholdAllocationsParams
	CreateHouseholdBudgetParams          = dbgen.CreateHouseholdBudgetParams
	DeleteHouseholdAllocationParams      = dbgen.DeleteHouseholdAllocationParams
	DeleteHouseholdBudgetParams          = dbgen.DeleteHouseholdBudgetParams
	DeleteHouseholdExpenseCategoryParams = dbgen.DeleteHouseholdExpenseCategoryParams
	GetHouseholdBudgetParams             = dbgen.GetHouseholdBudgetParams
	GetHouseholdBudgetExpenseParams      = dbgen.GetHouseholdBudgetExpenseParams
	GetHouseholdCategoryParams           = dbgen.GetHouseholdCategoryParams
	HouseholdBudgetCategoriesParams      = dbgen.HouseholdBudgetCategoriesParams
	HouseholdBudgetCategoriesRow         = dbgen.HouseholdBudgetCategoriesRow
	HouseholdBudgetExpensesParams        = dbgen.HouseholdBudgetExpensesParams
	HouseholdBudgetExpensesRow           = dbgen.HouseholdBudgetExpensesRow
	HouseholdBudgetVersionParams         = dbgen.HouseholdBudgetVersionParams
	ListHouseholdBudgetsParams           = dbgen.ListHouseholdBudgetsParams
	LockHouseholdBudgetMemberParams      = dbgen.LockHouseholdBudgetMemberParams
	LockPreviousHouseholdBudgetParams    = dbgen.LockPreviousHouseholdBudgetParams
	PutHouseholdAllocationParams         = dbgen.PutHouseholdAllocationParams
	PutHouseholdExpenseCategoryParams    = dbgen.PutHouseholdExpenseCategoryParams
	TouchHouseholdBudgetParams           = dbgen.TouchHouseholdBudgetParams
	UpdateHouseholdLimitParams           = dbgen.UpdateHouseholdLimitParams
)

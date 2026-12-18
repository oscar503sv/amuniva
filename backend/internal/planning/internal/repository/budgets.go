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

package repository

import "github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"

type (
	CheckEventBudgetParams   = dbgen.CheckEventBudgetParams
	CreateEventBudgetParams  = dbgen.CreateEventBudgetParams
	ReadEventBudgetsParams   = dbgen.ReadEventBudgetsParams
	ReadEventBudgetsRow      = dbgen.ReadEventBudgetsRow
	LockEventBudgetParams    = dbgen.LockEventBudgetParams
	UpdateEventBudgetParams  = dbgen.UpdateEventBudgetParams
	DeleteEventBudgetParams  = dbgen.DeleteEventBudgetParams
	ListEventMovementsParams = dbgen.ListEventMovementsParams
)

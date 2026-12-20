package repository

import "github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"

func New(db dbgen.DBTX) *dbgen.Queries { return dbgen.New(db) }

type (
	GetMovementGoalUse          = dbgen.GetMovementGoalUseParams
	GoalUseScope                = dbgen.GoalUseScopeExistsParams
	RecordGoalUse               = dbgen.RecordGoalUseParams
	LockGoalForMovementReversal = dbgen.LockGoalForMovementReversalParams
	LockGoalUseAccount          = dbgen.LockUserFinancialAccountParams
)

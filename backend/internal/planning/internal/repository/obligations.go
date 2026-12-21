package repository

import "github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"

type (
	SummarizePendingOccurrencesParams      = dbgen.SummarizePendingOccurrencesParams
	SetObligationMaterializedThroughParams = dbgen.SetObligationMaterializedThroughParams
	GetOccurrenceTransactionPublicIDParams = dbgen.GetOccurrenceTransactionPublicIDParams
	LockExpenseObligationParams            = dbgen.LockExpenseObligationParams
	AdjustOccurrenceAmountParams           = dbgen.AdjustOccurrenceAmountParams
	ChangeOccurrenceStatusParams           = dbgen.ChangeOccurrenceStatusParams
	FindObligationAccountParams            = dbgen.FindObligationAccountParams
	FindObligationCategoryParams           = dbgen.FindObligationCategoryParams
	FindObligationLoanAccountParams        = dbgen.FindObligationLoanAccountParams
	FindObligationLoanAccountRow           = dbgen.FindObligationLoanAccountRow
	FindObligationCardAccountParams        = dbgen.FindObligationCardAccountParams
	FindObligationCardAccountRow           = dbgen.FindObligationCardAccountRow
	LockOccurrenceForLoanPaymentParams     = dbgen.LockOccurrenceForLoanPaymentParams
	LockOccurrenceForLoanPaymentRow        = dbgen.LockOccurrenceForLoanPaymentRow
	LockOccurrenceForCardPaymentParams     = dbgen.LockOccurrenceForCardPaymentParams
	LockOccurrenceForCardPaymentRow        = dbgen.LockOccurrenceForCardPaymentRow
	ListCardInstallmentPlansByCardsParams  = dbgen.ListCardInstallmentPlansByCardsParams
	ListCardInstallmentPlansByCardsRow     = dbgen.ListCardInstallmentPlansByCardsRow
	GetObligationParams                    = dbgen.GetObligationParams
	GetObligationRow                       = dbgen.GetObligationRow
	InsertObligationParams                 = dbgen.InsertObligationParams
	InsertObligationRow                    = dbgen.InsertObligationRow
	ListObligationsParams                  = dbgen.ListObligationsParams
	ListObligationsRow                     = dbgen.ListObligationsRow
	ListOccurrencesParams                  = dbgen.ListOccurrencesParams
	ListOccurrencesRow                     = dbgen.ListOccurrencesRow
	ListRemindersParams                    = dbgen.ListRemindersParams
	ListRemindersRow                       = dbgen.ListRemindersRow
	CountRemindersParams                   = dbgen.CountRemindersParams
	LockReminderOccurrenceParams           = dbgen.LockReminderOccurrenceParams
	LockReminderOccurrenceRow              = dbgen.LockReminderOccurrenceRow
	DismissOccurrenceReminderParams        = dbgen.DismissOccurrenceReminderParams
	SnoozeOccurrenceReminderParams         = dbgen.SnoozeOccurrenceReminderParams
	LockActiveObligationSchedulesParams    = dbgen.LockActiveObligationSchedulesParams
	LockActiveObligationSchedulesRow       = dbgen.LockActiveObligationSchedulesRow
	LockObligationParams                   = dbgen.LockObligationParams
	LockObligationRow                      = dbgen.LockObligationRow
	LockOccurrenceParams                   = dbgen.LockOccurrenceParams
	LockOccurrenceRow                      = dbgen.LockOccurrenceRow
	MaterializeOccurrencesParams           = dbgen.MaterializeOccurrencesParams
	PayOccurrenceParams                    = dbgen.PayOccurrenceParams
	RefreshOccurrenceEstimatesParams       = dbgen.RefreshOccurrenceEstimatesParams
	RemoveObsoleteOccurrencesParams        = dbgen.RemoveObsoleteOccurrencesParams
	UpdateObligationParams                 = dbgen.UpdateObligationParams
)

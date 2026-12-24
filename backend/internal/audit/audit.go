// Package audit define el contrato tipado de los eventos de auditoría de
// cambios sensibles. Los llamadores solo pueden usar las acciones y los tipos
// de recurso declarados aquí; no se aceptan cadenas arbitrarias.
package audit

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	auditrepository "github.com/oscar503sv/amuniva/backend/internal/audit/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/infra/requestid"
)

// Action identifica la operación auditada. Debe coincidir con el CHECK de
// amuniva.audit_events; una acción nueva requiere migración.
type Action string

const (
	ActionDataExported                                      Action = "DATA_EXPORTED"
	ActionHouseholdDefaultSplitUpdated                      Action = "HOUSEHOLD_DEFAULT_SPLIT_UPDATED"
	ActionSharedExpenseRegistered                           Action = "SHARED_EXPENSE_REGISTERED"
	ActionSharedExpensePayerConfirmed                       Action = "SHARED_EXPENSE_PAYER_CONFIRMED"
	ActionSharedExpensePayerRejected                        Action = "SHARED_EXPENSE_PAYER_REJECTED"
	ActionSharedExpenseAllocationAccepted                   Action = "SHARED_EXPENSE_ALLOCATION_ACCEPTED"
	ActionSharedExpenseAllocationRejected                   Action = "SHARED_EXPENSE_ALLOCATION_REJECTED"
	ActionSharedExpenseVoidRequested                        Action = "SHARED_EXPENSE_VOID_REQUESTED"
	ActionSharedExpenseAllocationVoidConfirmed              Action = "SHARED_EXPENSE_ALLOCATION_VOID_CONFIRMED"
	ActionHouseholdCreated                                  Action = "HOUSEHOLD_CREATED"
	ActionHouseholdRenamed                                  Action = "HOUSEHOLD_RENAMED"
	ActionHouseholdMemberRoleChanged                        Action = "HOUSEHOLD_MEMBER_ROLE_CHANGED"
	ActionHouseholdMemberRemoved                            Action = "HOUSEHOLD_MEMBER_REMOVED"
	ActionHouseholdInvitationCreated                        Action = "HOUSEHOLD_INVITATION_CREATED"
	ActionHouseholdInvitationResent                         Action = "HOUSEHOLD_INVITATION_RESENT"
	ActionHouseholdInvitationRevoked                        Action = "HOUSEHOLD_INVITATION_REVOKED"
	ActionHouseholdInvitationAccepted                       Action = "HOUSEHOLD_INVITATION_ACCEPTED"
	ActionHouseholdInvitationDeclined                       Action = "HOUSEHOLD_INVITATION_DECLINED"
	ActionGoalCreated                                       Action = "GOAL_CREATED"
	ActionGoalUpdated                                       Action = "GOAL_UPDATED"
	ActionGoalArchived                                      Action = "GOAL_ARCHIVED"
	ActionGoalReactivated                                   Action = "GOAL_REACTIVATED"
	ActionGoalContributionVoided                            Action = "GOAL_CONTRIBUTION_VOIDED"
	ActionObligationCreated                                 Action = "OBLIGATION_CREATED"
	ActionObligationUpdated                                 Action = "OBLIGATION_UPDATED"
	ActionObligationArchived                                Action = "OBLIGATION_ARCHIVED"
	ActionOccurrenceLinked                                  Action = "OCCURRENCE_LINKED"
	ActionOccurrenceUnlinked                                Action = "OCCURRENCE_UNLINKED"
	ActionOccurrencePaid                                    Action = "OCCURRENCE_PAID"
	ActionOccurrenceSkipped                                 Action = "OCCURRENCE_SKIPPED"
	ActionOccurrenceUnskipped                               Action = "OCCURRENCE_UNSKIPPED"
	ActionOccurrenceAmountUpdated                           Action = "OCCURRENCE_AMOUNT_UPDATED"
	ActionOccurrenceUnlinkedByReversal                      Action = "OCCURRENCE_UNLINKED_BY_REVERSAL"
	ActionOccurrenceReminderDismissed                       Action = "OCCURRENCE_REMINDER_DISMISSED"
	ActionOccurrenceReminderSnoozed                         Action = "OCCURRENCE_REMINDER_SNOOZED"
	ActionEventBudgetCreated                                Action = "EVENT_BUDGET_CREATED"
	ActionEventBudgetUpdated                                Action = "EVENT_BUDGET_UPDATED"
	ActionEventBudgetDeleted                                Action = "EVENT_BUDGET_DELETED"
	ActionEventBudgetAssigned                               Action = "EVENT_BUDGET_ASSIGNED"
	ActionEventBudgetUnassigned                             Action = "EVENT_BUDGET_UNASSIGNED"
	ActionBudgetExpenseClassified                           Action = "BUDGET_EXPENSE_CLASSIFIED"
	ActionBudgetCreated                                     Action = "BUDGET_CREATED"
	ActionBudgetLimitUpdated                                Action = "BUDGET_LIMIT_UPDATED"
	ActionBudgetDeleted                                     Action = "BUDGET_DELETED"
	ActionBudgetAllocationUpserted                          Action = "BUDGET_ALLOCATION_UPSERTED"
	ActionBudgetAllocationDeleted                           Action = "BUDGET_ALLOCATION_DELETED"
	ActionProfileChanged                                    Action = "PROFILE_CHANGED"
	ActionProfileDisplayNameChanged                         Action = "PROFILE_DISPLAY_NAME_CHANGED"
	ActionProfileLocaleChanged                              Action = "PROFILE_LOCALE_CHANGED"
	ActionProfileTimeZoneChanged                            Action = "PROFILE_TIME_ZONE_CHANGED"
	ActionProfileRemindersChanged                           Action = "PROFILE_REMINDERS_CHANGED"
	ActionFinancialAccountCreated                           Action = "FINANCIAL_ACCOUNT_CREATED"
	ActionFinancialAccountUpdated                           Action = "FINANCIAL_ACCOUNT_UPDATED"
	ActionFinancialAccountArchived                          Action = "FINANCIAL_ACCOUNT_ARCHIVED"
	ActionFinancialAccountReactivated                       Action = "FINANCIAL_ACCOUNT_REACTIVATED"
	ActionLoanDetailsUpdated                                Action = "LOAN_DETAILS_UPDATED"
	ActionReceivableDetailsUpdated                          Action = "RECEIVABLE_DETAILS_UPDATED"
	ActionFinancialTransactionBalanceAdjusted               Action = "FINANCIAL_TRANSACTION_BALANCE_ADJUSTED"
	ActionFinancialTransactionRecorded                      Action = "FINANCIAL_TRANSACTION_RECORDED"
	ActionFinancialTransactionReversed                      Action = "FINANCIAL_TRANSACTION_REVERSED"
	ActionFinancialTransactionCategoryUpdated               Action = "FINANCIAL_TRANSACTION_CATEGORY_UPDATED"
	ActionFinancialTransactionDescriptionUpdated            Action = "FINANCIAL_TRANSACTION_DESCRIPTION_UPDATED"
	ActionFinancialTransactionCategoryAndDescriptionUpdated Action = "FINANCIAL_TRANSACTION_CATEGORY_AND_DESCRIPTION_UPDATED"
)

// ResourceType identifica la entidad afectada.
type ResourceType string

const (
	ResourceSharedExpense        ResourceType = "SHARED_EXPENSE"
	ResourceHousehold            ResourceType = "HOUSEHOLD"
	ResourceHouseholdMember      ResourceType = "HOUSEHOLD_MEMBER"
	ResourceHouseholdInvitation  ResourceType = "HOUSEHOLD_INVITATION"
	ResourceGoal                 ResourceType = "GOAL"
	ResourceGoalContribution     ResourceType = "GOAL_CONTRIBUTION"
	ResourceObligation           ResourceType = "OBLIGATION"
	ResourceObligationOccurrence ResourceType = "OBLIGATION_OCCURRENCE"
	ResourceEventBudget          ResourceType = "EVENT_BUDGET"
	ResourceBudget               ResourceType = "BUDGET"
	ResourceUser                 ResourceType = "USER"
	ResourceFinancialAccount     ResourceType = "FINANCIAL_ACCOUNT"
	ResourceFinancialTransaction ResourceType = "FINANCIAL_TRANSACTION"
)

// Event describe un hecho auditado. ActorUserID inválido representa al actor de
// sistema; SpaceID inválido significa que el evento no pertenece a un espacio.
// No incluye valores anteriores/nuevos, payloads, IP ni user agent.
type Event struct {
	ActorUserID          pgtype.UUID
	Action               Action
	ResourceType         ResourceType
	ResourceID           pgtype.UUID
	RelatedTransactionID pgtype.UUID
	SpaceID              pgtype.UUID
}

// Querier es la transacción (o pool) del llamador. Record debe invocarse dentro
// de la transacción que modifica el recurso para que ambos confirmen o
// reviertan juntos.
type Querier interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

func (e Event) validate() error {
	switch e.Action {
	case ActionHouseholdDefaultSplitUpdated, ActionSharedExpenseRegistered, ActionSharedExpensePayerConfirmed,
		ActionSharedExpensePayerRejected, ActionSharedExpenseAllocationAccepted, ActionSharedExpenseAllocationRejected,
		ActionSharedExpenseVoidRequested, ActionSharedExpenseAllocationVoidConfirmed:
	case ActionHouseholdCreated, ActionHouseholdRenamed, ActionHouseholdMemberRoleChanged, ActionHouseholdMemberRemoved,
		ActionHouseholdInvitationCreated, ActionHouseholdInvitationResent, ActionHouseholdInvitationRevoked,
		ActionHouseholdInvitationAccepted, ActionHouseholdInvitationDeclined:
	case ActionGoalCreated, ActionGoalUpdated, ActionGoalArchived, ActionGoalReactivated, ActionGoalContributionVoided:
	case ActionObligationCreated, ActionObligationUpdated, ActionObligationArchived,
		ActionOccurrenceLinked, ActionOccurrenceUnlinked, ActionOccurrencePaid,
		ActionOccurrenceSkipped, ActionOccurrenceUnskipped, ActionOccurrenceAmountUpdated,
		ActionOccurrenceUnlinkedByReversal, ActionOccurrenceReminderDismissed, ActionOccurrenceReminderSnoozed:
	case ActionDataExported, ActionProfileChanged, ActionProfileDisplayNameChanged, ActionProfileLocaleChanged, ActionProfileTimeZoneChanged,
		ActionProfileRemindersChanged, ActionFinancialAccountCreated,
		ActionFinancialAccountUpdated, ActionFinancialAccountArchived, ActionFinancialAccountReactivated,
		ActionLoanDetailsUpdated,
		ActionReceivableDetailsUpdated,
		ActionFinancialTransactionRecorded, ActionFinancialTransactionReversed, ActionFinancialTransactionBalanceAdjusted,
		ActionFinancialTransactionCategoryUpdated, ActionFinancialTransactionDescriptionUpdated,
		ActionFinancialTransactionCategoryAndDescriptionUpdated,
		ActionEventBudgetCreated, ActionEventBudgetUpdated, ActionEventBudgetDeleted, ActionEventBudgetAssigned, ActionEventBudgetUnassigned,
		ActionBudgetExpenseClassified, ActionBudgetCreated, ActionBudgetLimitUpdated, ActionBudgetDeleted, ActionBudgetAllocationUpserted, ActionBudgetAllocationDeleted:
	default:
		return fmt.Errorf("audit: acción no soportada %q", e.Action)
	}
	switch e.ResourceType {
	case ResourceSharedExpense, ResourceHousehold, ResourceHouseholdMember, ResourceHouseholdInvitation, ResourceGoal, ResourceGoalContribution, ResourceUser, ResourceFinancialAccount, ResourceFinancialTransaction, ResourceEventBudget, ResourceBudget, ResourceObligation, ResourceObligationOccurrence:
	default:
		return fmt.Errorf("audit: tipo de recurso no soportado %q", e.ResourceType)
	}
	if !e.ResourceID.Valid {
		return errors.New("audit: resource_id es obligatorio")
	}
	return nil
}

// Record escribe un evento con la transacción del llamador y toma el request ID
// ya validado del contexto. Un request ID inválido en el contexto es un error:
// la operación revierte en lugar de registrar auditoría dudosa.
func Record(ctx context.Context, q Querier, event Event) error {
	if err := event.validate(); err != nil {
		return err
	}
	requestID := requestid.FromContext(ctx)
	if requestID != "" && !requestid.Valid(requestID) {
		return errors.New("audit: request_id inválido en el contexto")
	}
	return auditrepository.Record(ctx, q, auditrepository.Event{
		ActorUserID:          event.ActorUserID,
		Action:               string(event.Action),
		ResourceType:         string(event.ResourceType),
		ResourceID:           event.ResourceID,
		RelatedTransactionID: event.RelatedTransactionID,
		SpaceID:              event.SpaceID,
		RequestID:            requestID,
	})
}

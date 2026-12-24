package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/split"
	identityhttp "github.com/oscar503sv/amuniva/backend/internal/identity/httpapi"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/idempotency"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/posting"
	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
	"github.com/oscar503sv/amuniva/backend/internal/sharedexpenses"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

type sharedExpenseFunding struct {
	AccountID  pgtype.UUID `json:"accountId"`
	CategoryID pgtype.UUID `json:"categoryId"`
}

type expenseMemberInput struct {
	UserID           pgtype.UUID `json:"userId"`
	AmountMinor      *string     `json:"amountMinor"`
	BasisPoints      *int64      `json:"basisPoints"`
	SettlementPolicy string      `json:"settlementPolicy"`
}

type registerSharedExpense struct {
	EventBudgetID *pgtype.UUID `json:"eventBudgetId"`
	sharedExpenseFunding
	PayerID     pgtype.UUID          `json:"payerId"`
	Description string               `json:"description"`
	ExpenseDate string               `json:"expenseDate"`
	TotalMinor  string               `json:"totalMinor"`
	Method      split.Method         `json:"splitMethod"`
	Members     []expenseMemberInput `json:"members"`
}

type registerAdjustment struct {
	sharedExpenseFunding
	Description string               `json:"description"`
	ExpenseDate string               `json:"expenseDate"`
	DeltaMinor  string               `json:"deltaMinor"`
	Method      split.Method         `json:"splitMethod"`
	Members     []expenseMemberInput `json:"members"`
}

type respondSharedExpense struct {
	sharedExpenseFunding
	Action sharedexpenses.Action `json:"action"`
}

func RegisterSharedExpenses(mux httpx.Router, service *sharedexpenses.Service, authorizer Authorizer,
	sessions identityhttp.SessionValidator, logger *slog.Logger, origin string, limits *identityhttp.UserRateLimiters,
) {
	guard := limits.Guard(identityhttp.UserRateLimitGroupLedger, identityhttp.UserMutationLimit, logger)
	wrap := func(parse func(http.ResponseWriter, *http.Request) (sharedexpenses.Command, error), status int) http.Handler {
		h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			space, _ := AuthorizedSpaceFromContext(r.Context())
			if space.Kind() != spaces.KindHousehold {
				writeNotFound(w)
				return
			}
			keys := r.Header.Values("Idempotency-Key")
			if len(keys) != 1 || !idempotency.ValidKey(keys[0]) {
				invalidHouseholdField(w, "Idempotency-Key")
				return
			}
			command, err := parse(w, r)
			if err != nil {
				writeSharedExpenseError(w, r, logger, err)
				return
			}

			if command.Action == sharedexpenses.Register && command.PayerID == space.ActorUserID() && !command.AccountID.Valid {
				invalidHouseholdField(w, "accountId")
				return
			}

			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			id, err := service.Execute(ctx, space, keys[0], command)
			if err != nil {
				writeSharedExpenseError(w, r, logger, err)
				return
			}
			writeJSONStatus(w, status, struct {
				ID string `json:"id"`
			}{ID: id.String()})
		})
		scoped := RequireSpace(authorizer, logger)(httpx.RequireSameOrigin(origin, guard(h)))
		return identityhttp.RequireSession(sessions, logger, scoped)
	}
	const path = "/api/v1/spaces/{spaceId}/shared-expenses"
	mux.Handle("POST /api/v1/spaces/{spaceId}/household-goals/{goalId}/uses", wrap(parseHouseholdGoalUse, http.StatusCreated))
	mux.Handle("POST "+path, wrap(parseSharedExpenseRegistration, http.StatusCreated))
	mux.Handle("POST "+path+"/{expenseId}/replacements", wrap(parseSharedExpenseEdit, http.StatusCreated))
	mux.Handle("POST "+path+"/{expenseId}/adjustments", wrap(parseSharedExpenseAdjustment, http.StatusCreated))
	mux.Handle("POST "+path+"/{expenseId}/commands", wrap(parseSharedExpenseResponse, http.StatusOK))
}

func parseSharedExpenseEdit(w http.ResponseWriter, r *http.Request) (sharedexpenses.Command, error) {
	var id pgtype.UUID
	if raw := r.PathValue("expenseId"); id.Scan(raw) != nil || !id.Valid || id.String() != raw {
		return sharedexpenses.Command{}, sharedexpenses.ErrUnavailable
	}
	command, err := parseSharedExpenseRegistration(w, r)
	command.Action, command.ExpenseID = sharedexpenses.Edit, id
	return command, err
}

func parseSharedExpenseRegistration(w http.ResponseWriter, r *http.Request) (sharedexpenses.Command, error) {
	var input registerSharedExpense
	if err := httpx.DecodeStrictJSON(w, r, &input, false); err != nil {
		return sharedexpenses.Command{}, err
	}
	total, err := money.Parse(input.TotalMinor, 0)
	if err != nil || total == 0 {
		return sharedexpenses.Command{}, spaces.InvalidHouseholdField("totalMinor")
	}
	members, err := parseExpenseMembers(input.Method, input.Members)
	if err != nil {
		return sharedexpenses.Command{}, err
	}
	return sharedexpenses.Command{
		EventBudgetID: input.EventBudgetID, Action: sharedexpenses.Register, PayerID: input.PayerID, AccountID: input.AccountID, CategoryID: input.CategoryID,
		Description: input.Description, Date: input.ExpenseDate,
		TotalMinor: total, Method: input.Method, Members: members,
	}, nil
}

func parseExpenseMembers(method split.Method, inputs []expenseMemberInput) ([]sharedexpenses.MemberParameter, error) {
	members := make([]sharedexpenses.MemberParameter, len(inputs))
	for index, member := range inputs {
		if member.SettlementPolicy != "" && member.SettlementPolicy != "REIMBURSE" && member.SettlementPolicy != "NO_REIMBURSEMENT" {
			return nil, spaces.InvalidHouseholdField("settlementPolicy")
		}
		parameter := sharedexpenses.MemberParameter{UserID: member.UserID, Gift: member.SettlementPolicy == "NO_REIMBURSEMENT"}
		switch {
		case method == split.Equal && member.AmountMinor == nil && member.BasisPoints == nil:
		case method == split.Percent && member.AmountMinor == nil && member.BasisPoints != nil:
			parameter.Value = *member.BasisPoints
		case method == split.Amounts && member.AmountMinor != nil && member.BasisPoints == nil:
			amount, err := money.Parse(*member.AmountMinor, 0)
			if err != nil {
				return nil, spaces.InvalidHouseholdField("members")
			}
			parameter.Value = amount
		default:
			return nil, spaces.InvalidHouseholdField("members")
		}
		members[index] = parameter
	}
	return members, nil
}

func parseSharedExpenseAdjustment(w http.ResponseWriter, r *http.Request) (sharedexpenses.Command, error) {
	var original pgtype.UUID
	if raw := r.PathValue("expenseId"); original.Scan(raw) != nil || !original.Valid || original.String() != raw {
		return sharedexpenses.Command{}, sharedexpenses.ErrUnavailable
	}
	var input registerAdjustment
	if err := httpx.DecodeStrictJSON(w, r, &input, false); err != nil {
		return sharedexpenses.Command{}, err
	}
	absolute, negative := strings.CutPrefix(input.DeltaMinor, "-")
	total, err := money.Parse(absolute, 0)
	if err != nil || total == 0 {
		return sharedexpenses.Command{}, spaces.InvalidHouseholdField("deltaMinor")
	}
	members, err := parseExpenseMembers(input.Method, input.Members)
	if err != nil {
		return sharedexpenses.Command{}, err
	}
	scope, _ := AuthorizedSpaceFromContext(r.Context())
	return sharedexpenses.Command{
		Action: sharedexpenses.Adjust, ExpenseID: original, PayerID: scope.ActorUserID(), AccountID: input.AccountID,
		CategoryID: input.CategoryID, Description: input.Description, Date: input.ExpenseDate,
		TotalMinor: total, Method: input.Method, Members: members, Negative: negative,
	}, nil
}

func parseSharedExpenseResponse(w http.ResponseWriter, r *http.Request) (sharedexpenses.Command, error) {
	var id pgtype.UUID
	if err := id.Scan(r.PathValue("expenseId")); err != nil || !id.Valid || id.String() != r.PathValue("expenseId") {
		return sharedexpenses.Command{}, sharedexpenses.ErrUnavailable
	}
	var input respondSharedExpense
	if err := httpx.DecodeStrictJSON(w, r, &input, false); err != nil {
		return sharedexpenses.Command{}, err
	}

	switch input.Action {
	case sharedexpenses.ConfirmPayer:
		if !input.AccountID.Valid {
			return sharedexpenses.Command{}, spaces.InvalidHouseholdField("accountId")
		}
	case sharedexpenses.Accept, sharedexpenses.AcceptEdit:
		if !input.CategoryID.Valid || input.AccountID.Valid {
			return sharedexpenses.Command{}, spaces.InvalidHouseholdField("categoryId")
		}
	case sharedexpenses.RejectEdit, sharedexpenses.RejectPayer, sharedexpenses.Reject, sharedexpenses.Void, sharedexpenses.ConfirmVoid,
		sharedexpenses.AdminClose, sharedexpenses.ConfirmAdminVoid:
		if input.CategoryID.Valid || input.AccountID.Valid {
			return sharedexpenses.Command{}, sharedexpenses.ErrCommand
		}
	default:
		return sharedexpenses.Command{}, spaces.InvalidHouseholdField("action")
	}
	return sharedexpenses.Command{
		Action: input.Action, ExpenseID: id, AccountID: input.AccountID,
		CategoryID: input.CategoryID,
	}, nil
}

func writeSharedExpenseError(w http.ResponseWriter, r *http.Request, logger *slog.Logger, err error) {
	var field spaces.InvalidHouseholdField
	switch {
	case errors.Is(err, sharedexpenses.ErrUnavailable):
		writeNotFound(w)
	case errors.Is(err, sharedexpenses.ErrEventArchived):
		httpx.WriteError(w, http.StatusConflict, "EVENT_BUDGET_ARCHIVED", "Reactiva el evento antes de asignar gastos.", nil)
	case errors.Is(err, sharedexpenses.ErrFundingAccountArchived):
		httpx.WriteError(w, http.StatusConflict, "FUNDING_ACCOUNT_ARCHIVED", "Reactiva la cuenta de fondeo para anular el gasto.", nil)
	case errors.Is(err, posting.ErrInsufficientCash):
		httpx.WriteError(w, http.StatusUnprocessableEntity, "INSUFFICIENT_CASH", "Saldo de efectivo insuficiente.", nil)
	case errors.Is(err, posting.ErrReceivableOverpayment):
		httpx.WriteError(w, http.StatusUnprocessableEntity, "RECEIVABLE_OVERPAYMENT", "La operación supera el saldo pendiente de la cuenta por cobrar.", nil)
	case errors.Is(err, sharedexpenses.ErrAmount):
		invalidHouseholdField(w, "totalMinor")
	case errors.Is(err, sharedexpenses.ErrCursor):
		invalidHouseholdField(w, "cursor")
	case errors.Is(err, sharedexpenses.ErrExpenseDate):
		invalidHouseholdField(w, "expenseDate")
	case errors.Is(err, sharedexpenses.ErrCommand):
		invalidHouseholdField(w, "body")
	case errors.Is(err, sharedexpenses.ErrAccount):
		invalidHouseholdField(w, "accountId")
	case errors.Is(err, sharedexpenses.ErrCategory):
		invalidHouseholdField(w, "categoryId")
	case errors.Is(err, sharedexpenses.ErrTransient):
		w.Header().Set("Retry-After", "1")
		httpx.WriteError(w, http.StatusServiceUnavailable, "TRANSIENT_CONFLICT", "Intenta de nuevo en un momento.", nil)
	case errors.Is(err, sharedexpenses.ErrDisputeReason):
		invalidHouseholdField(w, "reason")
	case errors.Is(err, sharedexpenses.ErrOpenPaymentLimit):
		httpx.WriteError(w, http.StatusConflict, "OPEN_REIMBURSEMENT_LIMIT", "Confirma o cancela un reembolso abierto antes de registrar otro.", nil)
	case errors.Is(err, sharedexpenses.ErrReimbursement):
		httpx.WriteError(w, http.StatusConflict, "SHARED_EXPENSE_REIMBURSEMENT_APPLIED", "Hay un reembolso aplicado. Usa un ajuste vinculado tras la confirmación.", nil)
	case errors.Is(err, sharedexpenses.ErrReplacementPending):
		httpx.WriteError(w, http.StatusConflict, "SHARED_EXPENSE_REPLACEMENT_PENDING", "Completa la anulación anterior desde el gasto editado.", nil)
	case errors.Is(err, sharedexpenses.ErrState):
		httpx.WriteError(w, http.StatusConflict, "SHARED_EXPENSE_STATE_CONFLICT", "La acción no está disponible.", nil)
	case errors.As(err, &field):
		invalidHouseholdField(w, string(field))
	default:
		householdHandlers{logger: logger}.writeError(w, r, err)
	}
}

func parseHouseholdGoalUse(w http.ResponseWriter, r *http.Request) (sharedexpenses.Command, error) {
	var id pgtype.UUID
	if raw := r.PathValue("goalId"); id.Scan(raw) != nil || !id.Valid || id.String() != raw {
		return sharedexpenses.Command{}, sharedexpenses.ErrUnavailable
	}
	var input struct {
		sharedExpenseFunding
		Description string `json:"description"`
		ExpenseDate string `json:"expenseDate"`
		TotalMinor  string `json:"totalMinor"`
	}
	if err := httpx.DecodeStrictJSON(w, r, &input, false); err != nil {
		return sharedexpenses.Command{}, err
	}
	total, err := money.Parse(input.TotalMinor, 0)
	if err != nil || total == 0 {
		return sharedexpenses.Command{}, sharedexpenses.ErrAmount
	}
	scope, _ := AuthorizedSpaceFromContext(r.Context())
	return sharedexpenses.Command{GoalID: &id, Action: sharedexpenses.Register, PayerID: scope.ActorUserID(), AccountID: input.AccountID, CategoryID: input.CategoryID, Description: input.Description, Date: input.ExpenseDate, TotalMinor: total}, nil
}

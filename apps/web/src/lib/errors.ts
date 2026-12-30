import type { ApiErrorCode } from "@amuniva/api-client";
import { ApiError as ClientError } from "@amuniva/api-client";
import { ApiError } from "./api";
import type { Message } from "./messages";

export function requiresLegal(error: unknown) {
  return (
    (error instanceof ApiError
      ? error.envelope?.code
      : error instanceof ClientError
        ? error.code
        : undefined) === "LEGAL_ACCEPTANCE_REQUIRED"
  );
}

const errorMessages: Record<string, Message | undefined> = {
  INVALID_TOKEN: "invalidLink",
  INVALID_CREDENTIALS: "invalidCredentials",
  VALIDATION_FAILED: "invalidInput",
  RATE_LIMITED: "rateLimited",
  AUTH_UNAVAILABLE: "unavailable",
};

// Domain-specific forms handle the remaining codes. Preserve the HTTP fallback
// for unknown wire values while requiring a decision for every generated code.
function clientMessage(code: ApiErrorCode): Message | undefined {
  switch (code) {
    case "LEGAL_ACCEPTANCE_REQUIRED":
      return "legalRequired";
    case "INVALID_TOKEN":
      return "invalidLink";
    case "INVALID_CREDENTIALS":
      return "reauthenticationFailed";
    case "ACCOUNT_ARCHIVED":
      return "adjustmentArchived";
    case "RECEIVABLE_OVERPAYMENT":
      return "sharedOverpayment";
    case "INSUFFICIENT_AVAILABLE":
      return "settlementAvailable";
    case "INSUFFICIENT_EARMARK":
      return "settlementEarmark";
    case "IDEMPOTENCY_KEY_REUSED":
      return "idempotencyReused";
    case "SHARED_EXPENSE_REIMBURSEMENT_APPLIED":
      return "sharedEditPaid";
    case "SHARED_EXPENSE_REPLACEMENT_PENDING":
      return "sharedEditPending";
    case "BUDGET_VERSION_CONFLICT":
      return "budgetConflict";
    case "TRANSIENT_CONFLICT":
      return "transientConflict";
    case "ACCOUNT_HAS_EARMARKS":
      return "accountHasEarmarks";
    case "SHARED_EXPENSE_STATE_CONFLICT":
      return "sharedStateConflict";
    case "GOAL_HAS_EARMARKS":
      return "goalHasEarmarks";
    case "GOAL_STATE_CONFLICT":
      return "goalArchivedError";
    case "GOAL_PROGRESS_OVERFLOW":
      return "goalOverflow";
    case "CHECKOUT_DAILY_LIMIT":
      return "checkoutLimit";
    case "ORDER_UNAVAILABLE":
      return "unavailable";
    case "PLAN_LIMIT_REACHED":
      return "planLimit";
    case "INVITATION_UNAVAILABLE":
      return "invitationUnavailable";
    case "HOUSEHOLD_LIMIT_REACHED":
      return "householdLimit";
    case "HOUSEHOLD_FULL":
      return "householdFull";
    case "HOUSEHOLD_MEMBER_EXISTS":
      return "householdMemberExists";
    case "INVITATION_ALREADY_PENDING":
      return "invitationAlreadyPending";
    case "INVITATION_STATE_CONFLICT":
      return "invitationStateConflict";
    case "EMAIL_NOT_VERIFIED":
      return "invitationEmailNotVerified";
    case "DELETION_LAST_OWNER":
      return "deletionLastOwner";
    case "DELETION_LAST_ADMIN":
      return "deletionLastAdmin";
    case "DELETION_BALANCE":
      return "deletionBalance";
    case "DELETION_TASK":
      return "deletionTask";
    case "DELETION_PAYMENT":
      return "deletionPayment";
    case "LAST_ADMIN":
      return "householdLastAdmin";
    case "HOUSEHOLD_SELF_REMOVAL":
      return "householdSelfRemoval";
    case "INVALID_REQUEST":
    case "VALIDATION_FAILED":
    case "UNAUTHENTICATED":
    case "FORBIDDEN_ORIGIN":
    case "FORBIDDEN":
    case "NOT_FOUND":
    case "METHOD_NOT_ALLOWED":
    case "ALREADY_REVERSED":
    case "NOT_REVERSIBLE":
    case "MOVEMENT_NOT_EDITABLE":
    case "OPENING_BALANCE_NOT_EDITABLE":
    case "BALANCE_UNCHANGED":
    case "BALANCE_ADJUSTMENT_UNAVAILABLE":
    case "EVENT_BUDGET_ARCHIVED":
    case "EVENT_EXPENSE_SHARED":
    case "EVENT_EXPENSE_INELIGIBLE":
    case "BUDGET_PERIOD_EXISTS":
    case "OBLIGATION_STATE_CONFLICT":
    case "OBLIGATION_PAYMENT_TYPE_MISMATCH":
    case "NO_EARMARK":
    case "GOAL_USE_REVERSAL_REQUIRED":
    case "GOAL_FEATURE_CONFLICT":
    case "GOAL_PROGRESS_NEGATIVE":
    case "PAYLOAD_TOO_LARGE":
    case "INSUFFICIENT_CASH":
    case "RATE_LIMITED":
    case "INTERNAL_ERROR":
    case "NOT_READY":
    case "AUTH_UNAVAILABLE":
    case "FUNDING_ACCOUNT_ARCHIVED":
    case "PLAN_GRANT_CONFLICT":
    case "HOUSEHOLD_STATE_CONFLICT":
    case "TICKET_STATE_CONFLICT":
    case "PAYMENT_CONFLICT":
    case "SHARED_EXPENSE_REVERSAL_REQUIRED":
      return undefined;
    default:
      code satisfies never;
      return undefined;
  }
}

// A timed-out, throttled or transient write can be retried with the same key.
// A domain rejection (e.g. a state conflict or overspend) ends the attempt.
export function isTransientWriteError(error: ClientError) {
  return (
    error.code === "TRANSIENT_CONFLICT" ||
    error.status === 408 ||
    error.status === 429 ||
    error.status >= 500
  );
}

export function deletionBlocker(error: unknown) {
  return error instanceof ClientError && error.code.startsWith("DELETION_");
}

export function errorStatus(error: unknown): number | undefined {
  if (error instanceof ApiError || error instanceof ClientError)
    return error.status;
}

export function missingResource(error: unknown) {
  const status = errorStatus(error);
  return status === 404 || status === 403;
}

export function errorMessage(
  error: unknown,
  fallback: Message = "genericError",
): Message {
  if (error instanceof ClientError) {
    const message =
      error.code === "UNEXPECTED_ERROR" ? undefined : clientMessage(error.code);
    if (message) return message;
  }
  if (error instanceof ApiError) {
    const code = error.envelope?.code;
    if (code === "INVALID_CREDENTIALS" && fallback === "invalidCode")
      return fallback;
    if (code && Object.hasOwn(errorMessages, code))
      return errorMessages[code] ?? "genericError";
  }
  const status = errorStatus(error);
  if (status === 401) return "sessionExpired";
  if (status === 403) return "permissionError";
  if (status === 404)
    return fallback === "genericError" ? "notFound" : fallback;
  if (status === 409) return "transientConflict";
  if (status === 429) return "rateLimited";
  if (status !== undefined && status >= 500)
    return fallback === "genericError" ? "requestServerError" : fallback;
  if (error instanceof TypeError) return "requestNetworkError";
  return fallback;
}

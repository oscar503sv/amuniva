import { ApiError as ClientError } from "@amuniva/api-client";
import { ApiError } from "./api";
import type { Message } from "./messages";

const errorMessages: Record<string, Message | undefined> = {
  INVALID_TOKEN: "invalidLink",
  INVALID_CREDENTIALS: "invalidCredentials",
  VALIDATION_FAILED: "invalidInput",
  RATE_LIMITED: "rateLimited",
  AUTH_UNAVAILABLE: "unavailable",
};

const clientErrors: Record<string, Message | undefined> = {
  ACCOUNT_HAS_EARMARKS: "accountHasEarmarks",
  HOUSEHOLD_LIMIT_REACHED: "householdLimit",
  HOUSEHOLD_FULL: "householdFull",
  HOUSEHOLD_MEMBER_EXISTS: "householdMemberExists",
  INVITATION_ALREADY_PENDING: "invitationAlreadyPending",
  INVITATION_STATE_CONFLICT: "invitationStateConflict",
  EMAIL_NOT_VERIFIED: "invitationEmailNotVerified",
  LAST_ADMIN: "householdLastAdmin",
  HOUSEHOLD_SELF_REMOVAL: "householdSelfRemoval",
};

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
    const message = clientErrors[error.code];
    if (message) return message;
  }
  if (error instanceof ApiError) {
    const code = error.envelope?.code;
    if (code && Object.hasOwn(errorMessages, code))
      return errorMessages[code] ?? "genericError";
  }
  const status = errorStatus(error);
  if (status === 401) return "sessionExpired";
  if (status === 403) return "permissionError";
  if (status === 404)
    return fallback === "genericError" ? "notFound" : fallback;
  if (
    status === 409 ||
    (status === 503 &&
      error instanceof ClientError &&
      error.code === "TRANSIENT_CONFLICT")
  )
    return "transientConflict";
  if (status === 429) return "rateLimited";
  if (status !== undefined && status >= 500)
    return fallback === "genericError" ? "requestServerError" : fallback;
  if (error instanceof TypeError) return "requestNetworkError";
  return fallback;
}

import { ApiError } from "@amuniva/api-client";
import type { Message } from "../../lib/messages";

export function loanActionError(error: unknown): Message {
  if (!(error instanceof ApiError)) return "loanNetworkError";
  if (error.status === 404) return "loanNotFound";
  if (error.status === 409) {
    if (error.code === "IDEMPOTENCY_KEY_REUSED") return "loanKeyConflict";
    if (error.code === "ALREADY_REVERSED") return "paymentsAlreadyReversed";
    if (error.code === "OBLIGATION_STATE_CONFLICT")
      return "paymentsStateConflict";
    return "loanStateConflict";
  }
  if (error.status === 422 || error.code === "INSUFFICIENT_CASH")
    return "loanInsufficientCash";
  if (error.status === 429) return "rateLimited";
  if (error.status === 503 || error.code === "TRANSIENT_CONFLICT")
    return "loanTransientError";
  if (error.status === 400) return "invalidInput";
  return "loanServerError";
}

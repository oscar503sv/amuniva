import { ApiError } from "@amuniva/api-client";
import type { Message } from "../../lib/messages";

export function receivableActionError(error: unknown): Message {
  if (!(error instanceof ApiError)) return "receivableNetworkError";
  if (error.status === 404) return "receivableNotFound";
  if (error.status === 409) {
    if (error.code === "IDEMPOTENCY_KEY_REUSED") return "receivableKeyConflict";
    if (error.code === "ALREADY_REVERSED") return "paymentsAlreadyReversed";
    return "receivableStateConflict";
  }
  if (error.status === 422) {
    if (error.code === "RECEIVABLE_OVERPAYMENT") return "receivableOverpayment";
    if (error.code === "INSUFFICIENT_CASH") return "receivableInsufficientCash";
    return "receivableOverpayment";
  }
  if (error.status === 429) return "rateLimited";
  if (error.status === 503 || error.code === "TRANSIENT_CONFLICT")
    return "receivableTransientError";
  if (error.status === 400) return "invalidInput";
  return "receivableServerError";
}

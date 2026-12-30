import { ApiError } from "@amuniva/api-client";
export function message(error: unknown) {
  if (error instanceof ApiError) {
    if (error.code === "INVALID_CREDENTIALS") return "invalid";
    if (error.status === 401) return "expired";
    if (error.status === 403) return "denied";
    if (error.code === "PAYMENT_CONFLICT") return "paymentConflict";
    if (error.code === "PLAN_GRANT_CONFLICT") return "grantConflict";
    if (error.status === 400) return "bad";
    if (error.code === "HOUSEHOLD_STATE_CONFLICT") return "householdConflict";
    if (error.code === "TICKET_STATE_CONFLICT") return "ticketConflict";
    if (error.status === 429) return "limited";
    if (error.status === 404) return "missing";
  }
  return "error";
}

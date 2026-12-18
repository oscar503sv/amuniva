import { ApiError } from "./api";
import type { Message } from "./messages";

const errorMessages: Record<string, Message | undefined> = {
  INVALID_TOKEN: "invalidLink",
  INVALID_CREDENTIALS: "invalidCredentials",
  VALIDATION_FAILED: "invalidInput",
  RATE_LIMITED: "rateLimited",
  AUTH_UNAVAILABLE: "unavailable",
};

export function errorMessage(error: unknown): Message {
  if (error instanceof ApiError) {
    const code = error.envelope?.code;
    if (code && Object.hasOwn(errorMessages, code))
      return errorMessages[code] ?? "genericError";
  }
  return "genericError";
}

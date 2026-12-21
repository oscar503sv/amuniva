import { useState } from "react";
import { useRetryWait } from "../../lib/retry-wait";
import type { Message } from "../../lib/messages";
import type { parseAmountToMinor } from "../../lib/money";

export function amountErrorMessage(
  parsed: ReturnType<typeof parseAmountToMinor>,
): Message | undefined {
  if (parsed.ok) return undefined;
  if (parsed.reason === "empty") return "paymentsAmountRequired";
  if (parsed.reason === "zero") return "paymentsAmountZero";
  if (parsed.reason === "tooLarge") return "paymentsAmountTooLarge";
  return "paymentsAmountInvalid";
}

export function useMutationError() {
  const retryWait = useRetryWait();
  const [error, setError] = useState<{
    message: Message;
    retryable: boolean;
  }>();
  return { retryWait, error, setError };
}

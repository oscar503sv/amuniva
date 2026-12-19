import type { Message } from "../../lib/messages";
import { RequestError } from "../../lib/request-error";

export function ObligationQueryError({
  error,
  message,
  onRetry,
}: {
  error: unknown;
  message: Message;
  onRetry: () => void;
}) {
  return <RequestError error={error} fallback={message} onRetry={onRetry} />;
}

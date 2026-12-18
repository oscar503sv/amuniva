import { ApiError } from "@amuniva/api-client";
import { useEffect, useEffectEvent } from "react";
import { Alert, Button } from "@amuniva/ui";
import { useI18n } from "../../lib/i18n";
import type { Message } from "../../lib/messages";
import { RetryWait, useRetryWait } from "../../lib/retry-wait";

export function ObligationQueryError({
  error,
  message,
  onRetry,
}: {
  error: unknown;
  message: Message;
  onRetry: () => void;
}) {
  const { t } = useI18n();
  const wait = useRetryWait();
  const block = useEffectEvent(wait.block);
  useEffect(() => {
    if (error) block(error);
  }, [error]);

  const text =
    error instanceof ApiError && error.status === 429 && !wait.wait
      ? t.rateLimited
      : !wait.wait
        ? t[message]
        : undefined;
  return (
    <div className="payments-query-error">
      <Alert>{text}</Alert>
      <RetryWait wait={wait.wait} />
      <Button
        variant="secondary"
        disabled={wait.blocked}
        onClick={() => {
          wait.clear();
          onRetry();
        }}
      >
        {t.retry}
      </Button>
    </div>
  );
}

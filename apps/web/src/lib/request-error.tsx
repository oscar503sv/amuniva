import { ErrorState } from "@amuniva/ui";
import { useEffect, useEffectEvent } from "react";
import { errorMessage } from "./errors";
import { useI18n } from "./i18n";
import type { Message } from "./messages";
import { getRetryDelay, RetryWait, useRetryWait } from "./retry-wait";

export function RequestError({
  error,
  fallback,
  onRetry,
  busy,
}: {
  error: unknown;
  fallback?: Message;
  onRetry: () => unknown;
  busy?: boolean;
}) {
  const { t } = useI18n();
  const retry = useRetryWait();
  const delay = getRetryDelay(error);
  const updateWait = useEffectEvent((failure: unknown) => {
    retry.clear();
    retry.block(failure);
  });
  useEffect(() => {
    updateWait(error);
  }, [error]);

  return (
    <ErrorState
      message={delay ? undefined : t[errorMessage(error, fallback)]}
      retryLabel={t.retry}
      busy={busy}
      retryDisabled={Boolean(delay) && (!retry.wait || retry.blocked)}
      onRetry={() => void onRetry()}
    >
      <RetryWait wait={delay ? retry.wait : undefined} moveFocus={false} />
    </ErrorState>
  );
}

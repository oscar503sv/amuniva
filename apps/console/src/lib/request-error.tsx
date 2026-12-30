import { useEffect, useEffectEvent } from "react";
import { RetryWait, useRetryWait } from "./retry-wait";
import { useI18n } from "./i18n";
import { message } from "./errors";
import { Button } from "@amuniva/ui";
export function RequestError({
  error,
  retry,
}: {
  error: unknown;
  retry?: () => void;
}) {
  const { t } = useI18n();
  return error ? (
    <div role="alert">
      {t[message(error)]}
      {retry && (
        <Button variant="secondary" onClick={retry}>
          {t.retry}
        </Button>
      )}
    </div>
  ) : null;
}

export function useReadWait(error: unknown) {
  const wait = useRetryWait();
  const block = useEffectEvent(() => wait.block(error));
  useEffect(() => {
    block();
  }, [error]);
  return wait;
}

export function ReadError({
  error,
  retry,
}: {
  error: unknown;
  retry: () => void;
}) {
  const wait = useReadWait(error);
  return (
    <>
      <RequestError error={error} retry={wait.blocked ? undefined : retry} />
      <RetryWait seconds={wait.seconds} />
    </>
  );
}

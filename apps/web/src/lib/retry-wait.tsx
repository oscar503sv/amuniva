import { ApiError as ClientError } from "@amuniva/api-client";
import { useEffect, useState } from "react";
import { ApiError } from "./api";
import { useI18n } from "./i18n";

type Wait = { deadline: number; initial: number; remaining: number };

export function useRetryWait() {
  const [wait, setWait] = useState<Wait>();
  const deadline = wait?.deadline;
  const blocked = Boolean(wait && wait.remaining > 0);

  useEffect(() => {
    if (deadline === undefined) return;
    let timer: ReturnType<typeof setTimeout>;
    function tick(until: number) {
      const milliseconds = Math.max(0, until - Date.now());
      const remaining = Math.ceil(milliseconds / 1000);
      setWait((current) =>
        current?.deadline === until && current.remaining !== remaining
          ? { ...current, remaining }
          : current,
      );
      if (remaining > 0)
        timer = setTimeout(
          () => tick(until),
          milliseconds - (remaining - 1) * 1000,
        );
    }
    tick(deadline);
    return () => clearTimeout(timer);
  }, [deadline]);

  return {
    wait,
    blocked,
    clear: () => setWait(undefined),
    block(error: unknown) {
      if (!(error instanceof ApiError || error instanceof ClientError)) return;
      if (error.status !== 429) return;
      const seconds = error.retryAfterSeconds;
      if (seconds === null || !Number.isSafeInteger(seconds) || seconds <= 0)
        return;
      const deadline = Date.now() + seconds * 1000;
      if (!Number.isSafeInteger(deadline)) return;
      setWait({ deadline, initial: seconds, remaining: seconds });
    },
  };
}

export function RetryWait({ wait }: { wait?: Wait }) {
  const { t } = useI18n();
  const message = (seconds: number) =>
    t.retryWait.replace("{seconds}", String(seconds));
  return (
    <>
      <span className="visually-hidden" aria-live="polite" aria-atomic="true">
        {wait && (wait.remaining ? message(wait.initial) : t.retryReady)}
      </span>
      {wait && (
        <div className="ui-alert ui-alert--error" aria-hidden="true">
          {wait.remaining ? message(wait.remaining) : t.retryReady}
        </div>
      )}
    </>
  );
}

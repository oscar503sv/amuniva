import { ApiError as ClientError } from "@amuniva/api-client";
import { useEffect, useId, useRef, useState } from "react";
import { ApiError } from "./api";
import { useI18n } from "./i18n";

const MAX_RETRY_SECONDS = 900;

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
      if (error.retryAfterSeconds === null) return;
      const seconds = Math.min(error.retryAfterSeconds, MAX_RETRY_SECONDS);
      if (!Number.isSafeInteger(seconds) || seconds <= 0) return;
      const deadline = Date.now() + seconds * 1000;
      setWait({ deadline, initial: seconds, remaining: seconds });
    },
  };
}

export function RetryWait({ wait }: { wait?: Wait }) {
  const { t } = useI18n();
  const messageId = useId();
  const focusTarget = useRef<HTMLDivElement>(null);
  const deadline = wait?.deadline;
  useEffect(() => {
    if (deadline !== undefined) focusTarget.current?.focus();
  }, [deadline]);

  const message = (seconds: number) =>
    t.retryWait.replace("{seconds}", String(seconds));
  return (
    <>
      <span
        id={messageId}
        className="visually-hidden"
        aria-live="polite"
        aria-atomic="true"
      >
        {wait && (wait.remaining ? message(wait.initial) : t.retryReady)}
      </span>
      {wait && (
        <div
          ref={focusTarget}
          className="ui-alert ui-alert--error"
          role="group"
          aria-labelledby={messageId}
          tabIndex={-1}
        >
          <span aria-hidden="true">
            {wait.remaining ? message(wait.remaining) : t.retryReady}
          </span>
        </div>
      )}
    </>
  );
}

import { ApiError as ClientError } from "@amuniva/api-client";
import { useEffect, useId, useRef, useState } from "react";
import { ApiError } from "./api";
import { useI18n } from "./i18n";

const MAX_RETRY_SECONDS = 900;

type Wait = {
  kind: "retryWait" | "serviceRetryWait" | "conflictRetryWait";
  deadline: number;
  initial: number;
  remaining: number;
};

export function getRetryDelay(
  error: unknown,
  maxSeconds = MAX_RETRY_SECONDS,
): { seconds: number; kind: Wait["kind"] } | undefined {
  if (!(error instanceof ApiError || error instanceof ClientError)) return;
  if (error.status !== 429 && error.status !== 503) return;
  if (error.retryAfterSeconds === null) return;
  const seconds = Math.min(error.retryAfterSeconds, maxSeconds);
  if (!Number.isSafeInteger(seconds) || seconds <= 0) return;
  if (error.status === 429) return { seconds, kind: "retryWait" };
  return {
    seconds,
    kind:
      error instanceof ClientError && error.code === "TRANSIENT_CONFLICT"
        ? "conflictRetryWait"
        : "serviceRetryWait",
  };
}

export function useRetryWait(maxSeconds = MAX_RETRY_SECONDS) {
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
      const delay = getRetryDelay(error, maxSeconds);
      if (!delay) return;
      const { seconds, kind } = delay;
      setWait({
        kind,
        deadline: Date.now() + seconds * 1000,
        initial: seconds,
        remaining: seconds,
      });
    },
  };
}

export function RetryWait({
  wait,
  moveFocus = true,
}: {
  wait?: Wait;
  moveFocus?: boolean;
}) {
  const { t } = useI18n();
  const messageId = useId();
  const focusTarget = useRef<HTMLDivElement>(null);
  const deadline = wait?.deadline;
  useEffect(() => {
    if (moveFocus && deadline !== undefined) focusTarget.current?.focus();
  }, [deadline, moveFocus]);

  const message = (seconds: number) =>
    t[wait?.kind ?? "retryWait"].replace("{seconds}", String(seconds));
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

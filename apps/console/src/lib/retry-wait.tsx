import { ApiError } from "@amuniva/api-client";
import { useEffect, useState } from "react";
import { useI18n } from "./i18n";

export function useRetryWait() {
  const [waits, setWaits] = useState(() => new Map<string, number>());
  const [now, setNow] = useState(Date.now);
  const active = waits.size > 0;
  useEffect(() => {
    if (!active) return;
    const handle = setInterval(() => {
      const tick = Date.now();
      setNow(tick);
      setWaits(
        (current) =>
          new Map([...current].filter(([, deadline]) => deadline > tick)),
      );
    }, 1000);
    return () => clearInterval(handle);
  }, [active]);
  const secondsFor = (key: string) =>
    Math.max(0, Math.ceil(((waits.get(key) ?? now) - now) / 1000));
  const seconds = secondsFor("");
  return {
    secondsFor,
    seconds,
    blocked: seconds > 0,
    block(error: unknown, key = "") {
      if (
        error instanceof ApiError &&
        (error.status === 429 || error.status === 503) &&
        error.retryAfterSeconds
      ) {
        const delay = Math.min(86400, error.retryAfterSeconds);
        const start = Date.now();
        setNow(start);
        setWaits((current) => new Map(current).set(key, start + delay * 1000));
      }
    },
  };
}
export function RetryWait({ seconds }: { seconds: number }) {
  const { t } = useI18n();
  return seconds ? (
    // The error alert announces the limit. A countdown must not speak each second.
    <p role="timer">{t.wait.replace("{seconds}", String(seconds))}</p>
  ) : null;
}

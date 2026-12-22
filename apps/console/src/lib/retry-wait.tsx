import { ApiError } from "@amuniva/api-client";
import { useEffect, useState } from "react";
import { useI18n } from "./i18n";
export function useRetryWait() {
  const [seconds, setSeconds] = useState(0);
  useEffect(() => {
    if (!seconds) return;
    const handle = setTimeout(() => setSeconds(seconds - 1), 1000);
    return () => clearTimeout(handle);
  }, [seconds]);
  return {
    seconds,
    blocked: seconds > 0,
    block(error: unknown) {
      if (
        error instanceof ApiError &&
        (error.status === 429 || error.status === 503) &&
        error.retryAfterSeconds
      )
        setSeconds(Math.min(86400, error.retryAfterSeconds));
    },
  };
}
export function RetryWait({ seconds }: { seconds: number }) {
  const { t } = useI18n();
  return seconds ? (
    <p role="status">{t.wait.replace("{seconds}", String(seconds))}</p>
  ) : null;
}

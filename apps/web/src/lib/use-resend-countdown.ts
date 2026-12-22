import { useEffect, useState } from "react";

export function useResendCountdown(durationMs: number) {
  const [deadline, setDeadline] = useState(() => Date.now() + durationMs);
  const [remaining, setRemaining] = useState(() =>
    Math.ceil(durationMs / 1000),
  );
  useEffect(() => {
    let timer: ReturnType<typeof setTimeout>;
    function tick(until: number) {
      const milliseconds = Math.max(0, until - Date.now());
      const next = Math.ceil(milliseconds / 1000);
      setRemaining(next);
      if (next > 0)
        timer = setTimeout(() => tick(until), milliseconds - (next - 1) * 1000);
    }
    tick(deadline);
    return () => clearTimeout(timer);
  }, [deadline]);

  function restart() {
    setDeadline(Date.now() + durationMs);
    setRemaining(Math.ceil(durationMs / 1000));
  }
  return { remaining, blocked: remaining > 0, restart };
}

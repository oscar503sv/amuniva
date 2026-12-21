import { useMutation, type UseMutationOptions } from "@tanstack/react-query";
import { useRef, useState } from "react";

// Query notifies observers asynchronously. Lock the current event immediately
// and render the busy state on the click, before signing or sending the write.
export function useSubmission() {
  const inFlight = useRef(false);
  const [busy, setBusy] = useState(false);
  function begin() {
    if (inFlight.current) return false;
    inFlight.current = true;
    setBusy(true);
    return true;
  }
  function finish() {
    inFlight.current = false;
    setBusy(false);
  }
  return { busy, begin, finish };
}

/**
 * One submission at a time per hook instance. Until it settles, mutateAsync
 * returns the first promise even for different variables. Later variables and
 * callbacks are ignored. Use separate instances for independent submissions.
 */
export function useWriteMutation<TData, TVariables = void, TContext = unknown>(
  options: UseMutationOptions<TData, Error, TVariables, TContext>,
) {
  const submission = useSubmission();
  const mutation = useMutation(options);
  const pending = useRef<Promise<TData> | undefined>(undefined);

  function mutateAsync(...args: Parameters<typeof mutation.mutateAsync>) {
    if (pending.current) return pending.current;
    submission.begin();
    const request = mutation.mutateAsync(...args).finally(() => {
      pending.current = undefined;
      submission.finish();
    });
    pending.current = request;
    return request;
  }

  return {
    ...mutation,
    isPending: submission.busy || mutation.isPending,
    // reset() only detaches the observer. The original request still owns the lock.
    mutateAsync,
    mutate(...args: Parameters<typeof mutation.mutate>) {
      void mutateAsync(...args).catch(() => {
        // Like Query's mutate(), report errors through the observer and callbacks.
      });
    },
  };
}

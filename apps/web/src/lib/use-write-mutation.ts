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

export function useWriteMutation<TData, TVariables = void>(
  options: Omit<UseMutationOptions<TData, Error, TVariables>, "onSettled">,
) {
  const submission = useSubmission();
  const mutation = useMutation({ ...options, onSettled: submission.finish });
  return {
    error: mutation.error,
    isError: mutation.isError,
    isSuccess: mutation.isSuccess,
    isPending: submission.busy || mutation.isPending,
    // Reset only the displayed result. An in-flight write still owns the
    // submission lock until onSettled, even if the observer detaches.
    reset: mutation.reset,
    mutate(variables: TVariables) {
      if (submission.begin()) mutation.mutate(variables);
    },
  };
}
